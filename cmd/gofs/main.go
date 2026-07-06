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
		log.Printf("%v", err)
		os.Exit(1)
	}
}

func run() error {

	mountpoint := flag.String("mountpoint", "", "path to the FUSE mount point")
	backendType := flag.String("backend", "", "storage backend: mem or block")
	deviceType := flag.String("device", "", "device type: file, loop, disk, ram (for block backend)")
	devicePath := flag.String("path", "", "path to the device file (for file/loop/disk devices)")
	format := flag.Bool("format", false, "format the block device (for block backend)")
	blocks := flag.Int("blocks", 1024, "number of blocks (for block backend, only if format)")
	logFile := flag.String("logfile", constants.LogFilePath, "path to the log file (default: gofs.log)")
	flag.Parse()

	if *mountpoint == "" || *backendType == "" {
		return fmt.Errorf("usage: %s --mountpoint <path> --backend mem|block", os.Args[0])
	}

	// Initialize logging
	if err := logging.InitLoggers(*logFile); err != nil {
		return fmt.Errorf("initialize loggers failed: %w", err)
	}

	if *backendType == "block" && *deviceType == "" {
		*deviceType = "file" // default to file-backed block device if not specified
	}

	// Initialize block device
	var device storage.BlockDevice = nil
	if *backendType == "block" {
		switch *deviceType {
		case "file":
			device, err := storage.NewFileBlockDevice(*devicePath, uint64(*blocks))
			if err != nil {
				return fmt.Errorf("initialize file block device failed: %w", err)
			}
			defer device.Close()
		case "loop":
			device, err := storage.NewLoopBlockDevice(*devicePath, uint64(*blocks))
			if err != nil {
				return fmt.Errorf("initialize loop block device failed: %w", err)
			}
			defer device.Close()
		case "disk":
			device, err := storage.NewDiskBlockDevice(*devicePath)
			if err != nil {
				return fmt.Errorf("initialize disk block device failed: %w", err)
			}
			defer device.Close()
		case "ram":
			device, err := storage.NewRAMBlockDevice(uint64(*blocks))
			if err != nil {
				return fmt.Errorf("initialize RAM block device failed: %w", err)
			}
			defer device.Close()
		default:
			return fmt.Errorf("unknown device type %s", *deviceType)
		}
	}

	// Initialize backend
	var backend storage.Backend
	var err error
	switch *backendType {
	case "mem":
		backend, err = storage.NewMemBackend()
	case "block":
		backend, err = storage.NewBlkBackend(device, *format)
	default:
		return fmt.Errorf("unknown backend type %s", *backendType)
	}
	if err != nil {
		return fmt.Errorf("initialize backend failed: %w", err)
	}

	// Initialize filesystem
	filesystem, err := core.NewFS(backend)
	if err != nil {
		return fmt.Errorf("initialize filesystem failed: %w", err)
	}

	err = filesystem.Open() // Open the filesystem (load root inode, etc.)
	if err != nil {
		return fmt.Errorf("open filesystem failed: %w", err)
	}
	defer filesystem.Close()

	// Create FUSE adapter
	adapter, err := fuseadapter.NewAdapter(filesystem)
	if err != nil {
		return fmt.Errorf("initialize adapter failed: %w", err)
	}

	// Ask the kernel to create a FUSE mount at `mountpoint`.
	conn, err := fuse.Mount(
		*mountpoint,
		fuse.FSName("gofs"), // appears in `mount` / `df` output
		fuse.Subtype("gofs"),
		// fuse.ReadOnly(),
	)
	if err != nil {
		return fmt.Errorf("mount %s: %w", *mountpoint, err)
	}
	defer conn.Close()

	// Unmount cleanly on Ctrl-C or `kill`.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Println("\nbye!")
		if err := fuse.Unmount(*mountpoint); err != nil {
			log.Printf("unmount failed: %v", err)
		}
	}()

	log.Printf("gofs mounted at %s", *mountpoint)
	log.Printf("press Ctrl-C to unmount...")

	// Serve FUSE requests until the filesystem is unmounted. Blocks.
	if err := fs.Serve(conn, adapter); err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	return nil
}
