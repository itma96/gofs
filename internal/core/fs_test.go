package core_test

// Run with:
//   go test ./internal/core/
//   go test -v -race ./internal/core/

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"gofs/internal/core"
	"gofs/internal/storage"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func newTestFS(t *testing.T) *core.FS {
	t.Helper()
	backend, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}

	fs, err := core.NewFS(backend)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}

	err = fs.Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return fs
}

func setup(t *testing.T) *core.FS {
	t.Helper()
	fs := newTestFS(t)
	hello, err := fs.CreateFile(fs.Root(), "hello", 0o644)
	if err != nil {
		t.Fatalf("setup(): %v", err)
	}
	err = fs.WriteFile(hello, []byte("hello, world\n"))
	if err != nil {
		t.Fatalf("setup(): %v", err)
	}
	return fs
}

func mustAttrs(t *testing.T, fs *core.FS, node *core.Node) core.Attrs {
	t.Helper()
	attrs, err := fs.Attrs(node)
	if err != nil {
		t.Fatalf("Attrs: %v", err)
	}
	return attrs
}

func createFile(t *testing.T, fs *core.FS, dir *core.Node, name string, mode os.FileMode) *core.Node {
	t.Helper()
	n, err := fs.CreateFile(dir, name, mode)
	if err != nil {
		t.Fatalf("CreateFile(%q): %v", name, err)
	}
	return n
}

func createDir(t *testing.T, fs *core.FS, dir *core.Node, name string) *core.Node {
	t.Helper()
	n, err := fs.CreateDir(dir, name, os.ModeDir|0o755)
	if err != nil {
		t.Fatalf("CreateDir(%q): %v", name, err)
	}
	return n
}

// ---------------------------------------------------------------------------

func TestFS_NewFS_Root(t *testing.T) {
	fs := setup(t)

	root := fs.Root()
	if root == nil {
		t.Fatal("Root() returned nil")
	}

	attrs := mustAttrs(t, fs, root)

	if attrs.Inode != 1 {
		t.Errorf("root inode: got %d, want 1", attrs.Inode)
	}
	if !attrs.Mode.IsDir() {
		t.Errorf("root mode: got %v, want directory", attrs.Mode)
	}
	if attrs.Mode.Perm() != os.FileMode(0o755) {
		t.Errorf("root perm: got %04o, want 0o755", attrs.Mode.Perm())
	}

	entries, err := fs.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir(root): %v", err)
	}
	if entries == nil {
		t.Error("ReadDir returned nil slice; children map was not initialised")
	}
}

func TestFS_Attrs_File(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	file, err := fs.Lookup(root, "hello")
	if err != nil {
		t.Fatalf("Lookup(hello): %v", err)
	}

	attrs := mustAttrs(t, fs, file)

	want := uint64(len("hello, world\n"))
	if attrs.Size != want {
		t.Errorf("file size: got %d, want %d", attrs.Size, want)
	}
	if attrs.Mode.IsDir() {
		t.Errorf("file mode: got %v, want regular file", attrs.Mode)
	}
	if attrs.Inode == 0 {
		t.Error("file inode is 0")
	}
	if attrs.Inode == 1 {
		t.Error("file inode must not equal root inode (1)")
	}
}

func TestFS_Attrs_Size(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	f := createFile(t, fs, root, "f", 0o644)

	if attrs := mustAttrs(t, fs, f); attrs.Size != 0 {
		t.Errorf("new file size: got %d, want 0", attrs.Size)
	}

	if err := fs.WriteFile(f, []byte("hello")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if attrs := mustAttrs(t, fs, f); attrs.Size != 5 {
		t.Errorf("after write size: got %d, want 5", attrs.Size)
	}
}

func TestFS_Attrs_DirSize(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	dir := createDir(t, fs, root, "subdir")

	attrs := mustAttrs(t, fs, dir)
	if attrs.Size == 0 {
		t.Fatalf("directory size: got 0, want non-zero")
	}
	if attrs.Blocks == 0 {
		t.Fatalf("directory blocks: got 0, want non-zero")
	}
}

func TestFS_Lookup_Found(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	node, err := fs.Lookup(root, "hello")
	if err != nil {
		t.Fatalf("Lookup(hello): unexpected error: %v", err)
	}
	if node == nil {
		t.Fatal("Lookup returned nil node without error")
	}
}

func TestFS_Lookup_NotFound(t *testing.T) {
	fs := setup(t)

	_, err := fs.Lookup(fs.Root(), "doesnotexist")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Lookup missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_Lookup_NotDir(t *testing.T) {
	// Calling Lookup on a file node must return ErrNotDir, not panic.
	fs := setup(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.Lookup(fileNode, "anything")
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("Lookup on file: got %v, want ErrNotDir", err)
	}
}

func TestFS_Lookup_ReturnsSameResult(t *testing.T) {
	// Two Lookup calls for the same name must return the same *Node pointer.
	// The adapter relies on this for bazil NodeID deduplication.
	fs := setup(t)
	root := fs.Root()

	n1, _ := fs.Lookup(root, "hello")
	n2, _ := fs.Lookup(root, "hello")
	if n1 != n2 {
		t.Error("Lookup returned different pointers for the same node")
	}
}

func TestFS_ReadDir(t *testing.T) {
	fs := setup(t)

	entries, err := fs.ReadDir(fs.Root())
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ReadDir: got %d entries, want 1", len(entries))
	}
	if entries[0].Name != "hello" {
		t.Errorf("entry name: got %q, want %q", entries[0].Name, "hello")
	}
	if entries[0].Type == os.ModeDir {
		t.Error("hello should not be a directory")
	}
}

func TestFS_ReadDir_NotDir(t *testing.T) {
	fs := setup(t)
	file, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.ReadDir(file)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("ReadDir on file: got %v, want ErrNotDir", err)
	}
}

func TestFS_ReadFile(t *testing.T) {
	fs := setup(t)
	file, _ := fs.Lookup(fs.Root(), "hello")

	data, err := fs.ReadFile(file)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	want := []byte("hello, world\n")
	if !bytes.Equal(data, want) {
		t.Errorf("ReadFile: got %q, want %q", data, want)
	}
}

func TestFS_ReadFile_NotFile(t *testing.T) {
	fs := setup(t)

	_, err := fs.ReadFile(fs.Root())
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("ReadFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_ReadFileAt_Partial(t *testing.T) {
	fs := setup(t)
	file, _ := fs.Lookup(fs.Root(), "hello")

	dst := make([]byte, 5)
	n, err := fs.ReadFileAt(file, 0, dst)
	if err != nil {
		t.Fatalf("ReadFileAt: %v", err)
	}
	if n != 5 {
		t.Errorf("ReadFileAt: read %d bytes, want 5", n)
	}
	if !bytes.Equal(dst[:n], []byte("hello")) {
		t.Errorf("ReadFileAt: got %q, want %q", dst[:n], "hello")
	}
}

func TestFS_ReadFileAt_Offset(t *testing.T) {
	fs := setup(t)
	file, _ := fs.Lookup(fs.Root(), "hello")

	dst := make([]byte, 5)
	n, err := fs.ReadFileAt(file, 7, dst)
	if err != nil {
		t.Fatalf("ReadFileAt: %v", err)
	}
	// "hello, world\n" — offset 7 is 'w', 5 bytes = "world"
	if !bytes.Equal(dst[:n], []byte("world")) {
		t.Errorf("ReadFileAt: got %q, want %q", dst[:n], "world")
	}
}

func TestFS_ReadFileAt_EOF(t *testing.T) {
	// A read at or past EOF must return 0 bytes, not an error.
	fs := setup(t)
	file, _ := fs.Lookup(fs.Root(), "hello")
	size := uint64(len("hello, world\n"))

	dst := make([]byte, 10)
	n, err := fs.ReadFileAt(file, size, dst)
	if err != nil {
		t.Fatalf("ReadFileAt at EOF: %v", err)
	}
	if n != 0 {
		t.Errorf("ReadFileAt at EOF: read %d bytes, want 0", n)
	}
}

func TestFS_ReadFileAt_NotFile(t *testing.T) {
	fs := setup(t)
	dst := make([]byte, 10)

	_, err := fs.ReadFileAt(fs.Root(), 0, dst)
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("ReadFileAt on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_CreateFile(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	node, err := fs.CreateFile(root, "new.txt", 0o644)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}

	attrs := mustAttrs(t, fs, node)
	if attrs.Mode.Perm() != 0o644 {
		t.Errorf("mode: got %04o, want 0644", attrs.Mode.Perm())
	}
	if attrs.Inode == 0 {
		t.Error("inode is 0")
	}
	if attrs.Size != 0 {
		t.Errorf("new file size: got %d, want 0", attrs.Size)
	}

	// Must be findable via Lookup.
	found, err := fs.Lookup(root, "new.txt")
	if err != nil {
		t.Fatalf("Lookup after Create: %v", err)
	}
	if found != node {
		t.Error("Lookup returned a different pointer than CreateFile")
	}
}

func TestFS_CreateFile_Exists(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createFile(t, fs, root, "dup.txt", 0o644)

	_, err := fs.CreateFile(root, "dup.txt", 0o644)
	if !errors.Is(err, core.ErrExists) {
		t.Errorf("CreateFile duplicate: got %v, want ErrExists", err)
	}
}

func TestFS_CreateFile_NotDir(t *testing.T) {
	fs := setup(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.CreateFile(fileNode, "child.txt", 0o644)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("CreateFile in file: got %v, want ErrNotDir", err)
	}
}

func TestFS_CreateFile_DirMode(t *testing.T) {
	// Passing a mode with directory type bits must be rejected.
	fs := setup(t)

	_, err := fs.CreateFile(fs.Root(), "bad", os.ModeDir|0o644)
	if err == nil {
		t.Error("CreateFile with dir mode: expected error, got nil")
	}
}

func TestFS_CreateDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	node, err := fs.CreateDir(root, "subdir", os.ModeDir|0o755)
	if err != nil {
		t.Fatalf("CreateDir: %v", err)
	}

	attrs := mustAttrs(t, fs, node)
	if !attrs.Mode.IsDir() {
		t.Errorf("CreateDir: got mode %v, want directory", attrs.Mode)
	}

	found, err := fs.Lookup(root, "subdir")
	if err != nil {
		t.Fatalf("Lookup after CreateDir: %v", err)
	}
	if found != node {
		t.Error("Lookup returned different pointer than CreateDir")
	}
}

func TestFS_MkDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	node, err := fs.CreateDir(root, "subdir", os.ModeDir|0o755)
	if err != nil {
		t.Fatalf("CreateDir: %v", err)
	}

	attrs := mustAttrs(t, fs, node)
	if !attrs.Mode.IsDir() {
		t.Errorf("CreateDir: got mode %v, want directory", attrs.Mode)
	}

	found, err := fs.Lookup(root, "subdir")
	if err != nil {
		t.Fatalf("Lookup after CreateDir: %v", err)
	}
	if found != node {
		t.Error("Lookup returned different pointer than CreateDir")
	}
}

func TestFS_MkDir_Exists(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "dup")

	_, err := fs.CreateDir(root, "dup", os.ModeDir|0o755)
	if !errors.Is(err, core.ErrExists) {
		t.Errorf("CreateDir duplicate: got %v, want ErrExists", err)
	}
}

func TestFS_MkDir_NotDir(t *testing.T) {
	fs := setup(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.CreateDir(fileNode, "child", os.ModeDir|0o755)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("CreateDir in file: got %v, want ErrNotDir", err)
	}
}

func TestFS_WriteFile(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	before := mustAttrs(t, fs, f).Mtime
	time.Sleep(time.Millisecond) // ensure mtime changes

	if err := fs.WriteFile(f, []byte("hello")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("hello")) {
		t.Errorf("after WriteFile: got %q, want %q", data, "hello")
	}
	if !mustAttrs(t, fs, f).Mtime.After(before) {
		t.Error("WriteFile did not update mtime")
	}
}

func TestFS_WriteFile_NotFile(t *testing.T) {
	fs := setup(t)

	err := fs.WriteFile(fs.Root(), []byte("x"))
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("WriteFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_WriteFileAt_Append(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	fs.WriteFile(f, []byte("hello"))

	n, err := fs.WriteFileAt(f, 5, []byte(" world"))
	if err != nil {
		t.Fatalf("WriteFileAt: %v", err)
	}
	if n != 6 {
		t.Errorf("WriteFileAt: wrote %d, want 6", n)
	}

	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("hello world")) {
		t.Errorf("WriteFileAt: got %q, want %q", data, "hello world")
	}
}

func TestFS_WriteFileAt_NotFile(t *testing.T) {
	fs := setup(t)

	_, err := fs.WriteFileAt(fs.Root(), 0, []byte("x"))
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("WriteFileAt on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_TruncateFile_Shrink(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	fs.WriteFile(f, []byte("hello world"))

	if err := fs.TruncateFile(f, 5); err != nil {
		t.Fatalf("TruncateFile shrink: %v", err)
	}

	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("hello")) {
		t.Errorf("TruncateFile shrink: got %q, want %q", data, "hello")
	}
}

func TestFS_TruncateFile_Grow(t *testing.T) {
	// Growing a file must zero-fill the new space.
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	fs.WriteFile(f, []byte("hi"))

	if err := fs.TruncateFile(f, 5); err != nil {
		t.Fatalf("TruncateFile grow: %v", err)
	}

	data, _ := fs.ReadFile(f)
	if len(data) != 5 {
		t.Fatalf("TruncateFile grow: got len %d, want 5", len(data))
	}
	if data[0] != 'h' || data[1] != 'i' {
		t.Error("TruncateFile grow: existing data was not preserved")
	}
	for i := 2; i < 5; i++ {
		if data[i] != 0 {
			t.Errorf("TruncateFile grow: byte %d = %d, want 0", i, data[i])
		}
	}
}

func TestFS_TruncateFile_NotFile(t *testing.T) {
	fs := setup(t)

	err := fs.TruncateFile(fs.Root(), 0)
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("TruncateFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_SetMode(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	if err := fs.SetMode(f, 0o600); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	attrs := mustAttrs(t, fs, f)
	if perm := attrs.Mode.Perm(); perm != 0o600 {
		t.Errorf("SetMode: got %04o, want 0600", perm)
	}
}

func TestFS_SetMode_TypeChange(t *testing.T) {
	// Changing the type bits (file → dir or vice versa) must be rejected.
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	err := fs.SetMode(f, os.ModeDir|0o755)
	if err == nil {
		t.Error("SetMode type change: expected error, got nil")
	}
}

func TestFS_SetOwner(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	if err := fs.SetOwner(f, 1000, 1000); err != nil {
		t.Fatalf("SetOwner: %v", err)
	}
	attrs := mustAttrs(t, fs, f)
	if attrs.Uid != 1000 || attrs.Gid != 1000 {
		t.Errorf("SetOwner: got uid=%d gid=%d, want 1000/1000", attrs.Uid, attrs.Gid)
	}
}

func TestFS_SetMTime(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	ts := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	if err := fs.SetMTime(f, ts); err != nil {
		t.Fatalf("SetMTime: %v", err)
	}
	attrs := mustAttrs(t, fs, f)
	if !attrs.Mtime.Equal(ts) {
		t.Errorf("SetMTime: got %v, want %v", attrs.Mtime, ts)
	}
}

func TestFS_SetATime(t *testing.T) {
	fs := setup(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	ts := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)

	if err := fs.SetATime(f, ts); err != nil {
		t.Fatalf("SetATime: %v", err)
	}
	attrs := mustAttrs(t, fs, f)
	if !attrs.Atime.Equal(ts) {
		t.Errorf("SetATime: got %v, want %v", attrs.Atime, ts)
	}
}

func TestFS_RemoveFile(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	f := createFile(t, fs, root, "del.txt", 0o644)

	if err := fs.RemoveFile(root, "del.txt"); err != nil {
		t.Fatalf("RemoveFile: %v", err)
	}

	// Must no longer be findable.
	_, err := fs.Lookup(root, "del.txt")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after RemoveFile: Lookup got %v, want ErrNotFound", err)
	}

	if !f.IsDead() {
		t.Error("removed file was not marked dead")
	}
}

func TestFS_RemoveFile_NotFound(t *testing.T) {
	fs := setup(t)

	err := fs.RemoveFile(fs.Root(), "nosuchfile")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("RemoveFile missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_RemoveFile_IsDir(t *testing.T) {
	// RemoveFile must refuse to remove a directory entry.
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "subdir")

	err := fs.RemoveFile(root, "subdir")
	if err == nil {
		t.Error("RemoveFile on dir: expected error, got nil")
	}
}

func TestFS_RemoveDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "sub")

	if err := fs.RemoveDir(root, "sub"); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}

	_, err := fs.Lookup(root, "sub")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after RemoveDir: Lookup got %v, want ErrNotFound", err)
	}
}

func TestFS_RemoveDir_NotEmpty(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	sub := createDir(t, fs, root, "sub")
	createFile(t, fs, sub, "child.txt", 0o644)

	err := fs.RemoveDir(root, "sub")
	if !errors.Is(err, core.ErrNotEmpty) {
		t.Errorf("RemoveDir non-empty: got %v, want ErrNotEmpty", err)
	}
}

func TestFS_RemoveDir_NotFound(t *testing.T) {
	fs := setup(t)

	err := fs.RemoveDir(fs.Root(), "nosuchdir")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("RemoveDir missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_Rename_SameDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createFile(t, fs, root, "old.txt", 0o644)

	if err := fs.Rename(root, "old.txt", root, "new.txt"); err != nil {
		t.Fatalf("Rename same dir: %v", err)
	}

	if _, err := fs.Lookup(root, "new.txt"); err != nil {
		t.Errorf("after Rename: new.txt not found: %v", err)
	}
	if _, err := fs.Lookup(root, "old.txt"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after Rename: old.txt still exists: %v", err)
	}
}

func TestFS_Rename(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	src := createDir(t, fs, root, "src")
	dst := createDir(t, fs, root, "dst")
	createFile(t, fs, src, "file.txt", 0o644)

	if err := fs.Rename(src, "file.txt", dst, "file.txt"); err != nil {
		t.Fatalf("Rename dir: %v", err)
	}

	if _, err := fs.Lookup(dst, "file.txt"); err != nil {
		t.Errorf("after Rename: file not in dst: %v", err)
	}
	if _, err := fs.Lookup(src, "file.txt"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("after Rename: file still in src: %v", err)
	}
}

func TestFS_Rename_Self(t *testing.T) {
	// Renaming a node to itself must succeed and leave the tree unchanged.
	fs := setup(t)
	root := fs.Root()
	createFile(t, fs, root, "f.txt", 0o644)

	if err := fs.Rename(root, "f.txt", root, "f.txt"); err != nil {
		t.Fatalf("Rename self: %v", err)
	}
	if _, err := fs.Lookup(root, "f.txt"); err != nil {
		t.Errorf("after self-rename: f.txt missing: %v", err)
	}
}

func TestFS_Rename_OverwriteFile(t *testing.T) {
	// Renaming onto an existing file must atomically replace it.
	fs := setup(t)
	root := fs.Root()
	createFile(t, fs, root, "src.txt", 0o644)
	dst := createFile(t, fs, root, "dst.txt", 0o644)
	fs.WriteFile(dst, []byte("original"))

	if err := fs.Rename(root, "src.txt", root, "dst.txt"); err != nil {
		t.Fatalf("Rename overwrite: %v", err)
	}

	if dst.IsDead() == false {
		t.Error("displaced node was not marked dead")
	}

	if _, err := fs.Lookup(root, "src.txt"); !errors.Is(err, core.ErrNotFound) {
		t.Error("src.txt still exists after rename")
	}
}

func TestFS_Rename_OverwriteEmptyDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "src")
	createDir(t, fs, root, "dst")

	if err := fs.Rename(root, "src", root, "dst"); err != nil {
		t.Fatalf("Rename overwrite empty dir: %v", err)
	}
}

func TestFS_Rename_OverwriteNonEmptyDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "src")
	dstDir := createDir(t, fs, root, "dst")
	createFile(t, fs, dstDir, "child.txt", 0o644)

	err := fs.Rename(root, "src", root, "dst")
	if !errors.Is(err, core.ErrNotEmpty) {
		t.Errorf("Rename over non-empty dir: got %v, want ErrNotEmpty", err)
	}
}

func TestFS_Rename_FileOverDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createFile(t, fs, root, "file", 0o644)
	createDir(t, fs, root, "dir")

	err := fs.Rename(root, "file", root, "dir")
	if !errors.Is(err, core.ErrIsDir) {
		t.Errorf("Rename file→dir: got %v, want ErrIsDir", err)
	}
}

func TestFS_Rename_DirOverFile(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	createDir(t, fs, root, "dir")
	createFile(t, fs, root, "file", 0o644)

	err := fs.Rename(root, "dir", root, "file")
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("Rename dir→file: got %v, want ErrNotDir", err)
	}
}

func TestFS_Rename_SrcNotFound(t *testing.T) {
	fs := setup(t)
	root := fs.Root()

	err := fs.Rename(root, "nosuchfile", root, "new")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Rename missing src: got %v, want ErrNotFound", err)
	}
}

func TestNode_IsDir(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	file, _ := fs.Lookup(root, "hello")

	isDir, err := fs.IsDir(root)
	if err != nil {
		t.Fatalf("IsDir(root): %v", err)
	}
	if !isDir {
		t.Error("IsDir(root) = false, want true")
	}

	isDir, err = fs.IsDir(file)
	if err != nil {
		t.Fatalf("IsDir(file): %v", err)
	}
	if isDir {
		t.Error("IsDir(file) = true, want false")
	}
}

func TestNode_IsFile(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	file, _ := fs.Lookup(root, "hello")

	isFile, err := fs.IsFile(root)
	if err != nil {
		t.Fatalf("IsFile(root): %v", err)
	}
	if isFile {
		t.Error("IsFile(root) = true, want false")
	}

	isFile, err = fs.IsFile(file)
	if err != nil {
		t.Fatalf("IsFile(file): %v", err)
	}
	if !isFile {
		t.Error("IsFile(file) = false, want true")
	}
}

func TestNode_IsDead(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	f := createFile(t, fs, root, "del.txt", 0o644)

	if f.IsDead() {
		t.Error("new node is already dead")
	}

	fs.RemoveFile(root, "del.txt")

	if !f.IsDead() {
		t.Error("removed node is not dead")
	}
}

func TestNode_INode(t *testing.T) {
	fs := setup(t)
	root := fs.Root()
	file, _ := fs.Lookup(root, "hello")

	if root.INode() != 1 {
		t.Errorf("root INode: got %d, want 1", root.INode())
	}
	if file.INode() == 0 {
		t.Error("file INode is 0")
	}
	if file.INode() == root.INode() {
		t.Error("file and root share the same inode number")
	}
}
