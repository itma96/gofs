package main

import (
	"flag"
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

	mountpoint := flag.String("mountpoint", "", "path to the FUSE mount point")
	backendType := flag.String("backend", "", "storage backend: mem or block")
	logFile := flag.String("logfile", "", "path to the log file")
	flag.Parse()

	if *mountpoint == "" || *backendType == "" {
		log.Fatalf("usage: %s --mountpoint <path> --backend mem|block", os.Args[0])
	}

	// initialize logging
	if err := logging.InitLoggers(*logFile); err != nil {
		log.Fatalf("initialize loggers failed: %v", err)
	}

	// initialize backend
	var backend storage.Backend
	switch *backendType {
	case "mem":
		backend = storage.NewMemBackend()
	case "block":
		//todo
	default:
		log.Fatalf("unknown backend type %s", *backendType)
	}

	// initialize filesystem
	filesystem, err := core.NewFS(backend)
	if err != nil {
		log.Fatalf("initialize filesystem failed: %v", err)
	}

	// create fuse adapter
	adapter, err := fuseadapter.NewAdapter(filesystem)
	if err != nil {
		log.Fatalf("initialize adapter failed: %v", err)
	}

	// Ask the kernel to create a FUSE mount at `mountpoint`.
	conn, err := fuse.Mount(
		*mountpoint,
		fuse.FSName("gofs"), // appears in `mount` / `df` output
		fuse.Subtype("gofs"),
		// fuse.ReadOnly(),
	)
	if err != nil {
		log.Fatalf("mount %s: %v", *mountpoint, err)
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
		log.Fatalf("serve: %v", err)
	}
}
