package core

import (
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// ---------------------------------------------------------------------------
// This file contains the core filesystem implementation. It is completely
// independent of FUSE and could be used in a different context (e.g. a
// network filesystem) without modification. The adapter translates between the
// two worlds.
// ---------------------------------------------------------------------------

// FS is the filesystem itself. Its single responsibility is to produce the
// root node and manage the inode counter and mutex. In a real filesystem, it would also
// manage the on-disk data structures and free space.
type FS struct {
	root    *Node
	counter atomic.Uint64
	mu      sync.RWMutex
}

// Node represents a file or directory.
// In a real filesystem, this would be the in-memory representation of an inode.
// For this milestone, it's just a struct with some metadata and a byte slice for file contents.
// In a real filesystem, the data would be on disk and you'd read it in chunks instead of
// slurping it all into memory at once.
type Node struct {
	inode    uint64
	mode     os.FileMode
	uid      uint32
	gid      uint32
	ctime    time.Time
	atime    time.Time
	mtime    time.Time
	data     []byte
	parent   *Node // backpointer to the parent directory (nil for root)
	children map[string]*Node
	isDead   bool // indicates whether this node has been deleted
}

// Attrs is the metadata that the kernel asks for when it needs to know about a file or directory.
// In a real filesystem, this would be the data stored in the inode on disk.
type Attrs struct {
	Inode    uint64
	Mode     os.FileMode
	Size     uint64
	Blocks   uint64
	Uid, Gid uint32
	Ctime    time.Time
	Atime    time.Time
	Mtime    time.Time
	Nlink    uint32
}

// DirEntry is the information about a directory entry that the kernel needs when listing a directory.
// In a real filesystem, this would be the data stored in the directory entry on disk.
type DirEntry struct {
	Name  string
	Inode uint64
	Type  os.FileMode
}

func NewFS() *FS {
	fs := FS{root: nil, counter: atomic.Uint64{}, mu: sync.RWMutex{}}

	root := &Node{
		inode:    fs.counter.Add(1),  // assign a unique inode number
		mode:     os.ModeDir | 0o555, // dr-xr-xr-x
		uid:      uint32(os.Getuid()),
		gid:      uint32(os.Getgid()),
		ctime:    time.Now(),
		atime:    time.Now(),
		mtime:    time.Now(),
		children: make(map[string]*Node),
	}

	fs.root = root
	return &fs
}

// Returns the root directory of the filesystem.
func (fs *FS) Root() *Node { return fs.root }

// Returns the attributes of a node.
func (fs *FS) Attrs(node *Node) Attrs {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	size := uint64(4096) // default size for POSIX directory
	if !node.mode.IsDir() {
		size = uint64(len(node.data))
	}

	blocks := uint64(8) // default blocks for POSIX directory
	if !node.mode.IsDir() {
		blocks = uint64((len(node.data) + 511) / 512)
	}

	nlink := uint32(1)
	if node.mode.IsDir() {
		nlink = 2 + uint32(len(node.children))
	}

	return Attrs{
		Inode:  node.inode,
		Mode:   node.mode,
		Size:   size,
		Blocks: blocks,
		Uid:    node.uid,
		Gid:    node.gid,
		Ctime:  node.ctime,
		Mtime:  node.mtime,
		Atime:  node.atime,
		Nlink:  nlink,
	}
}

// Lookup resolves ONE path component within a given directory.
// This is the "walk the directory table" step of path resolution.
// Returns the child node if found, or an error if not found or if the node is not a directory.
func (fs *FS) Lookup(node *Node, name string) (*Node, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	if node.mode&os.ModeType != os.ModeDir {
		return nil, ErrNotDir
	}

	child, ok := node.children[name]
	if !ok {
		return nil, ErrNotFound
	}
	return child, nil
}

// Lists the contents of a node.
// This is used by the kernel to implement `ls` and similar commands.
// In a real filesystem, this would read the directory entries from disk instead of iterating over an in-memory map.
// Returns an error if the node is not a directory.
func (fs *FS) ReadDir(node *Node) ([]DirEntry, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	if node.mode&os.ModeType != os.ModeDir {
		return nil, ErrNotDir
	}

	entries := make([]DirEntry, 0, len(node.children))
	for name, child := range node.children {
		entry := DirEntry{
			Name:  name,
			Inode: child.inode,
			Type:  child.mode & os.ModeType,
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// Reads the contents of a file.
// In a real filesystem, this would read the data from disk instead of returning an in-memory byte slice.
// Returns an error if the node is a file.
func (fs *FS) ReadFile(node *Node) ([]byte, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	if node.mode&os.ModeType == os.ModeDir {
		return nil, ErrNotFile
	}

	result := make([]byte, len(node.data))
	copy(result, node.data)
	return result, nil
}

// Reads a portion of a file starting at the given offset.
// This is used by the kernel to implement partial reads (e.g. when using `head` or `tail`).
// Returns the number of bytes read and an error if the node is not a file.
func (fs *FS) ReadFileAt(node *Node, offset int64, size int64, dst []byte) (int, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	if node.mode&os.ModeType == os.ModeDir {
		return 0, ErrNotFile
	}

	if offset >= int64(len(node.data)) {
		return 0, nil // EOF
	}

	if offset+size > int64(len(node.data)) {
		size = int64(len(node.data)) - offset
	}

	n := copy(dst, node.data[offset:offset+size])
	return n, nil
}

// CreateFile creates a new file with the given name and mode in the specified directory.
// Returns an error if the node is not a directory or if a file or directory with the same
// name already exists, or if the mode is not a regular file.
func (fs *FS) CreateFile(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	if node.mode&os.ModeType != os.ModeDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != 0 {
		return nil, ErrInvalidOp
	}

	newFile := &Node{
		inode:    fs.counter.Add(1),
		mode:     mode,
		uid:      uint32(os.Getuid()),
		gid:      uint32(os.Getgid()),
		ctime:    time.Now(),
		mtime:    time.Now(),
		parent:   node,
		children: nil,
	}

	node.children[name] = newFile
	return newFile, nil
}

func (fs *FS) CreateDir(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	if node.mode&os.ModeType != os.ModeDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != os.ModeDir {
		return nil, ErrInvalidOp
	}

	newDir := &Node{
		inode:    fs.counter.Add(1),
		mode:     mode,
		uid:      uint32(os.Getuid()),
		gid:      uint32(os.Getgid()),
		ctime:    time.Now(),
		mtime:    time.Now(),
		parent:   node,
		children: make(map[string]*Node),
	}

	node.children[name] = newDir
	return newDir, nil
}

// MkDir creates a new directory with the given name and mode in the specified directory.
// Returns an error if the parent is not a directory or if a file or directory with the same
// name already exists, or if the mode is not a directory.
func (fs *FS) MkDir(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	if node.mode&os.ModeType != os.ModeDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != os.ModeDir {
		return nil, ErrInvalidOp
	}

	newDir := &Node{
		inode:    fs.counter.Add(1),
		mode:     mode,
		uid:      uint32(os.Getuid()),
		gid:      uint32(os.Getgid()),
		ctime:    time.Now(),
		mtime:    time.Now(),
		parent:   node,
		children: make(map[string]*Node),
	}

	node.children[name] = newDir
	return newDir, nil
}

// WriteFile overwrites the entire contents of a file with the given data.
// Returns an error if the node is not a file.
func (fs *FS) WriteFile(node *Node, data []byte) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.mode&os.ModeType == os.ModeDir {
		return ErrNotFile
	}

	node.data = make([]byte, len(data))
	copy(node.data, data)

	node.mtime = time.Now()
	node.ctime = time.Now()
	return nil
}

// WriteFileAt writes data to a file starting at the given offset.
// If the offset is beyond the current end of the file, the file is extended with zero bytes as needed.
// Returns an error if the node is not a file.
func (fs *FS) WriteFileAt(node *Node, offset int64, data []byte) (int, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.mode&os.ModeType == os.ModeDir {
		return 0, ErrNotFile
	}

	newOffset := offset + int64(len(data))

	if newOffset > int64(len(node.data)) {
		newData := make([]byte, newOffset)
		copy(newData, node.data)
		node.data = newData
	}

	copy(node.data[offset:], data)

	node.mtime = time.Now()
	node.ctime = time.Now()
	return len(data), nil
}

// TruncateFile changes the size of a file.
// If the new size is smaller than the current size, the file is truncated.
// If the new size is larger, the file is extended with zero bytes.
// Returns an error if the node is not a file.
func (fs *FS) TruncateFile(node *Node, size uint64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.mode&os.ModeType == os.ModeDir {
		return ErrNotFile
	}

	if size < uint64(len(node.data)) {
		node.data = node.data[:size]
	} else {
		newData := make([]byte, size)
		copy(newData, node.data)
		node.data = newData
	}

	node.mtime = time.Now()
	node.ctime = time.Now()
	return nil
}

// SetMode changes the mode (permissions) of a file or directory.
func (fs *FS) SetMode(node *Node, mode os.FileMode) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if mode&os.ModeType != node.mode&os.ModeType {
		return ErrInvalidOp // cannot change between file and directory
	}

	node.mode = mode

	node.mtime = time.Now()
	node.ctime = time.Now()
	return nil
}

func (fs *FS) SetOwner(node *Node, uid, gid uint32) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	node.uid = uid
	node.gid = gid

	node.mtime = time.Now()
	node.ctime = time.Now()
	return nil
}

func (fs *FS) SetMTime(node *Node, mtime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	node.mtime = mtime
	return nil
}

func (fs *FS) SetATime(node *Node, atime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	node.atime = atime
	return nil
}

func (fs *FS) SetSize(node *Node, size uint64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if size < uint64(len(node.data)) {
		node.data = node.data[:size]
	} else {
		newData := make([]byte, size)
		copy(newData, node.data)
		node.data = newData
	}

	node.mtime = time.Now()
	node.ctime = time.Now()
	return nil
}

// Deletes a file with the given name from the specified node.
// Returns an error if the name does not exist or if the node is not a directory.
func (fs *FS) RemoveFile(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.mode&os.ModeType != os.ModeDir {
		return ErrNotDir
	}

	file, exists := node.children[name]
	if !exists {
		return ErrNotFound
	}

	if file.mode&os.ModeType == os.ModeDir {
		return ErrInvalidOp
	}

	delete(node.children, name) // remove the file from the directory
	file.isDead = true          // mark the file as deleted
	return nil
}

// Deletes a directory with the given name from the specified directory.
// Returns an error if the name does not exist, if it's not a directory, or if it's not empty.
func (fs *FS) RemoveDir(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.mode&os.ModeType != os.ModeDir {
		return ErrNotDir
	}

	dir, exists := node.children[name]
	if !exists {
		return ErrNotFound
	}

	if dir.mode&os.ModeType != os.ModeDir {
		return ErrInvalidOp
	}

	if len(dir.children) > 0 {
		return ErrNotEmpty
	}

	delete(node.children, name) // remove the directory from the parent
	dir.isDead = true           // mark the directory as deleted
	return nil
}

// Renames a file or directory from oldName in oldDir to newName in newDir.
// Returns an error if the source does not exist, if the destination parent does not exist,
// if the destination already exists and is a non-empty directory, or if the types of the
// source and destination do not match (e.g. trying to rename a file to a directory).
func (fs *FS) Rename(oldDir *Node, oldName string, newDir *Node, newName string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if oldDir.mode&os.ModeType != os.ModeDir {
		return ErrNotDir
	}

	if oldDir.isDead {
		return ErrNotFound
	}

	if newDir.mode&os.ModeType != os.ModeDir {
		return ErrNotDir
	}

	if newDir.isDead {
		return ErrNotFound
	}

	srcNode, ok := oldDir.children[oldName]
	if !ok {
		return ErrNotFound
	}

	if oldDir == newDir && oldName == newName {
		return nil
	}

	// handle existing destination
	if destNode, ok := newDir.children[newName]; ok {
		if destNode.mode.IsDir() && !srcNode.mode.IsDir() {
			return ErrIsDir
		}
		if !destNode.mode.IsDir() && srcNode.mode.IsDir() {
			return ErrNotDir
		}
		if destNode.mode.IsDir() && len(destNode.children) > 0 {
			return ErrNotEmpty
		}
		destNode.isDead = true // mark displaced node as gone
	}

	newDir.children[newName] = srcNode
	delete(oldDir.children, oldName)
	srcNode.parent = newDir

	srcNode.mtime = time.Now()
	srcNode.ctime = time.Now()
	return nil
}

func (n *Node) INode() uint64 {
	return n.inode
}

func (n *Node) IsDir() bool {
	return n.mode&os.ModeType == os.ModeDir
}

func (n *Node) IsFile() bool {
	return n.mode&os.ModeType != os.ModeDir
}

func (n *Node) IsDead() bool {
	return n.isDead
}
