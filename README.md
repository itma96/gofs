# gofs — learning to build a FUSE filesystem in Go

A from-scratch FUSE filesystem, built as a first Go project. It starts as a
read-only "hello world" and grows toward persistence, snapshots, auditing, and
error correction.

Built on [`bazil.org/fuse`](https://pkg.go.dev/bazil.org/fuse) and developed inside **WSL2 (Ubuntu)**

## What is FUSE

Normally a filesystem lives in the kernel. FUSE ("Filesystem in USErspace")
lets you implement one as an ordinary program. When something runs
`cat /mnt/gofs/hello`, the kernel turns that into requests, ships them to our
process over `/dev/fuse`, we answer in Go, and the kernel relays the answers
back. We implement *operations* (`lookup`, `getattr`, `read`, …) — never disk
blocks. Where the bytes actually live is entirely our choice.

## Prerequisites

- WSL2 with a Linux distro (this repo assumes Ubuntu).
- `/dev/fuse` present and `fusermount` installed (Ubuntu has these by default).
- Go toolchain in WSL. 

## Build & run (inside WSL)

```bash
# from the project root (e.g. /home/andrei/workspace/gofs)
go build -o /tmp/gofs-bin ./cmd/gofs   # build a Linux binary
mkdir -p /tmp/gofs                     # a Linux-native mountpoint
/tmp/gofs-bin /tmp/gofs                # mount; this blocks until Ctrl-C
```

Then, in a second shell:

```bash
ls -l /tmp/gofs        # -> hello
cat /tmp/gofs/hello    # -> hello, world
```

Press **Ctrl-C** in the first shell to unmount. If a crash ever leaves a stale
mount, clear it with:

```bash
fusermount -u /tmp/gofs
```

## The operations implemented so far

| Operation     | What it answers                       | Backs        |
| ------------- | ------------------------------------- | ------------ |
| `Root`        | "what is the root node?"              | the mount    |
| `Attr`        | metadata: type, mode, size, times     | `stat`, `ls` |
| `Lookup`      | "what child is named X?"              | path walking |
| `ReadDirAll`  | the list of entries in a directory    | `ls`         |
| `ReadAll`     | a file's contents                     | `cat`        |

## Target architecture

The guiding rule: **keep the FUSE binding thin; put real logic in a
backend-agnostic core** so it can be unit-tested without mounting, and so the
storage backend can be swapped (memory → disk → copy-on-write).

```
cmd/gofs/               Mount lifecycle: flags, mount, signals, clean unmount
internal/fuseadapter/   THIN: translate FUSE callbacks <-> core operations
internal/core/          The filesystem model: nodes, inodes, the tree (no FUSE imports)
internal/storage/       Where bytes & metadata actually live (memory now, disk later)
```

## Roadmap

- [x] **Milestone 0 — Read-only hello world.** One static file. Learn the mount lifecycle. *(done)*
- [x] **Milestone 1 — In-memory read/write.** A mutable in-memory tree with the full operation set
      (`Create`, `Write`, `Mkdir`, `Unlink`/`Rmdir`, `Rename`, `Setattr`). Design decisions:
    - **One `Node` type** for files and dirs — type lives in the mode bits; dirs hold a `children`
      map, files a `[]byte`; size is derived from the data length.
    - **A single FS-wide `sync.RWMutex`** on a `core.FS` that owns the root and the inode counter
      (read-lock for reads, write-lock for mutations; finer-grained locking is a later option).
    - **Clean-core-first:** `internal/core` is built and unit-tested with no mount, then a thin
      `internal/fuseadapter` maps the FUSE callbacks onto it. (`internal/storage` arrives in M2;
      in M1 a file's bytes live in a `[]byte` on its node.)

      *Build order:* core foundation → `Mkdir`/`Lookup` → file `Read`/`Write`/truncate →
      `Remove`/`Rename` → `fuseadapter` + mount → concurrency pass (`go test -race`).
- [ ] **Milestone 2 — Persistence.** Back the tree with a real directory or a single
      backing file + on-disk metadata; survive an unmount/remount.
- [ ] **Milestone 3 — Advanced.** Copy-on-write snapshots, an append-only audit log, and
      per-block checksums with error correction.
