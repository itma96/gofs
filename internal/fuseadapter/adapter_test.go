package fuseadapter_test

// Run with:
//   go test ./internal/fuseadapter/ -run TestAdapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"

	"gofs/internal/core"
	"gofs/internal/fuseadapter"

	fuse "bazil.org/fuse"
	fs "bazil.org/fuse/fs"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func setupAdapter(t *testing.T) (*fuseadapter.Adapter, fs.Node) {
	t.Helper()
	a, err := fuseadapter.NewAdapter(nil)
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}
	root, err := a.Root()
	if err != nil {
		t.Fatalf("Adapter.Root() unexpected error: %v", err)
	}
	return a, root
}

func createFile(t *testing.T, dir fs.Node, name string) (fs.Node, fs.Handle) {
	t.Helper()
	creater, ok := dir.(fs.NodeCreater)
	if !ok {
		t.Fatal("node does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  name,
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenReadWrite,
	}
	node, handle, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create(%q): %v", name, err)
	}
	return node, handle
}

func createDir(t *testing.T, dir fs.Node, name string) fs.Node {
	t.Helper()
	creater, ok := dir.(fs.NodeCreater)
	if !ok {
		t.Fatal("node does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  name,
		Mode:  os.ModeDir | 0o755,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	node, _, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create(%q): %v", name, err)
	}
	return node
}

func writeString(t *testing.T, handle fs.Handle, off int64, s string) {
	t.Helper()
	writer, ok := handle.(fs.HandleWriter)
	if !ok {
		t.Fatalf("handle of type %T does not implement fs.HandleWriter", handle)
	}
	resp := &fuse.WriteResponse{}
	if err := writer.Write(context.Background(), &fuse.WriteRequest{Offset: off, Data: []byte(s)}, resp); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if resp.Size != len(s) {
		t.Fatalf("Write acknowledged %d bytes, want %d", resp.Size, len(s))
	}
}

// ---------------------------------------------------------------------------

func TestAdapter_Root_Attr(t *testing.T) {
	_, root := setupAdapter(t)

	var a fuse.Attr
	if err := root.Attr(context.Background(), &a); err != nil {
		t.Fatalf("Attr() unexpected error: %v", err)
	}

	if a.Inode != 1 {
		t.Errorf("Attr.Inode: got %d, want 1", a.Inode)
	}
	if !a.Mode.IsDir() {
		t.Errorf("Attr.Mode: got %v, want a directory", a.Mode)
	}
	if a.Mode.Perm() != os.FileMode(0o755) {
		t.Errorf("Attr.Mode.Perm(): got %04o, want 0o755", a.Mode.Perm())
	}
	if a.Size == 0 {
		t.Errorf("Attr.Size: got %d, want non-zero directory size", a.Size)
	}
	if a.Blocks == 0 {
		t.Errorf("Attr.Blocks: got %d, want non-zero directory blocks", a.Blocks)
	}
}

func TestAdapter_Lookup_Found(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	node, err := lookuper.Lookup(context.Background(), "new.txt")
	if err != nil {
		t.Fatalf("Lookup(%q) unexpected error: %v", "new.txt", err)
	}
	if node == nil {
		t.Fatal("Lookup returned nil node without error")
	}
}

func TestAdapter_Lookup_NotFound(t *testing.T) {
	_, root := setupAdapter(t)

	lookuper := root.(fs.NodeStringLookuper)

	_, err := lookuper.Lookup(context.Background(), "doesnotexist")
	if err == nil {
		t.Fatal("Lookup of missing name: expected error, got nil")
	}

	if err != syscall.ENOENT {
		t.Errorf("Lookup of missing name: got %v, want ENOENT", err)
	}
}

func TestAdapter_Create_File(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}

	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	file, handle, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if file == nil {
		t.Fatal("Create returned nil node without error")
	}

	attr := &fuse.Attr{}
	if err := file.Attr(context.Background(), attr); err != nil {
		t.Fatalf("Attr() unexpected error: %v", err)
	}
	if !attr.Mode.IsRegular() {
		t.Errorf("Create: got mode %v, want a regular file", attr.Mode)
	}
	if req.Mode != attr.Mode {
		t.Errorf("Create: got mode %04o, want %04o", attr.Mode, req.Mode)
	}
	if handle == nil {
		t.Fatal("Create returned nil handle without error")
	}
	fileHandle, ok := handle.(fuseadapter.FileHandle)
	if !ok {
		t.Fatalf("Create: got handle of type %T, want *FileHandle", handle)
	}
	if fileHandle.Flags != req.Flags {
		t.Errorf("Create: got flags %v, want %v", fileHandle.Flags, req.Flags)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	found, err := lookuper.Lookup(context.Background(), "new.txt")
	if err != nil {
		t.Fatalf("Lookup(%q) unexpected error: %v", "new.txt", err)
	}
	if found == nil {
		t.Fatal("Lookup returned nil node without error")
	}
	if found != file {
		t.Error("Lookup returned a different node than Create")
	}
	if !ok {
		t.Fatalf("Create: got node of type %T, want *core.Node", file)
	}
}

func TestAdapter_Create_Dir(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}

	req := &fuse.CreateRequest{
		Name:  "newdir",
		Mode:  0o755 | os.ModeDir,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	dir, handle, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create: unexpected error: %v", err)
	}
	if dir == nil {
		t.Fatal("Create: returned nil node without error")
	}

	attr := &fuse.Attr{}
	if err := dir.Attr(context.Background(), attr); err != nil {
		t.Fatalf("Attr() unexpected error: %v", err)
	}
	if !attr.Mode.IsDir() {
		t.Errorf("Create: got mode %v, want a directory", attr.Mode)
	}
	if req.Mode != attr.Mode {
		t.Errorf("Create: got mode %04o, want %04o", attr.Mode, req.Mode)
	}
	if handle == nil {
		t.Fatal("Create returned nil handle without error")
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	found, err := lookuper.Lookup(context.Background(), "newdir")
	if err != nil {
		t.Fatalf("Lookup(%q) unexpected error: %v", "newdir", err)
	}
	if found == nil {
		t.Fatal("Lookup returned nil node without error")
	}
	if found != dir {
		t.Error("Lookup returned a different node than Create")
	}
	if !ok {
		t.Fatalf("Create: got node of type %T, want *core.Node", dir)
	}
}

func TestAdapter_Create_FileAlreadyExists(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}

	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	if _, _, err := creater.Create(context.Background(), req, nil); err == nil {
		t.Fatal("Create() expected error, got nil")
	} else if err != syscall.EEXIST {
		t.Errorf("Create(): got %v, want EEXIST", err)
	}
}

func TestAdapter_Remove(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	remover, ok := root.(fs.NodeRemover)
	if !ok {
		t.Fatal("root does not implement fs.NodeRemover")
	}

	err := remover.Remove(context.Background(), &fuse.RemoveRequest{Name: "new.txt"})
	if err != nil {
		t.Fatalf("Remove() unexpected error: %v", err)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	_, err = lookuper.Lookup(context.Background(), "new.txt")
	if err == nil {
		t.Fatal("Lookup of removed name: expected error, got nil")
	}
	if err != syscall.ENOENT {
		t.Errorf("Lookup of removed name: got %v, want ENOENT", err)
	}
}

func TestAdapter_Rename(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	dirReq := &fuse.CreateRequest{
		Name:  "subdir",
		Mode:  0o755 | os.ModeDir,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	subdir, _, err := creater.Create(context.Background(), dirReq, nil)
	if err != nil {
		t.Fatalf("Create() for subdir unexpected error: %v", err)
	}

	renamer, ok := root.(fs.NodeRenamer)
	if !ok {
		t.Fatal("root does not implement fs.NodeRenamer")
	}

	err = renamer.Rename(context.Background(), &fuse.RenameRequest{OldName: "new.txt", NewName: "new.txt"}, subdir)
	if err != nil {
		t.Fatalf("Rename() unexpected error: %v", err)
	}

	lookuper, ok := subdir.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("subdir does not implement fs.NodeStringLookuper")
	}

	_, err = lookuper.Lookup(context.Background(), "new.txt")
	if err != nil {
		t.Fatalf("Lookup of renamed file in new dir unexpected error: %v", err)
	}
}

func TestAdapter_Rename_SameDir(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	renamer, ok := root.(fs.NodeRenamer)
	if !ok {
		t.Fatal("root does not implement fs.NodeRenamer")
	}

	err := renamer.Rename(context.Background(), &fuse.RenameRequest{OldName: "new.txt", NewName: "renamed.txt"}, root)
	if err != nil {
		t.Fatalf("Rename() unexpected error: %v", err)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	_, err = lookuper.Lookup(context.Background(), "new.txt")
	if err == nil {
		t.Fatal("Lookup of old name after rename: expected error, got nil")
	}
	if err != syscall.ENOENT {
		t.Errorf("Lookup of old name after rename: got %v, want ENOENT", err)
	}

	new, err := lookuper.Lookup(context.Background(), "renamed.txt")
	if err != nil {
		t.Fatalf("Lookup of new name after rename unexpected error: %v", err)
	}
	if new == nil {
		t.Fatal("Lookup of new name after rename returned nil node without error")
	}
}

func TestAdapter_Mkdir(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req := &fuse.CreateRequest{
		Name:  "subdir",
		Mode:  0o755 | os.ModeDir,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	dir, _, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if dir == nil {
		t.Fatal("Create returned nil node without error")
	}

	attr := &fuse.Attr{}
	if err := dir.Attr(context.Background(), attr); err != nil {
		t.Fatalf("Attr() unexpected error: %v", err)
	}
	if !attr.Mode.IsDir() {
		t.Errorf("Create: got mode %v, want a directory", attr.Mode)
	}
	if req.Mode != attr.Mode {
		t.Errorf("Create: got mode %04o, want %04o", attr.Mode, req.Mode)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	found, err := lookuper.Lookup(context.Background(), "subdir")
	if err != nil {
		t.Fatalf("Lookup(%q) unexpected error: %v", "subdir", err)
	}
	if found == nil {
		t.Fatal("Lookup returned nil node without error")
	}
	if found != dir {
		t.Error("Lookup returned a different node than Create")
	}
	if !ok {
		t.Fatalf("Create: got node of type %T, want *core.Node", dir)
	}
}

func TestAdapter_OpenDir(t *testing.T) {
	_, root := setupAdapter(t)

	opener, ok := root.(fs.NodeOpener)
	if !ok {
		t.Fatal("root does not implement fs.NodeOpener")
	}

	req := &fuse.OpenRequest{
		Dir:   true,
		Flags: fuse.OpenDirectory | fuse.OpenWriteOnly,
	}
	handle, err := opener.Open(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	if handle == nil {
		t.Fatal("Open returned nil handle without error")
	}
	dirHandle, ok := handle.(fuseadapter.DirHandle)
	if !ok {
		t.Fatalf("Open: got handle of type %T, want fuseadapter.FileHandle", dirHandle)
	}
}

func TestAdapter_OpenFile(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}

	createReq := &fuse.CreateRequest{
		Name:  "new.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), createReq, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	lookuper, ok := root.(fs.NodeStringLookuper)
	if !ok {
		t.Fatal("root does not implement fs.NodeStringLookuper")
	}

	node, err := lookuper.Lookup(context.Background(), "new.txt")
	if err != nil {
		t.Fatalf("Lookup(%q) unexpected error: %v", "new.txt", err)
	}

	opener, ok := node.(fs.NodeOpener)
	if !ok {
		t.Fatal("file node does not implement fs.NodeOpener")
	}

	req := &fuse.OpenRequest{
		Dir:   false,
		Flags: fuse.OpenReadOnly,
	}
	handle, err := opener.Open(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	if handle == nil {
		t.Fatal("Open returned nil handle without error")
	}

	fileHandle, ok := handle.(fuseadapter.FileHandle)
	if !ok {
		t.Fatalf("Open: got handle of type %T, want fuseadapter.FileHandle", handle)
	}
	if fileHandle.Flags != req.Flags {
		t.Errorf("Open: got flags %v, want %v", fileHandle.Flags, req.Flags)
	}
}

func TestAdapter_ReadDirAll(t *testing.T) {
	_, root := setupAdapter(t)

	creater, ok := root.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}

	req := &fuse.CreateRequest{
		Name:  "subdir",
		Mode:  0o755 | os.ModeDir,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	dir, handle, err := creater.Create(context.Background(), req, nil)
	if err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}
	if dir == nil {
		t.Fatal("Create returned nil node without error")
	}
	if handle == nil {
		t.Fatal("Create returned nil handle without error")
	}

	// Create some files in the directory

	creater, ok = dir.(fs.NodeCreater)
	if !ok {
		t.Fatal("root does not implement fs.NodeCreater")
	}
	req = &fuse.CreateRequest{
		Name:  "file1.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	req = &fuse.CreateRequest{
		Name:  "file2.txt",
		Mode:  0o644,
		Flags: fuse.OpenCreate | fuse.OpenWriteOnly,
	}
	if _, _, err := creater.Create(context.Background(), req, nil); err != nil {
		t.Fatalf("Create() unexpected error: %v", err)
	}

	dirHandle, ok := handle.(fuseadapter.DirHandle)
	if !ok {
		t.Fatal("root does not implement fs.HandleReadDirAller")
	}

	entries, err := dirHandle.ReadDirAll(context.Background())
	if err != nil {
		t.Fatalf("ReadDirAll() unexpected error: %v", err)
	}

	expected := map[string]fuse.DirentType{
		"file1.txt": fuse.DT_File,
		"file2.txt": fuse.DT_File,
	}
	if len(entries) != len(expected) {
		t.Fatalf("ReadDirAll: got %d entries, want %d", len(entries), len(expected))
	}
	for _, entry := range entries {
		wantType, ok := expected[entry.Name]
		if !ok {
			t.Errorf("ReadDirAll: unexpected entry name %q", entry.Name)
			continue
		}
		if entry.Type != wantType {
			t.Errorf("ReadDirAll: for entry %q got type %v, want %v", entry.Name, entry.Type, wantType)
		}
	}
}

func TestAdapter_ReadDirAll_Mixed(t *testing.T) {
	// A listing with both a file and a directory must map each entry to the
	// right dirent type.
	_, root := setupAdapter(t)
	createFile(t, root, "file.txt")
	createDir(t, root, "subdir")

	opener := root.(fs.NodeOpener)
	handle, err := opener.Open(context.Background(), &fuse.OpenRequest{Dir: true, Flags: fuse.OpenDirectory}, nil)
	if err != nil {
		t.Fatalf("Open() unexpected error: %v", err)
	}
	dirHandle, ok := handle.(fs.HandleReadDirAller)
	if !ok {
		t.Fatal("handle does not implement fs.HandleReadDirAller")
	}

	entries, err := dirHandle.ReadDirAll(context.Background())
	if err != nil {
		t.Fatalf("ReadDirAll() unexpected error: %v", err)
	}

	expected := map[string]fuse.DirentType{
		"file.txt": fuse.DT_File,
		"subdir":   fuse.DT_Dir,
	}
	if len(entries) != len(expected) {
		t.Fatalf("ReadDirAll: got %d entries, want %d", len(entries), len(expected))
	}
	for _, entry := range entries {
		wantType, ok := expected[entry.Name]
		if !ok {
			t.Errorf("ReadDirAll: unexpected entry name %q", entry.Name)
			continue
		}
		if entry.Type != wantType {
			t.Errorf("ReadDirAll: for entry %q got type %v, want %v", entry.Name, entry.Type, wantType)
		}
		if entry.Inode == 0 {
			t.Errorf("ReadDirAll: entry %q has inode 0", entry.Name)
		}
	}
}

func TestAdapter_Read(t *testing.T) {
	_, root := setupAdapter(t)
	_, handle := createFile(t, root, "r.txt")
	writeString(t, handle, 0, "hello world")

	reader, ok := handle.(fs.HandleReader)
	if !ok {
		t.Fatal("handle does not implement fs.HandleReader")
	}

	req := &fuse.ReadRequest{Offset: 0, Size: 5}
	resp := &fuse.ReadResponse{Data: make([]byte, 0, req.Size)}
	if err := reader.Read(context.Background(), req, resp); err != nil {
		t.Fatalf("Read() unexpected error: %v", err)
	}
	if got := string(resp.Data); got != "hello" {
		t.Errorf("Read(0, 5): got %q, want %q", got, "hello")
	}

	req = &fuse.ReadRequest{Offset: 6, Size: 5}
	resp = &fuse.ReadResponse{Data: make([]byte, 0, req.Size)}
	if err := reader.Read(context.Background(), req, resp); err != nil {
		t.Fatalf("Read() unexpected error: %v", err)
	}
	if got := string(resp.Data); got != "world" {
		t.Errorf("Read(6, 5): got %q, want %q", got, "world")
	}
}

func TestAdapter_Write(t *testing.T) {
	_, root := setupAdapter(t)
	_, handle := createFile(t, root, "w.txt")

	writeString(t, handle, 0, "hello world")

	readAller, ok := handle.(fs.HandleReadAller)
	if !ok {
		t.Fatal("handle does not implement fs.HandleReadAller")
	}
	data, err := readAller.ReadAll(context.Background())
	if err != nil {
		t.Fatalf("ReadAll() unexpected error: %v", err)
	}
	if !bytes.Equal(data, []byte("hello world")) {
		t.Errorf("after write: got %q, want %q", data, "hello world")
	}

	// Overwrite in the middle through the same path.
	writeString(t, handle, 6, "gofs!")
	data, err = readAller.ReadAll(context.Background())
	if err != nil {
		t.Fatalf("ReadAll() unexpected error: %v", err)
	}
	if !bytes.Equal(data, []byte("hello gofs!")) {
		t.Errorf("after overwrite: got %q, want %q", data, "hello gofs!")
	}
}

func TestAdapter_Getattr(t *testing.T) {
	_, root := setupAdapter(t)
	file, _ := createFile(t, root, "g.txt")

	getattrer, ok := file.(fs.NodeGetattrer)
	if !ok {
		t.Fatal("file does not implement fs.NodeGetattrer")
	}
	resp := &fuse.GetattrResponse{}
	if err := getattrer.Getattr(context.Background(), &fuse.GetattrRequest{}, resp); err != nil {
		t.Fatalf("Getattr() unexpected error: %v", err)
	}
	if resp.Attr.Inode == 0 {
		t.Error("Getattr: inode is 0")
	}
	if !resp.Attr.Mode.IsRegular() {
		t.Errorf("Getattr: got mode %v, want a regular file", resp.Attr.Mode)
	}

	rootGetattrer, ok := root.(fs.NodeGetattrer)
	if !ok {
		t.Fatal("root does not implement fs.NodeGetattrer")
	}
	resp = &fuse.GetattrResponse{}
	if err := rootGetattrer.Getattr(context.Background(), &fuse.GetattrRequest{}, resp); err != nil {
		t.Fatalf("Getattr(root) unexpected error: %v", err)
	}
	if !resp.Attr.Mode.IsDir() {
		t.Errorf("Getattr(root): got mode %v, want a directory", resp.Attr.Mode)
	}
}

func TestAdapter_Setattr_Size(t *testing.T) {
	_, root := setupAdapter(t)
	file, handle := createFile(t, root, "t.txt")
	writeString(t, handle, 0, "hello world")

	setattrer, ok := file.(fs.NodeSetattrer)
	if !ok {
		t.Fatal("file does not implement fs.NodeSetattrer")
	}
	resp := &fuse.SetattrResponse{}
	req := &fuse.SetattrRequest{Valid: fuse.SetattrSize, Size: 5}
	if err := setattrer.Setattr(context.Background(), req, resp); err != nil {
		t.Fatalf("Setattr(size) unexpected error: %v", err)
	}
	if resp.Attr.Size != 5 {
		t.Errorf("Setattr response size: got %d, want 5", resp.Attr.Size)
	}

	readAller := handle.(fs.HandleReadAller)
	data, err := readAller.ReadAll(context.Background())
	if err != nil {
		t.Fatalf("ReadAll() unexpected error: %v", err)
	}
	if !bytes.Equal(data, []byte("hello")) {
		t.Errorf("after truncate: got %q, want %q", data, "hello")
	}
}

func TestAdapter_Setattr_Mode(t *testing.T) {
	_, root := setupAdapter(t)
	file, _ := createFile(t, root, "m.txt")

	setattrer := file.(fs.NodeSetattrer)
	resp := &fuse.SetattrResponse{}
	req := &fuse.SetattrRequest{Valid: fuse.SetattrMode, Mode: 0o600}
	if err := setattrer.Setattr(context.Background(), req, resp); err != nil {
		t.Fatalf("Setattr(mode) unexpected error: %v", err)
	}
	if resp.Attr.Mode.Perm() != 0o600 {
		t.Errorf("Setattr response perm: got %04o, want 0600", resp.Attr.Mode.Perm())
	}
}

func TestAdapter_Setattr_Times(t *testing.T) {
	_, root := setupAdapter(t)
	file, _ := createFile(t, root, "times.txt")

	mtime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	atime := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)

	setattrer := file.(fs.NodeSetattrer)
	resp := &fuse.SetattrResponse{}
	req := &fuse.SetattrRequest{
		Valid: fuse.SetattrMtime | fuse.SetattrAtime,
		Mtime: mtime,
		Atime: atime,
	}
	if err := setattrer.Setattr(context.Background(), req, resp); err != nil {
		t.Fatalf("Setattr(times) unexpected error: %v", err)
	}
	if !resp.Attr.Mtime.Equal(mtime) {
		t.Errorf("Setattr response mtime: got %v, want %v", resp.Attr.Mtime, mtime)
	}
	if !resp.Attr.Atime.Equal(atime) {
		t.Errorf("Setattr response atime: got %v, want %v", resp.Attr.Atime, atime)
	}
}

func TestAdapter_Remove_Dir(t *testing.T) {
	_, root := setupAdapter(t)
	createDir(t, root, "victim")

	remover := root.(fs.NodeRemover)
	if err := remover.Remove(context.Background(), &fuse.RemoveRequest{Name: "victim", Dir: true}); err != nil {
		t.Fatalf("Remove(dir) unexpected error: %v", err)
	}

	lookuper := root.(fs.NodeStringLookuper)
	if _, err := lookuper.Lookup(context.Background(), "victim"); err != syscall.ENOENT {
		t.Errorf("Lookup of removed dir: got %v, want ENOENT", err)
	}
}

func TestAdapter_Remove_DirNotEmpty(t *testing.T) {
	_, root := setupAdapter(t)
	dir := createDir(t, root, "full")
	createFile(t, dir, "child.txt")

	remover := root.(fs.NodeRemover)
	err := remover.Remove(context.Background(), &fuse.RemoveRequest{Name: "full", Dir: true})
	if err != syscall.ENOTEMPTY {
		t.Errorf("Remove of non-empty dir: got %v, want ENOTEMPTY", err)
	}
}

func TestAdapter_Remove_NotFound(t *testing.T) {
	_, root := setupAdapter(t)

	remover := root.(fs.NodeRemover)
	if err := remover.Remove(context.Background(), &fuse.RemoveRequest{Name: "ghost", Dir: false}); err != syscall.ENOENT {
		t.Errorf("Remove of missing file: got %v, want ENOENT", err)
	}
	if err := remover.Remove(context.Background(), &fuse.RemoveRequest{Name: "ghost", Dir: true}); err != syscall.ENOENT {
		t.Errorf("Remove of missing dir: got %v, want ENOENT", err)
	}
}

func TestAdapter_Rename_SrcMissing(t *testing.T) {
	_, root := setupAdapter(t)

	renamer := root.(fs.NodeRenamer)
	err := renamer.Rename(context.Background(), &fuse.RenameRequest{OldName: "ghost", NewName: "x"}, root)
	if err != syscall.ENOENT {
		t.Errorf("Rename of missing source: got %v, want ENOENT", err)
	}
}

func TestAdapter_MapErr(t *testing.T) {
	// MapErr is the error boundary: every core sentinel must translate to
	// the POSIX errno the kernel expects, wrapped errors must still match,
	// and anything unknown degrades to EIO.
	cases := []struct {
		name string
		in   error
		want error
	}{
		{"nil", nil, nil},
		{"not found", core.ErrNotFound, syscall.ENOENT},
		{"not empty", core.ErrNotEmpty, syscall.ENOTEMPTY},
		{"not dir", core.ErrNotDir, syscall.ENOTDIR},
		{"is dir", core.ErrIsDir, syscall.EISDIR},
		{"exists", core.ErrExists, syscall.EEXIST},
		{"not file", core.ErrNotFile, syscall.EISDIR},
		{"no space", core.ErrNoSpace, syscall.ENOSPC},
		{"file too big", core.ErrFileTooBig, syscall.EFBIG},
		{"not supported", core.ErrNotSupported, syscall.ENOSYS},
		{"invalid op", core.ErrInvalidOp, syscall.EPERM},
		{"invalid val", core.ErrInvalidVal, syscall.EINVAL},
		{"read error", core.ErrRead, syscall.EIO},
		{"write error", core.ErrWrite, syscall.EIO},
		{"wrapped", fmt.Errorf("creating: %w", core.ErrExists), syscall.EEXIST},
		{"unknown", errors.New("mystery"), syscall.EIO},
	}
	for _, tc := range cases {
		if got := fuseadapter.MapErr(tc.in); got != tc.want {
			t.Errorf("MapErr(%s): got %v, want %v", tc.name, got, tc.want)
		}
	}
}
