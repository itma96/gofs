package storage

import "errors"

// ---------------------------------------------------------------------------
// Common errors shared across the package
// ---------------------------------------------------------------------------
var (
	ErrInvalidOp   = errors.New("Invalid operation")
	ErrInvalidVal  = errors.New("Invalid value")
	ErrUnsupported = errors.New("Unsupported operation")
	ErrEncode      = errors.New("Error encoding data")
	ErrDecode      = errors.New("Error decoding data")
)

// ---------------------------------------------------------------------------
// Backend errors
// ---------------------------------------------------------------------------
var (
	ErrOpenDevice            = errors.New("Error opening device")
	ErrFormatDevice          = errors.New("Error formatting device")
	ErrDeviceRead            = errors.New("Error reading data from device")
	ErrDeviceWrite           = errors.New("Error writing data to device")
	ErrInodeNotFound         = errors.New("Inode not found")
	ErrInodeNotAllocated     = errors.New("Inode is not allocated")
	ErrInodeAlreadyAllocated = errors.New("Inode is already allocated")
	ErrNoFreeInodesAvailable = errors.New("No free inodes available")
	ErrNoFreeSpaceAvailable  = errors.New("No free space available")
	ErrFileSizeExceeded      = errors.New("File size limit exceeded")
)

// ---------------------------------------------------------------------------
// Block device errors
// ---------------------------------------------------------------------------
var (
	ErrBlockRead  = errors.New("Error reading block")
	ErrBlockWrite = errors.New("Error writing block")
)
