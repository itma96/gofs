# Milestone 2 — Persistence (block-device storage)

> Design doc + implementation plan for gofs Milestone 2. This is the persistent
> source of truth for what M2 is, why it's shaped the way it is, and the order we
> build it in. Written before implementation; update as reality teaches us things.

---

## 1. Goal

The filesystem must **survive an unmount/remount**. A file written today
(`echo hi > /tmp/gofs/foo`, `mkdir sub`) must still be there after the gofs
process is restarted tomorrow.

To get there we stop keeping file content in RAM and instead treat a real backing
store as the **source of truth**, laid out like an actual on-disk filesystem
(superblock + bitmaps + inode table + data blocks), with an allocator and a block
cache in front of it.

---

## 2. Why this model (and not a simpler one)

We considered three persistence models:

- **Model A — write-through snapshot:** every mutation immediately serializes the
  whole tree. Simple, but pays I/O on every op and keeps everything in RAM.
- **Model B — checkpoint:** load the whole tree on mount, run purely in memory,
  flush the whole tree on unmount (atomic `rename` of a JSON/gob file). Simple and
  fast, but **keeps the entire filesystem resident in RAM** the whole time — a 4 GB
  file means 4 GB of `[]byte`. Crash loses everything since the last checkpoint.
- **Model C / "Path 2" — block device (chosen):** disk is the source of truth.
  File bytes live in fixed-size blocks on a backing store; only a bounded cache is
  in RAM. This is how real filesystems (ext2/3/4) work. It's more work, but it's
  the genuinely educational path and it's the only one that bounds memory.

We chose **Path 2**. It reshapes M3 too: WAL/journaling, CoW snapshots, and
checksums all become *backend decorators* on top of the abstraction we build here.

### Key realization: memory bound vs durability are two different problems

A periodic write-buffer/flush goroutine (write-back) solves **durability and write
batching** — it does **not** by itself bound memory. Memory is only bounded when
**disk is the source of truth** and we keep just a **bounded cache** that can
**evict clean blocks** and fault them back in on demand. The two mechanisms compose
but are independent; we need both, and they live in the same cache structure.

---

## 3. Core concepts (the two cache mechanisms)

Disk is the truth; RAM is a small, fast window onto it. One **block cache** holds
both mechanisms:

### Cache with eviction (the read side / demand paging)
- A bounded map `blockNum → bytes`. **Hit** → return instantly. **Miss** → `pread`
  from disk, insert, return ("demand paging" — a block enters RAM only when touched).
- When full, **evict** by **LRU** (least-recently-used): map for O(1) lookup +
  doubly-linked list for use-order; move-to-front on access, drop the tail.
  (Real kernels approximate LRU with clock/second-chance to avoid per-access list
  locking; strict LRU is the right first build.)

### Write batching (the write side / write-back)
- **Write-through** = every write hits disk immediately (simple, safe, slow).
- **Write-back** (chosen) = a write only updates the cached block and sets a
  **dirty bit**; the real disk write is deferred and batched by a background flusher.
- Batching wins via **write coalescing** (1000 appends to one block → one disk
  write), **amortization**, and **ordering** (fewer seeks).
- Flush triggers: **periodic** goroutine, **dirty-pressure threshold**, **eviction
  of a dirty block** (must write back before reuse), and **explicit fsync/unmount**.
- Cost: a **crash window** between "write returned" and "flushed" — the durability
  price of speed. `fsync`/unmount force the flush. (Ordering hazards here are what
  M3's journaling tames.)

### They are one structure
Each cache entry: `{ blockNum, data, dirty }` + its LRU position.
- Read: hit → return; miss → maybe evict, load, insert.
- Write: load if needed, modify, set `dirty`, return (disk untouched).
- Eviction: dirty victim → flush first, then reuse; clean victim → drop free.
- Flusher: walk cache, write dirty entries, clear dirty bits.

Demand paging fills it, write-back drains it, eviction empties it, the dirty bit
decides whether emptying costs a write. Resident memory is capped at
`cacheCapacity × blockSize` regardless of file sizes — this is the payoff.

---

## 4. High-level design (HLD)

### Layering — two seams

```
bazil.org/fuse
     │
     ▼
internal/fuseadapter   (thin: translate FUSE callbacks <-> core)
     │ imports
     ▼
internal/core          (logical FS: tree, names, POSIX semantics, locking)
     │ depends on  storage.Backend (INTERFACE)
     ▼
internal/storage
     Backend (interface)  ◀── BlockBackend (impl)  [+ MemBackend bridge/reference]
                                   │ uses
                                   ▼
                            BlockDevice (interface)
                                   │ 
                                   ▼ 
                            BlockDeviceImpl
                    (*os.File: img / loop / tmpfs / memfd)
```

Two interfaces = two layers of variation:

| Variation | Lives at |
| --- | --- |
| mem vs file vs loop vs tmpfs vs partition | **`BlockDevice`** |
| RAID/striping, block-level encryption | **`BlockDevice`** |
| heap vs block vs remote storage model | **`Backend`** |
| WAL, CoW snapshots, checksums (M3) | **`Backend`** (decorators — they compose/stack) |

Rule of thumb: needs only raw block r/w → `BlockDevice`; needs inode/allocation
knowledge → `Backend`.

### Why `Backend` is an interface but `FS` is not
`Backend` has many real implementations (block, mem, remote, and M3 decorators:
WAL/CoW/checksum) and test fakes — `core` must swap them without changing. `FS` has
exactly one implementation and no consumer that needs to swap it; an interface there
would be speculative. Abstract on the second instance, not the first. (`FS` would
graduate to an interface only when a second filesystem-logic exists, e.g. an M3 CoW
snapshot view.)

### The mountpoint vs the backing store (crucial distinction)
- **Mountpoint** (`/tmp/gofs`) is a **view** — a directory the kernel hijacks to
  route FUSE requests to our process. Nothing is stored there; it's empty when
  unmounted.
- **Backing store** (`gofs.img`, `/dev/loop0` or in-memory file) is where bytes actually live — a
  regular file or block device we treat as a raw array of blocks via `pread`/`pwrite`.
  Only this survives an unmount. Set via a `--backing <path>` flag, separate from the
  mountpoint.

The nice irony: our filesystem stores its "disk" as a single file inside another
filesystem (ext4) — exactly how disk images, VM disks, and loop mounts work.

### Backing-store "realness" ladder
To gofs every rung is identical — an array of blocks at byte offsets — so moving up
costs **zero code**, just a different `--backing` target:
- **Regular file** (`gofs.img`) — simplest.
- **Loop device** (`losetup /dev/loop0 gofs.img`) — a file presented as a real
  block-device node. **Our default "closer to real" target; works in WSL2.**
- **LVM logical volume** (`/dev/vg/gofs`) — the real "allocate 60 GB" carve-out;
  may need device-mapper kernel modules in WSL2.
- **Real attached disk/partition** via `wsl --mount`.
- ⚠️ Pointing `--backing` at a real device silently overwrites whatever is there.
  Until battle-tested, only use a loop device / scratch volume / `gofs.img`.

`BlockDeviceImpl` can represent an in-memory-backed device via RAM-backed fd
(`memfd_create`) or path-backed device modes (file/loop/disk). A kernel RAM disk
(`'/dev/ram0'`, or a file on tmpfs/`/dev/shm`) is still accessed through the same
unified `BlockDeviceImpl` abstraction.

---

## 5. Low-level design (LLD)

### 5.1 Domain split — single ownership, nothing mirrored

The big decision: **storage owns the entire inode** (metadata + size + blocks).
`core.Node` slims to the **namespace/tree** node + an inode handle. This kills the
only place we'd have had duplicated in-memory state.

```
core.Node  (logical / namespace node — close to a kernel dentry + inode handle)
    inode    uint64              ← the handle into storage
    parent   *Node
    children map[string]*Node
    isDead   bool

storage inode  (owned entirely by storage, keyed by inode number)
    mode, uid, gid
    atime, ctime, mtime
    size
    blocks []uint32             ← direct (+ later indirect) block pointers
```

- **No field appears on both sides.** The only shared thing is the `uint64` inode
  number (the handle).
- **No `Meta` DTO / write-through sync.** (We deliberately dropped it — see §5.2.)
- Consequences vs M1: `Node.data []byte` **removed**; `Node` never gains `size`;
  `FS.counter` **removed** (inode allocation moves to `Backend.AllocInode`).
- `nlink` stays **core-derived** from the tree (`core` owns `children`), not stored.

#### Why storage owns metadata (we rejected the Meta DTO)
Initially we planned `core.Node` to cache metadata and sync it down via a metadata-
only `Meta` DTO (`GetMeta`/`SetMeta`). We rejected it because:
- `size` already lives in storage; **times change on the same write op as size**,
  so splitting them across the boundary was an inconsistency. One owner fixes it.
- storage keeps the (still small: 32768 × 128 B = 4 MB) inode table **resident in memory**
  anyway, so caching metadata again in `core.Node` is a redundant second copy —
  the exact "two homes → drift" hazard we've avoided everywhere (cf. derived size).
- The kernel caches metadata in the VFS inode because its on-disk inode isn't fully
  resident and generic VFS code touches metadata without the fs driver — **neither
  applies to us** (inodes resident; `core` always goes through `Backend`).

Trade-offs we accepted:
- `getattr` (hot) now crosses into storage — but it's an in-memory map lookup, not
  I/O, **provided storage keeps inodes resident**.
- Slightly more lock contention on `getattr` (core lock + storage's own lock, which
  it needs anyway for the flusher). Acceptable for clarity.

The boundary struct didn't vanish — it changed role: instead of a cached
bidirectional sync packet, it's a **transient read-through result** (`Stat(ino)`)
that `core` forwards to the kernel and does not store.

### 5.2 `storage.Backend` interface (what `core` depends on)

Per-inode, byte-oriented. `core` thinks "bytes at offset in file N"; storage turns
that into block allocation + cache writes internally. Illustrative shape:

```go
type Backend interface {
    // content
  ReadAt(ino uint64, off uint64, dst []byte) (uint64, error)
  WriteAt(ino uint64, off uint64, src []byte) (uint64, error) // non-shrinking; grows as needed
  Truncate(ino uint64, size uint64) error                     // grows/shrinks inode size

    // metadata: read-through + explicit setters (NO cached Meta DTO)
    Stat(ino uint64) (InodeInfo, error)                      // mode/uid/gid/times/size
    SetMode(ino uint64, mode os.FileMode) error
    SetOwner(ino uint64, uid, gid uint32) error
    SetTimes(ino uint64, ctime, atime, mtime time.Time) error

    // lifecycle
    AllocInode(info InodeInfo, data []byte) (uint64, error)
    FreeInode(ino uint64) error

    Flush() error
    Close() error
}
```

- `InodeInfo` is a transient read result (mode, uid, gid, size, a/c/mtime). `core`
  adds `inode` + derived `nlink` to build `core.Attrs`.
- **Timestamp policy:** content ops (`WriteAt`/`Truncate`) bump `mtime`/`ctime`
  inside storage (it owns them and is the one mutating). Pure-metadata ops are
  driven by `core` calling the setters. POSIX *policy* otherwise stays in `core`.

### 5.3 `BlockDevice` interface (raw block I/O)

The lowest seam — "an array of blocks I can read and write." The **only** thing
that differs between in-memory and on-disk; everything above it (`BlockBackend`:
format, allocator, inode table, cache) is written **once** against this.

```go
type BlockDevice interface {
  Type() BlockDeviceType
  BlockSize() uint64
    NumBlocks() uint64
  ReadBlock(n uint64, buf []byte) error
  ReadBlockAt(n uint64, off uint64, dst []byte) error
  ReadBlocks(n uint64, count uint64, dst []byte) error
  WriteBlock(n uint64, buf []byte) error
  WriteBlockAt(n uint64, off uint64, src []byte) error
  WriteBlocks(n uint64, count uint64, src []byte) error
    Sync() error
    Close() error
}
```

Implementation:
- **`BlockDeviceImpl`** — unified implementation backed by `*os.File`, with constructor
  modes for file, loop, disk, and RAM-backed (`memfd_create`) devices. `ReadAt`/
  `WriteAt` are issued at `n*blockSize`; `NumBlocks` is configured per constructor
  mode and reflects the effective device capacity.

> Naming/update: device variants are now constructor modes on one concrete type
> (`BlockDeviceImpl`) instead of separate concrete device structs.

### 5.4 On-disk layout

Conventions:
- **Block size: 4096 bytes.**
- **Little-endian** everywhere (baked into the format).
- **`0` is the nil sentinel** for both block pointers (`direct[i]==0` = no block,
  enables sparse files) and inode numbers. Block 0 is the superblock (never a data
  block) and inode 0 is reserved, so neither is ever allocated.
- **Inode 1 = root.**
- **Whole-device block bitmap** (one bit per block across the entire device) so a
  block's bitmap index *is* its absolute block number — no translation.

```
 block #
┌────────────┬──────────────────────────────────────────────────────────┐
│ 0          │ Superblock                                                 │
│ 1 … B      │ Block bitmap   (B = ceil(totalBlocks / 8 / 4096) blocks)   │
│ next I     │ Inode bitmap   (I = ceil(inodeCount / 8 / 4096) blocks)    │
│ next 1024  │ Inode table    (32768 inodes ÷ 32 per block)               │
│ rest       │ Data blocks    (allocated on demand)                       │
└────────────┴──────────────────────────────────────────────────────────┘
```

Region boundaries are computed at format from `totalBlocks` and stored in the
superblock — code never hardcodes offsets, it reads them from block 0.

Worked sizes:
- **64 MB device** → 16,384 blocks → block bitmap = 1 block, inode bitmap = 1
  block, inode table = 1024 blocks → data starts at block 1027.
  (Use a 64 MB device — or even a plain 64 MB file — for fast tests.)
- **60 GB device** → ~15.7 M blocks → block bitmap = 480 blocks.

**Superblock (block 0):**
```
magic        uint32   // 0x676F6673 ("gofs")
version      uint32   // format version, from day one
blockSize    uint32   // 4096
totalBlocks  uint64
inodeCount   uint32   // 32768 (fixed for now; can scale later)
freeBlocks   uint64
freeInodes   uint32
blockBitmapStart uint32
inodeBitmapStart uint32
inodeTableStart  uint32
dataStart        uint32
rootInode    uint64   // 1
```

**Inode record — 128 bytes** (32 per 4 KB block; same size ext2 uses):
```
mode   uint32
uid    uint32
gid    uint32
size   uint64
atime  int64           // unix nanos (time.Time <-> int64 via UnixNano)
ctime  int64
mtime  int64
nlink  uint32          // for later hardlinks; computed value otherwise
direct [12]uint32      // 12 direct pointers      → 48 KB inline
singleIndirect uint32  // block of 1024 pointers  → +4 MB
doubleIndirect uint32  // reserved
_      [padding]byte   // pin to exactly 128 bytes
```

> Implement **direct pointers only first**; reserve the indirect slots now so the
> on-disk format is stable and adding indirection later needs no reformat. In memory
> `BlockBackend` can hold a flat `blocks []uint32` and pack/unpack direct+indirect at
> save/load so read/write logic stays simple.

### 5.5 Block allocator

- **Free bitmap**, one bit per block (`1`=used). Held in memory as `[]uint64`/`[]byte`
  for fast scanning; persisted to its region.
- `alloc() uint32`: first 0 bit → set used, decrement `freeBlocks`, return (ENOSPC if
  none). `free(n)`: clear bit, increment.
- **First-fit** to start (simplest); next-fit (a `lastAlloc` cursor) later for spread.

#### Fragmentation: a non-issue here (important observation)
Because a file is a **list of block numbers**, not a contiguous extent, **growth
never fails due to fragmentation as long as any block is free anywhere**. Scattering
only costs **locality** (more seeks), never correctness — and the cache hides most of
that. Contrast contiguous/extent allocation, where the next adjacent block must be
free and growth can fail amid plenty of free space (the real fragmentation nightmare).
So for M2 we **do not solve fragmentation** — just allocate from wherever's free.
(Optional later: bias `alloc` toward a file's existing blocks for locality.)

### 5.6 Truncate

- **Grow:** for each new block index, `alloc()`, **zero-fill** it (POSIX: grown region
  reads as zeros — also a security must, no leaking a deleted file's bytes), append to
  `blocks`. Also zero the old last block's slack. Set `size`.
- **Shrink:** `free()` the tail blocks back to the bitmap, trim `blocks`, set `size`.
- **Reads always clamp to `size`** (the block list rounds up to block granularity; the
  last block is partially used). This is why `size` must be stored explicitly — it can
  no longer be derived from `len(data)`.
- Optional later: **sparse files / holes** — `blocks[i]==0` means "unallocated, reads
  as zeros, costs no disk"; only `alloc` on actual write. Makes huge sparse files O(1).

### 5.7 Format (`mkfs`) vs mount

- **Format lives in storage**, not `core` (pure physical layout). Triggered by a
  `--format` flag.
- Format only **initializes metadata regions + root inode**; it does **not** zero the
  data region (slow and pointless). Safe because the **bitmap is the source of truth**
  for validity and `alloc` zero-fills on use.
- Steps: determine device size (`Seek` to end) → compute geometry → write superblock →
  write block bitmap (mark all metadata blocks `0…dataStart-1` used) → write inode
  bitmap (mark inode 0 + root used) → write root inode (empty dir: `ModeDir|0755`, size 0,
  no blocks, nlink 2) → `Sync`.
- **Mount vs format decision** via the superblock **magic number**: normal run reads
  block 0, magic present → load; absent → fail loudly ("not formatted; run --format").
  `--format` writes fresh metadata regardless (guard against clobbering an existing
  magic — refuse or require `--force`).

### 5.8 Directory persistence — "directories are files"

Everything above persists inode content + metadata, but the **tree** (names → inodes,
parent/child) must also survive restart. In current code, directories are persisted as
**files whose content is fixed-size dirents**, written through the same `WriteAt` path.

- **Runtime:** `core.Node.children` (the map) stays the live, fast tree.
- **On disk:** a directory's data blocks hold serialized fixed-size dirents.
- **Mutations** (create/remove/rename) update the map **and** the directory's on-disk
  content via the backend.
- **Mount (`OpenFS`):** read root dirents, rebuild `children`, recurse down with
  a visited-inode guard.

Current dirent format:
- `DirEntrySize = 256` bytes.
- `name[248]` zero-padded bytes + `inode uint64`.
- `OpenFS` validates directory size alignment (`size % DirEntrySize == 0`) and skips
  tombstone/empty records (`inode == 0`).

---

## 6. Implementation plan (phased; each phase ends green)

Sequencing trick that makes "strip core first" safe: introduce the `Backend`
**interface** plus a **trivial `MemBackend`** (`map[uint64]*{data []byte, info}`,
~30 lines, non-persistent) as a **bridge**. The moment content leaves `core`,
`MemBackend` backs it and the whole suite stays green. All block complexity is then
built behind the same interface and swapped in. Nothing is red for long; nothing is
thrown away. (`MemBackend` also stays forever as a fault-isolation reference: a bug
that appears against `BlockBackend` but not `MemBackend` is in the block layer.)

- **Phase 1 — Interface + strip `core` onto `MemBackend`.** Define `storage.Backend`
  + `InodeInfo`. Implement `MemBackend`. Slim `core.Node` (drop `data`; never add
  `size`); `core.FS` gains `backend`, drops `counter`. Rewire ops to the backend
  (`ReadAt`/`WriteAt`/`Truncate`/`Stat`/setters/`AllocInode`/`FreeInode`). ✅ **full
  existing core + adapter suite passes against `MemBackend`** — core is now
  content-free, interface proven.

- **Phase 2 — `BlockDevice` + `BlockDeviceImpl` modes.** Define the interface; implement
  the unified block-device type with file/loop/disk/ram constructor modes.

- **Phase 3 — On-disk format.** Constants; `superblock` + `inode` structs (fixed, LE,
  128 B, padding); encode/decode via `encoding/binary`. `BlockBackend` skeleton over a
  `BlockDevice`; `Format()`; mount-load (read + validate superblock). ✅ format →
  reopen → decode superblock, spot-check bitmap bits + root inode. No mount, no FUSE.

- **Phase 4 — Allocator + inode table + content ops (the meat).** Block + inode
  allocators (bitmaps); inode-table read/write; implement all `Backend` methods on
  `BlockBackend` (direct-pointer addressing; truncate grow/shrink; reads clamp to
  size). Start **write-through or a dead-simple cache** — correctness first. ✅ storage
  unit tests vs in-memory block-device mode: offset r/w, truncate both ways, free+realloc
  reuse, flush-then-reread.
  - ✅ fixed-size directory dirents and `OpenFS` tree reconstruction are implemented.

- **Phase 5 — Swap `BlockBackend` in behind `core`.** Construct `core` with
  `BlockBackend` over in-memory block-device mode; run the full core + adapter suite unchanged.
  ✅ real FS logic exercised end-to-end in memory.

- **Phase 6 — persistent block-device mode + wire `main.go`.** Implement path-backed
  mode plumbing. `main.go`: add `--backing` + `--format`; build `BlockDeviceImpl`;
  format or mount-load; `Flush`+`Close` on unmount. ✅ **the milestone:** mount over
  `gofs.img`/`/dev/loop0`, `echo hi > foo` + `mkdir sub`, Ctrl-C, remount same backing,
  data survives.

- **Phase 7 — Refinements (toward M3).** LRU write-back cache + flusher goroutine;
  single-indirect blocks for large files; `fsync` ordering for crash safety. Optional
  within M2; bridges to M3.

---

## 7. Important observations / decisions (quick reference)

- **Path 2 (block device), disk is source of truth.** Bounds memory; reshapes M3.
- **Memory bound ≠ durability.** Write-back gives durability/batching; only
  cache+eviction (disk-as-truth) bounds memory. Both, same cache.
- **Two seams:** `Backend` (per-inode bytes) and `BlockDevice` (raw blocks). Put a
  variation at the lowest layer that can express it.
- **`Backend` is an interface, `FS` is not** — `Backend` has many real impls + M3
  decorators; `FS` has one. Abstract on the second instance.
- **storage owns the whole inode** (metadata + size + blocks); **`core.Node` is the
  slim namespace node** (handle + tree). No mirrored state, **no `Meta` DTO** —
  read-through `Stat` + explicit setters instead.
- **`nlink` is core-derived** from the tree; **`size` is stored** (can't be derived
  once `data` is gone); **inode allocation moved to storage**.
- **Mountpoint = view; backing store = bytes.** Only the backing store persists.
  Loop device is our "closer to real" default; same code as a regular file.
- **`BlockDeviceImpl` covers RAM and path-backed devices;** RAM-backed mode can use
  `memfd_create`, and kernel RAM disks/tmpfs paths are also handled via the same type.
- **Fragmentation is a non-problem** with a block list — growth succeeds while any
  block is free; scattering costs only locality. Don't solve it in M2.
- **Format = mkfs:** init metadata + root only, never zero the data region; magic
  number decides mount vs format.
- **Directories are files** (fixed-size 256-byte dirents in data blocks) — that's how
  the tree persists.
- **Conventions:** 4096-byte blocks, little-endian, `0` = nil sentinel, inode 1 =
  root, whole-device bitmap, 128-byte inodes (32/block), 12 direct pointers + reserved
  indirect.
- **`MemBackend` bridge** keeps the suite green through the `core` strip and lives on
  as a fault-isolation reference.
- **`ReadAt` updates atime, so reads mutate the inode.** `core` takes only an `RLock`
  for reads, so N readers hit the same inode concurrently — a data race on the in-memory
  `atime` field and on the inode-record write-back (a whole-block read-modify-write, so
  it corrupts even unrelated inodes sharing the block). Guarded by a **backend-wide
  `sync.Mutex`** (`BlockBackend.mu`, `Lock()`+`defer Unlock()`) spanning the atime set,
  `Encode`, and device `WriteBlockAt`. Global (not per-inode) is deliberate: the persist
  unit is the *block* (32 inodes/block), so inode-keyed striping would still lose updates —
  any future striping must key on **block number**, not `ino`. The locked region is large
  today only because we write-through on every read; **once the block cache lands (Phase 7),
  the device write becomes a "mark dirty" and the critical section shrinks to the in-memory
  `atime` store**, with the flusher persisting under its own lock. The mutex itself stays —
  it protects reader-vs-reader mutation of inode memory, which is independent of write-back.
