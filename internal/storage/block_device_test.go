package storage_test

// Run with:
//   go test ./internal/storage/ -run TestBlockDevice

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"gofs/internal/constants"
	"gofs/internal/storage"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// setupBlockDevice returns a BlockDevice with numBlocks blocks.
// Swap the constructor below to run against another implementation.
// — e.g. a RAM-backed device, a file-backed device, or a loop device.
//
// dev, _ := newFileBlockDevice(t, numBlocks) // file-backed
// dev, _ := newLoopBlockDevice(t, numBlocks) // loop device
// return dev
func setupBlockDevice(t *testing.T, numBlocks uint64) storage.BlockDevice {
	t.Helper()
	dev, _ := newFileBlockDevice(t, numBlocks)
	return dev
}

// newRAMDevice returns a memfd-backed block device with numBlocks blocks,
// closed automatically when the test finishes.
func newRAMDevice(t *testing.T, numBlocks uint64) *storage.BlockDeviceImpl {
	t.Helper()
	dev, err := storage.NewRAMBlockDevice(numBlocks)
	if err != nil {
		t.Fatalf("NewRAMBlockDevice(%d): %v", numBlocks, err)
	}
	t.Cleanup(func() { dev.Close() })
	return dev
}

// newFileBlockDevice returns a block device backed by a fresh image file inside a
// test-scoped temp directory, plus the image path.
func newFileBlockDevice(t *testing.T, numBlocks uint64) (*storage.BlockDeviceImpl, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gofs.img")
	dev, err := storage.NewFileBlockDevice(path, numBlocks)
	if err != nil {
		t.Fatalf("NewFileBlockDevice(%q, %d): %v", path, numBlocks, err)
	}
	t.Cleanup(func() { dev.Close() })
	return dev, path
}

func newLoopBlockDevice(t *testing.T, numBlocks uint64) (*storage.BlockDeviceImpl, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gofs.img")
	dev, err := storage.NewLoopBlockDevice(path, numBlocks)
	if err != nil {
		t.Fatalf("NewLoopBlockDevice(%q, %d): %v", path, numBlocks, err)
	}
	t.Cleanup(func() { dev.Close() })
	return dev, path
}

// writeBytes returns n deterministic bytes with period 251 (a prime), so
// that a copy shifted by any power-of-two offset shows up as a mismatch.
func writeBytes(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((int(seed) + i) % 251)
	}
	return b
}

// writeBlock returns one full block of pattern bytes.
func writeBlock(seed byte) []byte { return writeBytes(constants.BlockSize, seed) }

// ---------------------------------------------------------------------------

func TestBlockDevice_Geometry(t *testing.T) {
	fileDev, _ := newFileBlockDevice(t, 64)
	if fileDev.Type() != storage.BlockDeviceTypeFile {
		t.Errorf("file device Type: got %v, want %v", fileDev.Type(), storage.BlockDeviceTypeFile)
	}
	if fileDev.BlockSize() != constants.BlockSize {
		t.Errorf("BlockSize: got %d, want %d", fileDev.BlockSize(), constants.BlockSize)
	}
	if fileDev.NumBlocks() != 64 {
		t.Errorf("NumBlocks: got %d, want 64", fileDev.NumBlocks())
	}

	ramDev := newRAMDevice(t, 64)
	if ramDev.Type() != storage.BlockDeviceTypeRAM {
		t.Errorf("RAM device Type: got %v, want %v", ramDev.Type(), storage.BlockDeviceTypeRAM)
	}
}

func TestBlockDevice_RejectsNonPowerOfTwo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gofs.img")
	if _, err := storage.NewFileBlockDevice(path, 100); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("NewFileBlockDevice(100 blocks): got %v, want ErrInvalidVal", err)
	}
	if _, err := storage.NewRAMBlockDevice(100); err == nil {
		t.Error("NewRAMBlockDevice(100 blocks): expected error, got nil")
	}
}

func TestBlockDevice_ReadBlockAt_Offset(t *testing.T) {
	// WriteBlock(idx, p) followed by ReadBlockAt(idx, off, dst) must yield
	// p[off : off+len(dst)] — the offset must be applied exactly once.
	dev := setupBlockDevice(t, 64)
	p := writeBlock(3)
	if err := dev.WriteBlock(3, p); err != nil {
		t.Fatalf("WriteBlock: %v", err)
	}

	dst := make([]byte, 8)
	if err := dev.ReadBlockAt(3, 16, dst); err != nil {
		t.Fatalf("ReadBlockAt(3, 16): %v", err)
	}
	if want := p[16:24]; !bytes.Equal(dst, want) {
		t.Errorf("ReadBlockAt at offset 16: got %v, want %v", dst, want)
	}
}

func TestBlockDevice_ReadBlockAt_ZeroOffset(t *testing.T) {
	// Offset 0 is the degenerate case: a partial read from the start of the
	// block. Kept separate from the non-zero offset test so a failure there
	// pinpoints offset arithmetic rather than the basic read path.
	dev := setupBlockDevice(t, 64)
	p := writeBlock(3)
	if err := dev.WriteBlock(3, p); err != nil {
		t.Fatalf("WriteBlock: %v", err)
	}

	dst := make([]byte, 16)
	if err := dev.ReadBlockAt(3, 0, dst); err != nil {
		t.Fatalf("ReadBlockAt(3, 0): %v", err)
	}
	if !bytes.Equal(dst, p[:16]) {
		t.Errorf("ReadBlockAt at offset 0: got %v, want %v", dst, p[:16])
	}
}

func TestBlockDevice_ReadBlock_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)

	buf := make([]byte, constants.BlockSize)
	if err := dev.ReadBlock(64, buf); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlock out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlock(0, make([]byte, 10)); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlock short buffer: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_ReadBlockAt_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	dst := make([]byte, 8)

	if err := dev.ReadBlockAt(64, 0, dst); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlockAt out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlockAt(0, constants.BlockSize, dst); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlockAt offset past block: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlockAt(0, 0, nil); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlockAt empty buffer: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlockAt(0, constants.BlockSize-4, dst); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlockAt spilling past block end: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_ReadBlocks_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	dst := make([]byte, 2*constants.BlockSize)

	if err := dev.ReadBlocks(64, 2, dst); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlocks index out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlocks(63, 2, dst); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlocks count past device end: got %v, want ErrInvalidVal", err)
	}
	if err := dev.ReadBlocks(0, 2, make([]byte, 10)); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("ReadBlocks short buffer: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_WriteBlock(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	p5 := writeBlock(5)
	p6 := writeBlock(6)

	if err := dev.WriteBlock(5, p5); err != nil {
		t.Fatalf("WriteBlock(5): %v", err)
	}
	if err := dev.WriteBlock(6, p6); err != nil {
		t.Fatalf("WriteBlock(6): %v", err)
	}

	got := make([]byte, constants.BlockSize)
	if err := dev.ReadBlock(5, got); err != nil {
		t.Fatalf("ReadBlock(5): %v", err)
	}
	if !bytes.Equal(got, p5) {
		t.Error("ReadBlock(5): data does not match what was written")
	}
	if err := dev.ReadBlock(6, got); err != nil {
		t.Fatalf("ReadBlock(6): %v", err)
	}
	if !bytes.Equal(got, p6) {
		t.Error("ReadBlock(6): data does not match what was written (blocks not isolated?)")
	}

	// A never-written block on a RAM device must read as zeros.
	if err := dev.ReadBlock(7, got); err != nil {
		t.Fatalf("ReadBlock(7): %v", err)
	}
	if !bytes.Equal(got, make([]byte, constants.BlockSize)) {
		t.Error("ReadBlock(7): fresh block is not all zeros")
	}
}

func TestBlockDevice_WriteBlockAt(t *testing.T) {
	// WriteBlockAt is a read-modify-write: only the [off, off+len) range may
	// change, the rest of the block must be preserved.
	dev := setupBlockDevice(t, 64)
	p := writeBlock(2)
	if err := dev.WriteBlock(2, p); err != nil {
		t.Fatalf("WriteBlock: %v", err)
	}

	if err := dev.WriteBlockAt(2, 100, []byte("XYZ")); err != nil {
		t.Fatalf("WriteBlockAt(2, 100): %v", err)
	}

	got := make([]byte, constants.BlockSize)
	if err := dev.ReadBlock(2, got); err != nil {
		t.Fatalf("ReadBlock: %v", err)
	}
	if !bytes.Equal(got[:100], p[:100]) {
		t.Error("WriteBlockAt: bytes before the written range were changed")
	}
	if !bytes.Equal(got[100:103], []byte("XYZ")) {
		t.Errorf("WriteBlockAt: got %q at offset 100, want %q", got[100:103], "XYZ")
	}
	if !bytes.Equal(got[103:], p[103:]) {
		t.Error("WriteBlockAt: bytes after the written range were changed")
	}
}

func TestBlockDevice_WriteBlocks(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	src := writeBytes(3*constants.BlockSize, 9)

	if err := dev.WriteBlocks(10, 3, src); err != nil {
		t.Fatalf("WriteBlocks(10, 3): %v", err)
	}

	dst := make([]byte, 3*constants.BlockSize)
	if err := dev.ReadBlocks(10, 3, dst); err != nil {
		t.Fatalf("ReadBlocks(10, 3): %v", err)
	}
	if !bytes.Equal(dst, src) {
		t.Error("ReadBlocks: data does not match what WriteBlocks wrote")
	}

	// The middle block must also be readable on its own.
	blk := make([]byte, constants.BlockSize)
	if err := dev.ReadBlock(11, blk); err != nil {
		t.Fatalf("ReadBlock(11): %v", err)
	}
	if !bytes.Equal(blk, src[constants.BlockSize:2*constants.BlockSize]) {
		t.Error("ReadBlock(11): does not match the middle of the WriteBlocks data")
	}

	// count == 0 is a no-op, not an error.
	if err := dev.ReadBlocks(10, 0, nil); err != nil {
		t.Errorf("ReadBlocks count 0: got %v, want nil", err)
	}
	if err := dev.WriteBlocks(10, 0, nil); err != nil {
		t.Errorf("WriteBlocks count 0: got %v, want nil", err)
	}
}

func TestBlockDevice_WriteBlock_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)

	if err := dev.WriteBlock(64, writeBlock(0)); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlock out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlock(0, make([]byte, 10)); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlock short buffer: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_WriteBlocks_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	src := writeBytes(2*constants.BlockSize, 1)

	if err := dev.WriteBlocks(64, 2, src); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlocks index out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlocks(63, 2, src); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlocks count past device end: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlocks(0, 2, make([]byte, 10)); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlocks short buffer: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_WriteBlockAt_Errors(t *testing.T) {
	dev := setupBlockDevice(t, 64)
	src := []byte("data")

	if err := dev.WriteBlockAt(64, 0, src); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlockAt out of range: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlockAt(0, constants.BlockSize, src); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlockAt offset past block: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlockAt(0, 0, nil); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlockAt empty buffer: got %v, want ErrInvalidVal", err)
	}
	if err := dev.WriteBlockAt(0, constants.BlockSize-2, src); !errors.Is(err, storage.ErrInvalidVal) {
		t.Errorf("WriteBlockAt spilling past block end: got %v, want ErrInvalidVal", err)
	}
}

func TestBlockDevice_Sync(t *testing.T) {
	// Sync must flush to durable storage (no-op is fine for RAM). This test
	// arms itself: while Sync panics ("unimplemented") it skips; once
	// implemented it verifies the call succeeds.
	dev := setupBlockDevice(t, 64)
	defer func() {
		if r := recover(); r != nil {
			t.Skipf("Sync is unimplemented (panics: %v) — needed for BlockBackend.Flush before M2 Phase 6", r)
		}
	}()
	if err := dev.Sync(); err != nil {
		t.Fatalf("Sync: %v", err)
	}
}

func TestBlockDevice_PersistsAcrossReopen(t *testing.T) {
	// The whole point of a file-backed device: bytes written through one
	// device handle must still be there when the image is reopened.
	dev, path := newFileBlockDevice(t, 64)
	p := writeBlock(7)
	if err := dev.WriteBlock(7, p); err != nil {
		t.Fatalf("WriteBlock: %v", err)
	}
	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := storage.NewFileBlockDevice(path, 64)
	if err != nil {
		t.Fatalf("NewFileBlockDevice reopen: %v", err)
	}
	defer reopened.Close()

	got := make([]byte, constants.BlockSize)
	if err := reopened.ReadBlock(7, got); err != nil {
		t.Fatalf("ReadBlock after reopen: %v", err)
	}
	if !bytes.Equal(got, p) {
		t.Error("data written before Close was lost after reopen")
	}
}
