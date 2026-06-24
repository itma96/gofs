package storage

// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------

type BlkDevice interface {
	BlockSize() uint64                         // bytes per block, fixed for the device's life
	NumBlocks() uint64                         // total blocks (capacity)
	ReadBlock(index uint64, dst []byte) error  // copy block `index` into dst
	WriteBlock(index uint64, src []byte) error // copy src into block `index`
	Sync() error                               // flush durable (no-op for memory)
	Close() error
}
