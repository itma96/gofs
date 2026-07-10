package storage_test

// Run with:
//   go test ./internal/storage/ -run TestBlockBackend

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"gofs/internal/constants"
	"gofs/internal/storage"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// blkTestBlocks is the device size used by the backend tests: 32768 blocks
// (128 MiB, virtual — memfd pages are only allocated when written). It is the
// smallest device whose block bitmap fills a whole number of blocks
// (32768 bits / 8 = 4096 B = exactly 1 block), which the format path
// currently requires; TestBlockBackend_Format_64MiBDevice covers the doc's
// smaller worked example.
const blkTestBlocks = 32768

// setupBlockBackend formats a fresh device and opens a BlockBackend over it,
// ready to execute operations. The backing device comes from setupBlockDevice,
// so the whole backend suite runs against whatever implementation is selected
// there — that single line is the swap point for both the device and the
// backend tests.
func setupBlockBackend(t *testing.T) *storage.BlockBackend {
	t.Helper()
	dev := setupBlockDevice(t, blkTestBlocks)
	blk, err := storage.NewBlkBackend(dev, true)
	if err != nil {
		t.Fatalf("NewBlkBackend(format): %v", err)
	}
	return blk
}

// ---------------------------------------------------------------------------

func TestBlockBackend_Open_Format(t *testing.T) {
	// Format writes the superblock, bitmaps and inode table; a second open
	// of the same device without formatting must load them back (§5.7).
	dev := setupBlockDevice(t, blkTestBlocks)
	if _, err := storage.NewBlkBackend(dev, true); err != nil {
		t.Fatalf("NewBlkBackend(format): %v", err)
	}

	blk, err := storage.NewBlkBackend(dev, false)
	if err != nil {
		t.Fatalf("NewBlkBackend(reopen): %v", err)
	}

	// On a virgin filesystem the root inode is not yet allocated — core's
	// Open() creates it on first mount. The reopened inode bitmap must agree.
	if _, err := blk.Stat(constants.RootInodeNumber); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Stat(root) on virgin fs: got %v, want ErrInodeNotAllocated", err)
	}
}

func TestBlockBackend_Open_Unformatted(t *testing.T) {
	// §5.7: a normal open reads block 0 and checks the magic number; if it is
	// absent the mount must fail loudly ("not formatted; run --format"), not
	// come up over garbage.
	dev := setupBlockDevice(t, blkTestBlocks)
	if _, err := storage.NewBlkBackend(dev, false); err == nil {
		t.Fatal("NewBlkBackend on an unformatted device: expected error, got nil (superblock magic is never validated)")
	}
}

func TestBlockBackend_Format_64MiBDevice(t *testing.T) {
	// The doc's worked example (§5.4): a 64 MB device → 16384 blocks → a
	// 1-block block bitmap. The raw bitmap is only 2048 bytes, so writing it
	// must pad to a whole block (that is what Bitmap.Encode is for).
	dev := setupBlockDevice(t, 16384)
	if _, err := storage.NewBlkBackend(dev, true); err != nil {
		t.Fatalf("NewBlkBackend(format, 16384 blocks): %v", err)
	}
}

func TestBlockBackend_AllocInode(t *testing.T) {
	blk := setupBlockBackend(t)

	// AllocInode touches the backing device; if NewBlkBackend ever regressed to
	// constructing a backend without attaching its device, the first device
	// access would dereference a nil interface. Fail loudly rather than obscurely.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("AllocInode panicked: %v", r)
		}
	}()

	info := storage.InodeInfo{
		Mode:  0o640,
		Uid:   10,
		Gid:   20,
		Ctime: time.Unix(100, 0),
		Atime: time.Unix(200, 0),
		Mtime: time.Unix(300, 0),
	}
	ino, err := blk.AllocInode(0, info, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}
	if ino != 1 {
		t.Errorf("first auto-allocated inode: got %d, want 1 (inode 0 is reserved)", ino)
	}

	got, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if got.Mode != info.Mode {
		t.Errorf("mode = %v, want %v", got.Mode, info.Mode)
	}
	if got.Uid != info.Uid || got.Gid != info.Gid {
		t.Errorf("owner = (%d, %d), want (%d, %d)", got.Uid, got.Gid, info.Uid, info.Gid)
	}
	if got.Size != 0 {
		t.Errorf("size = %d, want 0", got.Size)
	}
	// Times survive the round trip through unix nanos in the inode record.
	if !got.Ctime.Equal(info.Ctime) || !got.Atime.Equal(info.Atime) || !got.Mtime.Equal(info.Mtime) {
		t.Errorf("times = (%v, %v, %v), want (%v, %v, %v)",
			got.Ctime, got.Atime, got.Mtime, info.Ctime, info.Atime, info.Mtime)
	}
}

func TestBlockBackend_AllocInode_Explicit(t *testing.T) {
	blk := setupBlockBackend(t)

	ino, err := blk.AllocInode(7, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode(7): %v", err)
	}
	if ino != 7 {
		t.Errorf("explicit inode: got %d, want 7", ino)
	}
	if _, err := blk.Stat(7); err != nil {
		t.Errorf("Stat(7): %v", err)
	}

	if _, err := blk.AllocInode(7, storage.InodeInfo{}, nil); !errors.Is(err, storage.ErrInodeAlreadyAllocated) {
		t.Errorf("realloc of inode 7: got %v, want ErrInodeAlreadyAllocated", err)
	}

	// Auto-allocation must hand out the lowest free number, skipping 7's gap.
	auto, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode(auto): %v", err)
	}
	if auto != 1 {
		t.Errorf("auto inode after explicit 7: got %d, want 1", auto)
	}
}

func TestBlockBackend_AllocInode_WithData(t *testing.T) {
	blk := setupBlockBackend(t)
	data := []byte("hello world")

	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: uint64(len(data))}, data)
	if err != nil {
		t.Fatalf("AllocInode with data: %v", err)
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != uint64(len(data)) {
		t.Errorf("size = %d, want %d", info.Size, len(data))
	}

	buf := make([]byte, len(data))
	n, err := blk.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != string(data) {
		t.Errorf("data = %q, want %q", got, data)
	}
}

func TestBlockBackend_AllocInode_DataSizeMismatch(t *testing.T) {
	blk := setupBlockBackend(t)

	_, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 5}, []byte("abc"))
	if !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("data/size mismatch: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockBackend_AllocInode_FileTooBig(t *testing.T) {
	// Only direct pointers exist for now: 12 × 4096 = 48 KiB per file.
	blk := setupBlockBackend(t)

	tooBig := uint64(constants.DirectPointers*constants.BlockSize + 1)
	_, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: tooBig}, nil)
	if !errors.Is(err, storage.ErrFileSizeExceeded) {
		t.Errorf("oversized inode: got %v, want ErrFileSizeExceeded", err)
	}
}

func TestBlockBackend_FreeInode_Reuse(t *testing.T) {
	// Doc Phase 4 checkpoint: free + realloc must reuse the freed number
	// (first-fit) without disturbing other inodes.
	blk := setupBlockBackend(t)

	a, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode a: %v", err)
	}
	b, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o640}, nil)
	if err != nil {
		t.Fatalf("AllocInode b: %v", err)
	}

	if err := blk.FreeInode(a); err != nil {
		t.Fatalf("FreeInode(a): %v", err)
	}
	if _, err := blk.Stat(a); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Stat after free: got %v, want ErrInodeNotAllocated", err)
	}

	c, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode c: %v", err)
	}
	if c != a {
		t.Errorf("realloc after free: got inode %d, want %d (first-fit reuse)", c, a)
	}

	info, err := blk.Stat(b)
	if err != nil {
		t.Fatalf("Stat(b): %v", err)
	}
	if info.Mode != 0o640 {
		t.Errorf("inode b mode = %v, want 0640 (unrelated inode disturbed)", info.Mode)
	}
}

func TestBlockBackend_MissingInode(t *testing.T) {
	// Every per-inode operation must report ErrInodeNotAllocated for an
	// inode number that was never allocated.
	blk := setupBlockBackend(t)
	const ino = 9

	if _, err := blk.Stat(ino); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Stat: got %v, want ErrInodeNotAllocated", err)
	}
	if err := blk.SetMode(ino, 0o644); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("SetMode: got %v, want ErrInodeNotAllocated", err)
	}
	if err := blk.SetOwner(ino, 1, 1); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("SetOwner: got %v, want ErrInodeNotAllocated", err)
	}
	if err := blk.SetTimes(ino, time.Now(), time.Now(), time.Now()); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("SetTimes: got %v, want ErrInodeNotAllocated", err)
	}
	if _, err := blk.ReadAt(ino, 0, make([]byte, 1)); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("ReadAt: got %v, want ErrInodeNotAllocated", err)
	}
	if _, err := blk.WriteAt(ino, 0, []byte("x")); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("WriteAt: got %v, want ErrInodeNotAllocated", err)
	}
	if err := blk.Truncate(ino, 0); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Truncate: got %v, want ErrInodeNotAllocated", err)
	}
	if err := blk.FreeInode(ino); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("FreeInode: got %v, want ErrInodeNotAllocated", err)
	}
}

func TestBlockBackend_SetMode(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := blk.SetMode(ino, 0o755); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode != 0o755 {
		t.Errorf("mode = %v, want 0755", info.Mode)
	}
}

func TestBlockBackend_SetOwner(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := blk.SetOwner(ino, 42, 84); err != nil {
		t.Fatalf("SetOwner: %v", err)
	}
	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Uid != 42 || info.Gid != 84 {
		t.Errorf("owner = (%d, %d), want (42, 84)", info.Uid, info.Gid)
	}
}

func TestBlockBackend_SetTimes(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	ctime := time.Unix(50, 123)
	atime := time.Unix(100, 456)
	mtime := time.Unix(200, 789)
	if err := blk.SetTimes(ino, ctime, atime, mtime); err != nil {
		t.Fatalf("SetTimes: %v", err)
	}
	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !info.Ctime.Equal(ctime) || !info.Atime.Equal(atime) || !info.Mtime.Equal(mtime) {
		t.Errorf("times = (%v, %v, %v), want (%v, %v, %v)",
			info.Ctime, info.Atime, info.Mtime, ctime, atime, mtime)
	}
}

func TestBlockBackend_ReadAt_Offset(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}
	if _, err := blk.WriteAt(ino, 0, []byte("hello world")); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}

	buf := make([]byte, 5)
	n, err := blk.ReadAt(ino, 6, buf)
	if err != nil {
		t.Fatalf("ReadAt(6): %v", err)
	}
	if got := string(buf[:n]); got != "world" {
		t.Errorf("ReadAt at offset 6 = %q, want %q", got, "world")
	}
}

func TestBlockBackend_ReadAt_ClampsToSize(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 3}, []byte("abc"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	// dst larger than the remaining bytes: read stops at size.
	buf := make([]byte, 10)
	n, err := blk.ReadAt(ino, 1, buf)
	if err != nil {
		t.Fatalf("ReadAt(1): %v", err)
	}
	if got := string(buf[:n]); got != "bc" {
		t.Errorf("clamped read = %q, want %q", got, "bc")
	}

	// At or past EOF: 0 bytes, no error.
	n, err = blk.ReadAt(ino, 3, buf)
	if err != nil {
		t.Fatalf("ReadAt at EOF: %v", err)
	}
	if n != 0 {
		t.Errorf("read at EOF count = %d, want 0", n)
	}
	n, err = blk.ReadAt(ino, 100, buf)
	if err != nil {
		t.Fatalf("ReadAt past EOF: %v", err)
	}
	if n != 0 {
		t.Errorf("read past EOF count = %d, want 0", n)
	}
}

func TestBlockBackend_ConcurrentReadAt(t *testing.T) {
	// core takes only a read lock for reads, so the backend must tolerate
	// concurrent ReadAt calls on the same inode. (M1 decision: no atime
	// update on the read path — an atime write here would both race and
	// force read serialization.) Run under -race.
	blk := setupBlockBackend(t)

	data := writeBytes(2000, 4)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: uint64(len(data))}, data)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, len(data))
			for j := 0; j < 50; j++ {
				n, err := blk.ReadAt(ino, 0, buf)
				if err != nil {
					select {
					case errCh <- err:
					default:
					}
					return
				}
				if n != uint64(len(data)) || !bytes.Equal(buf[:n], data) {
					select {
					case errCh <- fmt.Errorf("corrupt concurrent read (n=%d)", n):
					default:
					}
					return
				}
			}
		}()
	}
	wg.Wait()

	select {
	case err := <-errCh:
		t.Fatalf("concurrent ReadAt: %v", err)
	default:
	}
}

func TestBlockBackend_WriteAt(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	n, err := blk.WriteAt(ino, 0, []byte("hello world"))
	if err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if n != 11 {
		t.Errorf("WriteAt count = %d, want 11", n)
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 11 {
		t.Errorf("size = %d, want 11", info.Size)
	}

	buf := make([]byte, 11)
	n, err = blk.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != "hello world" {
		t.Errorf("data = %q, want %q", got, "hello world")
	}
}

func TestBlockBackend_WriteAt_Append(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if _, err := blk.WriteAt(ino, 0, []byte("hello")); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if _, err := blk.WriteAt(ino, 5, []byte(" world")); err != nil {
		t.Fatalf("WriteAt append: %v", err)
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 11 {
		t.Errorf("size = %d, want 11", info.Size)
	}

	buf := make([]byte, 11)
	n, err := blk.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != "hello world" {
		t.Errorf("data = %q, want %q", got, "hello world")
	}
}

func TestBlockBackend_WriteAt_MultipleBlocks(t *testing.T) {
	// 10000 bytes span three blocks: the write must allocate blocks as it
	// crosses each boundary and the read must stitch them back together.
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	data := writeBytes(10000, 6)
	n, err := blk.WriteAt(ino, 0, data)
	if err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if n != uint64(len(data)) {
		t.Errorf("WriteAt count = %d, want %d", n, len(data))
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != uint64(len(data)) {
		t.Errorf("size = %d, want %d", info.Size, len(data))
	}

	buf := make([]byte, len(data))
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(buf, data) {
		t.Error("multi-block read does not match what was written")
	}
}

func TestBlockBackend_WriteAt_Overwrite(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}
	if _, err := blk.WriteAt(ino, 0, []byte("abcd")); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}

	n, err := blk.WriteAt(ino, 1, []byte("XY"))
	if err != nil {
		t.Fatalf("WriteAt overwrite: %v", err)
	}
	if n != 2 {
		t.Errorf("overwrite count = %d, want 2", n)
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 4 {
		t.Errorf("size after interior overwrite = %d, want 4 (must not shrink)", info.Size)
	}

	buf := make([]byte, 4)
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf); got != "aXYd" {
		t.Errorf("data = %q, want %q", got, "aXYd")
	}
}

func TestBlockBackend_WriteAt_OverwriteKeepsTail(t *testing.T) {
	// POSIX pwrite in the middle of a file: rewriting an early range of a
	// larger file must succeed without allocating anything and leave the
	// tail untouched. (Exercises the free-space precheck with
	// off+len < size, where the "new bytes required" subtraction must not
	// wrap below zero.)
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	data := writeBytes(3*constants.BlockSize, 2)
	if _, err := blk.WriteAt(ino, 0, data); err != nil {
		t.Fatalf("WriteAt initial: %v", err)
	}

	patch := bytes.Repeat([]byte{0xEE}, 100)
	n, err := blk.WriteAt(ino, 0, patch)
	if err != nil {
		t.Fatalf("WriteAt overwrite of first 100 bytes: %v", err)
	}
	if n != 100 {
		t.Errorf("overwrite count = %d, want 100", n)
	}

	buf := make([]byte, len(data))
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(buf[:100], patch) {
		t.Error("overwritten range does not contain the new bytes")
	}
	if !bytes.Equal(buf[100:], data[100:]) {
		t.Error("bytes after the overwritten range were changed")
	}
}

func TestBlockBackend_WriteAt_BeyondEOF(t *testing.T) {
	// Writing past EOF must zero-fill the gap — MemBackend (the reference
	// implementation) already behaves this way, and FUSE will forward such
	// writes (e.g. dd seek=…). The two backends must agree before core can
	// swap between them (M2 Phase 5).
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	n, err := blk.WriteAt(ino, 100, []byte("x"))
	if err != nil {
		t.Fatalf("WriteAt past EOF: %v", err)
	}
	if n != 1 {
		t.Errorf("WriteAt count = %d, want 1", n)
	}

	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 101 {
		t.Errorf("size = %d, want 101", info.Size)
	}

	buf := make([]byte, 101)
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(buf[:100], make([]byte, 100)) {
		t.Error("gap before the write is not zero-filled")
	}
	if buf[100] != 'x' {
		t.Errorf("byte at offset 100 = %q, want 'x'", buf[100])
	}
}

func TestBlockBackend_WriteAt_FileTooBig(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	tooBig := make([]byte, constants.DirectPointers*constants.BlockSize+1)
	if _, err := blk.WriteAt(ino, 0, tooBig); !errors.Is(err, storage.ErrFileSizeExceeded) {
		t.Errorf("oversized write: got %v, want ErrFileSizeExceeded", err)
	}
}

func TestBlockBackend_Truncate_Shrink(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	data := writeBytes(2*constants.BlockSize, 8)
	if _, err := blk.WriteAt(ino, 0, data); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}

	if err := blk.Truncate(ino, 100); err != nil {
		t.Fatalf("Truncate shrink: %v", err)
	}
	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 100 {
		t.Errorf("size = %d, want 100", info.Size)
	}

	buf := make([]byte, 200)
	n, err := blk.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if n != 100 {
		t.Errorf("read count = %d, want 100 (reads clamp to size)", n)
	}
	if !bytes.Equal(buf[:n], data[:100]) {
		t.Error("surviving bytes do not match the original data")
	}
}

func TestBlockBackend_Truncate_Grow(t *testing.T) {
	// §5.6: growing must keep existing data and expose the new region as
	// zeros (POSIX, and a security must — freed blocks may hold old bytes).
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}
	if _, err := blk.WriteAt(ino, 0, []byte("hello")); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}

	if err := blk.Truncate(ino, 2*constants.BlockSize); err != nil {
		t.Fatalf("Truncate grow: %v", err)
	}
	info, err := blk.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 2*constants.BlockSize {
		t.Errorf("size = %d, want %d", info.Size, 2*constants.BlockSize)
	}

	buf := make([]byte, 2*constants.BlockSize)
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:5]); got != "hello" {
		t.Errorf("existing data after grow = %q, want %q", got, "hello")
	}
	if !bytes.Equal(buf[5:], make([]byte, len(buf)-5)) {
		t.Error("grown region is not zero-filled")
	}
}

func TestBlockBackend_Truncate_ShrinkThenGrow(t *testing.T) {
	// Shrinking then growing back must not resurrect the truncated bytes:
	// after Truncate(10) the tail is gone, so growing again exposes zeros
	// (§5.6: "also zero the old last block's slack").
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	data := bytes.Repeat([]byte{'A'}, constants.BlockSize)
	if _, err := blk.WriteAt(ino, 0, data); err != nil {
		t.Fatalf("WriteAt: %v", err)
	}
	if err := blk.Truncate(ino, 10); err != nil {
		t.Fatalf("Truncate shrink: %v", err)
	}
	if err := blk.Truncate(ino, constants.BlockSize); err != nil {
		t.Fatalf("Truncate grow: %v", err)
	}

	buf := make([]byte, constants.BlockSize)
	if _, err := blk.ReadAt(ino, 0, buf); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if !bytes.Equal(buf[:10], data[:10]) {
		t.Error("bytes below the shrink point were lost")
	}
	if !bytes.Equal(buf[10:], make([]byte, constants.BlockSize-10)) {
		t.Error("region beyond the old shrink point is not zero-filled (old data leaks back)")
	}
}

func TestBlockBackend_Truncate_FileTooBig(t *testing.T) {
	blk := setupBlockBackend(t)
	ino, err := blk.AllocInode(0, storage.InodeInfo{Mode: 0o644}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	tooBig := uint64(constants.DirectPointers*constants.BlockSize + 1)
	if err := blk.Truncate(ino, tooBig); !errors.Is(err, storage.ErrFileSizeExceeded) {
		t.Errorf("oversized truncate: got %v, want ErrFileSizeExceeded", err)
	}
}

func TestBlockBackend_FlushClose(t *testing.T) {
	blk := setupBlockBackend(t)

	if err := blk.Flush(); err != nil {
		t.Errorf("Flush: %v", err)
	}
	if err := blk.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
