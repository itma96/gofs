package fuseadapter_test

// Run with:
//   go test ./internal/fuseadapter/
//   go test -v -race ./internal/fuseadapter/

import (
	"context"
	"os"
	"syscall"
	"testing"

	"gofs/internal/fuseadapter"

	fuse "bazil.org/fuse"
	fs "bazil.org/fuse/fs"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func setup(t *testing.T) (*fuseadapter.Adapter, fs.Node) {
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

// ---------------------------------------------------------------------------

func TestAdapter_Root_Attr(t *testing.T) {
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
	_, root := setup(t)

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
		wantType, _ := expected[entry.Name]
		if !ok {
			t.Errorf("ReadDirAll: unexpected entry name %q", entry.Name)
			continue
		}
		if entry.Type != wantType {
			t.Errorf("ReadDirAll: for entry %q got type %v, want %v", entry.Name, entry.Type, wantType)
		}
	}
}
