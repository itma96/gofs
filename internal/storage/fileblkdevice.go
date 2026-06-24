package storage

import (
	"gofs/internal/util"
	"os"
)

// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------

type FileBlkDevice struct {
	f         *os.File
	blockSize uint64
	numBlocks uint64
}

func NewBlkDevice(filePath string, blockSize, numBlocks uint64) (*FileBlkDevice, error) {
	var f *os.File
	var err error

	if filePath == "" {
		f = os.NewFile(0, "gofs.img")
	} else {
		f, err = os.OpenFile(filePath, os.O_RDWR|os.O_CREATE, 0o666)
	}
	if err != nil {
		return nil, err
	}

	dev, err := util.CreateLoopDevice(f, blockSize, numBlocks)
	if err != nil {
		return nil, err
	}

	return &FileBlkDevice{
		f:         dev,
		blockSize: blockSize,
		numBlocks: numBlocks,
	}, nil
}

// BlockSize implements [BlkDevice].
func (f *FileBlkDevice) BlockSize() uint64 {
	panic("unimplemented")
}

// NumBlocks implements [BlkDevice].
func (f *FileBlkDevice) NumBlocks() uint64 {
	panic("unimplemented")
}

// ReadBlock implements [BlkDevice].
func (f *FileBlkDevice) ReadBlock(index uint64, dst []byte) error {
	panic("unimplemented")
}

// WriteBlock implements [BlkDevice].
func (f *FileBlkDevice) WriteBlock(index uint64, src []byte) error {
	panic("unimplemented")
}

// Sync implements [BlkDevice].
func (f *FileBlkDevice) Sync() error {
	panic("unimplemented")
}

// Close implements [BlkDevice].
func (f *FileBlkDevice) Close() error {
	panic("unimplemented")
}

var _ BlkDevice = (*FileBlkDevice)(nil)
