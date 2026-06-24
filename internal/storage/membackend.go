package storage

import (
	"os"
	"sync/atomic"
	"time"
)

// ---------------------------------------------------------------------------
// This file contains an in-memory storage backend. It keeps inode metadata and
// file contents in a map, making it useful for development and tests where
// persistent storage is not required.
// ---------------------------------------------------------------------------

type entry struct {
	info InodeInfo // inode metadata
	data []byte    // actual data for a single inode
}

type MemBackend struct {
	entries map[uint64]*entry
	counter atomic.Uint64
}

var _ Backend = (*MemBackend)(nil)

// NewMemBackend creates an empty in-memory backend.
func NewMemBackend() *MemBackend {
	return &MemBackend{
		entries: make(map[uint64]*entry),
	}
}

func (mb *MemBackend) AllocInode(info InodeInfo, data []byte) (uint64, error) {
	ino := mb.counter.Add(1)
	entry := &entry{info: info, data: data}
	mb.entries[ino] = entry

	return ino, nil
}

func (mb *MemBackend) FreeInode(ino uint64) error {
	if _, exists := mb.entries[ino]; exists {
		delete(mb.entries, ino)
		return nil
	} else {
		return ErrNotFound
	}
}

func (mb *MemBackend) Stat(ino uint64) (InodeInfo, error) {
	if _, exists := mb.entries[ino]; exists {
		return mb.entries[ino].info, nil
	} else {
		return InodeInfo{}, ErrNotFound
	}
}

func (mb *MemBackend) SetMode(ino uint64, mode os.FileMode) error {
	if _, exists := mb.entries[ino]; exists {
		mb.entries[ino].info.Mode = mode
		return nil
	} else {
		return ErrNotFound
	}
}

func (mb *MemBackend) SetOwner(ino uint64, uid, gid uint32) error {
	if _, exists := mb.entries[ino]; exists {
		mb.entries[ino].info.Uid = uid
		mb.entries[ino].info.Gid = gid
		return nil
	} else {
		return ErrNotFound
	}
}

func (mb *MemBackend) SetTimes(ino uint64, ctime, atime, mtime time.Time) error {
	if _, exists := mb.entries[ino]; exists {
		mb.entries[ino].info.Ctime = ctime
		mb.entries[ino].info.Atime = atime
		mb.entries[ino].info.Mtime = mtime
		return nil
	} else {
		return ErrNotFound
	}
}

func (mb *MemBackend) SetSize(ino uint64, size uint64) error {
	if _, exists := mb.entries[ino]; exists {
		mb.entries[ino].info.Size = size
		return nil
	} else {
		return ErrNotFound
	}
}

func (mb *MemBackend) ReadAt(ino uint64, off uint64, dst []byte) (uint64, error) {
	if _, exists := mb.entries[ino]; exists {
		data := mb.entries[ino].data

		if off >= uint64(len(data)) {
			return 0, nil // EOF
		}

		size := uint64(len(dst))
		if off+size > uint64(len(data)) {
			size = uint64(len(data)) - off
		}

		n := copy(dst, data[off:off+size])
		return uint64(n), nil
	} else {
		return 0, ErrNotFound
	}
}

func (mb *MemBackend) WriteAt(ino uint64, off uint64, src []byte) (uint64, error) {
	if _, exists := mb.entries[ino]; exists {
		data := mb.entries[ino].data

		newOffset := off + uint64(len(src))

		if newOffset > uint64(len(data)) {
			newData := make([]byte, newOffset)
			copy(newData, data)
			data = newData
		}

		copy(data[off:], src)
		mb.entries[ino].data = data

		mb.SetSize(ino, uint64(len(data)))

		return uint64(len(src)), nil
	} else {
		return 0, ErrNotFound
	}
}

func (mb *MemBackend) Truncate(ino uint64, size uint64) error {
	entry, exists := mb.entries[ino]
	if !exists {
		return ErrNotFound
	}

	if size < uint64(len(entry.data)) {
		entry.data = entry.data[:size]
	} else if size > uint64(len(entry.data)) {
		data := make([]byte, size)
		copy(data, entry.data)
		entry.data = data
	}

	mb.SetSize(ino, uint64(len(entry.data)))

	return nil
}

func (mb *MemBackend) Flush() error {
	return nil
}

func (mb *MemBackend) Close() error {
	return nil
}
