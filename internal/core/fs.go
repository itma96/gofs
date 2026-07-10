package core

import (
	"bytes"
	"errors"
	"gofs/internal/constants"
	"gofs/internal/storage"
	"gofs/internal/util"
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
	inode    uint64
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

// NewFS creates a new filesystem from an existing backend
//
// Errors:
//   - [ErrInvalidOp] — backend is nil
func NewFS(backend storage.Backend) (*FS, error) {
	if backend == nil {
		return nil, ErrInvalidOp
	}

	fs := FS{mu: sync.RWMutex{}, root: nil, backend: backend}

	return &fs, nil
}

// Opens an existing filesystem from a backend, reconstructing the in-memory tree of nodes.
//
// Errors:
//   - [ErrInvalidOp]
//   - [ErrNotFound] — inode does not exist in the backend
//   - [ErrRead] — failed to read from the backend
//   - [ErrWrite] — failed to write to the backend
func (fs *FS) Open() error {
	if fs.backend == nil {
		return ErrInvalidOp
	}

	info, err := fs.backend.Stat(1) // root inode is always 1

	// root inode does not exist, create it
	if errors.Is(err, storage.ErrInodeNotAllocated) {
		info = storage.InodeInfo{
			Mode:  os.ModeDir | 0o755,
			Uid:   uint32(os.Getuid()),
			Gid:   uint32(os.Getgid()),
			Ctime: time.Now(),
			Atime: time.Now(),
			Mtime: time.Now(),
		}

		_, err := fs.backend.AllocInode(1, info, nil)
		if err != nil {
			return mapErr(err)
		}
		info, err = fs.backend.Stat(1)
	} else if err != nil {
		return mapErr(err)
	}

	if info.Mode&os.ModeType != os.ModeDir {
		return ErrInvalidOp
	}

	root := &Node{
		inode:    1,
		children: make(map[string]*Node),
	}

	s := util.NewStack[*Node]()
	s.Push(root)

	visited := make(map[uint64]bool)

	for !s.IsEmpty() {
		n, _ := s.Pop()
		if n == nil {
			continue
		}
		if visited[n.inode] {
			continue // guard against cycles in the directory structure
		}
		visited[n.inode] = true

		info, err := fs.backend.Stat(n.inode)
		if err != nil {
			return mapErr(err)
		}
		if info.Mode&os.ModeType != os.ModeDir {
			continue // not a directory, no children to load
		}
		if info.Size%constants.DirEntrySize != 0 {
			return ErrInvalidVal
		}

		dirEntriesBytes := make([]byte, info.Size)
		_, err = fs.backend.ReadAt(n.inode, 0, dirEntriesBytes)
		if err != nil {
			return mapErr(err)
		}
		for i := 0; i < len(dirEntriesBytes); i += constants.DirEntrySize {
			dirEntryRecordBytes := dirEntriesBytes[i : i+constants.DirEntrySize]
			dirEntry := storage.DirEntry{}
			err = dirEntry.Decode(dirEntryRecordBytes)
			if err != nil {
				return mapErr(err)
			}

			if dirEntry.Inode == 0 {
				continue // guard for removed entries
			}

			childInfo, err := fs.backend.Stat(dirEntry.Inode)
			if err != nil {
				return mapErr(err)
			}

			child := &Node{
				inode:    dirEntry.Inode,
				parent:   n,
				children: make(map[string]*Node),
			}

			name := string(bytes.TrimRight(dirEntry.Name[:], "\x00"))
			n.children[name] = child

			if childInfo.Mode&os.ModeType == os.ModeDir {
				s.Push(child)
			}
		}
	}

	fs.root = root
	return nil
}

// Close closes the filesystem and releases any resources associated with it.
//
// Errors:
//   - TODO
func (fs *FS) Close() error {
	if fs.backend != nil {
		err := fs.backend.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Returns the root node of the filesystem.
func (fs *FS) Root() *Node { return fs.root }

// Returns the metadata of node.
//
// Params:
//   - node: the node to get the metadata for
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (fs *FS) Attrs(node *Node) (Attrs, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return Attrs{}, mapErr(err)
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
// Params:
//   - node: the parent node to search within
//   - name: the name of the child node to find
//
// Errors:
//   - [ErrNotDir] — node is not a directory
//   - [ErrNotFound] — name does not exist in node
func (fs *FS) Lookup(node *Node, name string) (*Node, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, mapErr(err)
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
// Params:
//   - node: the directory node to read
//
// Errors:
//   - [ErrNotDir] — node is not a directory
//   - [ErrNotFound] — node does not exist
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
			return nil, mapErr(err)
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
// Params:
//   - node: the file node to read
//
// Errors:
//   - [ErrNotFile] — node is a directory, not a regular file
func (fs *FS) ReadFile(node *Node) ([]byte, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return nil, mapErr(err)
	}

	if !isFile {
		return nil, ErrNotFile
	}

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return nil, mapErr(err)
	}

	size := info.Size
	data := make([]byte, size)
	_, err = fs.backend.ReadAt(node.inode, 0, data)
	if err != nil {
		return []byte{}, mapErr(err)
	}
	return data, nil
}

// ReadFileAt reads into dst from node starting at off.
//
// Params:
//   - node: the file node to read from
//   - off: the byte offset to start reading from
//   - dst: the buffer to copy data into
//
// Errors:
//   - [ErrNotFile] — node is a directory, not a regular file
func (fs *FS) ReadFileAt(node *Node, off uint64, dst []byte) (uint64, error) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return 0, mapErr(err)
	}

	if !isFile {
		return 0, ErrNotFile
	}

	n, err := fs.backend.ReadAt(node.inode, off, dst)
	if err != nil {
		return 0, mapErr(err)
	}

	return n, nil
}

// CreateFile creates a regular file named name inside node with the given mode.
//
// Params:
//   - node: the parent node to create the file in
//   - name: the name of the file to create
//   - mode: the file mode
//
// Errors:
//   - [ErrInvalidOp] — node is dead, or mode has a type bit set (not a regular file)
//   - [ErrNotDir]    — node is not a directory
//   - [ErrExists]    — name already exists in node
func (fs *FS) CreateFile(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, mapErr(err)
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

	if len(name) > constants.DirEntrySize-8 {
		return nil, ErrInvalidVal
	}
	if len(node.children) >= constants.DirDataSize/constants.DirEntrySize {
		return nil, ErrNoSpace
	}

	info := storage.InodeInfo{
		Mode:  mode,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(0, info, nil)
	if err != nil {
		return nil, mapErr(err)
	}

	newFile := &Node{
		inode:    inode,
		parent:   node,
		children: nil,
	}

	node.children[name] = newFile

	// update parent directory entries
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, mapErr(err)
	}

	dirEntriesBytes := make([]byte, info.Size)
	_, err = fs.backend.ReadAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return nil, mapErr(err)
	}

	err = fs.appendDirEntry(&dirEntriesBytes, name, inode)
	if err != nil {
		return nil, err
	}

	err = fs.backend.Truncate(node.inode, uint64(len(dirEntriesBytes)))
	if err != nil {
		return nil, mapErr(err)
	}

	_, err = fs.backend.WriteAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return nil, mapErr(err)
	}

	// update parent ctime/mtime
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, mapErr(err)
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return nil, mapErr(err)
	}

	return newFile, nil
}

// CreateDir creates a directory named name inside node with the given mode.
//
// Params:
//   - node: the parent node to create the directory in
//   - name: the name of the directory to create
//   - mode: the directory mode
//
// Errors:
//   - [ErrInvalidOp] — node is dead, or mode type is not ModeDir
//   - [ErrNotDir]    — node is not a directory
//   - [ErrExists]    — name already exists in node
func (fs *FS) CreateDir(node *Node, name string, mode os.FileMode) (*Node, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if node.isDead {
		return nil, ErrInvalidOp
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return nil, mapErr(err)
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

	if len(name) > constants.DirEntrySize-8 {
		return nil, ErrInvalidVal
	}
	if len(node.children) >= constants.DirDataSize/constants.DirEntrySize {
		return nil, ErrNoSpace
	}

	info := storage.InodeInfo{
		Mode:  mode,
		Uid:   uint32(os.Getuid()),
		Gid:   uint32(os.Getgid()),
		Ctime: time.Now(),
		Atime: time.Now(),
		Mtime: time.Now(),
	}

	inode, err := fs.backend.AllocInode(0, info, nil)
	if err != nil {
		return nil, mapErr(err)
	}

	newDir := &Node{
		inode:    inode,
		parent:   node,
		children: make(map[string]*Node),
	}

	node.children[name] = newDir

	// update parent directory entries
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, mapErr(err)
	}

	dirEntriesBytes := make([]byte, info.Size)
	_, err = fs.backend.ReadAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return nil, mapErr(err)
	}

	err = fs.appendDirEntry(&dirEntriesBytes, name, inode)
	if err != nil {
		return nil, err
	}

	err = fs.backend.Truncate(node.inode, uint64(len(dirEntriesBytes)))
	if err != nil {
		return nil, mapErr(err)
	}

	_, err = fs.backend.WriteAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return nil, mapErr(err)
	}

	// update parent ctime/mtime
	info, err = fs.backend.Stat(node.inode)
	if err != nil {
		return nil, mapErr(err)
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return nil, mapErr(err)
	}

	return newDir, nil
}

// WriteFile overwrites the entire contents of node with data.
//
// Params:
//   - node: the file node to write to
//   - data: the data to write
//
// Errors:
//   - [ErrNotFile] — node is a directory, not a regular file
func (fs *FS) WriteFile(node *Node, data []byte) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return mapErr(err)
	}

	if !isFile {
		return ErrNotFile
	}

	err = fs.backend.Truncate(node.inode, 0)
	if err != nil {
		return mapErr(err)
	}

	_, err = fs.backend.WriteAt(node.inode, 0, data)
	if err != nil {
		return mapErr(err)
	}

	// update file ctime/mtime after data mutation
	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// WriteFileAt writes data into node starting at off.
// Writing past the end of the file zero-extends it.
// Returns the number of bytes written.
//
// Params:
//   - node: the file node to write to
//   - off: the byte offset to start writing at
//   - data: the data to write
//
// Errors:
//   - [ErrNotFile] — node is a directory, not a regular file
func (fs *FS) WriteFileAt(node *Node, off uint64, data []byte) (int, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return 0, mapErr(err)
	}

	if !isFile {
		return 0, ErrNotFile
	}

	_, err = fs.backend.WriteAt(node.inode, off, data)
	if err != nil {
		return 0, mapErr(err)
	}

	// update file ctime/mtime after data mutation
	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return 0, mapErr(err)
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return 0, mapErr(err)
	}

	return len(data), nil
}

// TruncateFile sets the size of node to size bytes.
// Shrinks the file if size < current size; zero-extends it if size > current size.
//
// Params:
//   - node: the file node to truncate
//   - size: the new size of the file
//
// Errors:
//   - [ErrNotFile] — node is a directory, not a regular file
func (fs *FS) TruncateFile(node *Node, size uint64) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	isFile, err := fs.IsFile(node)
	if err != nil {
		return mapErr(err)
	}

	if !isFile {
		return ErrNotFile
	}

	err = fs.backend.Truncate(node.inode, size)
	if err != nil {
		return mapErr(err)
	}

	// update file ctime/mtime after size mutation
	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// SetMode sets the permission bits of node to mode.
//
// Params:
//   - node: the node to change the mode of
//   - mode: the new file mode
//
// Errors:
//   - [ErrInvalidOp] — mode would change the node type (e.g. file to directory)
func (fs *FS) SetMode(node *Node, mode os.FileMode) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	if mode&os.ModeType != info.Mode&os.ModeType {
		return ErrInvalidOp // cannot change between file and directory
	}

	err = fs.backend.SetMode(node.inode, mode)
	if err != nil {
		return mapErr(err)
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// SetOwner sets the uid and gid of node.
//
// Params:
//   - node: the node to change the owner of
//   - uid: the new user ID
//   - gid: the new group ID
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (fs *FS) SetOwner(node *Node, uid, gid uint32) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	err = fs.backend.SetOwner(node.inode, uid, gid)
	if err != nil {
		return mapErr(err)
	}

	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// SetMTime sets the modification time of node.
//
// Params:
//   - node: the node to change the modification time of
//   - mtime: the new modification time
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (fs *FS) SetMTime(node *Node, mtime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	err = fs.backend.SetTimes(node.inode, info.Ctime, info.Atime, mtime)
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// SetATime sets the access time of node.
//
// Params:
//   - node: the node to change the access time of
//   - atime: the new access time
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (fs *FS) SetATime(node *Node, atime time.Time) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	err = fs.backend.SetTimes(node.inode, info.Ctime, atime, info.Mtime)
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// RemoveFile removes the regular file named name from node.
//
// Params:
//   - node: the parent node to remove the file from
//   - name: the name of the file to remove
//
// Errors:
//   - [ErrNotDir]    — node is not a directory
//   - [ErrNotFound]  — name does not exist in node
//   - [ErrInvalidOp] — name refers to a directory, not a regular file
func (fs *FS) RemoveFile(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return mapErr(err)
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
		return mapErr(err)
	}

	if !isFile {
		return ErrInvalidOp
	}

	err = fs.backend.FreeInode(file.inode)
	if err != nil {
		return mapErr(err)
	}

	file.isDead = true // mark the file as deleted

	delete(node.children, name) // remove the file from the directory

	// update parent directory entries
	dirEntriesBytes := make([]byte, info.Size)
	_, err = fs.backend.ReadAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return mapErr(err)
	}

	err = fs.removeDirEntry(&dirEntriesBytes, file.inode)
	if err != nil {
		return err
	}

	err = fs.backend.Truncate(node.inode, uint64(len(dirEntriesBytes)))
	if err != nil {
		return mapErr(err)
	}

	if len(dirEntriesBytes) > 0 {
		_, err = fs.backend.WriteAt(node.inode, 0, dirEntriesBytes)
		if err != nil {
			return mapErr(err)
		}
	}

	// update parent ctime/mtime
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// RemoveDir removes the empty directory named name from node.
//
// Params:
//   - node: the parent node to remove the directory from
//   - name: the name of the directory to remove
//
// Errors:
//   - [ErrNotDir]    — node is not a directory
//   - [ErrNotFound]  — name does not exist in node
//   - [ErrInvalidOp] — name refers to a file, not a directory
//   - [ErrNotEmpty]  — the directory named name is not empty
func (fs *FS) RemoveDir(node *Node, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	info, err := fs.backend.Stat(node.inode)
	if err != nil {
		return mapErr(err)
	}

	isDir, err := fs.IsDir(node)
	if err != nil {
		return mapErr(err)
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
		return mapErr(err)
	}

	if !isDir {
		return ErrInvalidOp
	}

	if len(dir.children) > 0 {
		return ErrNotEmpty
	}

	err = fs.backend.FreeInode(dir.inode)
	if err != nil {
		return mapErr(err)
	}

	dir.isDead = true // mark the directory as deleted

	delete(node.children, name) // remove the directory from the parent

	// update parent directory entries
	dirEntriesBytes := make([]byte, info.Size)
	_, err = fs.backend.ReadAt(node.inode, 0, dirEntriesBytes)
	if err != nil {
		return mapErr(err)
	}

	err = fs.removeDirEntry(&dirEntriesBytes, dir.inode)
	if err != nil {
		return err
	}

	err = fs.backend.Truncate(node.inode, uint64(len(dirEntriesBytes)))
	if err != nil {
		return mapErr(err)
	}

	if len(dirEntriesBytes) > 0 {
		_, err = fs.backend.WriteAt(node.inode, 0, dirEntriesBytes)
		if err != nil {
			return mapErr(err)
		}
	}

	// update parent ctime/mtime
	err = fs.backend.SetTimes(node.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// Rename moves oldDir/oldName to newDir/newName.
//
// Params:
//   - oldDir: the parent directory of the source node
//   - oldName: the name of the source node in oldDir
//   - newDir: the parent directory of the destination node
//   - newName: the name of the destination node in newDir
//
// Errors:
//   - [ErrNotDir]     — oldDir or newDir is not a directory
//   - [ErrNotFound]   — either directory is dead, or oldName does not exist in oldDir
//   - [ErrInvalidVal] — newDir is a descendant of oldDir (sub-tree cycle found)
//   - [ErrIsDir]      — source is a file but an existing directory occupies newName
//   - [ErrNotDir]     — source is a directory but an existing file occupies newName
//   - [ErrNotEmpty]   — destination directory exists and is non-empty
func (fs *FS) Rename(oldDir *Node, oldName string, newDir *Node, newName string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if oldDir.isDead {
		return ErrNotFound
	}
	if newDir.isDead {
		return ErrNotFound
	}

	isDir, err := fs.IsDir(oldDir)
	if err != nil {
		return mapErr(err)
	}

	if !isDir {
		return ErrNotDir
	}

	isDir, err = fs.IsDir(newDir)
	if err != nil {
		return mapErr(err)
	}

	if !isDir {
		return ErrNotDir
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
			return mapErr(err)
		}
		if isDesc {
			return ErrInvalidVal // prevent sub-tree cycles
		}
	}

	var replacedInode uint64

	// handle existing destination
	if destNode, ok := newDir.children[newName]; ok {
		destIsDir, err := fs.IsDir(destNode)
		if err != nil {
			return mapErr(err)
		}
		srcIsDir, err := fs.IsDir(srcNode)
		if err != nil {
			return mapErr(err)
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

		replacedInode = destNode.inode
		destNode.isDead = true // mark displaced node as gone
	}

	newDir.children[newName] = srcNode
	delete(oldDir.children, oldName)
	srcNode.parent = newDir

	// update oldDir entries
	info, err := fs.backend.Stat(oldDir.inode)
	if err != nil {
		return mapErr(err)
	}

	dirEntriesBytes := make([]byte, info.Size)
	_, err = fs.backend.ReadAt(oldDir.inode, 0, dirEntriesBytes)
	if err != nil {
		return mapErr(err)
	}

	if err := fs.removeDirEntry(&dirEntriesBytes, srcNode.inode); err != nil {
		return err
	}

	if oldDir == newDir && replacedInode != 0 {
		if err := fs.removeDirEntry(&dirEntriesBytes, replacedInode); err != nil {
			return err
		}
	}

	if oldDir == newDir {
		if err := fs.appendDirEntry(&dirEntriesBytes, newName, srcNode.inode); err != nil {
			return err
		}
	}

	err = fs.backend.Truncate(oldDir.inode, uint64(len(dirEntriesBytes)))
	if err != nil {
		return mapErr(err)
	}

	if len(dirEntriesBytes) > 0 {
		_, err = fs.backend.WriteAt(oldDir.inode, 0, dirEntriesBytes)
		if err != nil {
			return mapErr(err)
		}
	}

	// update newDir entries
	if newDir != oldDir {
		info, err = fs.backend.Stat(newDir.inode)
		if err != nil {
			return mapErr(err)
		}

		newDirEntriesBytes := make([]byte, info.Size)
		_, err = fs.backend.ReadAt(newDir.inode, 0, newDirEntriesBytes)
		if err != nil {
			return mapErr(err)
		}

		if replacedInode != 0 {
			if err := fs.removeDirEntry(&newDirEntriesBytes, replacedInode); err != nil {
				return err
			}
		}

		if err := fs.appendDirEntry(&newDirEntriesBytes, newName, srcNode.inode); err != nil {
			return err
		}

		err = fs.backend.Truncate(newDir.inode, uint64(len(newDirEntriesBytes)))
		if err != nil {
			return mapErr(err)
		}

		if len(newDirEntriesBytes) > 0 {
			_, err = fs.backend.WriteAt(newDir.inode, 0, newDirEntriesBytes)
			if err != nil {
				return mapErr(err)
			}
		}
	}

	// update file ctime
	info, err = fs.backend.Stat(srcNode.inode)
	if err != nil {
		return mapErr(err)
	}
	err = fs.backend.SetTimes(srcNode.inode, time.Now(), info.Atime, info.Mtime)
	if err != nil {
		return mapErr(err)
	}

	// update newDir ctime/mtime
	info, err = fs.backend.Stat(newDir.inode)
	if err != nil {
		return mapErr(err)
	}
	err = fs.backend.SetTimes(newDir.inode, time.Now(), info.Atime, time.Now())
	if err != nil {
		return mapErr(err)
	}

	return nil
}

// IsDir reports whether n is a directory.
//
// Params:
//   - n: the node to check
//
// Returns:
//   - true if n is a directory, false otherwise
//   - error if there was an issue checking the node type
func (fs *FS) IsDir(n *Node) (bool, error) {
	info, err := fs.backend.Stat(n.inode)
	if err != nil {
		return false, mapErr(err)
	}
	return info.Mode&os.ModeType == os.ModeDir, nil
}

// IsFile reports whether n is a regular file.
// Returns true if n is a regular file, false otherwise
//
// Params:
//   - n: the node to check
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (fs *FS) IsFile(n *Node) (bool, error) {
	info, err := fs.backend.Stat(n.inode)
	if err != nil {
		return false, mapErr(err)
	}
	return info.Mode&os.ModeType != os.ModeDir, nil
}

// IsDead reports whether n has been deleted.
// Returns true if n has been deleted, false otherwise.
// Params:
//   - n: the node to check
//
// Errors:
//   - [ErrNotFound] — node does not exist
func (n *Node) IsDead() bool {
	return n.isDead
}

// INode returns the inode number of n.
//
// Params:
//   - n: the node to get the inode number of
func (n *Node) INode() uint64 {
	return n.inode
}

// Parent returns the parent directory of n, or nil for the root node.
//
// Params:
//   - n: the node to get the parent of
func (n *Node) Parent() *Node {
	return n.parent
}

// isDescendant reports whether n is a descendant of m.
//
// Params:
//   - n: the node to check if it is a descendant
//   - m: the node to check if it is an ancestor
//
// Errors:
//   - [ErrNotDir] — m is not a directory
func (fs *FS) isDescendant(n *Node, m *Node) (bool, error) {
	isDir, err := fs.IsDir(m)

	if err != nil {
		return false, mapErr(err)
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

// appendDirEntry appends a new directory entry to the entries slice.
//
// Params:
//   - entries: a pointer to the slice of directory entries
//   - name: the name of the new entry
//   - inode: the inode number of the new entry
func (fs *FS) appendDirEntry(entries *[]byte, name string, inode uint64) error {
	dirEntry := storage.DirEntry{}
	copy(dirEntry.Name[:], name)
	dirEntry.Inode = inode

	dirEntryRecordBytes := make([]byte, constants.DirEntrySize)
	if err := dirEntry.Encode(dirEntryRecordBytes); err != nil {
		return mapErr(err)
	}

	*entries = append(*entries, dirEntryRecordBytes...)
	return nil
}

// removeDirEntry removes a directory entry with the specified inode from the entries slice.
//
// Params:
//   - entries: a pointer to the slice of directory entries
//   - inode: the inode number of the entry to remove
func (fs *FS) removeDirEntry(entries *[]byte, inode uint64) error {
	for i := 0; i < len(*entries); i += constants.DirEntrySize {
		dirEntryRecordBytes := (*entries)[i : i+constants.DirEntrySize]
		dirEntry := storage.DirEntry{}
		if err := dirEntry.Decode(dirEntryRecordBytes); err != nil {
			return mapErr(err)
		}

		if dirEntry.Inode == inode {
			copy((*entries)[i:], (*entries)[i+constants.DirEntrySize:])
			*entries = (*entries)[:len(*entries)-constants.DirEntrySize]
			break
		}
	}

	return nil
}

// mapErr maps storage-layer errors into core-layer errors.
//
// Params:
//   - err: the error to map
//
// Returns:
//   - the mapped error
func mapErr(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, storage.ErrInvalidOp):
		return ErrInvalidOp
	case errors.Is(err, storage.ErrInvalidVal):
		return ErrInvalidVal
	case errors.Is(err, storage.ErrUnsupported):
		return ErrNotSupported
	case errors.Is(err, storage.ErrInodeNotAllocated):
		return ErrNotFound
	case errors.Is(err, storage.ErrNoFreeInodesAvailable):
		return ErrNoSpace
	case errors.Is(err, storage.ErrNoFreeSpaceAvailable):
		return ErrNoSpace
	case errors.Is(err, storage.ErrFileSizeExceeded):
		return ErrFileTooBig
	case errors.Is(err, storage.ErrDeviceRead):
		return ErrRead
	case errors.Is(err, storage.ErrDeviceWrite):
		return ErrWrite
	case errors.Is(err, storage.ErrDecode):
		return ErrRead
	case errors.Is(err, storage.ErrEncode):
		return ErrWrite
	default:
		return ErrUnexpected
	}
}
