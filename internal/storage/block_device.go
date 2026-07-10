package storage

// ---------------------------------------------------------------------------
// This file contains the BlockDevice interface, which represents a block device
// that provides fixed-size blocks of storage. This interface is implemented by
// various block device types such as file, loop, disk, and RAM.
// ---------------------------------------------------------------------------

type BlockDevice interface {
	Type() BlockDeviceType                                      // type of block device (file, loop, disk, ram)
	BlockSize() uint64                                          // bytes per block, fixed for the device's life
	NumBlocks() uint64                                          // total blocks (capacity)
	ReadBlock(index uint64, dst []byte) error                   // copy block `index` into dst
	ReadBlockAt(index uint64, offset uint64, dst []byte) error  // copy block `index` at offset `offset` into dst
	ReadBlocks(index uint64, count uint64, dst []byte) error    // copy `count` blocks starting at `index` into dst
	WriteBlock(index uint64, src []byte) error                  // copy src into block `index`
	WriteBlockAt(index uint64, offset uint64, src []byte) error // copy src into block `index` at offset `offset`
	WriteBlocks(index uint64, count uint64, src []byte) error   // copy `count` blocks starting at `index` from src
	Sync() error                                                // flush durable (no-op for memory)
	Close() error
}
