# gofs — learning to build a FUSE filesystem in Go

A from-scratch FUSE filesystem, built as a first Go project. It starts as a
read-only "hello world" and grows toward persistence, snapshots, auditing, and
error correction.

Built on [`bazil.org/fuse`](https://pkg.go.dev/bazil.org/fuse) and developed inside **WSL2**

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

Common tasks are bundled in the **`Makefile`** — run them from the project root:

Build:

```bash
make build     # compile the gofs binary (./gofs)
```

Mount:

```bash
./gofs --mountpoint /tmp/gofs --backend mem
```

Then, in a second shell:

```bash
ls -l /tmp/gofs        # -> hello
cat /tmp/gofs/hello    # -> hello, world
```

Press **Ctrl-C** in the mount shell to unmount. If a crash ever leaves a stale
mount, clear it with:

```bash
fusermount -u /tmp/gofs
```

### Make targets

| Target | What it does |
| --- | --- |
| `make build` | Compile the `gofs` binary into the repo root. |
| `make test` | Run all unit tests (`go test ./...`, cached). |
| `make race` | Run all unit tests under the race detector. |
| `make cover` | Run tests and print per-package coverage. |
| `make vet` | Static analysis (`go vet ./...`). |
| `make fmt` | Format every Go file in place (`gofmt -w`). |
| `make check` | Pre-commit gate: `fmt` → `vet` → `race`. |
| `make verify` | Build + mount + exercise the filesystem (smoke test). |
| `make clean` | Remove the built binary. |
