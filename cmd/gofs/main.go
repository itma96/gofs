package main

import (
	"flag"
	"fmt"
	"gofs/internal/constants"
	"gofs/internal/core"
	"gofs/internal/fuseadapter"
	"gofs/internal/logging"
	"gofs/internal/storage"
	"log"
	"os"
	"os/signal"
	"syscall"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
)

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		logging.Error.Printf("%v", err)
		os.Exit(1)
	}
}

func run() error {

	mountpoint := flag.String("mountpoint", "", "path to the FUSE mount point")
	backendType := flag.String("backend", "", "storage backend: mem or block")
	deviceType := flag.String("device", "", "device type: file, loop, disk, ram (for block backend)")
	devicePath := flag.String("path", "", "path to the device file (for file/loop/disk devices)")
	format := flag.Bool("format", false, "format the block device (for block backend)")
	blocks := flag.Int("blocks", 32768, "number of blocks (for block backend, only if format)")
	logFile := flag.String("logfile", constants.LogFilePath, "path to the log file (default: gofs.log)")
	flag.Parse()

	if *mountpoint == "" || *backendType == "" {
		return fmt.Errorf("usage: %s --mountpoint <path> --backend mem|block", os.Args[0])
	}

	logging.Info.Printf("---- Starting gofs ----")
	logging.Info.Printf("\tMountpoint: %s", *mountpoint)
	logging.Info.Printf("\tBackend: %s", *backendType)
	logging.Info.Printf("\tDevice: %s", *deviceType)
	logging.Info.Printf("\tDevice Path: %s", *devicePath)
	logging.Info.Printf("\tFormat: %v", *format)
	logging.Info.Printf("\tBlocks: %d", *blocks)
	logging.Info.Printf("\tLog File: %s", *logFile)

	// Initialize logging
	if err := logging.InitLoggers(*logFile); err != nil {
		return fmt.Errorf("Initialize loggers failed: %w", err)
	}

	if *backendType == "block" && *deviceType == "" {
		*deviceType = "file" // default to file-backed block device if not specified
	}

	// Initialize block device
	logging.Info.Printf("Initializing block device: type=%s, path=%s, blocks=%d", *deviceType, *devicePath, *blocks)
	var device storage.BlockDevice = nil
	if *backendType == "block" {
		switch *deviceType {
		case "file":
			device, err := storage.NewFileBlockDevice(*devicePath, uint64(*blocks))
			if err != nil {
				return fmt.Errorf("Initialize file block device failed: %w", err)
			}
			defer device.Close()
		case "loop":
			device, err := storage.NewLoopBlockDevice(*devicePath, uint64(*blocks))
			if err != nil {
				return fmt.Errorf("Initialize loop block device failed: %w", err)
			}
			defer device.Close()
		case "disk":
			device, err := storage.NewDiskBlockDevice(*devicePath)
			if err != nil {
				return fmt.Errorf("Initialize disk block device failed: %w", err)
			}
			defer device.Close()
		case "ram":
			device, err := storage.NewRAMBlockDevice(uint64(*blocks))
			if err != nil {
				return fmt.Errorf("Initialize RAM block device failed: %w", err)
			}
			defer device.Close()
		default:
			logging.Error.Printf("Unknown device type: %s", *deviceType)
			return fmt.Errorf("Unknown device type %s", *deviceType)
		}
	}

	// Initialize backend
	logging.Info.Printf("Initializing backend: type=%s", *backendType)
	var backend storage.Backend
	var err error
	switch *backendType {
	case "mem":
		logging.Info.Printf("Initializing in-memory backend")
		backend, err = storage.NewMemBackend()
	case "block":
		logging.Info.Printf("Initializing block backend: format=%v", *format)
		backend, err = storage.NewBlkBackend(device, *format)
	default:
		logging.Error.Printf("Unknown backend type: %s", *backendType)
		return fmt.Errorf("Unknown backend type %s", *backendType)
	}
	if err != nil {
		logging.Error.Printf("Initialize backend failed: %v", err)
		return fmt.Errorf("Initialize backend failed: %w", err)
	}

	// Initialize filesystem
	logging.Info.Printf("Initializing filesystem")
	filesystem, err := core.NewFS(backend)
	if err != nil {
		logging.Error.Printf("Initialize filesystem failed: %v", err)
		return fmt.Errorf("Initialize filesystem failed: %w", err)
	}

	logging.Info.Printf("Opening filesystem")
	err = filesystem.Open() // Open the filesystem (load root inode, etc.)
	if err != nil {
		logging.Error.Printf("Open filesystem failed: %v", err)
		return fmt.Errorf("Open filesystem failed: %w", err)
	}
	defer filesystem.Close()

	// Create FUSE adapter
	logging.Info.Printf("Initializing FUSE adapter")
	adapter, err := fuseadapter.NewAdapter(filesystem)
	if err != nil {
		logging.Error.Printf("Initialize adapter failed: %v", err)
		return fmt.Errorf("Initialize adapter failed: %w", err)
	}

	// Ask the kernel to create a FUSE mount at `mountpoint`.
	logging.Info.Printf("Mounting FUSE filesystem at %s", *mountpoint)
	conn, err := fuse.Mount(
		*mountpoint,
		fuse.FSName("gofs"), // appears in `mount` / `df` output
		fuse.Subtype("gofs"),
		// fuse.ReadOnly(),
	)
	if err != nil {
		logging.Error.Printf("Mount %s failed: %v", *mountpoint, err)
		return fmt.Errorf("Mount %s failed: %w", *mountpoint, err)
	}
	defer conn.Close()

	// Unmount cleanly on Ctrl-C or `kill`.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		logging.Info.Printf("Received signal, unmounting %s", *mountpoint)
		if err := fuse.Unmount(*mountpoint); err != nil {
			logging.Error.Printf("Unmount %s failed: %v", *mountpoint, err)
		}
		logging.Info.Printf("Bye!")
	}()

	logging.Info.Printf("Gofs mounted at %s", *mountpoint)
	logging.Info.Printf("Press Ctrl-C to unmount...")

	// Serve FUSE requests until the filesystem is unmounted. Blocks.
	if err := fs.Serve(conn, adapter); err != nil {
		logging.Debug.Printf("Serve failed: %v", err)
		return fmt.Errorf("Serve failed: %w", err)
	}

	return nil
}
