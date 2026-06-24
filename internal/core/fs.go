package core

import (
	"gofs/internal/storage"
	"os"
	"sync"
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
	mu      sync.RWMutex
	root    *Node
	backend storage.Backend
}

// Node represents a file or directory.
// In a real filesystem, this would be the in-memory representation of an inode.
// For this milestone, it's just a struct with some metadata and a byte slice for file contents.
// In a real filesystem, the data would be on disk and you'd read it in chunks instead of
// slurping it all into memory at once.
type Node struct {
	inode uint64
	// mode     os.FileMode
	// uid      uint32
	// gid      uint32
	// ctime    time.Time
	// atime    time.Time
	// mtime    time.Time
	// data     []byte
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

func NewFS(backend storage.Backend) (*FS, error) {
	fs := FS{mu: sync.RWMutex{}, root: nil, backend: backend}

	info := storage.InodeInfo{
		Mode:  os.ModeDir | 0o755,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(info, nil)
	if err != nil {
		return nil, err
	}

	root := &Node{
		inode:    inode,
		children: make(map[string]*Node),
	}

	fs.root = root
	return &fs, nil
}

// Root returns the root node of the filesystem.
func (fs *FS) Root() *Node { return fs.root }

// Attrs returns the metadata of node.
func (fs *FS) Attrs(node *Node) (Attrs, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return Attrs{}, err
	}

	size := uint64(4096) // default size for POSIX directory
	blocks := uint64(8)  // default blocks for POSIX directory

	if isDir, _ := fs.IsDir(node); !isDir {
		size = info.Size
	}

	if isDir, _ := fs.IsDir(node); !isDir {
		blocks = uint64((info.Size + 511) / 512)
	}

	nlink := uint32(1)
	if isDir, _ := fs.IsDir(node); isDir {
		nlink = 2
		for _, child := range node.children {
			if isDir, _ := fs.IsDir(child); isDir {
				nlink += 1
			}
		}
	}

	return Attrs{
		Inode:  node.inode,
		Mode:   info.Mode,
		Size:   size,
		Blocks: blocks,
		Uid:    info.Uid,
		Gid:    info.Gid,
		Ctime:  info.Ctime,
		Mtime:  info.Mtime,
		Atime:  info.Atime,
		Nlink:  nlink,
	}, nil
}

// Lookup resolves one path component within node.
//
// Errors:
//   - ErrNotDir   — node is not a directory
//   - ErrNotFound — name does not exist in node
func (fs *FS) Lookup(node *Node, name string) (*Node, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, err
	}
	if !isDir {
		return nil, ErrNotDir
	}

	child, ok := node.children[name]
	if !ok {
		return nil, ErrNotFound
	}
	return child, nil
}

// ReadDir returns all directory entries within node.
//
// Errors:
//   - ErrNotDir — node is not a directory
func (fs *FS) ReadDir(node *Node) ([]DirEntry, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, err
	}

	if !isDir {
		return nil, ErrNotDir
	}

	entries := make([]DirEntry, 0, len(node.children))
	for name, child := range node.children {
		info, err := fs.backend.Stat(child.inode)
		if err != nil {
			return nil, err
		}
		entry := DirEntry{
			Name:  name,
			Inode: child.inode,
			Type:  info.Mode & os.ModeType,
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// ReadFile returns the full contents of node.
//
// Errors:
//   - ErrNotFile — node is a directory, not a regular file
func (fs *FS) ReadFile(node *Node) ([]byte, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return nil, err
	}

	if !isFile {
		return nil, ErrNotFile
	}

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return nil, err
	}

	size := info.Size
	data := make([]byte, size)
	_, err = fs.backend.ReadAt(node.inode, 0, data)
	if err != nil {
		return []byte{}, err
	}
	return data, nil
}

// ReadFileAt reads into dst from node starting at off.
//
// Errors:
//   - ErrNotFile — node is a directory, not a regular file
func (fs *FS) ReadFileAt(node *Node, off uint64, dst []byte) (uint64, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return 0, err
	}

	if !isFile {
		return 0, ErrNotFile
	}

	n, err := fs.backend.ReadAt(node.inode, off, dst)
	if err != nil {
		return 0, err
	}

	return n, nil
}

// CreateFile creates a regular file named name inside node with the given mode.
//
// Errors:
//   - ErrInvalidOp — node is dead, or mode has a type bit set (not a regular file)
//   - ErrNotDir    — node is not a directory
//   - ErrExists    — name already exists in node
func (fs *FS) CreateFile(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, err
	}

	if !isDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != 0 {
		return nil, ErrInvalidOp
	}

	info := storage.InodeInfo{
		Mode:  mode,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(info, nil)
	if err != nil {
		return nil, err
	}

	newFile := &Node{
		inode:    inode,
		parent:   node,
		children: nil,
	}

	node.children[name] = newFile

	// update parent ctime/mtime
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, err
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return nil, err
	}

	return newFile, nil
}

// CreateDir creates a directory named name inside node with the given mode.
//
// Errors:
//   - ErrInvalidOp — node is dead, or mode type is not ModeDir
//   - ErrNotDir    — node is not a directory
//   - ErrExists    — name already exists in node
func (fs *FS) CreateDir(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, err
	}

	if !isDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != os.ModeDir {
		return nil, ErrInvalidOp
	}

	info := storage.InodeInfo{
		Mode:  mode,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(info, nil)
	if err != nil {
		return nil, err
	}

	newDir := &Node{
		inode:    inode,
		parent:   node,
		children: make(map[string]*Node),
	}

	node.children[name] = newDir

	// update parent ctime/mtime
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, err
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return nil, err
	}

	return newDir, nil
}

// MkDir creates a directory named name inside node with the given mode.
//
// Errors:
//   - ErrInvalidOp — node is dead, or mode type is not ModeDir
//   - ErrNotDir    — node is not a directory
//   - ErrExists    — name already exists in node
func (fs *FS) MkDir(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, err
	}

	if !isDir {
		return nil, ErrNotDir
	}

	if _, exists := node.children[name]; exists {
		return nil, ErrExists
	}

	if mode&os.ModeType != os.ModeDir {
		return nil, ErrInvalidOp
	}

	info := storage.InodeInfo{
		Mode:  mode,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(info, nil)
	if err != nil {
		return nil, err
	}

	newDir := &Node{
		inode:    inode,
		parent:   node,
		children: make(map[string]*Node),
	}

	node.children[name] = newDir

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return nil, err
	}

	return newDir, nil
}

// WriteFile overwrites the entire contents of node with data.
//
// Errors:
//   - ErrNotFile — node is a directory, not a regular file
func (fs *FS) WriteFile(node *Node, data []byte) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return err
	}

	if !isFile {
		return ErrNotFile
	}

	n, err := fs.backend.WriteAt(node.inode, 0, data)
	if err != nil {
		return err
	}

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	err = fs.backend.SetSize(node.inode, n)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return err
	}

	return nil
}

// WriteFileAt writes data into node starting at off.
// Writing past the end of the file zero-extends it.
//
// Errors:
//   - ErrNotFile — node is a directory, not a regular file
func (fs *FS) WriteFileAt(node *Node, off uint64, data []byte) (int, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return 0, err
	}

	if !isFile {
		return 0, ErrNotFile
	}

	_, err = fs.backend.WriteAt(node.inode, off, data)
	if err != nil {
		return 0, err
	}

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return 0, err
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return 0, err
	}

	return len(data), nil
}

// TruncateFile sets the size of node to size bytes.
// Shrinks the file if size < current size; zero-extends it if size > current size.
//
// Errors:
//   - ErrNotFile — node is a directory, not a regular file
func (fs *FS) TruncateFile(node *Node, size uint64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return err
	}

	if !isFile {
		return ErrNotFile
	}

	err = fs.backend.Truncate(node.inode, size)
	if err != nil {
		return err
	}

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return err
	}

	return nil
}

// SetMode sets the permission bits of node to mode.
//
// Errors:
//   - ErrInvalidOp — mode would change the node type (e.g. file to directory)
func (fs *FS) SetMode(node *Node, mode os.FileMode) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	if mode&os.ModeType != info.Mode&os.ModeType {
		return ErrInvalidOp // cannot change between file and directory
	}

	err = fs.backend.SetMode(node.inode, mode)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return err
	}

	return nil
}

// SetOwner sets the uid and gid of node.
func (fs *FS) SetOwner(node *Node, uid, gid uint32) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	err = fs.backend.SetOwner(node.inode, uid, gid)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return err
	}

	return nil
}

// SetMTime sets the modification time of node.
func (fs *FS) SetMTime(node *Node, mtime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, info.Ctime, info.Atime, mtime)
	if err != nil {
		return err
	}

	return nil
}

// SetATime sets the access time of node.
func (fs *FS) SetATime(node *Node, atime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	err = fs.backend.SetTimes(node.inode, info.Ctime, atime, info.Mtime)
	if err != nil {
		return err
	}

	return nil
}

// RemoveFile removes the regular file named name from node.
//
// Errors:
//   - ErrNotDir    — node is not a directory
//   - ErrNotFound  — name does not exist in node
//   - ErrInvalidOp — name refers to a directory, not a regular file
func (fs *FS) RemoveFile(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return err
	}

	if !isDir {
		return ErrNotDir
	}

	file, exists := node.children[name]
	if !exists {
		return ErrNotFound
	}

	isFile, err := fs.IsFile(file)
	if err != nil {
		return err
	}

	if !isFile {
		return ErrInvalidOp
	}

	err = fs.backend.FreeInode(file.inode)
	if err != nil {
		return err
	}

	delete(node.children, name) // remove the file from the directory
	file.isDead = true          // mark the file as deleted

	// update parent ctime/mtime
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return err
	}

	return nil
}

// RemoveDir removes the empty directory named name from node.
//
// Errors:
//   - ErrNotDir    — node is not a directory
//   - ErrNotFound  — name does not exist in node
//   - ErrInvalidOp — name refers to a file, not a directory
//   - ErrNotEmpty  — the directory named name is not empty
func (fs *FS) RemoveDir(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return err
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return err
	}

	if !isDir {
		return ErrNotDir
	}

	dir, exists := node.children[name]
	if !exists {
		return ErrNotFound
	}

	isDir, err = fs.IsDir(dir)
	if err != nil {
		return err
	}

	if !isDir {
		return ErrInvalidOp
	}

	if len(dir.children) > 0 {
		return ErrNotEmpty
	}

	err = fs.backend.FreeInode(dir.inode)
	if err != nil {
		return err
	}

	delete(node.children, name) // remove the directory from the parent
	dir.isDead = true           // mark the directory as deleted

	// update parent ctime/mtime
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return err
	}

	return nil
}

// Rename moves oldDir/oldName to newDir/newName.
//
// Errors:
//   - ErrNotDir     — oldDir or newDir is not a directory
//   - ErrNotFound   — either directory is dead, or oldName does not exist in oldDir
//   - ErrInvalidVal — newDir is a descendant of oldDir (sub-tree cycle found)
//   - ErrIsDir      — source is a file but an existing directory occupies newName
//   - ErrNotDir     — source is a directory but an existing file occupies newName
//   - ErrNotEmpty   — destination directory exists and is non-empty
func (fs *FS) Rename(oldDir *Node, oldName string, newDir *Node, newName string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isDir, err := fs.IsDir(oldDir)
	if err != nil {
		return err
	}

	if !isDir {
		return ErrNotDir
	}

	if oldDir.isDead {
		return ErrNotFound
	}

	isDir, err = fs.IsDir(newDir)
	if err != nil {
		return err
	}

	if !isDir {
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

	if isDir, _ = fs.IsDir(srcNode); isDir {
		if srcNode == newDir {
			return ErrInvalidVal // prevent sub-tree cycles
		}
		isDesc, err := fs.isDescendant(newDir, srcNode)
		if err != nil {
			return err
		}
		if isDesc {
			return ErrInvalidVal // prevent sub-tree cycles
		}
	}

	// handle existing destination
	if destNode, ok := newDir.children[newName]; ok {
		destIsDir, err := fs.IsDir(destNode)
		if err != nil {
			return err
		}
		srcIsDir, err := fs.IsDir(srcNode)
		if err != nil {
			return err
		}
		if destIsDir && !srcIsDir {
			return ErrIsDir
		}
		if !destIsDir && srcIsDir {
			return ErrNotDir
		}
		if destIsDir && len(destNode.children) > 0 {
			return ErrNotEmpty
		}
		destNode.isDead = true // mark displaced node as gone
	}

	newDir.children[newName] = srcNode
	delete(oldDir.children, oldName)
	srcNode.parent = newDir

	// update file ctime
	info, err := fs.backend.Stat(srcNode.inode)
	if err != nil {
		return err
	}
	err = fs.backend.SetTimes(srcNode.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return err
	}

	// update newDir ctime/mtime
	info, err = fs.backend.Stat(newDir.inode)
	if err != nil {
		return err
	}
	err = fs.backend.SetTimes(newDir.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return err
	}

	return nil
}

// IsDir reports whether n is a directory.
func (fs *FS) IsDir(n *Node) (bool, error) {
	info, err := fs.backend.Stat(n.inode)
	if err != nil {
		return false, err
	}
	return info.Mode&os.ModeType == os.ModeDir, nil
}

// IsFile reports whether n is a regular file.
func (fs *FS) IsFile(n *Node) (bool, error) {
	info, err := fs.backend.Stat(n.inode)
	if err != nil {
		return false, err
	}
	return info.Mode&os.ModeType != os.ModeDir, nil
}

// IsDead reports whether n has been deleted.
func (n *Node) IsDead() bool {
	return n.isDead
}

// INode returns the inode number of n.
func (n *Node) INode() uint64 {
	return n.inode
}

// Parent returns the parent directory of n, or nil for the root node.
func (n *Node) Parent() *Node {
	return n.parent
}

// isDescendant reports whether n is a descendant of m.
//
// Errors:
//   - ErrNotDir — m is not a directory
func (fs *FS) isDescendant(n *Node, m *Node) (bool, error) {
	isDir, err := fs.IsDir(m)

	if err != nil {
		return false, err
	}

	if !isDir {
		return false, ErrNotDir
	}

	k := n
	found := false
	for {
		if k.Parent() == nil || k.Parent() == fs.root {
			break
		}
		if k.Parent() == m {
			found = true
		}
		k = k.Parent()
	}

	return found, nil
}
