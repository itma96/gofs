package storage

import (
	"fmt"
	"gofs/internal/constants"
	"gofs/internal/util"
	"io"
	"os"
)

// ---------------------------------------------------------------------------
// This file contains the BlockDeviceImpl implementation, which is a block device
// that can be used as a storage backend. Implements the [BlockDevice] interface.
// ---------------------------------------------------------------------------

type BlockDeviceImpl struct {
	f          *os.File
	blockSize  uint64
	numBlocks  uint64
	deviceType BlockDeviceType
}

// NewFileBlockDevice creates a new FileBlockDevice backed by a file
func NewFileBlockDevice(filePath string, numBlocks uint64) (*BlockDeviceImpl, error) {
	f, err := os.OpenFile(filePath, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, err
	}

	if !util.IsPowerOfTwo(numBlocks) {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %v", ErrInvalidVal, "numBlocks must be a power of two")
	}

	return &BlockDeviceImpl{
		f:          f,
		blockSize:  constants.BlockSize,
		numBlocks:  numBlocks,
		deviceType: BlockDeviceTypeFile,
	}, nil
}

// NewLoopBlockDevice creates a new BlockDeviceImpl backed by a loop device
func NewLoopBlockDevice(filePath string, numBlocks uint64) (*BlockDeviceImpl, error) {
	loopDevice, err := util.CreateLoopDevice(filePath, numBlocks)
	if err != nil {
		return nil, err
	}

	return &BlockDeviceImpl{
		f:          loopDevice,
		blockSize:  constants.BlockSize,
		numBlocks:  numBlocks,
		deviceType: BlockDeviceTypeLoop,
	}, nil
}

// NewDiskBlockDevice creates a new BlockDeviceImpl backed by a disk device
func NewDiskBlockDevice(filePath string) (*BlockDeviceImpl, error) {
	f, err := os.OpenFile(filePath, os.O_RDWR, 0o666)
	if err != nil {
		return nil, err
	}

	sizeBytes, err := util.DeviceSizeBytes(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}

	numBlocks := sizeBytes / constants.BlockSize

	return &BlockDeviceImpl{
		f:          f,
		blockSize:  constants.BlockSize,
		numBlocks:  numBlocks,
		deviceType: BlockDeviceTypeDisk,
	}, nil
}

// NewRAMBlockDevice creates a new BlockDeviceImpl backed by a RAM device
func NewRAMBlockDevice(numBlocks uint64) (*BlockDeviceImpl, error) {
	f, err := util.CreateRamDevice(numBlocks)
	if err != nil {
		return nil, err
	}

	return &BlockDeviceImpl{
		f:          f,
		blockSize:  constants.BlockSize,
		numBlocks:  numBlocks,
		deviceType: BlockDeviceTypeRAM,
	}, nil
}

// Type implements [BlockDevice.Type].
func (blkDevice *BlockDeviceImpl) Type() BlockDeviceType {
	return blkDevice.deviceType
}

// BlockSize implements [BlockDevice.BlockSize].
func (blkDevice *BlockDeviceImpl) BlockSize() uint64 {
	return blkDevice.blockSize
}

// NumBlocks implements [BlockDevice.NumBlocks].
func (blkDevice *BlockDeviceImpl) NumBlocks() uint64 {
	return blkDevice.numBlocks
}

// ReadBlock implements [BlockDevice.ReadBlock].
func (blkDevice *BlockDeviceImpl) ReadBlock(index uint64, dst []byte) error {
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if len(dst) != int(blkDevice.blockSize) {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(dst))
	}

	blockOffset := int64(index * blkDevice.blockSize)
	n, err := blkDevice.f.ReadAt(dst[:blkDevice.blockSize], blockOffset)
	if err != nil && err != io.EOF {
		return fmt.Errorf("%w: %v", ErrBlockRead, err)
	}

	// Zero-fill any short reads
	for i := n; i < len(dst); i++ {
		dst[i] = 0
	}
	return nil
}

// ReadBlockAt implements [BlockDevice.ReadBlockAt].
func (blkDevice *BlockDeviceImpl) ReadBlockAt(index uint64, offset uint64, dst []byte) error {
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if offset >= blkDevice.blockSize {
		return fmt.Errorf("%w: invalid offset %d", ErrInvalidVal, offset)
	}
	if len(dst) == 0 || uint64(len(dst))+offset > blkDevice.blockSize {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(dst))
	}

	blk := make([]byte, blkDevice.blockSize)
	blockOffset := int64(index * blkDevice.blockSize)
	_, err := blkDevice.f.ReadAt(blk, blockOffset+int64(offset))
	if err != nil && err != io.EOF {
		return fmt.Errorf("%w: %v", ErrBlockRead, err)
	}

	copy(dst, blk)

	return nil
}

// ReadBlocks implements [BlockDevice.ReadBlocks].
func (blkDevice *BlockDeviceImpl) ReadBlocks(index uint64, count uint64, dst []byte) error {
	if count == 0 {
		return nil
	}
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if count > blkDevice.numBlocks-index {
		return fmt.Errorf("%w: invalid count %d", ErrInvalidVal, count)
	}
	byteCount := count * blkDevice.blockSize
	if uint64(len(dst)) != byteCount {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(dst))
	}

	blockOffset := int64(index * blkDevice.blockSize)
	n, err := blkDevice.f.ReadAt(dst[:byteCount], blockOffset)
	if err != nil && err != io.EOF {
		return fmt.Errorf("%w: %v", ErrBlockRead, err)
	}

	// Zero-fill any short reads
	for i := n; i < int(byteCount); i++ {
		dst[i] = 0
	}
	return nil
}

// WriteBlock implements [BlockDevice.WriteBlock].
func (blkDevice *BlockDeviceImpl) WriteBlock(index uint64, src []byte) error {
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if len(src) != int(blkDevice.blockSize) {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(src))
	}

	blockOffset := int64(index * blkDevice.blockSize)
	_, err := blkDevice.f.WriteAt(src[:blkDevice.blockSize], blockOffset)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockWrite, err)
	}
	return nil
}

// WriteBlockAt implements [BlockDevice.WriteBlockAt].
func (blkDevice *BlockDeviceImpl) WriteBlockAt(index uint64, offset uint64, src []byte) error {
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if offset >= blkDevice.blockSize {
		return fmt.Errorf("%w: invalid offset %d", ErrInvalidVal, offset)
	}
	if len(src) == 0 || uint64(len(src))+offset > blkDevice.blockSize {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(src))
	}

	blk := make([]byte, blkDevice.blockSize)
	blockOffset := int64(index * blkDevice.blockSize)
	_, err := blkDevice.f.ReadAt(blk, blockOffset)
	if err != nil && err != io.EOF {
		return fmt.Errorf("%w: %v", ErrBlockWrite, err)
	}

	copy(blk[offset:], src)

	_, err = blkDevice.f.WriteAt(blk, blockOffset)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockWrite, err)
	}

	return nil
}

// WriteBlocks implements [BlockDevice.WriteBlocks].
func (blkDevice *BlockDeviceImpl) WriteBlocks(index uint64, count uint64, src []byte) error {
	if count == 0 {
		return nil
	}
	if index >= blkDevice.numBlocks {
		return fmt.Errorf("%w: invalid index %d", ErrInvalidVal, index)
	}
	if count > blkDevice.numBlocks-index {
		return fmt.Errorf("%w: invalid count %d", ErrInvalidVal, count)
	}
	byteCount := count * blkDevice.blockSize
	if uint64(len(src)) != byteCount {
		return fmt.Errorf("%w: invalid buffer size %d", ErrInvalidVal, len(src))
	}

	blockOffset := int64(index * blkDevice.blockSize)
	_, err := blkDevice.f.WriteAt(src[:byteCount], blockOffset)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBlockWrite, err)
	}
	return nil
}

// Sync implements [BlockDevice.Sync].
func (blkDevice *BlockDeviceImpl) Sync() error {
	panic("unimplemented")
}

// Close implements [BlockDevice.Close].
func (blkDevice *BlockDeviceImpl) Close() error {
	if blkDevice.deviceType == BlockDeviceTypeLoop {
		return util.DetachLoopDevice(blkDevice.f)
	} else {
		return blkDevice.f.Close()
	}
}

var _ BlockDevice = (*BlockDeviceImpl)(nil)
