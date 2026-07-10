package storage

import (
	"fmt"
	"gofs/internal/constants"
	"os"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// This file contains an in-memory storage backend. It keeps inode metadata and
// file contents in a map, making it useful for development and tests where
// persistent storage is not required. Implements the [Backend] interface.
// ---------------------------------------------------------------------------

type entry struct {
	info InodeInfo // inode metadata
	data []byte    // actual data for a single inode
}

type MemBackend struct {
	entries  map[uint64]*entry // maps inode numbers to their corresponding entries
	inodeMap map[uint64]bool   // tracks allocated inodes
	mu       sync.RWMutex
}

var _ Backend = (*MemBackend)(nil)

// NewMemBackend creates an empty in-memory backend.
func NewMemBackend() (*MemBackend, error) {
	mb := &MemBackend{
		entries:  make(map[uint64]*entry),
		inodeMap: make(map[uint64]bool),
		mu:       sync.RWMutex{},
	}

	mb.inodeMap[0] = true // reserve inode 0 for the root directory

	for i := uint64(1); i < constants.InodeCount; i++ {
		mb.inodeMap[i] = false
	}
	return mb, nil
}

// Implements [Backend.AllocInode]
func (mb *MemBackend) AllocInode(ino uint64, info InodeInfo, data []byte) (uint64, error) {
	if ino != 0 && mb.inodeMap[ino] {
		return 0, ErrInodeAlreadyAllocated
	} else if ino == 0 {
		for i := uint64(1); i < constants.InodeCount; i++ {
			if !mb.inodeMap[i] {
				ino = i
				break
			}
		}
		if ino == 0 {
			return 0, ErrNoFreeInodesAvailable
		}
	}

	if _, exists := mb.entries[ino]; exists {
		return 0, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeAlreadyAllocated, ino)
	}

	entry := &entry{info: info, data: data}
	mb.entries[ino] = entry
	mb.inodeMap[ino] = true

	return ino, nil
}

// Implements [Backend.FreeInode]
func (mb *MemBackend) FreeInode(ino uint64) error {
	if mb.inodeMap[ino] == false {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)

	}

	delete(mb.entries, ino)
	mb.inodeMap[ino] = false
	return nil
}

// Implements [Backend.Stat]
func (mb *MemBackend) Stat(ino uint64) (InodeInfo, error) {
	mb.mu.RLock()
	defer mb.mu.RUnlock()
	if mb.inodeMap[ino] == false {
		return InodeInfo{}, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return InodeInfo{}, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}
	return mb.entries[ino].info, nil
}

// Implements [Backend.SetMode]
func (mb *MemBackend) SetMode(ino uint64, mode os.FileMode) error {
	if mb.inodeMap[ino] == false {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	mb.entries[ino].info.Mode = mode
	return nil
}

// Implements [Backend.SetOwner]
func (mb *MemBackend) SetOwner(ino uint64, uid, gid uint32) error {
	if mb.inodeMap[ino] == false {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	mb.entries[ino].info.Uid = uid
	mb.entries[ino].info.Gid = gid
	return nil
}

// Implements [Backend.SetTimes]
func (mb *MemBackend) SetTimes(ino uint64, ctime, atime, mtime time.Time) error {
	if mb.inodeMap[ino] == false {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	mb.entries[ino].info.Ctime = ctime
	mb.entries[ino].info.Atime = atime
	mb.entries[ino].info.Mtime = mtime
	return nil
}

// Implements [Backend.ReadAt]
func (mb *MemBackend) ReadAt(ino uint64, off uint64, dst []byte) (uint64, error) {
	if mb.inodeMap[ino] == false {
		return 0, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return 0, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	data := mb.entries[ino].data

	if off >= uint64(len(data)) {
		return 0, nil // EOF
	}

	size := uint64(len(dst))
	if off+size > uint64(len(data)) {
		size = uint64(len(data)) - off // truncate size to available data
	}

	// update atime
	mb.mu.Lock()
	mb.entries[ino].info.Atime = time.Now()
	mb.mu.Unlock()

	n := copy(dst, data[off:off+size])
	return uint64(n), nil

}

// Implements [Backend.WriteAt]
func (mb *MemBackend) WriteAt(ino uint64, off uint64, src []byte) (uint64, error) {
	if mb.inodeMap[ino] == false {
		return 0, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return 0, fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	data := mb.entries[ino].data

	newOffset := off + uint64(len(src))

	if newOffset > uint64(len(data)) {
		newData := make([]byte, newOffset)
		copy(newData, data)
		data = newData
		mb.entries[ino].info.Size = newOffset
	}

	copy(data[off:], src)
	mb.entries[ino].data = data
	mb.entries[ino].info.Mtime = time.Now()
	mb.entries[ino].info.Ctime = time.Now()

	return uint64(len(src)), nil
}

// Implements [Backend.Truncate]
func (mb *MemBackend) Truncate(ino uint64, size uint64) error {
	if mb.inodeMap[ino] == false {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotAllocated, ino)
	}
	if _, exists := mb.entries[ino]; !exists {
		return fmt.Errorf("[storage.MemBackend] %w: inode %d", ErrInodeNotFound, ino)
	}

	entry := mb.entries[ino]

	if size < entry.info.Size {
		entry.data = entry.data[:size]
		entry.info.Size = size
	} else if size > uint64(len(entry.data)) {
		data := make([]byte, size)
		copy(data, entry.data)
		entry.data = data
		entry.info.Size = size
	}

	mb.entries[ino].info.Size = uint64(len(entry.data))
	entry.info.Mtime = time.Now()
	entry.info.Ctime = time.Now()

	return nil
}

// Implements [Backend.Flush]
func (mb *MemBackend) Flush() error {
	return nil
}

// Implements [Backend.Close]
func (mb *MemBackend) Close() error {
	return nil
}
