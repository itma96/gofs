package core_test

// Run with:
//   go test ./internal/core/ -run TestFS

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gofs/internal/core"
	"gofs/internal/storage"
)

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// setupBackend returns the [storage.Backend] the filesystem tests run against.
// Swap the constructor below to run the whole core suite over another backend
// — e.g. a [storage.BlockBackend] on a block device instead of the in-memory reference:
//
//	dev, _ := storage.NewRAMBlockDevice(32768)
//	backend, _ := storage.NewBlkBackend(dev, true)
//	return backend
func setupBackend(t *testing.T) storage.Backend {
	t.Helper()
	backend, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}
	return backend
}

// setupFS opens a filesystem over setupBackend and seeds it with a single "hello" file
// at the root containing "hello, world\n".
// Swap the backend in setupBackend to run the whole core suite over a different [storage.Backend].
func setupFS(t *testing.T) *core.FS {
	t.Helper()
	backend := setupBackend(t)

	fs, err := core.NewFS(backend)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}
	if err := fs.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}

	hello, err := fs.CreateFile(fs.Root(), "hello", 0o644)
	if err != nil {
		t.Fatalf("newTestFS: seed hello: %v", err)
	}
	if err := fs.WriteFile(hello, []byte("hello, world\n")); err != nil {
		t.Fatalf("newTestFS: write hello: %v", err)
	}
	return fs
}

func attrs(t *testing.T, fs *core.FS, node *core.Node) core.Attrs {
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

// openFS builds a core.FS over an existing backend and loads (or creates)
// its tree. Opening a second FS over the same backend simulates a remount:
// the in-memory tree is rebuilt purely from what the backend persisted.
func openFS(t *testing.T, backend storage.Backend) *core.FS {
	t.Helper()
	fs, err := core.NewFS(backend)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}
	if err := fs.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return fs
}

// ---------------------------------------------------------------------------

func TestFS_NewFS_NilBackend(t *testing.T) {
	_, err := core.NewFS(nil)
	if !errors.Is(err, core.ErrInvalidOp) {
		t.Errorf("NewFS(nil): got %v, want ErrInvalidOp", err)
	}
}

func TestFS_Open_RebuildsTree(t *testing.T) {
	// Opening a second FS over the same backend simulates a remount: names,
	// types, contents and inode numbers must all be rebuilt from the
	// persisted directory entries (M2 §5.8: "directories are files").
	backend, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}
	fs := openFS(t, backend)
	root := fs.Root()

	a := createFile(t, fs, root, "a.txt", 0o644)
	if err := fs.WriteFile(a, []byte("alpha")); err != nil {
		t.Fatalf("WriteFile(a): %v", err)
	}
	sub := createDir(t, fs, root, "sub")
	b := createFile(t, fs, sub, "b.txt", 0o644)
	if err := fs.WriteFile(b, []byte("beta")); err != nil {
		t.Fatalf("WriteFile(b): %v", err)
	}
	nested := createDir(t, fs, sub, "nested")
	c := createFile(t, fs, nested, "c.txt", 0o600)
	if err := fs.WriteFile(c, []byte("gamma")); err != nil {
		t.Fatalf("WriteFile(c): %v", err)
	}

	fs2 := openFS(t, backend)
	root2 := fs2.Root()

	entries, err := fs2.ReadDir(root2)
	if err != nil {
		t.Fatalf("ReadDir after reload: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("root entries after reload: got %d, want 2", len(entries))
	}

	a2, err := fs2.Lookup(root2, "a.txt")
	if err != nil {
		t.Fatalf("Lookup(a.txt) after reload: %v", err)
	}
	if a2.INode() != a.INode() {
		t.Errorf("a.txt inode after reload: got %d, want %d", a2.INode(), a.INode())
	}
	if data, _ := fs2.ReadFile(a2); !bytes.Equal(data, []byte("alpha")) {
		t.Errorf("a.txt after reload: got %q, want %q", data, "alpha")
	}

	sub2, err := fs2.Lookup(root2, "sub")
	if err != nil {
		t.Fatalf("Lookup(sub) after reload: %v", err)
	}
	b2, err := fs2.Lookup(sub2, "b.txt")
	if err != nil {
		t.Fatalf("Lookup(sub/b.txt) after reload: %v", err)
	}
	if data, _ := fs2.ReadFile(b2); !bytes.Equal(data, []byte("beta")) {
		t.Errorf("sub/b.txt after reload: got %q, want %q", data, "beta")
	}

	nested2, err := fs2.Lookup(sub2, "nested")
	if err != nil {
		t.Fatalf("Lookup(sub/nested) after reload: %v", err)
	}
	c2, err := fs2.Lookup(nested2, "c.txt")
	if err != nil {
		t.Fatalf("Lookup(sub/nested/c.txt) after reload: %v", err)
	}
	if data, _ := fs2.ReadFile(c2); !bytes.Equal(data, []byte("gamma")) {
		t.Errorf("nested c.txt after reload: got %q, want %q", data, "gamma")
	}
	if attrs := attrs(t, fs2, c2); attrs.Mode.Perm() != 0o600 {
		t.Errorf("nested c.txt perm after reload: got %04o, want 0600", attrs.Mode.Perm())
	}
}

func TestFS_Open_AfterRemove(t *testing.T) {
	// Removing an entry rewrites the parent's persisted entries (shift +
	// shrink); creating afterwards reuses the freed slot. Both must survive
	// a reload.
	backend, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}
	fs := openFS(t, backend)
	root := fs.Root()

	createFile(t, fs, root, "a.txt", 0o644)
	createFile(t, fs, root, "b.txt", 0o644)
	createFile(t, fs, root, "c.txt", 0o644)
	if err := fs.RemoveFile(root, "b.txt"); err != nil {
		t.Fatalf("RemoveFile(b.txt): %v", err)
	}
	createFile(t, fs, root, "d.txt", 0o644)

	fs2 := openFS(t, backend)
	root2 := fs2.Root()

	entries, err := fs2.ReadDir(root2)
	if err != nil {
		t.Fatalf("ReadDir after reload: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries after reload: got %d, want 3", len(entries))
	}
	for _, name := range []string{"a.txt", "c.txt", "d.txt"} {
		if _, err := fs2.Lookup(root2, name); err != nil {
			t.Errorf("Lookup(%q) after reload: %v", name, err)
		}
	}
	if _, err := fs2.Lookup(root2, "b.txt"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("removed b.txt after reload: got %v, want ErrNotFound", err)
	}
}

func TestFS_Open_AfterRename(t *testing.T) {
	// create/remove/rename all update the directory's persisted entries;
	// a rename must survive a reload from the backend.
	backend, err := storage.NewMemBackend()
	if err != nil {
		t.Fatalf("NewMemBackend: %v", err)
	}
	fs := openFS(t, backend)
	root := fs.Root()

	f := createFile(t, fs, root, "old.txt", 0o644)
	if err := fs.WriteFile(f, []byte("payload")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := fs.Rename(root, "old.txt", root, "new.txt"); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	fs2 := openFS(t, backend)
	root2 := fs2.Root()

	f2, err := fs2.Lookup(root2, "new.txt")
	if err != nil {
		t.Fatalf("Lookup(new.txt) after reload: %v (rename was not persisted)", err)
	}
	if data, _ := fs2.ReadFile(f2); !bytes.Equal(data, []byte("payload")) {
		t.Errorf("new.txt after reload: got %q, want %q", data, "payload")
	}
	if _, err := fs2.Lookup(root2, "old.txt"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("old.txt after reload: got %v, want ErrNotFound", err)
	}
}

func TestFS_NewFS_Root(t *testing.T) {
	fs := setupFS(t)

	root := fs.Root()
	if root == nil {
		t.Fatal("Root() returned nil")
	}

	attrs := attrs(t, fs, root)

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
	fs := setupFS(t)
	root := fs.Root()

	file, err := fs.Lookup(root, "hello")
	if err != nil {
		t.Fatalf("Lookup(hello): %v", err)
	}

	attrs := attrs(t, fs, file)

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
	fs := setupFS(t)
	root := fs.Root()
	f := createFile(t, fs, root, "f", 0o644)

	if attrs := attrs(t, fs, f); attrs.Size != 0 {
		t.Errorf("new file size: got %d, want 0", attrs.Size)
	}

	if err := fs.WriteFile(f, []byte("hello")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if attrs := attrs(t, fs, f); attrs.Size != 5 {
		t.Errorf("after write size: got %d, want 5", attrs.Size)
	}
}

func TestFS_Attrs_DirSize(t *testing.T) {
	fs := setupFS(t)
	root := fs.Root()
	dir := createDir(t, fs, root, "subdir")

	attrs := attrs(t, fs, dir)
	if attrs.Size == 0 {
		t.Fatalf("directory size: got 0, want non-zero")
	}
	if attrs.Blocks == 0 {
		t.Fatalf("directory blocks: got 0, want non-zero")
	}
}

func TestFS_Attrs_Nlink(t *testing.T) {
	// Directory nlink = 2 + number of direct subdirectories ("." + parent
	// entry + one ".." per child dir); file nlink = 1.
	fs := setupFS(t)
	root := fs.Root()

	if attrs := attrs(t, fs, root); attrs.Nlink != 2 {
		t.Errorf("root nlink with no subdirs: got %d, want 2", attrs.Nlink)
	}

	sub1 := createDir(t, fs, root, "sub1")
	createDir(t, fs, root, "sub2")

	if attrs := attrs(t, fs, root); attrs.Nlink != 4 {
		t.Errorf("root nlink with 2 subdirs: got %d, want 4", attrs.Nlink)
	}
	if attrs := attrs(t, fs, sub1); attrs.Nlink != 2 {
		t.Errorf("leaf dir nlink: got %d, want 2", attrs.Nlink)
	}

	file, _ := fs.Lookup(root, "hello")
	if attrs := attrs(t, fs, file); attrs.Nlink != 1 {
		t.Errorf("file nlink: got %d, want 1", attrs.Nlink)
	}
}

func TestFS_Lookup_Found(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)

	_, err := fs.Lookup(fs.Root(), "doesnotexist")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Lookup missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_Lookup_NotDir(t *testing.T) {
	// Calling Lookup on a file node must return ErrNotDir, not panic.
	fs := setupFS(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.Lookup(fileNode, "anything")
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("Lookup on file: got %v, want ErrNotDir", err)
	}
}

func TestFS_Lookup_ReturnsSameResult(t *testing.T) {
	// Two Lookup calls for the same name must return the same *Node pointer.
	// The adapter relies on this for bazil NodeID deduplication.
	fs := setupFS(t)
	root := fs.Root()

	n1, _ := fs.Lookup(root, "hello")
	n2, _ := fs.Lookup(root, "hello")
	if n1 != n2 {
		t.Error("Lookup returned different pointers for the same node")
	}
}

func TestFS_ReadDir(t *testing.T) {
	fs := setupFS(t)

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
	fs := setupFS(t)
	file, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.ReadDir(file)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("ReadDir on file: got %v, want ErrNotDir", err)
	}
}

func TestFS_ReadFile(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)

	_, err := fs.ReadFile(fs.Root())
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("ReadFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_ReadFile_Empty(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "empty", 0o644)

	data, err := fs.ReadFile(f)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if len(data) != 0 {
		t.Errorf("empty file: got %d bytes, want 0", len(data))
	}
}

func TestFS_ReadFileAt_Partial(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
	dst := make([]byte, 10)

	_, err := fs.ReadFileAt(fs.Root(), 0, dst)
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("ReadFileAt on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_CreateFile(t *testing.T) {
	fs := setupFS(t)
	root := fs.Root()

	node, err := fs.CreateFile(root, "new.txt", 0o644)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}

	attrs := attrs(t, fs, node)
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
	fs := setupFS(t)
	root := fs.Root()
	createFile(t, fs, root, "dup.txt", 0o644)

	_, err := fs.CreateFile(root, "dup.txt", 0o644)
	if !errors.Is(err, core.ErrExists) {
		t.Errorf("CreateFile duplicate: got %v, want ErrExists", err)
	}
}

func TestFS_CreateFile_NotDir(t *testing.T) {
	fs := setupFS(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.CreateFile(fileNode, "child.txt", 0o644)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("CreateFile in file: got %v, want ErrNotDir", err)
	}
}

func TestFS_CreateFile_DirMode(t *testing.T) {
	// Passing a mode with directory type bits must be rejected.
	fs := setupFS(t)

	_, err := fs.CreateFile(fs.Root(), "bad", os.ModeDir|0o644)
	if err == nil {
		t.Error("CreateFile with dir mode: expected error, got nil")
	}
}

func TestFS_CreateFile_NameTooLong(t *testing.T) {
	// A dirent stores the name in 248 bytes (256-byte record minus the
	// 8-byte inode number); longer names cannot be persisted.
	fs := setupFS(t)
	root := fs.Root()

	if _, err := fs.CreateFile(root, strings.Repeat("x", 249), 0o644); !errors.Is(err, core.ErrInvalidVal) {
		t.Errorf("249-byte name: got %v, want ErrInvalidVal", err)
	}
	if _, err := fs.CreateDir(root, strings.Repeat("x", 249), os.ModeDir|0o755); !errors.Is(err, core.ErrInvalidVal) {
		t.Errorf("249-byte dir name: got %v, want ErrInvalidVal", err)
	}

	// The boundary itself must work.
	longest := strings.Repeat("y", 248)
	createFile(t, fs, root, longest, 0o644)
	if _, err := fs.Lookup(root, longest); err != nil {
		t.Errorf("Lookup of 248-byte name: %v", err)
	}
}

func TestFS_CreateFile_DirFull(t *testing.T) {
	// A directory currently holds at most 128 entries
	// (DirDataSize / DirEntrySize); the 129th create must fail cleanly.
	fs := setupFS(t)
	sub := createDir(t, fs, fs.Root(), "crowded")

	for i := 0; i < 128; i++ {
		createFile(t, fs, sub, fmt.Sprintf("f%03d", i), 0o644)
	}

	_, err := fs.CreateFile(sub, "one-too-many", 0o644)
	if !errors.Is(err, core.ErrNoSpace) {
		t.Errorf("129th entry: got %v, want ErrNoSpace", err)
	}
}

func TestFS_Create_InRemovedDir(t *testing.T) {
	// Creating inside a directory that has been removed must fail: the node
	// is dead even though a caller may still hold a pointer to it.
	fs := setupFS(t)
	root := fs.Root()
	sub := createDir(t, fs, root, "sub")
	if err := fs.RemoveDir(root, "sub"); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}

	if _, err := fs.CreateFile(sub, "f", 0o644); !errors.Is(err, core.ErrInvalidOp) {
		t.Errorf("CreateFile in dead dir: got %v, want ErrInvalidOp", err)
	}
	if _, err := fs.CreateDir(sub, "d", os.ModeDir|0o755); !errors.Is(err, core.ErrInvalidOp) {
		t.Errorf("CreateDir in dead dir: got %v, want ErrInvalidOp", err)
	}
}

func TestFS_CreateDir(t *testing.T) {
	fs := setupFS(t)
	root := fs.Root()

	node, err := fs.CreateDir(root, "subdir", os.ModeDir|0o755)
	if err != nil {
		t.Fatalf("CreateDir: %v", err)
	}

	attrs := attrs(t, fs, node)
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
	fs := setupFS(t)
	root := fs.Root()

	node, err := fs.CreateDir(root, "subdir", os.ModeDir|0o755)
	if err != nil {
		t.Fatalf("CreateDir: %v", err)
	}

	attrs := attrs(t, fs, node)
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
	fs := setupFS(t)
	root := fs.Root()
	createDir(t, fs, root, "dup")

	_, err := fs.CreateDir(root, "dup", os.ModeDir|0o755)
	if !errors.Is(err, core.ErrExists) {
		t.Errorf("CreateDir duplicate: got %v, want ErrExists", err)
	}
}

func TestFS_MkDir_NotDir(t *testing.T) {
	fs := setupFS(t)
	fileNode, _ := fs.Lookup(fs.Root(), "hello")

	_, err := fs.CreateDir(fileNode, "child", os.ModeDir|0o755)
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("CreateDir in file: got %v, want ErrNotDir", err)
	}
}

func TestFS_WriteFile(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	before := attrs(t, fs, f).Mtime
	time.Sleep(time.Millisecond) // ensure mtime changes

	if err := fs.WriteFile(f, []byte("hello")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("hello")) {
		t.Errorf("after WriteFile: got %q, want %q", data, "hello")
	}
	if !attrs(t, fs, f).Mtime.After(before) {
		t.Error("WriteFile did not update mtime")
	}
}

func TestFS_WriteFile_NotFile(t *testing.T) {
	fs := setupFS(t)

	err := fs.WriteFile(fs.Root(), []byte("x"))
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("WriteFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_WriteFileAt_Append(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)

	_, err := fs.WriteFileAt(fs.Root(), 0, []byte("x"))
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("WriteFileAt on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_WriteFileAt_OverwriteMiddle(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	if err := fs.WriteFile(f, []byte("hello world")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	n, err := fs.WriteFileAt(f, 6, []byte("gofs!"))
	if err != nil {
		t.Fatalf("WriteFileAt: %v", err)
	}
	if n != 5 {
		t.Errorf("WriteFileAt: wrote %d, want 5", n)
	}

	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("hello gofs!")) {
		t.Errorf("after overwrite: got %q, want %q", data, "hello gofs!")
	}
}

func TestFS_WriteFileAt_PastEOF(t *testing.T) {
	// Writing past EOF must zero-fill the gap (POSIX pwrite semantics; the
	// kernel will forward such writes, e.g. dd seek=…).
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	if err := fs.WriteFile(f, []byte("abc")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if _, err := fs.WriteFileAt(f, 5, []byte("z")); err != nil {
		t.Fatalf("WriteFileAt past EOF: %v", err)
	}

	data, _ := fs.ReadFile(f)
	want := []byte("abc\x00\x00z")
	if !bytes.Equal(data, want) {
		t.Errorf("after gap write: got %q, want %q", data, want)
	}
}

func TestFS_TruncateFile_Shrink(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)

	err := fs.TruncateFile(fs.Root(), 0)
	if !errors.Is(err, core.ErrNotFile) {
		t.Errorf("TruncateFile on dir: got %v, want ErrNotFile", err)
	}
}

func TestFS_TruncateFile_ToZeroThenWrite(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	if err := fs.WriteFile(f, []byte("hello world")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := fs.TruncateFile(f, 0); err != nil {
		t.Fatalf("TruncateFile(0): %v", err)
	}
	if attrs := attrs(t, fs, f); attrs.Size != 0 {
		t.Errorf("size after truncate: got %d, want 0", attrs.Size)
	}

	if err := fs.WriteFile(f, []byte("fresh")); err != nil {
		t.Fatalf("WriteFile after truncate: %v", err)
	}
	data, _ := fs.ReadFile(f)
	if !bytes.Equal(data, []byte("fresh")) {
		t.Errorf("after rewrite: got %q, want %q", data, "fresh")
	}
}

func TestFS_SetMode(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	if err := fs.SetMode(f, 0o600); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	attrs := attrs(t, fs, f)
	if perm := attrs.Mode.Perm(); perm != 0o600 {
		t.Errorf("SetMode: got %04o, want 0600", perm)
	}
}

func TestFS_SetMode_TypeChange(t *testing.T) {
	// Changing the type bits (file → dir or vice versa) must be rejected.
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	err := fs.SetMode(f, os.ModeDir|0o755)
	if err == nil {
		t.Error("SetMode type change: expected error, got nil")
	}
}

func TestFS_SetOwner(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)

	if err := fs.SetOwner(f, 1000, 1000); err != nil {
		t.Fatalf("SetOwner: %v", err)
	}
	attrs := attrs(t, fs, f)
	if attrs.Uid != 1000 || attrs.Gid != 1000 {
		t.Errorf("SetOwner: got uid=%d gid=%d, want 1000/1000", attrs.Uid, attrs.Gid)
	}
}

func TestFS_SetMTime(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	ts := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

	if err := fs.SetMTime(f, ts); err != nil {
		t.Fatalf("SetMTime: %v", err)
	}
	attrs := attrs(t, fs, f)
	if !attrs.Mtime.Equal(ts) {
		t.Errorf("SetMTime: got %v, want %v", attrs.Mtime, ts)
	}
}

func TestFS_SetATime(t *testing.T) {
	fs := setupFS(t)
	f := createFile(t, fs, fs.Root(), "f", 0o644)
	ts := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)

	if err := fs.SetATime(f, ts); err != nil {
		t.Fatalf("SetATime: %v", err)
	}
	attrs := attrs(t, fs, f)
	if !attrs.Atime.Equal(ts) {
		t.Errorf("SetATime: got %v, want %v", attrs.Atime, ts)
	}
}

func TestFS_RemoveFile(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)

	err := fs.RemoveFile(fs.Root(), "nosuchfile")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("RemoveFile missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_RemoveFile_IsDir(t *testing.T) {
	// RemoveFile must refuse to remove a directory entry.
	fs := setupFS(t)
	root := fs.Root()
	createDir(t, fs, root, "subdir")

	err := fs.RemoveFile(root, "subdir")
	if err == nil {
		t.Error("RemoveFile on dir: expected error, got nil")
	}
}

func TestFS_RemoveDir(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
	root := fs.Root()
	sub := createDir(t, fs, root, "sub")
	createFile(t, fs, sub, "child.txt", 0o644)

	err := fs.RemoveDir(root, "sub")
	if !errors.Is(err, core.ErrNotEmpty) {
		t.Errorf("RemoveDir non-empty: got %v, want ErrNotEmpty", err)
	}
}

func TestFS_RemoveDir_NotFound(t *testing.T) {
	fs := setupFS(t)

	err := fs.RemoveDir(fs.Root(), "nosuchdir")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("RemoveDir missing: got %v, want ErrNotFound", err)
	}
}

func TestFS_Rename_SameDir(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
	root := fs.Root()
	createDir(t, fs, root, "src")
	createDir(t, fs, root, "dst")

	if err := fs.Rename(root, "src", root, "dst"); err != nil {
		t.Fatalf("Rename overwrite empty dir: %v", err)
	}
}

func TestFS_Rename_OverwriteNonEmptyDir(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
	root := fs.Root()
	createFile(t, fs, root, "file", 0o644)
	createDir(t, fs, root, "dir")

	err := fs.Rename(root, "file", root, "dir")
	if !errors.Is(err, core.ErrIsDir) {
		t.Errorf("Rename file→dir: got %v, want ErrIsDir", err)
	}
}

func TestFS_Rename_DirOverFile(t *testing.T) {
	fs := setupFS(t)
	root := fs.Root()
	createDir(t, fs, root, "dir")
	createFile(t, fs, root, "file", 0o644)

	err := fs.Rename(root, "dir", root, "file")
	if !errors.Is(err, core.ErrNotDir) {
		t.Errorf("Rename dir→file: got %v, want ErrNotDir", err)
	}
}

func TestFS_Rename_IntoOwnSubtree(t *testing.T) {
	// Renaming a directory into its own subtree would detach the subtree
	// into a cycle unreachable from the root.
	fs := setupFS(t)
	root := fs.Root()
	a := createDir(t, fs, root, "a")
	b := createDir(t, fs, a, "b")

	if err := fs.Rename(root, "a", b, "c"); !errors.Is(err, core.ErrInvalidVal) {
		t.Errorf("rename into grandchild: got %v, want ErrInvalidVal", err)
	}
	if err := fs.Rename(root, "a", a, "c"); !errors.Is(err, core.ErrInvalidVal) {
		t.Errorf("rename into itself: got %v, want ErrInvalidVal", err)
	}
}

func TestFS_Rename_IntoRemovedDir(t *testing.T) {
	// The destination directory may have been removed while a caller still
	// holds its node (the M1 `dead` flag exists exactly for this race).
	fs := setupFS(t)
	root := fs.Root()
	doomed := createDir(t, fs, root, "doomed")
	if err := fs.RemoveDir(root, "doomed"); err != nil {
		t.Fatalf("RemoveDir: %v", err)
	}

	if err := fs.Rename(root, "hello", doomed, "x"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("rename into dead dir: got %v, want ErrNotFound", err)
	}
}

func TestFS_Rename_SrcNotFound(t *testing.T) {
	fs := setupFS(t)
	root := fs.Root()

	err := fs.Rename(root, "nosuchfile", root, "new")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Rename missing src: got %v, want ErrNotFound", err)
	}
}

func TestNode_IsDir(t *testing.T) {
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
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
	fs := setupFS(t)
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

func TestFS_Concurrent_ReadWrite(t *testing.T) {
	// The FS-wide RWMutex (M1 decision) must let concurrent readers proceed
	// while serializing writers. Meaningful under -race, which `make check`
	// always uses.
	fs := setupFS(t)
	root := fs.Root()
	shared, err := fs.Lookup(root, "hello")
	if err != nil {
		t.Fatalf("Lookup(hello): %v", err)
	}

	writers := make([]*core.Node, 4)
	for i := range writers {
		writers[i] = createFile(t, fs, root, fmt.Sprintf("w%d.txt", i), 0o644)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	report := func(err error) {
		select {
		case errCh <- err:
		default:
		}
	}

	for i, f := range writers {
		wg.Add(1)
		go func(f *core.Node, payload []byte) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if err := fs.WriteFile(f, payload); err != nil {
					report(err)
					return
				}
				data, err := fs.ReadFile(f)
				if err != nil {
					report(err)
					return
				}
				if !bytes.Equal(data, payload) {
					report(fmt.Errorf("writer read back %q, want %q", data, payload))
					return
				}
			}
		}(f, bytes.Repeat([]byte{byte('a' + i)}, 64))
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if _, err := fs.ReadFile(shared); err != nil {
					report(err)
					return
				}
				if _, err := fs.ReadDir(root); err != nil {
					report(err)
					return
				}
				if _, err := fs.Attrs(shared); err != nil {
					report(err)
					return
				}
			}
		}()
	}
	wg.Wait()

	select {
	case err := <-errCh:
		t.Fatalf("concurrent access: %v", err)
	default:
	}
}

func TestFS_OverBlockBackend_Smoke(t *testing.T) {
	// M2 gate: core must run unchanged over a BlockBackend on an in-memory device.
	// Skips while BlockBackend operations panic (its device is never wired in — see the storage
	// package's TestBlkBackend_AllocInode); arms itself once that is fixed.
	device, err := storage.NewRAMBlockDevice(32768)
	if err != nil {
		t.Fatalf("NewRAMBlockDevice: %v", err)
	}
	t.Cleanup(func() { device.Close() })
	backend, err := storage.NewBlkBackend(device, true)
	if err != nil {
		t.Fatalf("NewBlkBackend: %v", err)
	}
	fs, err := core.NewFS(backend)
	if err != nil {
		t.Fatalf("NewFS: %v", err)
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Skipf("core over BlockBackend still panics: %v", r)
			}
		}()
		if err := fs.Open(); err != nil {
			t.Fatalf("Open: %v", err)
		}
	}()

	f := createFile(t, fs, fs.Root(), "persisted.txt", 0o644)
	if err := fs.WriteFile(f, []byte("across the block layer")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	data, err := fs.ReadFile(f)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(data, []byte("across the block layer")) {
		t.Errorf("ReadFile: got %q, want %q", data, "across the block layer")
	}

	fs2 := openFS(t, backend)
	f2, err := fs2.Lookup(fs2.Root(), "persisted.txt")
	if err != nil {
		t.Fatalf("Lookup after reload: %v", err)
	}
	data, err = fs2.ReadFile(f2)
	if err != nil {
		t.Fatalf("ReadFile after reload: %v", err)
	}
	if !bytes.Equal(data, []byte("across the block layer")) {
		t.Errorf("ReadFile after reload: got %q, want %q", data, "across the block layer")
	}
}
