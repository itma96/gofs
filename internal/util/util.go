package util

import (
	"gofs/internal/core"
	"syscall"
)

// MapErr converts an error from the core filesystem into a syscall.Errno
// that bazil can return to the kernel.
func MapErr(err error) error {
	switch err {
	case core.ErrNotFound:
		return syscall.ENOENT
	case core.ErrNotEmpty:
		return syscall.ENOTEMPTY
	case core.ErrNotDir:
		return syscall.ENOTDIR
	case core.ErrIsDir:
		return syscall.EISDIR
	case core.ErrExists:
		return syscall.EEXIST
	case core.ErrNotFile:
		return syscall.EISDIR
	case core.ErrInvalidOp:
		return syscall.EPERM
	default:
		return syscall.EIO // generic "I/O error" for unexpected errors
	}
}
