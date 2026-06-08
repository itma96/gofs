# Milestone 1 — In-memory read/write

> Design record for gofs Milestone 1
>
> **Status: done 2026-06-03. All tests pass under `go test -race ./...`.**

---

## 1. Goal

Turn the static M0 mount into a **mutable, in-memory filesystem** with the full
everyday operation set, and — just as importantly — establish the **layered
architecture** that the rest of the project is built on. File bytes still live purely
in RAM (a `[]byte` per node); *persistence* is M2's job.

Operation set: `Create`, `Write`, `Mkdir`, `Remove`/`Rmdir`, `Rename`,
`Setattr` (truncate / chmod / chown / utimes), and `Open`/`Release` handles.

---

## 2. High-level design (HLD)

### Layering — "clean-core-first"
The guiding rule: keep the FUSE binding **thin**; put real logic in a
**backend-agnostic core** that is unit-testable without ever mounting.

```
bazil.org/fuse
     │
     ▼
internal/fuseadapter   THIN: translate FUSE callbacks <-> core operations
     │ imports
     ▼
internal/core          The filesystem model: nodes, inodes, the tree (NO fuse imports)
     │ uses
     ▼
internal/util          Shared error translation (core sentinels -> syscall.Errno)
```

- **`internal/core`** never imports `bazil.org/fuse`. It's built and unit-tested first,
  in isolation, with no mount involved.
- **`internal/fuseadapter`** is a thin translation layer that maps bazil's interface
  methods onto `core` operations and translates errors via `util.MapErr`.
- **`internal/util`** holds the error boundary so POSIX `errno` values never leak into
  `core`.

This is the architecture M2 plugs `internal/storage` into (below `core`).

### Where bazil's methods come from
bazil maps kernel operations onto Go interfaces; you implement the ones you need, and
bazil discovers them by **type assertion**. Satisfaction is asserted at compile time
with `var _ fs.NodeCreater = Dir{}`-style checks at the top of `adapter.go`.

---

## 3. Low-level design (LLD)

### 3.1 `core.FS` — owns the tree, the inode counter, and the lock
```go
type FS struct {
    root    *Node
    counter atomic.Uint64   // lock-free inode allocator
    mu      sync.RWMutex    // single FS-wide lock
}
```
All filesystem operations are methods on `*FS`. `NewFS()` builds the root directory
(inode 1, `ModeDir | 0555`).

### 3.2 `core.Node` — one type for files and dirs
```go
type Node struct {
    inode    uint64
    mode     os.FileMode      // type bits carry file-vs-dir
    uid, gid uint32
    ctime, atime, mtime time.Time
    data     []byte           // file contents (files only)
    parent   *Node            // backpointer (nil for root)
    children map[string]*Node // entries (dirs only)
    isDead   bool             // set on delete; guards stale references
}
```
- **Single `Node` type** for both files and directories — the `os.ModeDir` bit in
  `mode` carries the type. Dirs hold a `children` map; files hold `data`; **size is
  derived** (`len(data)`), never stored, so there's no two-sources-of-truth drift.
- Accessors: `INode()`, `IsDir()`, `IsFile()`, `IsDead()`.

### 3.3 Supporting types
```go
type Attrs struct {     // what the kernel asks for via getattr
    Inode, Size, Blocks uint64
    Mode os.FileMode; Uid, Gid uint32
    Ctime, Atime, Mtime time.Time; Nlink uint32
}
type DirEntry struct { Name string; Inode uint64; Type os.FileMode }
```
- `Attrs()` derives `Size`/`Blocks` from `len(data)` (4096/8 defaults for dirs), and
  **`Nlink`**: `1` for files, `2 + len(children)` for directories.

### 3.4 Operations on `*FS`
`Attrs`, `Lookup`, `ReadDir`, `ReadFile`, `ReadFileAt`, `CreateFile`, `CreateDir`,
`MkDir`, `WriteFile`, `WriteFileAt`, `TruncateFile`, `SetMode`, `SetOwner`, `SetMTime`,
`SetATime`, `SetSize`, `RemoveFile`, `RemoveDir`, `Rename`.

- **Locking:** RLock for reads (`Attrs`/`Lookup`/`ReadDir`/`ReadFile*`), exclusive Lock
  for mutations. **No atime-on-read** (it would force a write lock on every read and
  kill read parallelism).
- **`ReadFile` copies out** (`make`+`copy`) rather than returning the internal slice —
  avoids handing callers an aliased `[]byte` that races with writers.
- **`Rename`** implements POSIX **atomic replacement** (not delete-then-create),
  including a **self-rename short-circuit** (`oldDir==newDir && oldName==newName → nil`)
  and type-match checks for an existing destination (file↔dir mismatches, non-empty
  target dir → error).

### 3.5 Error boundary — `internal/util.MapErr`
`core` returns **sentinel errors** (`ErrNotFound`, `ErrIsDir`, `ErrNotDir`, `ErrIsFile`,
`ErrNotFile`, `ErrExists`, `ErrNotEmpty`, `ErrInvalidOp`); `util.MapErr` translates them
to `syscall.Errno` (`ENOENT`, `EISDIR`, `ENOTDIR`, `EEXIST`, `ENOTEMPTY`, `EPERM`, with
`EIO` as the catch-all). POSIX stays entirely out of `core`.

### 3.6 Adapter shape (`internal/fuseadapter`)
```go
type Adapter struct { fs *core.FS }
type Dir  struct { n *core.Node; fs *core.FS }   // VALUE type
type File struct { n *core.Node; fs *core.FS }   // VALUE type
type DirHandle  struct { n *core.Node; fs *core.FS }
type FileHandle struct { n *core.Node; fs *core.FS; Flags fuse.OpenFlags }
```
- **`Dir`/`File` are value types** — required so bazil's NodeID map-key equality works
  (two `Dir{}` wrapping the same `*Node`+`*FS` compare equal).
- **Dispatch logic:** `Dir.Create` branches on `req.Mode&os.ModeDir` (→ `CreateDir`+
  `DirHandle` or `CreateFile`+`FileHandle`); `Dir.Remove` branches on `req.Dir`
  (→ `RemoveDir`/`RemoveFile`); `Dir.Rename` type-asserts `newDir` back to `Dir` to
  reach its `*core.Node`.
- **`Setattr`** checks the `req.Valid` bitmask before calling each setter
  (`Mode`/`Uid`/`Gid`/`Mtime`/`Atime`/`Size`), then re-reads `Attrs` and fills
  `resp.Attr` so the kernel's attribute cache stays current.
- **`Dir.Open` returns a `DirHandle`** (and `DirHandle.ReadDirAll` backs `ls`); without
  this the kernel can't `readdir` subdirectories on a real mount.
- **`ReadDirAll`** converts `DirEntry.Type` (`os.FileMode`) to `fuse.DirentType` with an
  explicit switch — **not** a numeric cast (`os.ModeDir = 0x80000000 ≠ fuse.DT_Dir = 4`).

### 3.7 Mount wiring (`cmd/gofs/main.go`)
Same lifecycle as M0 (mount → signal handler → `fs.Serve`), but now wires
`core.NewFS()` + `fuseadapter.NewAdapter(filesystem)`, and `fuse.ReadOnly()` is removed
so writes are allowed.

---

## 4. bazil interface ↔ core method map

| bazil interface / method            | Implemented on | core call(s)                          |
| ----------------------------------- | -------------- | ------------------------------------- |
| `fs.FS.Root`                        | `Adapter`      | `FS.Root`                             |
| `fs.Node.Attr` / `NodeGetattrer`    | `Dir`,`File`   | `FS.Attrs`                            |
| `NodeStringLookuper.Lookup`         | `Dir`          | `FS.Lookup` (+`Attrs` to pick type)   |
| `NodeCreater.Create`                | `Dir`          | `FS.CreateDir` / `FS.CreateFile`      |
| `NodeMkdirer.Mkdir`                 | `Dir`          | `FS.MkDir`                            |
| `NodeRemover.Remove`                | `Dir`          | `FS.RemoveDir` / `FS.RemoveFile`      |
| `NodeRenamer.Rename`                | `Dir`          | `FS.Rename`                           |
| `NodeOpener.Open`                   | `Dir`,`File`   | → `DirHandle` / `FileHandle`          |
| `NodeSetattrer.Setattr`             | `Dir`,`File`   | `SetMode`/`SetOwner`/`SetMTime`/`SetATime`/`SetSize` |
| `HandleReadDirAller.ReadDirAll`     | `DirHandle`    | `FS.ReadDir`                          |
| `HandleReader.Read`                 | `FileHandle`   | `FS.ReadFileAt`                       |
| `HandleWriter.Write`                | `FileHandle`   | `FS.WriteFileAt`                      |
| `HandleReadAller.ReadAll`           | `FileHandle`   | `FS.ReadFile`                         |

---

## 5. Important observations / decisions

- **Value vs pointer types in the adapter.** `Dir`/`File` are *value* types because
  bazil uses them as map keys (NodeID equality). Handles are where per-open state and a
  meaningful `Release` would live.
- **Package-level encapsulation.** Go's encapsulation is per-*package*, not per-type, so
  `core.FS` can touch a `core.Node`'s unexported fields directly — no getters/setters
  needed inside `core`. The adapter only sees the exported accessors.
- **The `isDead` flag.** A global write lock alone does **not** prevent a `Rename` into a
  directory that was concurrently removed (a stale cached `Dir` reference could be passed
  as `newDir`). `isDead` is set on delete and checked by mutators to reject operations on
  orphaned nodes. (We considered using the `parent` pointer instead but kept the explicit
  flag.)
- **POSIX semantics encoded:** `Rename` is atomic replacement; unlink-while-open is
  handled by Go's GC keeping a deleted node alive as long as an open handle/reference
  exists; deleting a node just `delete()`s it from its parent's `children`.
- **`xxxLocked` discipline.** `sync.RWMutex` is **non-reentrant** — a method that already
  holds the lock must call an unlocked helper, never another public locking method.
- **Derived size** (`len(data)`, never stored) avoids two-sources-of-truth drift — a
  principle carried forward into M2's design.
- **Test placement (deliberate):** `core` is **white-box** tested (`package core` /
  internal access) because it's our own internals we may want to poke at low level for
  future complex scenarios; `fuseadapter` is **black-box** tested
  (`package fuseadapter_test`, through bazil's interfaces via type assertions) because it
  acts as an API consumed by an external library. 65+ tests, all green under `-race`.
- **The adapter exposes `core` internals** (`*core.Node`/`*core.FS` on the wrapper
  structs). Accepted as unavoidable for the wrapper pattern.

---

---
