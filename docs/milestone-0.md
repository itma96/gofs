# Milestone 0 — Read-only "hello world"

> Historicaly reconstructed design record for gofs Milestone 0. 
> M0's single-file implementation has since been **superseded** by M1's layered architecture — this doc captures what M0
> *was* and what it taught us.
>
> **Status: done 2026-05-29.**

---

## 1. Goal

Get the **smallest possible mountable filesystem** working in order to learn the
**mount lifecycle** and the handful of operations the kernel calls — *not* storage.
Success = `ls /tmp/gofs` shows one file and `cat /tmp/gofs/hello` prints its contents.

Everything was intentionally in **one file** (`cmd/gofs/main.go`). There was no real
logic worth separating yet, so the layered architecture (`core` / `storage` /
`adapter`) was deliberately deferred to M1.

---

## 2. What was built

A single, hard-coded, **read-only** file named `hello` living at the root of the
mount, containing static contents (`hello, world`). The mount was opened with
`fuse.ReadOnly()` (later removed in M1 to allow writes).

Operations implemented (the minimum to satisfy `ls` + `cat`):

| Operation     | What it answers                     | Backs        |
| ------------- | ----------------------------------- | ------------ |
| `Root`        | "what is the root node?"            | the mount    |
| `Attr`        | metadata: type, mode, size, times   | `stat`, `ls` |
| `Lookup`      | "what child is named X?"            | path walking |
| `ReadDirAll`  | the list of entries in a directory  | `ls`         |
| `ReadAll`     | a file's contents                   | `cat`        |

---

## 3. How FUSE works (the concept M0 exists to teach)

Normally a filesystem lives in the kernel. **FUSE** ("Filesystem in USErspace") lets
you implement one as an ordinary userspace program:

```
   cat /tmp/gofs/hello
        │
        ▼  the kernel sees /tmp/gofs is a FUSE mount
   VFS layer  ──▶  /dev/fuse  ──▶  our gofs process (answers in Go)
        ◀───────────────────────────────┘
   kernel relays our answer back to `cat`
```

The kernel turns a syscall (`open`, `read`, `getdents`, …) into a **FUSE request**,
ships it over the `/dev/fuse` character device to our process, we answer it in Go, and
the kernel relays the answer back to the calling program. We implement **operations**
(`lookup`, `getattr`, `read`, …) — **never disk blocks**. Where the bytes live is
entirely our choice (in M0: a hard-coded Go string).

Two foundational ideas introduced here:
- **The VFS layer** is where FUSE plugs in — the uniform interface every filesystem
  implements, so `cat` doesn't care whether it's talking to ext4 or to us.
- **Inode model:** identity (the inode number) is separate from naming (a directory
  entry mapping a name → a node). The same node could be reachable by multiple names.

---

## 4. Low-level design (LLD)

### bazil's object-per-node model
`bazil.org/fuse` (pure-Go, no cgo) maps kernel operations onto **Go interfaces**, one
object per node. You implement only the methods you need; any operation whose interface
you don't implement is reported to the kernel as "not supported". Optional capabilities
are discovered by **type assertion** (e.g. "does this node implement `NodeStringLookuper`?").

M0 defined small structs for the root directory and the `hello` file, each implementing
just the interfaces above (`fs.FS` for `Root`, `fs.Node` for `Attr`, `NodeStringLookuper`
for `Lookup`, `HandleReadDirAller` for `ReadDirAll`, `HandleReadAller` for `ReadAll`).

### The mount lifecycle (`cmd/gofs/main.go`)
This is the part M0 really exists to nail, and it survives essentially unchanged today:

1. **Parse** the mountpoint argument (`/tmp/gofs`).
2. **`fuse.Mount(mountpoint, FSName("gofs"), Subtype("gofs"), …)`** — ask the kernel to
   create a FUSE mount; returns a connection over `/dev/fuse`. `defer conn.Close()`.
3. **Signal handling** — `signal.Notify` on `SIGINT`/`SIGTERM`; a goroutine calls
   `fuse.Unmount(mountpoint)` so Ctrl-C / `kill` unmounts cleanly instead of leaving a
   stale mount.
4. **`fs.Serve(conn, root)`** — blocks, serving FUSE requests until unmounted.
5. If a crash ever leaves a stale mount: `fusermount -u /tmp/gofs`.

---

## 5. Concepts learned (carried into later milestones)

- The **FUSE user/kernel round-trip** over `/dev/fuse`; we answer *operations*, not
  block I/O.
- The **VFS layer** and why every filesystem looks the same to `cat`/`ls`.
- **Inode identity vs naming** (the seed of the whole node model).
- **`getattr` is the most-called operation** — the kernel hammers it to validate its
  caches; the `os.ModeDir` bit is what tells the kernel "treat this as a directory".
- bazil's **object-per-node model** and **optional interfaces via type assertion** —
  the pattern the whole adapter is built on.
- The **mount lifecycle** and clean unmount on signals — reused verbatim ever since.

---

## 6. Build & run (unchanged since M0)

```bash
# inside WSL2, from the project root
go build -o /tmp/gofs-bin ./cmd/gofs
mkdir -p /tmp/gofs
/tmp/gofs-bin /tmp/gofs        # mount; blocks until Ctrl-C

# in a second shell:
ls -l /tmp/gofs               # -> hello   (M0)
cat /tmp/gofs/hello           # -> hello, world   (M0)
```
