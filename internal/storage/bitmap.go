package storage

// ---------------------------------------------------------------------------
// Bitmap-like structure for inode and block allocation tracking.
// Each bit represents the allocation status of an inode or block.
// ---------------------------------------------------------------------------

type Bitmap []byte

func NewBitmap(bits uint64) Bitmap {
	return make(Bitmap, (bits+7)/8)
}

func (b Bitmap) IsSet(i uint64) bool {
	return b[i/8]&(1<<(i%8)) != 0
}

func (b Bitmap) Set(i uint64) {
	b[i/8] |= 1 << (i % 8)
}

func (b Bitmap) Clear(i uint64) {
	b[i/8] &^= 1 << (i % 8)
}
