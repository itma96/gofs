package storage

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
