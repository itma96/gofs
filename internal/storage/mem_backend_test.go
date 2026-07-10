package storage_test

// Run with:
//   go test ./internal/storage/ -run TestMemBackend
//   go test -v -race ./internal/storage/

import (
	"errors"
	"gofs/internal/storage"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestMemBackend_AllocInode_Implicit(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	info := storage.InodeInfo{
		Mode:  0o640,
		Uid:   10,
		Gid:   20,
		Ctime: time.Unix(100, 0),
		Atime: time.Unix(200, 0),
		Mtime: time.Unix(300, 0),
		Size:  4096,
	}

	ino, err := mb.AllocInode(0, info, []byte("one"))
	if err != nil {
		t.Fatalf("AllocInode first: %v", err)
	}

	got, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !reflect.DeepEqual(got, info) {
		t.Errorf("Stat = %+v, want %+v", got, info)
	}
}

func TestMemBackend_AllocInode_Explicit(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	info := storage.InodeInfo{
		Mode:  0o640,
		Uid:   10,
		Gid:   20,
		Ctime: time.Unix(100, 0),
		Atime: time.Unix(200, 0),
		Mtime: time.Unix(300, 0),
		Size:  4096,
	}

	ino, err := mb.AllocInode(7, info, nil)
	if err != nil {
		t.Fatalf("AllocInode(7): %v", err)
	}
	if ino != 7 {
		t.Errorf("explicit inode: got %d, want 7", ino)
	}
	if _, err := mb.Stat(7); err != nil {
		t.Errorf("Stat(7): %v", err)
	}

	if _, err := mb.AllocInode(7, storage.InodeInfo{}, nil); !errors.Is(err, storage.ErrInodeAlreadyAllocated) {
		t.Errorf("realloc of inode 7: got %v, want ErrInodeAlreadyAllocated", err)
	}
}

func TestMemBackend_StatNotFound(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	if _, err := mb.Stat(1); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Stat error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
}

func TestMemBackend_FreeInode(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.FreeInode(ino); err != nil {
		t.Fatalf("FreeInode: %v", err)
	}
	if _, err := mb.Stat(ino); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("Stat after FreeInode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
	if err := mb.FreeInode(ino); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("second FreeInode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
}

func TestMemBackend_FreeInode_ReuseInode(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	a, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode a: %v", err)
	}

	if err := mb.FreeInode(a); err != nil {
		t.Fatalf("FreeInode(a): %v", err)
	}

	c, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode c: %v", err)
	}
	if c != a {
		t.Errorf("realloc after free: got inode %d, want %d (first-fit reuse)", c, a)
	}
}

func TestMemBackend_SetMode(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o600}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.SetMode(ino, 0o755); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode != 0o755 {
		t.Errorf("mode = %v, want %v", info.Mode, os.FileMode(0o755))
	}
	if err := mb.SetMode(ino+1, 0); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
}

func TestMemBackend_SetOwner(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.SetOwner(ino, 42, 84); err != nil {
		t.Fatalf("SetOwner: %v", err)
	}
	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Uid != 42 || info.Gid != 84 {
		t.Errorf("owner = (%d, %d), want (42, 84)", info.Uid, info.Gid)
	}
	if err := mb.SetOwner(ino+1, 0, 0); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
}

func TestMemBackend_SetTimes(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{}, nil)
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}
	ctime := time.Unix(50, 0)
	atime := time.Unix(100, 0)
	mtime := time.Unix(200, 0)

	if err := mb.SetTimes(ino, ctime, atime, mtime); err != nil {
		t.Fatalf("SetTimes: %v", err)
	}
	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if !info.Ctime.Equal(ctime) || !info.Atime.Equal(atime) || !info.Mtime.Equal(mtime) {
		t.Errorf("times = (%v, %v, %v), want (%v, %v, %v)", info.Ctime, info.Atime, info.Mtime, ctime, atime, mtime)
	}
	if err := mb.SetTimes(ino+1, ctime, atime, mtime); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}
}

func TestMemBackend_ReadAt(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 6}, []byte("abcdef"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	buf := make([]byte, 4)
	n, err := mb.ReadAt(ino, 2, buf)
	if err != nil {
		t.Fatalf("ReadAt partial: %v", err)
	}
	if got, want := string(buf[:n]), "cdef"; got != want {
		t.Errorf("partial read = %q, want %q", got, want)
	}

	n, err = mb.ReadAt(ino, 6, buf)
	if err != nil {
		t.Fatalf("ReadAt EOF: %v", err)
	}
	if n != 0 {
		t.Errorf("EOF read count = %d, want 0", n)
	}
}

func TestMemBackend_ReadAt_Error(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	if _, err := mb.ReadAt(1, 0, nil); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}

}

func TestMemBackend_TruncateShrink(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	before := time.Now().Add(-time.Hour)
	ino, err := mb.AllocInode(0, storage.InodeInfo{
		Mode:  0o644,
		Size:  6,
		Mtime: before,
		Ctime: before,
	}, []byte("abcdef"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.Truncate(ino, 3); err != nil {
		t.Fatalf("Truncate: %v", err)
	}

	buf := make([]byte, 6)
	n, err := mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != "abc" {
		t.Errorf("data = %q, want %q", got, "abc")
	}

	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 3 {
		t.Errorf("size = %d, want 3", info.Size)
	}
}

func TestMemBackend_TruncateGrow(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 2}, []byte("ab"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.Truncate(ino, 5); err != nil {
		t.Fatalf("Truncate: %v", err)
	}

	buf := make([]byte, 5)
	n, err := mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if n != uint64(len(buf)) {
		t.Fatalf("ReadAt read %d bytes, want %d", n, len(buf))
	}
	if got, want := string(buf), "ab\x00\x00\x00"; got != want {
		t.Errorf("data = %q, want %q", got, want)
	}
}

func TestMemBackend_Truncate_Error(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	if err := mb.Truncate(1, 0); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}

}

func TestMemBackend_WriteAt(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	before := time.Now().Add(-time.Hour)
	ino, err := mb.AllocInode(0, storage.InodeInfo{
		Mode:  0o644,
		Size:  4,
		Mtime: before,
		Ctime: before,
	}, []byte("abcd"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	n, err := mb.WriteAt(ino, 1, []byte("XY"))
	if err != nil {
		t.Fatalf("WriteAt overwrite: %v", err)
	}
	if n != 2 {
		t.Errorf("overwrite count = %d, want 2", n)
	}
	if _, err := mb.WriteAt(ino, 6, []byte("z")); err != nil {
		t.Fatalf("WriteAt grow: %v", err)
	}

	buf := make([]byte, 7)
	n, err = mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got, want := string(buf[:n]), "aXYd\x00\x00z"; got != want {
		t.Errorf("data = %q, want %q", got, want)
	}

	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 7 {
		t.Errorf("size = %d, want 7", info.Size)
	}
}

func TestMemBackend_WriteAt_Error(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	if _, err := mb.WriteAt(1, 0, nil); !errors.Is(err, storage.ErrInodeNotAllocated) {
		t.Errorf("missing inode error = %v, want %v", err, storage.ErrInodeNotAllocated)
	}

}

func TestMemBackend_FlushAndClose(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	if err := mb.Flush(); err != nil {
		t.Errorf("Flush: %v", err)
	}
	if err := mb.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestMemBackend_Truncate_ToZero(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 6}, []byte("abcdef"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	if err := mb.Truncate(ino, 0); err != nil {
		t.Fatalf("Truncate(0): %v", err)
	}
	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 0 {
		t.Errorf("size = %d, want 0", info.Size)
	}

	buf := make([]byte, 6)
	n, err := mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if n != 0 {
		t.Errorf("read count on empty inode = %d, want 0", n)
	}

	if _, err := mb.WriteAt(ino, 0, []byte("new")); err != nil {
		t.Fatalf("WriteAt after truncate: %v", err)
	}
	n, err = mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt after rewrite: %v", err)
	}
	if got := string(buf[:n]); got != "new" {
		t.Errorf("data = %q, want %q", got, "new")
	}
}

func TestMemBackend_WriteAt_Append(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 4}, []byte("abcd"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	n, err := mb.WriteAt(ino, 4, []byte("ef"))
	if err != nil {
		t.Fatalf("WriteAt append: %v", err)
	}
	if n != 2 {
		t.Errorf("append count = %d, want 2", n)
	}

	info, err := mb.Stat(ino)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 6 {
		t.Errorf("size = %d, want 6", info.Size)
	}

	buf := make([]byte, 6)
	n, err = mb.ReadAt(ino, 0, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != "abcdef" {
		t.Errorf("data = %q, want %q", got, "abcdef")
	}
}

func TestMemBackend_ReadAt_ClampsToSize(t *testing.T) {
	mb, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	ino, err := mb.AllocInode(0, storage.InodeInfo{Mode: 0o644, Size: 3}, []byte("abc"))
	if err != nil {
		t.Fatalf("AllocInode: %v", err)
	}

	buf := make([]byte, 10)
	n, err := mb.ReadAt(ino, 1, buf)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if got := string(buf[:n]); got != "bc" {
		t.Errorf("clamped read = %q, want %q", got, "bc")
	}
}
