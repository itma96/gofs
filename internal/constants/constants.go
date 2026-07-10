package constants

const Version = 1
const BlockSize = 4096                             // default block size (4 KB)
const BlockMagic = 0x676f6673                      // "gofs"
const SuperblockStart = 0                          // superblock starts at the beginning of the device
const SuperblockRecordSize = 64                    // 64 bytes per superblock record
const BlockBitmapStart = 1                         // block bitmap starts at block 1
const InodeCount = 32768                           // default number of inodes (32K)
const InodeRecordSize = 128                        // 128 bytes per inode record
const RootInodeNumber = 1                          // root inode number
const InodesPerBlock = BlockSize / InodeRecordSize // 32 inodes per block
const DirectPointers = 12                          // number of direct pointers in an inode
const DirDataSize = 8 * BlockSize                  // default size for directory (allow for up to 128 entries)
const DirEntrySize = 256                           // 256 bytes per directory entry

const LogFilePath = "gofs.log"
