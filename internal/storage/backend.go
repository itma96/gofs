package storage

import (
	"os"
	"time"
)

// ---------------------------------------------------------------------------
// This file defines the storage layer used by the filesystem core. A Backend
// is responsible for persisting inode metadata and file contents, without
// knowing anything about directory structure or FUSE.
// ---------------------------------------------------------------------------

// InodeInfo contains the metadata stored for an inode.
// File contents are managed separately by the Backend's read and write methods.
type InodeInfo struct {
	Mode  os.FileMode
	Uid   uint32
	Gid   uint32
	Ctime time.Time
	Atime time.Time
	Mtime time.Time
	Size  uint64
}

// Backend defines the operations required to store inode metadata and file data.
// Implementations may keep data in memory, write it to disk, or persist it in
// another storage system.
type Backend interface {
	// AllocInode creates an inode with the supplied metadata and initial data.
	// It returns the unique inode number assigned by the backend.
	//
	// Params:
	//  - ino: the desired inode number, or 0 to let the backend assign one
	//  - info: the metadata for the inode
	//  - data: the initial data for the inode
	//
	// Errors:
	//   - ErrInvalidVal: if the provided metadata is invalid
	//   - ErrNoFreeInodesAvailable: if the backend has no free inodes
	//   - ErrNoFreeSpaceAvailable: if the backend has no free space for the data
	//   - ErrFileSizeExceeded: if the data exceeds the maximum file size
	//   - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	AllocInode(ino uint64, info InodeInfo, data []byte) (uint64, error)

	// FreeInode removes an inode and its associated data from the backend.
	//
	// Params:
	//  - ino: the inode number to free
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	FreeInode(ino uint64) error

	// Stat returns the metadata associated with an inode.
	//
	// Params:
	//  - ino: the inode number to query
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	Stat(ino uint64) (InodeInfo, error)

	// SetMode changes an inode's file type and permission bits.
	//
	// Params:
	//  - ino: the inode number to modify
	//  - mode: the new file mode
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	SetMode(ino uint64, mode os.FileMode) error

	// SetOwner changes an inode's user and group ownership.
	//
	// Params:
	//  - ino: the inode number to modify
	//  - uid: the new user ID
	//  - gid: the new group ID
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	SetOwner(ino uint64, uid, gid uint32) error

	// SetTimes changes an inode's access and modification times.
	//
	// Params:
	//  - ino: the inode number to modify
	//  - ctime: the new change time
	//  - atime: the new access time
	//  - mtime: the new modification time
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	SetTimes(ino uint64, ctime, atime, mtime time.Time) error

	// ReadAt reads data from an inode starting at the given byte offset.
	// It returns the number of bytes copied into dst.
	//
	// Params:
	//  - ino: the inode number to read from
	//  - off: the byte offset to start reading from
	//  - dst: the buffer to copy data into
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrUnsupported: if the backend does not support reading data from inodes
	//  - ErrDeviceRead: if the backend fails to read data from the underlying storage
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	ReadAt(ino uint64, off uint64, dst []byte) (uint64, error)

	// WriteAt writes data to an inode starting at the given byte offset.
	// If the write extends beyond the current size of the inode, new blocks
	// will be allocated and the inode's size will be updated accordingly.
	// It returns the number of bytes written from src.
	//
	// Params:
	//  - ino: the inode number to write to
	//  - off: the byte offset to start writing at
	//  - src: the data to write
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrInvalidVal: if the write operation is invalid (e.g., negative offset)
	//  - ErrFileSizeExceeded: if the write would exceed the maximum file size
	//  - ErrNoFreeSpaceAvailable: if the backend has no free space for the data
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	WriteAt(ino uint64, off uint64, src []byte) (uint64, error)

	// Truncate changes the size of an inode's data.
	// Growing an inode fills the new region with zero bytes and keeps the existing data intact.
	// Shrinking an inode zeroes out data beyond the new size.
	//
	// Params:
	//  - ino: the inode number to truncate
	//  - size: the new size of the inode's data
	//
	// Errors:
	//  - ErrInodeNotAllocated: if the inode number does not exist in the backend
	//  - ErrFileSizeExceeded: if the new size exceeds the maximum file size
	//  - ErrNoFreeSpaceAvailable: if the backend has no free space for the new size
	//  - ErrDeviceWrite: if the backend fails to write data to the underlying storage
	Truncate(ino uint64, size uint64) error

	// Flush ensures that pending changes are committed to the underlying storage.
	Flush() error

	// Close releases resources held by the backend.
	Close() error
}
