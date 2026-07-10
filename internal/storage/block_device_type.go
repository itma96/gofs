package storage

// ---------------------------------------------------------------------------
// This file contains the BlockDeviceType definition, which represents the type of a block device.
// Currently supported types are: file, loop, disk, and ram. This type is used to identify the
// specific implementation of a block device in the [BlockDeviceImpl] struct.
// ---------------------------------------------------------------------------

type BlockDeviceType int

const (
	BlockDeviceTypeFile BlockDeviceType = iota
	BlockDeviceTypeLoop
	BlockDeviceTypeDisk
	BlockDeviceTypeRAM
)

func (b BlockDeviceType) String() string {
	switch b {
	case BlockDeviceTypeFile:
		return "file"
	case BlockDeviceTypeLoop:
		return "loop"
	case BlockDeviceTypeDisk:
		return "disk"
	case BlockDeviceTypeRAM:
		return "ram"
	default:
		return "unknown"
	}
}
