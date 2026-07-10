package storage

import (
	"encoding/binary"
	"fmt"
	"gofs/internal/constants"
)

//---------------------------------------------------------------------------
// This file contains the layout of the filesystem on disk, including the superblock,
// inode table, and data blocks.
//
//    ┌────────────┬────────────────────────────────────────────────────────────┐
//    │ 0          │ Superblock                                                 │
//    │ 1 … B      │ Block bitmap   (B = ceil(totalBlocks / 8 / 4096) blocks)   │
//    │ next I     │ Inode bitmap   (I = ceil(inodeCount / 8 / 4096) blocks)    │
//    │ next 1024  │ Inode table    (32768 inodes ÷ 32 per block)               │
//    │ rest       │ Data blocks                         						│
//    └────────────┴────────────────────────────────────────────────────────────┘
//---------------------------------------------------------------------------

const (
	sbMagicOffset            = 0
	sbVersionOffset          = sbMagicOffset + 4
	sbBlockSizeOffset        = sbVersionOffset + 4
	sbTotalBlocksOffset      = sbBlockSizeOffset + 8 // 4 bytes blockSize + 4 bytes explicit padding
	sbFreeBlocksOffset       = sbTotalBlocksOffset + 8
	sbInodeCountOffset       = sbFreeBlocksOffset + 8
	sbFreeInodesOffset       = sbInodeCountOffset + 4
	sbRootInodeOffset        = sbFreeInodesOffset + 4
	sbBlockBitmapStartOffset = sbRootInodeOffset + 8
	sbInodeBitmapStartOffset = sbBlockBitmapStartOffset + 4
	sbInodeTableStartOffset  = sbInodeBitmapStartOffset + 4
	sbDataStartOffset        = sbInodeTableStartOffset + 4
)

const (
	inoModeOffset           = 0
	inoUidOffset            = inoModeOffset + 4
	inoGidOffset            = inoUidOffset + 4
	inoSizeOffset           = inoGidOffset + 8 // 4 bytes gid + 4 bytes explicit padding
	inoAtimeOffset          = inoSizeOffset + 8
	inoCtimeOffset          = inoAtimeOffset + 8
	inoMtimeOffset          = inoCtimeOffset + 8
	inoNlinkOffset          = inoMtimeOffset + 8
	inoDirectPointersOffset = inoNlinkOffset + 4
	inoSingleIndirectOffset = inoDirectPointersOffset + (12 * 4)
	inoDoubleIndirectOffset = inoSingleIndirectOffset + 4
)

// Superblock structure — 64 encoded bytes (1 per 4 KB block).
type Superblock struct {
	magic            uint32  // 0x676F6673 ("gofs")
	version          uint32  // current format version
	blockSize        uint32  // 4096
	_                [4]byte // explicit padding to align to 8 bytes
	totalBlocks      uint64  // total blocks in the device (including superblock, bitmaps, inode table, and data region)
	freeBlocks       uint64  // free blocks in the data region (not including superblock, bitmaps, inode table)
	inodeCount       uint32  // total inode records in the inode table
	freeInodes       uint32  // free inode records available for new files/dirs
	rootInode        uint64  // 1
	blockBitmapStart uint32  // block number of the first block of the block bitmap
	inodeBitmapStart uint32  // block number of the first block of the inode bitmap
	inodeTableStart  uint32  // block number of the first block of the inode table
	dataStart        uint32  // block number of the first block of the data region
}

// Inode record — 128 encoded bytes (32 per 4 KB block).
type Inode struct {
	mode           uint32     // file type and permissions (e.g., 0o100644 for regular file, 0o040755 for directory)
	uid            uint32     // user ID of the owner
	gid            uint32     // group ID of the owner
	_              [4]byte    // explicit padding for allignment
	size           uint64     // size of the file in bytes
	atime          int64      // unix nanos (time.Time <-> int64 via UnixNano)
	ctime          int64      // unix nanos (time.Time <-> int64 via UnixNano)
	mtime          int64      // unix nanos (time.Time <-> int64 via UnixNano)
	nlink          uint32     // for later hardlinks; computed value otherwise
	direct         [12]uint32 // 12 direct pointers      → 48 KB inline
	singleIndirect uint32     // block of 1024 pointers  → +4 MB
	doubleIndirect uint32     // reserved
	_              [20]byte   // explicit padding for allignment
}

// DirEntry record — 256 encoded bytes (16 per 4 KB block).
type DirEntry struct {
	Name  [248]byte
	Inode uint64
}

// Layout of the filesystem on disk
type Layout struct {
	totalBlocks      uint64 // total blocks in the device (including superblock, bitmaps, inode table, and data region)
	freeBlocks       uint64 // free blocks in the data region (not including superblock, bitmaps, inode table)
	freeInodes       uint32 // free inode records available
	rootInode        uint64 // inode number of the root directory (always 1)
	inodeCount       uint32 // total inode records in the inode table
	superBlockStart  uint32 // block number of the superblock (always 0)
	blockBitmapStart uint32 // block number of the first block of the block bitmap
	blockBitmapSize  uint32 // size of the block bitmap in blocks
	inodeBitmapStart uint32 // block number of the first block of the inode bitmap
	inodeBitmapSize  uint32 // size of the inode bitmap in blocks
	inodeTableStart  uint32 // block number of the first block of the inode table
	inodeTableSize   uint32 // size of the inode table in blocks
	dataStart        uint32 // block number of the first block of the data region
}

// Encodes the layout into a byte slice.
// The slice must be at least 64 bytes long.
func (sb *Superblock) Encode(dst []byte) error {
	if len(dst) < constants.BlockSize {
		return fmt.Errorf("%w: %v", ErrEncode, ErrInvalidVal)
	}

	le := binary.LittleEndian
	le.PutUint32(dst[sbMagicOffset:sbMagicOffset+4], sb.magic)
	le.PutUint32(dst[sbVersionOffset:sbVersionOffset+4], sb.version)
	le.PutUint32(dst[sbBlockSizeOffset:sbBlockSizeOffset+4], sb.blockSize)
	le.PutUint64(dst[sbTotalBlocksOffset:sbTotalBlocksOffset+8], sb.totalBlocks)
	le.PutUint64(dst[sbFreeBlocksOffset:sbFreeBlocksOffset+8], sb.freeBlocks)
	le.PutUint32(dst[sbInodeCountOffset:sbInodeCountOffset+4], sb.inodeCount)
	le.PutUint32(dst[sbFreeInodesOffset:sbFreeInodesOffset+4], sb.freeInodes)
	le.PutUint64(dst[sbRootInodeOffset:sbRootInodeOffset+8], sb.rootInode)
	le.PutUint32(dst[sbBlockBitmapStartOffset:sbBlockBitmapStartOffset+4], sb.blockBitmapStart)
	le.PutUint32(dst[sbInodeBitmapStartOffset:sbInodeBitmapStartOffset+4], sb.inodeBitmapStart)
	le.PutUint32(dst[sbInodeTableStartOffset:sbInodeTableStartOffset+4], sb.inodeTableStart)
	le.PutUint32(dst[sbDataStartOffset:sbDataStartOffset+4], sb.dataStart)
	return nil
}

// Decodes the layout from a byte slice.
// The slice must be at least 64 bytes long.
func (sb *Superblock) Decode(src []byte) error {
	if len(src) < constants.BlockSize {
		return fmt.Errorf("%w: %v", ErrDecode, ErrInvalidVal)
	}

	le := binary.LittleEndian
	sb.magic = le.Uint32(src[sbMagicOffset : sbMagicOffset+4])
	sb.version = le.Uint32(src[sbVersionOffset : sbVersionOffset+4])
	sb.blockSize = le.Uint32(src[sbBlockSizeOffset : sbBlockSizeOffset+4])
	sb.totalBlocks = le.Uint64(src[sbTotalBlocksOffset : sbTotalBlocksOffset+8])
	sb.freeBlocks = le.Uint64(src[sbFreeBlocksOffset : sbFreeBlocksOffset+8])
	sb.inodeCount = le.Uint32(src[sbInodeCountOffset : sbInodeCountOffset+4])
	sb.freeInodes = le.Uint32(src[sbFreeInodesOffset : sbFreeInodesOffset+4])
	sb.rootInode = le.Uint64(src[sbRootInodeOffset : sbRootInodeOffset+8])
	sb.blockBitmapStart = le.Uint32(src[sbBlockBitmapStartOffset : sbBlockBitmapStartOffset+4])
	sb.inodeBitmapStart = le.Uint32(src[sbInodeBitmapStartOffset : sbInodeBitmapStartOffset+4])
	sb.inodeTableStart = le.Uint32(src[sbInodeTableStartOffset : sbInodeTableStartOffset+4])
	sb.dataStart = le.Uint32(src[sbDataStartOffset : sbDataStartOffset+4])
	return nil
}

// Encodes the bitmap into a byte slice.
// The slice must be at least as long as the bitmap.
func (bmp Bitmap) Encode(dst []byte) error {
	if len(dst) < len(bmp) {
		return fmt.Errorf("%w: %v", ErrEncode, ErrInvalidVal)
	}
	copy(dst, bmp)
	return nil
}

// Decodes the bitmap from a byte slice.
// The slice must be at least as long as the bitmap.
func (bmp *Bitmap) Decode(src []byte) error {
	if len(src) < len(*bmp) {
		return fmt.Errorf("%w: %v", ErrDecode, ErrInvalidVal)
	}
	copy(*bmp, src)
	return nil
}

// Encodes the inode into a byte slice.
// The slice must be at least as long as the inode record.
func (ino *Inode) Encode(dst []byte) error {
	if len(dst) < constants.InodeRecordSize {
		return fmt.Errorf("%w: %v", ErrEncode, ErrInvalidVal)
	}

	le := binary.LittleEndian
	le.PutUint32(dst[inoModeOffset:inoModeOffset+4], ino.mode)
	le.PutUint32(dst[inoUidOffset:inoUidOffset+4], ino.uid)
	le.PutUint32(dst[inoGidOffset:inoGidOffset+4], ino.gid)
	le.PutUint64(dst[inoSizeOffset:inoSizeOffset+8], ino.size)
	le.PutUint64(dst[inoAtimeOffset:inoAtimeOffset+8], uint64(ino.atime))
	le.PutUint64(dst[inoCtimeOffset:inoCtimeOffset+8], uint64(ino.ctime))
	le.PutUint64(dst[inoMtimeOffset:inoMtimeOffset+8], uint64(ino.mtime))
	le.PutUint32(dst[inoNlinkOffset:inoNlinkOffset+4], ino.nlink)
	for i := 0; i < 12; i++ {
		le.PutUint32(dst[inoDirectPointersOffset+i*4:inoDirectPointersOffset+(i+1)*4], ino.direct[i])
	}
	le.PutUint32(dst[inoSingleIndirectOffset:inoSingleIndirectOffset+4], ino.singleIndirect)
	le.PutUint32(dst[inoDoubleIndirectOffset:inoDoubleIndirectOffset+4], ino.doubleIndirect)
	return nil
}

// Decodes the inode from a byte slice.
// The slice must be at least as long as the inode record.
func (ino *Inode) Decode(src []byte) error {
	if len(src) < constants.InodeRecordSize {
		return fmt.Errorf("%w: %v", ErrDecode, ErrInvalidVal)
	}

	le := binary.LittleEndian
	ino.mode = le.Uint32(src[inoModeOffset : inoModeOffset+4])
	ino.uid = le.Uint32(src[inoUidOffset : inoUidOffset+4])
	ino.gid = le.Uint32(src[inoGidOffset : inoGidOffset+4])
	ino.size = le.Uint64(src[inoSizeOffset : inoSizeOffset+8])
	ino.atime = int64(le.Uint64(src[inoAtimeOffset : inoAtimeOffset+8]))
	ino.ctime = int64(le.Uint64(src[inoCtimeOffset : inoCtimeOffset+8]))
	ino.mtime = int64(le.Uint64(src[inoMtimeOffset : inoMtimeOffset+8]))
	ino.nlink = le.Uint32(src[inoNlinkOffset : inoNlinkOffset+4])
	for i := 0; i < 12; i++ {
		ino.direct[i] = le.Uint32(src[inoDirectPointersOffset+i*4 : inoDirectPointersOffset+(i+1)*4])
	}
	ino.singleIndirect = le.Uint32(src[inoSingleIndirectOffset : inoSingleIndirectOffset+4])
	ino.doubleIndirect = le.Uint32(src[inoDoubleIndirectOffset : inoDoubleIndirectOffset+4])
	return nil
}

// Encodes the directory entry into a byte slice.
// The slice must be at least as long as the directory entry record.
func (de *DirEntry) Encode(dst []byte) error {
	if len(dst) < constants.DirEntrySize {
		return fmt.Errorf("%w: %v", ErrEncode, ErrInvalidVal)
	}
	copy(dst[:248], de.Name[:])
	binary.LittleEndian.PutUint64(dst[248:], de.Inode)
	return nil
}

// Decodes the directory entry from a byte slice.
// The slice must be at least as long as the directory entry record.
func (de *DirEntry) Decode(src []byte) error {
	if len(src) < constants.DirEntrySize {
		return fmt.Errorf("%w: %v", ErrDecode, ErrInvalidVal)
	}
	copy(de.Name[:], src[:248])
	de.Inode = binary.LittleEndian.Uint64(src[248:])
	return nil
}
