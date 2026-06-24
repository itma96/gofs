package util

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func IsPowerOfTwo(n uint64) bool {
	return n&(n-1) == 0
}

// Creates a new loop device (i.e /dev/loop<x>) backed by a file at filePath.
func CreateLoopDevice(file *os.File, blockSize, numBlocks uint64) (_ *os.File, err error) {
	if err != nil {
		return nil, fmt.Errorf("Error creating file: %w", err)
	}
	defer file.Close()

	if !IsPowerOfTwo(blockSize) || !IsPowerOfTwo(numBlocks) {
		return nil, fmt.Errorf("blockSize and numBlocks must be powers of two")
	}

	size := blockSize * numBlocks
	if err := file.Truncate(int64(size)); err != nil {
		return nil, fmt.Errorf("Error resizing file: %w", err)
	}

	control, err := os.OpenFile("/dev/loop-control", os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("Error opening loop control: %w", err)
	}
	defer control.Close()

	// LOOP_CTL_GET_FREE returns the index as ioctl's return value.
	index, err := unix.IoctlRetInt(
		int(control.Fd()),
		unix.LOOP_CTL_GET_FREE,
	)
	if err != nil {
		return nil, fmt.Errorf("Error finding free loop device: %w", err)
	}

	path := fmt.Sprintf("Loop device: /dev/loop%d", index)
	loop, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	attached := false
	defer func() {
		if err != nil {
			if attached {
				_ = unix.IoctlSetInt(
					int(loop.Fd()),
					unix.LOOP_CLR_FD,
					0,
				)
			}
			_ = loop.Close()
		}
	}()

	err = unix.IoctlSetInt(
		int(loop.Fd()),
		unix.LOOP_SET_FD,
		int(file.Fd()),
	)
	if err != nil {
		return nil, fmt.Errorf("attach %s: %w", path, err)
	}
	attached = true

	// Automatically detach after the last process closes the device.
	info := &unix.LoopInfo64{
		Flags: unix.LO_FLAGS_AUTOCLEAR,
	}
	copy(info.File_name[:], file.Name())

	if err = unix.IoctlLoopSetStatus64(int(loop.Fd()), info); err != nil {
		return nil, fmt.Errorf("configure %s: %w", path, err)
	}

	return loop, nil
}
