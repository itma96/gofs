// MILESTONE 0: a single hard-coded file named "hello" living at the root of
// the mount. The point of this milestone is to learn the *mount lifecycle*
// and the handful of operations the kernel calls — not storage.
//
// Everything is intentionally in one file. There is no real logic to separate
// yet, so the layered architecture (core / storage / fuseadapter) waits until
// milestone 1, when write support gives us something worth abstracting.
//
// How FUSE works, in one breath: when a program runs `ls /mnt/gofs`, the
// kernel turns that into FUSE requests, hands them to this process over
// /dev/fuse, we answer them in Go, and the kernel relays our answers back to
// `ls`. We never touch a disk block — we just answer questions.
package main

import (
	"flag"
	"gofs/internal/core"
	"gofs/internal/fuseadapter"
	"log"
	"os"
	"os/signal"
	"syscall"

	"bazil.org/fuse"
	"bazil.org/fuse/fs"
)

func main() {
	log.SetFlags(0)
	flag.Parse()

	mountpoint := flag.Arg(0)
	if mountpoint == "" {
		log.Fatalf("usage: %s <mountpoint>\n  e.g. %s /tmp/gofs", os.Args[0], os.Args[0])
	}

	// Ask the kernel to create a FUSE mount at `mountpoint`.
	conn, err := fuse.Mount(
		mountpoint,
		fuse.FSName("gofs"), // appears in `mount` / `df` output
		fuse.Subtype("gofs"),
		// fuse.ReadOnly(),
	)
	if err != nil {
		log.Fatalf("mount %s: %v", mountpoint, err)
	}
	defer conn.Close()

	// Unmount cleanly on Ctrl-C or `kill`.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sig
		log.Println("\nbye!")
		if err := fuse.Unmount(mountpoint); err != nil {
			log.Printf("unmount failed: %v", err)
		}
	}()

	log.Printf("gofs mounted at %s", mountpoint)
	log.Printf("press Ctrl-C to unmount")

	// initialize filesystem
	filesystem := core.NewFS()

	// create fuse adapter
	adapter := fuseadapter.NewAdapter(filesystem)

	// Serve FUSE requests until the filesystem is unmounted. Blocks.
	if err := fs.Serve(conn, adapter); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
