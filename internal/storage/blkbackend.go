package storage

import (
	"os"
	"time"
)

// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------

type BlkBackend struct {
}

var _ Backend = (*BlkBackend)(nil)

func NewBlkBackend() *BlkBackend {
	return &BlkBackend{}
}

func (mb *BlkBackend) AllocInode(info InodeInfo, data []byte) (uint64, error) {
	return 0, nil
}

func (mb *BlkBackend) FreeInode(ino uint64) error {
	return nil
}

func (mb *BlkBackend) Stat(ino uint64) (InodeInfo, error) {
	return InodeInfo{}, nil
}

func (mb *BlkBackend) SetMode(ino uint64, mode os.FileMode) error {
	return nil
}

func (mb *BlkBackend) SetOwner(ino uint64, uid, gid uint32) error {
	return nil
}

func (mb *BlkBackend) SetTimes(ino uint64, ctime, atime, mtime time.Time) error {
	return nil
}

func (mb *BlkBackend) SetSize(ino uint64, size uint64) error {
	return nil
}

func (mb *BlkBackend) ReadAt(ino uint64, off uint64, dst []byte) (uint64, error) {
	return 0, nil
}

func (mb *BlkBackend) WriteAt(ino uint64, off uint64, src []byte) (uint64, error) {
	return 0, nil
}

func (mb *BlkBackend) Truncate(ino uint64, size uint64) error {
	return nil
}

func (mb *BlkBackend) Flush() error {
	return nil
}

func (mb *BlkBackend) Close() error {
	return nil
}
