# gofs — project context for Claude

> Auto-loaded by Claude Code at the start of every session (lives at the project root).
> Keep it current as milestones progress — this is the shared source of truth for what gofs
> is, where it's going, and how to work on it.

## What this is

**gofs** is a FUSE (Filesystem in USErspace) written in Go, built as Andrei's **first Go
project**. The goal is *learning*: start with the smallest mountable filesystem and grow it
toward real features. Andrei is new to both Go and filesystem internals, so **explain the
"why" as we build** (inodes, lookup, the VFS layer, the FUSE user/kernel round-trip),
introduce abstractions only when there's real variation to justify them, and go one
milestone at a time.

## Working agreement

- **Andrei writes all the gofs code.** Claude's role is design, concept explanation, API/reference,
  and code review — *not* producing the implementation. Generic Go snippets that illustrate a language
  feature are fine; gofs structs and method bodies are Andrei's to write.
- **Teach as we build**, exhaustively and unhurried — explain the *why* (inodes, lookup, the VFS layer,
  the FUSE user/kernel round-trip, Go idioms). Introduce abstractions only when real variation justifies them.
- Keep the FUSE binding layer **thin**; put real logic in a **backend-agnostic core** that is
  unit-testable without mounting (the `core` package must never import `bazil.org/fuse`).
- Verify every milestone by actually mounting and exercising the filesystem.

## Tech & environment

- Language: **Go** (Linux build — `go1.26.3` at `/usr/local/go` inside WSL).
- FUSE library: **`bazil.org/fuse`** (pure Go, no cgo).
- Platform: **WSL2 Ubuntu** (FUSE is Linux-only; Windows has no native FUSE).
- Code lives at **`/home/andrei/workspace/gofs`** (native ext4).

## Build / run / test

A **`Makefile`** at the repo root wraps the common tasks — prefer it:

```bash
cd /home/andrei/workspace/gofs
make check     # pre-commit gate: fmt -> vet -> race (run this before claiming green)
make test      # go test ./...  (cached; runs every package from the root)
make race      # go test -race ./...
make build     # compile ./gofs
make verify    # one-shot build + mount + smoke test (wraps scripts/verify.sh)
```

Mount manually after `make build` (blocks until Ctrl-C):

```bash
./gofs --mountpoint /tmp/gofs --backend mem
```

Full target list and the equivalent raw `go` commands are in `README.md`.
Note `make build` outputs the binary as `./gofs` in the repo root (not
`/tmp/gofs-bin`); `scripts/verify.sh` runs it as `./gofs`.

## Architecture

```
cmd/gofs/             Mount lifecycle: flags, mount, signals, clean unmount
internal/fuseadapter/ THIN: translate FUSE callbacks <-> core operations
internal/core/        Filesystem model: nodes, inodes, the tree
internal/storage/     Where bytes & metadata actually live
```

At Milestone 0 everything is intentionally in one file (`cmd/gofs/main.go`). 
Milestone 1 introduces `internal/core` (built and unit-tested *first*, before any FUSE glue) and a thin `internal/fuseadapter`;
`internal/storage` is deferred to Milestone 2 (in M1 a file's bytes are just a `[]byte` on its node).

## Milestones / scope of work

- [x] **Milestone 0 — Read-only hello world.** A single static `hello` file at the root. Implements
      `Root`, `Attr`, `Lookup`, `ReadDirAll`, `ReadAll`. Goal: learn the mount lifecycle.
      **Status: done & verified 2026-05-29.** Design record: [`docs/milestone-0.md`](docs/milestone-0.md).
- [x] **Milestone 1 — In-memory read/write.** Mutable node tree; full op set: `Create`, `Write`,
      `Mkdir`, `Remove`/`Rmdir`, `Rename`, `Setattr` (truncate/chmod/chown), `Open`/`Release`
      handles. Layered architecture (`core` / `fuseadapter` / `util`). Concurrency via single
      FS-wide `RWMutex`. Full unit test coverage under `go test -race`. 
      **Status: done & verified 2026-06-03.** Design record: [`docs/milestone-1.md`](docs/milestone-1.md).
- [ ] **Milestone 2 — Persistence (block-device storage).** The tree must survive
      unmount/remount. **Full design + phased plan: [`docs/milestone-2.md`](docs/milestone-2.md).**
      Decided approach (Path 2): disk is the source of truth, laid out like a real on-disk
      filesystem (superblock + bitmaps + inode table + data blocks) with a block allocator and a
      block cache. Two seams: `storage.Backend` (per-inode bytes, what `core` depends on) over
      `BlockDevice` (raw blocks: `MemoryBlockDevice` / `FileBlockDevice`). **storage owns the
      whole inode** (metadata + size + blocks); `core.Node` slims to a namespace node (inode
      handle + tree) — no mirrored state, no Meta DTO (read-through `Stat` + setters). Build via a
      trivial `MemBackend` bridge so the suite stays green through the `core` strip, then swap in
      `BlockBackend`, then `FileBlockDevice` for real persistence.
- [ ] **Milestone 3 — Advanced.** Copy-on-write **snapshots** (atomic root pointer swap, retained
      old roots), an append-only **audit log** (record every mutating op with timestamp + args),
      and per-block **checksums + error correction** (hash on write, verify on read, parity).

## Milestone 1 — design decisions (complete)

**Architecture decisions:**
- **Node model:** single `Node` type for both files and dirs (mode bits carry the type). Dirs hold
  `children map[string]*Node`; files hold `data []byte`. Size is derived (`len(data)`), never stored.
- **Locking:** single FS-wide `sync.RWMutex` on `core.FS`. RLock for reads, Lock for mutations. No
  atime-on-read (would force write lock on every read). `dead bool` flag on Node guards against
  Rename into an orphaned directory.
- **Error boundary:** `core` returns sentinel errors (`ErrExists`, `ErrNotFound`, `ErrNotEmpty`, …);
  `internal/util.MapErr` translates to `syscall.Errno` — POSIX stays out of `core`.
- **Adapter shape:** `Dir`/`File` value types (required for bazil NodeID map key equality);
  `*FileHandle`/`*DirHandle` pointer types (enables meaningful `Release`). Compile-time interface
  checks (`var _ fs.NodeCreater = Dir{}`) at top of adapter.go.
- **Packages introduced:** `internal/core` (filesystem model, no FUSE imports),
  `internal/fuseadapter` (thin FUSE glue), `internal/util` (shared `MapErr`).

**Status: done. All tests pass under `go test -race ./...`.**

## Current focus

**Milestone 2 — persistence (block-device storage).** Design is complete and
captured in **[`docs/milestone-2.md`](docs/milestone-2.md)** (HLD + LLD + phased
implementation plan + key decisions). Next action: start **Phase 1** (define `storage.Backend`, 
add the `MemBackend` bridge, strip content out of `core.Node`). 
