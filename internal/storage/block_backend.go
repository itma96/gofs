package storage

import (
	"fmt"
	"gofs/internal/constants"
	"gofs/internal/util"
	"os"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// This file contains the BlockBackend implementation, which is a storage backend
// that uses a block device as its storage medium. Implements the [Backend] interface.
// ---------------------------------------------------------------------------

type BlockBackend struct {
	device     BlockDevice
	layout     Layout
	superblock Superblock
	inodeMap   Bitmap
	blockMap   Bitmap
	inodes     []Inode
	mu         sync.RWMutex
}

var _ Backend = (*BlockBackend)(nil)

func NewBlkBackend(device BlockDevice, format bool) (*BlockBackend, error) {
	blk := BlockBackend{}

	blk.mu = sync.RWMutex{}

	if format {
		totalBlocks := device.NumBlocks()
		blockBitmapBlocks := (totalBlocks + 8*constants.BlockSize - 1) / (8 * constants.BlockSize)
		inodeBitmapBlocks := (uint64(constants.InodeCount) + 8*constants.BlockSize - 1) / (8 * constants.BlockSize)                  // 32768 inodes = 4096 * 8 bits/byte = 1 block
		inodeTableBlocks := (uint64(constants.InodeCount)*constants.InodeRecordSize + constants.BlockSize - 1) / constants.BlockSize // 32768 inodes * 128 bytes/inode = 4,194,304 bytes -> 1024 blocks
		layout := Layout{
			totalBlocks:      totalBlocks,
			inodeCount:       constants.InodeCount,
			superBlockStart:  constants.SuperblockStart,
			blockBitmapStart: constants.BlockBitmapStart,
			blockBitmapSize:  uint32(blockBitmapBlocks),
			inodeBitmapStart: constants.BlockBitmapStart + uint32(blockBitmapBlocks),
			inodeBitmapSize:  uint32(inodeBitmapBlocks),
			inodeTableStart:  constants.BlockBitmapStart + uint32(blockBitmapBlocks) + uint32(inodeBitmapBlocks),
			inodeTableSize:   uint32(inodeTableBlocks),
			dataStart:        constants.BlockBitmapStart + uint32(blockBitmapBlocks) + uint32(inodeBitmapBlocks) + uint32(inodeTableBlocks),
		}

		err := blk.formatDevice(device, layout)
		if err != nil {
			return nil, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrFormatDevice, err)
		}
	}

	err := blk.openDevice(device)
	if err != nil {
		return nil, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrOpenDevice, err)
	}

	blk.device = device

	return &blk, nil
}

// Implements [Backend.AllocInode].
func (blkBackend *BlockBackend) AllocInode(ino uint64, info InodeInfo, data []byte) (uint64, error) {
	if ino != 0 && blkBackend.inodeMap.IsSet(ino) {
		return 0, ErrInodeAlreadyAllocated
	} else if ino == 0 {
		found := util.FindFirst(blkBackend.inodeMap, 0)
		if found == -1 {
			return 0, ErrNoFreeInodesAvailable
		}
		ino = uint64(found)
	}

	if info.Size > constants.BlockSize*uint64(len(blkBackend.inodes[ino].direct)) {
		return 0, ErrFileSizeExceeded // handle only direct pointers for now
	}
	if data != nil && uint64(len(data)) != info.Size {
		return 0, fmt.Errorf("%w: %v", ErrInvalidVal, "data length does not match inode size")
	}

	newInode := Inode{
		mode:  uint32(info.Mode),
		uid:   info.Uid,
		gid:   info.Gid,
		size:  info.Size,
		atime: info.Atime.UnixNano(),
		ctime: info.Ctime.UnixNano(),
		mtime: info.Mtime.UnixNano(),
		nlink: 1,
	}

	// Allocate blocks for the inode's data
	if data != nil {
		blocksNeeded := (info.Size + constants.BlockSize - 1) / constants.BlockSize
		// Check if we have enough free blocks to allocate
		if uint64(blocksNeeded) > blkBackend.superblock.freeBlocks {
			return 0, ErrNoFreeSpaceAvailable
		}

		bytesWritten := uint64(0)
		for i := uint64(0); i < blocksNeeded; i++ {
			blockIndex := util.FindFirst(blkBackend.blockMap, 0)
			if blockIndex == -1 {
				return 0, ErrNoFreeSpaceAvailable
			}

			blkBackend.blockMap.Set(uint64(blockIndex))
			newInode.direct[i] = uint32(blockIndex)

			start := bytesWritten
			end := start + min(info.Size-bytesWritten, constants.BlockSize)
			blockData := data[start:end]
			if end-start < constants.BlockSize {
				// If the last block is not fully filled, zero out the remaining bytes
				padding := make([]byte, constants.BlockSize-(end-start))
				blockData = append(blockData, padding...)
			}
			// Write the data to the device
			err := blkBackend.device.WriteBlock(uint64(blockIndex), blockData)
			if err != nil {
				return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
			}
			bytesWritten += constants.BlockSize
		}

		// Write the block bitmap to the device
		err := blkBackend.device.WriteBlocks(uint64(blkBackend.layout.blockBitmapStart), uint64(blkBackend.layout.blockBitmapSize), blkBackend.blockMap)
		if err != nil {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
		}
	}

	// Update the inode table with the new inode record
	blkBackend.inodes[ino] = newInode
	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize

	// Write the inode record to the device
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Update the inode bitmap to mark the inode as allocated
	blkBackend.inodeMap.Set(uint64(ino))

	// Write the inode bitmap to the device
	err = blkBackend.device.WriteBlocks(uint64(blkBackend.layout.inodeBitmapStart), uint64(blkBackend.layout.inodeBitmapSize), blkBackend.inodeMap)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Update superblock's free inode count
	blkBackend.superblock.freeInodes--
	superBlockBytes := make([]byte, blkBackend.device.BlockSize())
	err = blkBackend.superblock.Encode(superBlockBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Write the superblock to the device
	err = blkBackend.device.WriteBlock(uint64(blkBackend.layout.superBlockStart), superBlockBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return uint64(ino), nil
}

// FreeInode implements [Backend.FreeInode].
func (blkBackend *BlockBackend) FreeInode(ino uint64) error {
	if !blkBackend.inodeMap.IsSet(ino) {
		return ErrInodeNotAllocated
	}

	// Copy inode record
	inodeCopy := blkBackend.inodes[ino]

	// Update the inode bitmap by removing the freed inode
	blkBackend.inodeMap.Clear(ino)

	// Write the inode bitmap to the device
	err := blkBackend.device.WriteBlocks(uint64(blkBackend.layout.inodeBitmapStart), uint64(blkBackend.layout.inodeBitmapSize), blkBackend.inodeMap)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Update the inode table by clearing the freed inode record
	blkBackend.inodes[ino] = Inode{}
	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err = blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize

	// Write the freed inode record to the device
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	blocksFreed := uint64(0)

	// Update the block bitmap for all blocks used by the freed inode (handle only direct pointers for now)
	// We don't need to zero out the blocks, just mark them as free in the bitmap
	for _, blockIndex := range inodeCopy.direct {
		if blockIndex == 0 {
			continue
		}
		blkBackend.blockMap.Clear(uint64(blockIndex))
		blocksFreed++
	}

	// Write the block bitmap to the device
	err = blkBackend.device.WriteBlocks(uint64(blkBackend.layout.blockBitmapStart), uint64(blkBackend.layout.blockBitmapSize), blkBackend.blockMap)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Update superblock counts
	blkBackend.superblock.freeInodes++
	blkBackend.superblock.freeBlocks += blocksFreed
	superBlockBytes := make([]byte, blkBackend.device.BlockSize())
	err = blkBackend.superblock.Encode(superBlockBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Write the superblock to the device
	err = blkBackend.device.WriteBlock(uint64(blkBackend.layout.superBlockStart), superBlockBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// Stat implements [Backend.Stat].
func (blkBackend *BlockBackend) Stat(ino uint64) (InodeInfo, error) {
	blkBackend.mu.RLock()
	defer blkBackend.mu.RUnlock()
	if !blkBackend.inodeMap.IsSet(ino) {
		return InodeInfo{}, ErrInodeNotAllocated
	}
	return InodeInfo{
		Mode:  os.FileMode(blkBackend.inodes[ino].mode),
		Uid:   blkBackend.inodes[ino].uid,
		Gid:   blkBackend.inodes[ino].gid,
		Size:  blkBackend.inodes[ino].size,
		Atime: time.Unix(0, blkBackend.inodes[ino].atime),
		Ctime: time.Unix(0, blkBackend.inodes[ino].ctime),
		Mtime: time.Unix(0, blkBackend.inodes[ino].mtime),
	}, nil
}

// SetMode implements [Backend.SetMode].
func (blkBackend *BlockBackend) SetMode(ino uint64, mode os.FileMode) error {
	if !blkBackend.inodeMap.IsSet(ino) {
		return ErrInodeNotAllocated
	}
	blkBackend.inodes[ino].mode = uint32(mode)

	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// SetOwner implements [Backend.SetOwner].
func (blkBackend *BlockBackend) SetOwner(ino uint64, uid, gid uint32) error {
	if !blkBackend.inodeMap.IsSet(ino) {
		return ErrInodeNotAllocated
	}
	blkBackend.inodes[ino].uid = uid
	blkBackend.inodes[ino].gid = gid

	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// SetTimes implements [Backend.SetTimes].
func (blkBackend *BlockBackend) SetTimes(ino uint64, ctime, atime, mtime time.Time) error {
	if !blkBackend.inodeMap.IsSet(ino) {
		return ErrInodeNotAllocated
	}
	blkBackend.inodes[ino].ctime = ctime.UnixNano()
	blkBackend.inodes[ino].atime = atime.UnixNano()
	blkBackend.inodes[ino].mtime = mtime.UnixNano()

	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// ReadAt implements [Backend.ReadAt].
func (blkBackend *BlockBackend) ReadAt(ino uint64, off uint64, dst []byte) (uint64, error) {
	if !blkBackend.inodeMap.IsSet(ino) {
		return 0, ErrInodeNotAllocated
	}
	if off >= blkBackend.inodes[ino].size {
		return 0, nil // reading beyond the end of the file returns EOF
	}
	if off+uint64(len(dst)) > blkBackend.inodes[ino].size {
		dst = dst[:blkBackend.inodes[ino].size-off] // truncate dst to the actual file size
	}

	// Find the block number and offset within the block (handle only direct pointers for now)
	blockIndex := off / blkBackend.device.BlockSize()
	blockOffset := off % blkBackend.device.BlockSize()

	if blockIndex >= uint64(len(blkBackend.inodes[ino].direct)) {
		return 0, ErrUnsupported
	}

	bytesRead := 0
	for bytesRead < len(dst) && blockIndex < uint64(len(blkBackend.inodes[ino].direct)) {
		currentBlock := uint64(blkBackend.inodes[ino].direct[blockIndex])
		n := int(blkBackend.device.BlockSize() - blockOffset)
		if n > len(dst)-bytesRead {
			n = len(dst) - bytesRead
		}

		err := blkBackend.device.ReadBlockAt(currentBlock, blockOffset, dst[bytesRead:bytesRead+n])
		if err != nil {
			return uint64(bytesRead), fmt.Errorf("%w: %v", ErrDeviceRead, err)
		}
		bytesRead += n
		blockIndex++
		blockOffset = 0 // reset offset for subsequent blocks
	}

	// Update inode access time
	blkBackend.mu.Lock() // Not very efficient but we'll keep it simple for now. Adding a block cache layer would help with this.
	defer blkBackend.mu.Unlock()
	blkBackend.inodes[ino].atime = time.Now().UnixNano()
	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize

	// Write the inode record to the device
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return uint64(bytesRead), nil
}

// WriteAt implements [Backend.WriteAt].
func (blkBackend *BlockBackend) WriteAt(ino uint64, off uint64, src []byte) (uint64, error) {
	if !blkBackend.inodeMap.IsSet(ino) {
		return 0, ErrInodeNotAllocated
	}
	prePendedBytes := 0
	if off > blkBackend.inodes[ino].size {
		// Prepend zeros to fill the gap
		prePendedBytes = int(off - blkBackend.inodes[ino].size)
		src = util.PrependZeros(src, prePendedBytes)
		off = blkBackend.inodes[ino].size
	}
	if off+uint64(len(src)) > uint64(len(blkBackend.inodes[ino].direct))*blkBackend.device.BlockSize() {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrFileSizeExceeded, "write exceeds maximum file size")
	}

	// Check if we have enough free blocks to accommodate the write
	if off+uint64(len(src)) > blkBackend.inodes[ino].size {
		newBytesRequired := off + uint64(len(src)) - blkBackend.inodes[ino].size
		newBlocksRequired := (newBytesRequired + blkBackend.device.BlockSize() - 1) / blkBackend.device.BlockSize()
		if newBlocksRequired > blkBackend.superblock.freeBlocks {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrNoFreeSpaceAvailable, "not enough free blocks available")
		}
	}

	// Find the block number and offset within the block (handle only direct pointers for now)
	blockIndex := off / blkBackend.device.BlockSize()
	blockOffset := off % blkBackend.device.BlockSize()
	blocksAllocated := uint64(0)

	bytesWritten := 0
	for bytesWritten < len(src) && blockIndex < uint64(len(blkBackend.inodes[ino].direct)) {
		currentBlock := uint64(blkBackend.inodes[ino].direct[blockIndex])
		n := int(blkBackend.device.BlockSize() - blockOffset)
		if n > len(src)-bytesWritten {
			n = len(src) - bytesWritten
		}

		// If we don't have a block allocated yet, allocate one
		if currentBlock == 0 {
			newBlock := util.FindFirst(blkBackend.blockMap, 0)
			if newBlock == -1 {
				return 0, ErrNoFreeSpaceAvailable
			}
			blkBackend.blockMap.Set(uint64(newBlock))
			blkBackend.inodes[ino].direct[blockIndex] = uint32(newBlock)
			blocksAllocated++
			currentBlock = uint64(newBlock)
		}

		err := blkBackend.device.WriteBlockAt(currentBlock, blockOffset, src[bytesWritten:bytesWritten+n])
		if err != nil {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
		}
		bytesWritten += n
		blockIndex++
		blockOffset = 0 // reset offset for subsequent blocks
	}

	if blocksAllocated > 0 {
		// Write the block bitmap to the device
		err := blkBackend.device.WriteBlocks(uint64(blkBackend.layout.blockBitmapStart), uint64(blkBackend.layout.blockBitmapSize), blkBackend.blockMap)
		if err != nil {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
		}

		// Update superblock block count
		blkBackend.superblock.freeBlocks -= blocksAllocated
		superBlockBytes := make([]byte, blkBackend.device.BlockSize())
		err = blkBackend.superblock.Encode(superBlockBytes)
		if err != nil {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
		}
		err = blkBackend.device.WriteBlock(uint64(blkBackend.layout.superBlockStart), superBlockBytes)
		if err != nil {
			return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
		}
	}

	// Update the inode size and times
	if blocksAllocated > 0 || off+uint64(bytesWritten) > blkBackend.inodes[ino].size {
		blkBackend.inodes[ino].size = off + uint64(bytesWritten)
	}
	blkBackend.inodes[ino].mtime = time.Now().UnixNano()
	blkBackend.inodes[ino].ctime = time.Now().UnixNano()

	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err := blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize

	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return 0, fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return uint64(bytesWritten - prePendedBytes), nil
}

// Truncate implements [Backend.Truncate].
func (blkBackend *BlockBackend) Truncate(ino uint64, size uint64) error {
	if !blkBackend.inodeMap.IsSet(ino) {
		return ErrInodeNotAllocated
	}

	oldSize := blkBackend.inodes[ino].size

	if size > constants.BlockSize*uint64(len(blkBackend.inodes[ino].direct)) {
		return ErrFileSizeExceeded
	}

	// If size is greater than current size, we need to allocate new blocks
	if size > oldSize {
		blockCount := (oldSize + constants.BlockSize - 1) / constants.BlockSize
		blocksNeeded := (size + constants.BlockSize - 1) / constants.BlockSize

		// Check if we have enough free blocks to allocate
		if blocksNeeded-blockCount > blkBackend.superblock.freeBlocks {
			return ErrNoFreeSpaceAvailable
		}

		for i := blockCount; i < blocksNeeded; i++ {
			blockIndex := util.FindFirst(blkBackend.blockMap, 0)
			if blockIndex == -1 {
				return ErrNoFreeSpaceAvailable
			}

			// Zero out the new block
			zeroBlock := make([]byte, blkBackend.device.BlockSize())
			err := blkBackend.device.WriteBlock(uint64(blockIndex), zeroBlock)
			if err != nil {
				return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
			}

			blkBackend.blockMap.Set(uint64(blockIndex))
			blkBackend.inodes[ino].direct[i] = uint32(blockIndex)
		}

		blkBackend.superblock.freeBlocks -= (blocksNeeded - blockCount)

	} else {
		// If size is less than current size, we need to free blocks
		blockCount := (oldSize + constants.BlockSize - 1) / constants.BlockSize
		blocksNeeded := (size + constants.BlockSize - 1) / constants.BlockSize
		blocksFreed := uint64(0)

		for i := blocksNeeded; i < blockCount; i++ {
			blockIndex := blkBackend.inodes[ino].direct[i]
			if blockIndex != 0 {
				// Zero out the block before freeing it
				zeroBlock := make([]byte, blkBackend.device.BlockSize())
				err := blkBackend.device.WriteBlock(uint64(blockIndex), zeroBlock)
				if err != nil {
					return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
				}

				blkBackend.blockMap.Clear(uint64(blockIndex))
				blkBackend.inodes[ino].direct[i] = 0
				blocksFreed++
			}
		}

		// If shrinking keeps a partial last block, zero its truncated tail so
		// future growth does not expose stale bytes.
		if size > 0 {
			blockOffset := size % constants.BlockSize
			if blockOffset != 0 {
				blockIndex := blkBackend.inodes[ino].direct[size/constants.BlockSize]
				if blockIndex != 0 {
					zeroedBytes := int(constants.BlockSize - blockOffset)
					if err := blkBackend.device.WriteBlockAt(uint64(blockIndex), blockOffset, make([]byte, zeroedBytes)); err != nil {
						return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
					}
				}
			}
		}

		blkBackend.superblock.freeBlocks += blocksFreed
	}

	// Update the inode size and times
	blkBackend.inodes[ino].size = size

	blkBackend.inodes[ino].mtime = time.Now().UnixNano()
	blkBackend.inodes[ino].ctime = time.Now().UnixNano()

	// Write the inode bitmap to the device
	err := blkBackend.device.WriteBlocks(uint64(blkBackend.layout.inodeBitmapStart), uint64(blkBackend.layout.inodeBitmapSize), blkBackend.inodeMap)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Update the inode table
	inoRecordBytes := make([]byte, constants.InodeRecordSize)
	err = blkBackend.inodes[ino].Encode(inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inoTableOffset := uint64(ino / constants.InodesPerBlock)
	inoRecordOffset := uint64(ino%constants.InodesPerBlock) * constants.InodeRecordSize

	// Write the inode record to the device
	err = blkBackend.device.WriteBlockAt(uint64(blkBackend.layout.inodeTableStart)+inoTableOffset, inoRecordOffset, inoRecordBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Write the block bitmap to the device
	err = blkBackend.device.WriteBlocks(uint64(blkBackend.layout.blockBitmapStart), uint64(blkBackend.layout.blockBitmapSize), blkBackend.blockMap)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	superBlockBytes := make([]byte, blkBackend.device.BlockSize())
	err = blkBackend.superblock.Encode(superBlockBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	// Write the superblock to the device
	err = blkBackend.device.WriteBlock(uint64(blkBackend.layout.superBlockStart), superBlockBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// Initializes the block device with a new filesystem layout,
// including superblock, bitmaps, and inode table.
func (blkBackend *BlockBackend) formatDevice(device BlockDevice, layout Layout) error {
	// Initialize superblock, bitmaps, inode table etc
	super := Superblock{
		magic:            constants.BlockMagic,
		version:          constants.Version,
		blockSize:        uint32(device.BlockSize()),
		totalBlocks:      layout.totalBlocks,
		freeBlocks:       layout.totalBlocks - uint64(layout.dataStart), // free blocks in the data region
		inodeCount:       uint32(constants.InodeCount),
		freeInodes:       uint32(constants.InodeCount) - 1,
		rootInode:        constants.RootInodeNumber, // root inode will be allocated later
		blockBitmapStart: layout.blockBitmapStart,
		inodeBitmapStart: layout.inodeBitmapStart,
		inodeTableStart:  layout.inodeTableStart,
		dataStart:        layout.dataStart,
	}
	blk := make([]byte, device.BlockSize())
	err := super.Encode(blk)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrEncode, err)
	}
	err = device.WriteBlock(uint64(layout.superBlockStart), blk)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	blockBitMap := NewBitmap(layout.totalBlocks) // 1 bit per block
	for i := uint64(0); i < uint64(layout.dataStart); i++ {
		blockBitMap.Set(i)
	}

	blockBitMapBytes := make([]byte, uint64(layout.blockBitmapSize)*device.BlockSize())
	err = blockBitMap.Encode(blockBitMapBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrEncode, err)
	}

	err = device.WriteBlocks(uint64(layout.blockBitmapStart), uint64(layout.blockBitmapSize), blockBitMapBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inodeBitMap := NewBitmap(uint64(constants.InodeCount)) // 1 bit per inode
	inodeBitMap.Set(0)                                     // reserve inode 0 (not used)

	inodeBitMapBytes := make([]byte, uint64(layout.inodeBitmapSize)*device.BlockSize())
	err = inodeBitMap.Encode(inodeBitMapBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrEncode, err)
	}

	err = device.WriteBlocks(uint64(layout.inodeBitmapStart), uint64(layout.inodeBitmapSize), inodeBitMapBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	inodeTableBytes := make([]byte, uint64(layout.inodeTableSize)*device.BlockSize())
	err = device.WriteBlocks(uint64(layout.inodeTableStart), uint64(layout.inodeTableSize), inodeTableBytes)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceWrite, err)
	}

	return nil
}

// Reads the superblock, bitmaps, and inode table from the block device and
// initializes the BlockBackend's internal structures.
func (blkBackend *BlockBackend) openDevice(device BlockDevice) error {
	// Read superblock, bitmaps, inode table etc
	blk := make([]byte, device.BlockSize())
	err := device.ReadBlock(uint64(0), blk)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}
	super := Superblock{}
	err = super.Decode(blk)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}

	// Check magic number and version
	if super.magic != constants.BlockMagic {
		return fmt.Errorf("[storage.BlockBackend] %w: invalid magic number", ErrInvalidVal)
	}
	if super.version != constants.Version {
		return fmt.Errorf("[storage.BlockBackend] %w: unsupported version", ErrInvalidVal)
	}

	blockBitmapSize := uint64(super.inodeBitmapStart - super.blockBitmapStart)
	blks := make([]byte, blockBitmapSize*device.BlockSize())
	err = device.ReadBlocks(uint64(super.blockBitmapStart), blockBitmapSize, blks)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}
	blockMap := NewBitmap(super.totalBlocks) // 1 bit per block
	err = blockMap.Decode(blks)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}

	inodeBitmapSize := uint64(super.inodeTableStart - super.inodeBitmapStart)
	blks = make([]byte, inodeBitmapSize*device.BlockSize())
	err = device.ReadBlocks(uint64(super.inodeBitmapStart), inodeBitmapSize, blks)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}
	inodeMap := NewBitmap(uint64(super.inodeCount)) // 1 bit per inode
	err = inodeMap.Decode(blks)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}

	inodeTableSize := uint64(super.dataStart - super.inodeTableStart)
	blks = make([]byte, inodeTableSize*device.BlockSize())
	err = device.ReadBlocks(uint64(super.inodeTableStart), inodeTableSize, blks)
	if err != nil {
		return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
	}

	inodes := make([]Inode, super.inodeCount)
	k := 0
	for i := uint64(0); i < uint64(len(blks)); i += device.BlockSize() {
		blk := blks[i : i+device.BlockSize()]
		inodesPerBlock := device.BlockSize() / constants.InodeRecordSize
		for j := uint64(0); j < inodesPerBlock-1; j += constants.InodeRecordSize {
			if k >= len(inodes) {
				break
			}
			inode := Inode{}
			err = inode.Decode(blk[j : j+constants.InodeRecordSize])
			if err != nil {
				return fmt.Errorf("[storage.BlockBackend] %w: %v", ErrDeviceRead, err)
			}
			inodes[k] = inode
			k++
		}

	}

	layout := Layout{
		totalBlocks:      super.totalBlocks,
		inodeCount:       super.inodeCount,
		superBlockStart:  constants.SuperblockStart,
		blockBitmapStart: constants.BlockBitmapStart,
		blockBitmapSize:  uint32(blockBitmapSize),
		inodeBitmapStart: super.inodeBitmapStart,
		inodeBitmapSize:  uint32(inodeBitmapSize),
		inodeTableStart:  super.inodeTableStart,
		inodeTableSize:   uint32(inodeTableSize),
		dataStart:        super.dataStart,
	}

	blkBackend.layout = layout
	blkBackend.superblock = super
	blkBackend.blockMap = blockMap
	blkBackend.inodeMap = inodeMap
	blkBackend.inodes = inodes

	return nil

}

// Flush implements [Backend.Flush].
func (blkBackend *BlockBackend) Flush() error {
	return nil
}

// Close implements [Backend.Close].
func (blkBackend *BlockBackend) Close() error {
	if blkBackend.device != nil {
		err := blkBackend.Flush()
		if err != nil {
			return err
		}
		return blkBackend.device.Close()
	}
	return nil
}
