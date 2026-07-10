package util

import (
	"fmt"
	"gofs/internal/constants"
	"math"
	"math/bits"
	"os"

	"golang.org/x/sys/unix"
)

// Checks if a number n is a power of two.
func IsPowerOfTwo(n uint64) bool {
	return n&(n-1) == 0
}

// Finds the first occurrence of a bit with the specified value (0 or 1) in the given byte slice.
// Returns the index of the first occurrence, or -1 if not found.
func FindFirst(hay []byte, needle byte) int {
	if needle > 1 {
		return -1
	}

	if needle == 1 {
		for i, b := range hay {
			if b != 0 {
				return i*8 + bits.TrailingZeros8(b)
			}
		}
	} else {
		for i, b := range hay {
			if b != 0xff {
				return i*8 + bits.TrailingZeros8(^b)
			}
		}
	}

	return -1
}

// Prepends zeros to a byte slice
// Returns a new slice with n zeros prepended to the original slice.
func PrependZeros(s []byte, n int) []byte {
	return append(make([]byte, n), s...)
}

// Appends zeros to a byte slice
func AppendZeros(s []byte, n int) []byte {
	return append(s, make([]byte, n)...)
}

// Prints the binary representation of a byte slice in a human-readable format.
func PrintBytes(data []byte) {
	bytesPerLine := int(math.Ceil(math.Sqrt(float64(len(data)))))
	for i := 0; i < len(data); i += bytesPerLine {
		end := i + bytesPerLine
		if end > len(data) {
			end = len(data)
		}
		line := data[i:end]
		fmt.Printf("%08x: ", i*8)
		for _, b := range line {
			for j := 7; j >= 0; j-- {
				if (b>>uint(j))&1 == 1 {
					fmt.Print("1 ")
				} else {
					fmt.Print("0 ")
				}
			}
			fmt.Print(" ")
		}
		fmt.Println()
	}
}

// DeviceSizeBytes returns the size of the device in bytes.
// For regular files, it returns the file size.
// For block devices, it uses ioctl to get the size.
// Returns the size in bytes and an error if any.
func DeviceSizeBytes(f *os.File) (uint64, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}

	if st.Mode().IsRegular() {
		return uint64(st.Size()), nil
	}

	// Linux block device: returns total size in bytes.
	size, err := unix.IoctlRetInt(int(f.Fd()), unix.BLKGETSIZE64)
	if err != nil {
		return 0, err
	}

	return uint64(size), nil
}

// Creates a new loop device (i.e /dev/loop<x>) backed by a file at filePath.
func CreateLoopDevice(filePath string, numBlocks uint64) (_ *os.File, err error) {

	file, err := os.OpenFile(filePath, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", filePath, err)
	}

	defer file.Close()

	if !IsPowerOfTwo(constants.BlockSize) || !IsPowerOfTwo(numBlocks) {
		return nil, fmt.Errorf("blockSize and numBlocks must be powers of two")
	}

	size := constants.BlockSize * numBlocks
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

// Creates an anonymous in-memory file (RAM-backed) using memfd_create syscall.
func CreateRamDevice(numBlocks uint64) (*os.File, error) {
	if !IsPowerOfTwo(numBlocks) {
		return nil, fmt.Errorf("numBlocks must be a power of two")
	}

	size := constants.BlockSize * numBlocks
	fd, err := unix.MemfdCreate("gofs.memfd", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("create memfd: %w", err)
	}

	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("size memfd: %w", err)
	}

	f := os.NewFile(uintptr(fd), "gofs.memfd")
	if f == nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wrap memfd: invalid file descriptor")
	}

	return f, nil
}

// DetachLoopDevice detaches a loop device and closes the file descriptor.
func DetachLoopDevice(loop *os.File) error {
	if err := unix.IoctlSetInt(
		int(loop.Fd()),
		unix.LOOP_CLR_FD,
		0,
	); err != nil {
		return fmt.Errorf("detach %s: %w", loop.Name(), err)
	}

	if err := loop.Close(); err != nil {
		return fmt.Errorf("close %s: %w", loop.Name(), err)
	}

	return nil
}

// Stack is a generic LIFO stack.
type Stack[T any] struct {
	items []T
}

// NewStack creates an empty stack.
func NewStack[T any]() *Stack[T] {
	return &Stack[T]{}
}

// Push adds an item to the top.
func (s *Stack[T]) Push(item T) {
	s.items = append(s.items, item)
}

// Pop removes and returns the top item; ok is false if the stack was empty.
func (s *Stack[T]) Pop() (item T, ok bool) {
	if len(s.items) == 0 {
		return item, false // item is the zero value here
	}
	last := len(s.items) - 1
	item = s.items[last]
	var zero T
	s.items[last] = zero // clear the slot so pointer elements can be GC'd
	s.items = s.items[:last]
	return item, true
}

// Peek returns the top item without removing it.
func (s *Stack[T]) Peek() (item T, ok bool) {
	if len(s.items) == 0 {
		return item, false
	}
	return s.items[len(s.items)-1], true
}

func (s *Stack[T]) Len() int      { return len(s.items) }
func (s *Stack[T]) IsEmpty() bool { return len(s.items) == 0 }
