package fuseadapter

import (
	"context"
	"errors"
	"gofs/internal/core"
	"gofs/internal/storage"
	"os"
	"syscall"

	fuse "bazil.org/fuse"
	fs "bazil.org/fuse/fs"
)

// ---------------------------------------------------------------------------
// This file contains the "adapter" code that connects the core filesystem
// implementation to the bazil FUSE library. Bazil maps kernel filesystem
// operations onto Go interfaces. You implement only the methods you need;
// any operation whose interface you don't implement is reported to the kernel
// as "not supported".
// ---------------------------------------------------------------------------

// Adapter is the root of the FUSE filesystem.
// It implements fs.FS, which has only one method: Root(),
// which returns the root directory of the filesystem.
type Adapter struct {
	fs *core.FS // backpointer to the core filesystem
}

// File is a fs.Node that represents a regular file.
type File struct {
	n  *core.Node // backpointer to the core node
	fs *core.FS   // backpointer to the core filesystem
}

// Dir is a fs.Node that represents a directory.
type Dir struct {
	n  *core.Node // backpointer to the core node
	fs *core.FS   // backpointer to the core filesystem
}

// FileHandle is a fs.Handle that represents an open file.
type FileHandle struct {
	n     *core.Node // backpointer to the core node
	fs    *core.FS   // backpointer to the core filesystem
	Flags fuse.OpenFlags
}

// DirHandle is a fs.Handle that represents an open directory.
type DirHandle struct {
	n  *core.Node // backpointer to the core node
	fs *core.FS   // backpointer to the core filesystem
}

var _ fs.Node = Dir{}
var _ fs.Node = File{}

var _ fs.NodeCreater = Dir{}
var _ fs.NodeRemover = Dir{}
var _ fs.NodeRenamer = Dir{}
var _ fs.NodeMkdirer = Dir{}
var _ fs.NodeOpener = Dir{}
var _ fs.NodeGetattrer = Dir{}
var _ fs.NodeSetattrer = Dir{}
var _ fs.NodeStringLookuper = Dir{}
var _ fs.HandleReadDirAller = DirHandle{}

var _ fs.NodeGetattrer = File{}
var _ fs.NodeSetattrer = File{}
var _ fs.NodeOpener = File{}
var _ fs.HandleReader = FileHandle{}
var _ fs.HandleWriter = FileHandle{}
var _ fs.HandleReadAller = FileHandle{}

// NewAdapter wraps coreFS in a FUSE adapter.
// If coreFS is nil, it creates a new in-memory filesystem.
func NewAdapter(fs *core.FS) (*Adapter, error) {
	if fs == nil {
		var err error
		var backend storage.Backend
		backend, err = storage.NewMemBackend()
		fs, err = core.NewFS(backend)
		if err != nil {
			return &Adapter{}, err
		}
		err = fs.Open()
		if err != nil {
			return &Adapter{}, err
		}
	}
	return &Adapter{fs: fs}, nil
}

// Root returns the root directory of the filesystem.
func (a *Adapter) Root() (fs.Node, error) { return Dir{n: a.fs.Root(), fs: a.fs}, nil }

// Attr populates a with this directory's metadata.
// Implements fs.Node.
func (d Dir) Attr(ctx context.Context, a *fuse.Attr) error {
	attrs, err := d.fs.Attrs(d.n)
	if err != nil {
		return MapErr(err)
	}

	a.Inode = attrs.Inode
	a.Mode = attrs.Mode
	a.Nlink = attrs.Nlink
	a.Size = attrs.Size
	a.Blocks = attrs.Blocks
	a.Uid = attrs.Uid
	a.Gid = attrs.Gid
	a.Ctime = attrs.Ctime
	a.Atime = attrs.Atime
	a.Mtime = attrs.Mtime
	return nil
}

// Create creates a file or directory named req.Name inside d.
// Implements fs.NodeCreater.
func (d Dir) Create(ctx context.Context, req *fuse.CreateRequest, resp *fuse.CreateResponse) (fs.Node, fs.Handle, error) {
	if req.Mode&os.ModeDir != 0 { // it's a directory
		newNode, err := d.fs.CreateDir(d.n, req.Name, req.Mode)
		if err != nil {
			return nil, nil, MapErr(err)
		}
		return Dir{n: newNode, fs: d.fs}, DirHandle{n: newNode, fs: d.fs}, nil
	} else { // it's a file
		newNode, err := d.fs.CreateFile(d.n, req.Name, req.Mode)
		if err != nil {
			return nil, nil, MapErr(err)
		}
		return File{n: newNode, fs: d.fs}, FileHandle{n: newNode, fs: d.fs, Flags: req.Flags}, nil
	}
}

// Remove deletes the file or directory named req.Name from d.
// Implements fs.NodeRemover.
func (d Dir) Remove(ctx context.Context, req *fuse.RemoveRequest) error {
	if req.Dir { // it's a directory
		err := d.fs.RemoveDir(d.n, req.Name)
		if err != nil {
			return MapErr(err)
		}
	} else {
		err := d.fs.RemoveFile(d.n, req.Name)
		if err != nil {
			return MapErr(err)
		}
	}
	return nil
}

// Rename moves req.OldName from d to newDir/req.NewName.
// Implements fs.NodeRenamer.
func (d Dir) Rename(ctx context.Context, req *fuse.RenameRequest, newDir fs.Node) error {
	targetDir, ok := newDir.(Dir)
	if !ok {
		return syscall.EIO
	}
	err := d.fs.Rename(d.n, req.OldName, targetDir.n, req.NewName)
	if err != nil {
		return MapErr(err)
	}
	return nil
}

// Mkdir creates a directory named req.Name inside d.
// Implements fs.NodeMkdirer.
func (d Dir) Mkdir(ctx context.Context, req *fuse.MkdirRequest) (fs.Node, error) {
	newDir, err := d.fs.CreateDir(d.n, req.Name, req.Mode)
	if err != nil {
		return nil, MapErr(err)
	}
	return Dir{n: newDir, fs: d.fs}, nil
}

// Open opens d and returns a DirHandle.
// Implements fs.NodeOpener.
func (d Dir) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	return DirHandle{n: d.n, fs: d.fs}, nil
}

// Getattr populates resp with this directory's metadata.
// Implements fs.NodeGetattrer.
func (d Dir) Getattr(ctx context.Context, req *fuse.GetattrRequest, resp *fuse.GetattrResponse) error {
	attrs, err := d.fs.Attrs(d.n)
	if err != nil {
		return MapErr(err)
	}

	resp.Attr.Inode = attrs.Inode
	resp.Attr.Mode = attrs.Mode
	resp.Attr.Size = attrs.Size
	resp.Attr.Blocks = attrs.Blocks
	resp.Attr.Uid = attrs.Uid
	resp.Attr.Gid = attrs.Gid
	resp.Attr.Ctime = attrs.Ctime
	resp.Attr.Atime = attrs.Atime
	resp.Attr.Mtime = attrs.Mtime
	resp.Attr.Nlink = attrs.Nlink
	return nil
}

// Setattr applies the attribute changes in req to this directory.
// Implements fs.NodeSetattrer.
func (d Dir) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) error {
	attrs, err := d.fs.Attrs(d.n)
	if err != nil {
		return MapErr(err)
	}

	if req.Valid.Mode() {
		err := d.fs.SetMode(d.n, req.Mode)
		if err != nil {
			return MapErr(err)
		}
	}
	if req.Valid.Uid() {
		err := d.fs.SetOwner(d.n, req.Uid, attrs.Gid)
		if err != nil {
			return MapErr(err)
		}
	}
	if req.Valid.Gid() {
		err := d.fs.SetOwner(d.n, attrs.Uid, req.Gid)
		if err != nil {
			return MapErr(err)
		}
	}
	if req.Valid.Mtime() {
		err := d.fs.SetMTime(d.n, req.Mtime)
		if err != nil {
			return MapErr(err)
		}
	}
	if req.Valid.Atime() {
		err := d.fs.SetATime(d.n, req.Atime)
		if err != nil {
			return MapErr(err)
		}
	}

	attrs, err = d.fs.Attrs(d.n) // re-read attrs after mutations
	if err != nil {
		return MapErr(err)
	}

	resp.Attr.Inode = attrs.Inode
	resp.Attr.Mode = attrs.Mode
	resp.Attr.Size = attrs.Size
	resp.Attr.Uid = attrs.Uid
	resp.Attr.Gid = attrs.Gid
	resp.Attr.Ctime = attrs.Ctime
	resp.Attr.Atime = attrs.Atime
	resp.Attr.Mtime = attrs.Mtime
	resp.Attr.Nlink = attrs.Nlink
	return nil
}

// Lookup resolves one path component name within d.
// Implements fs.NodeStringLookuper.
func (d Dir) Lookup(ctx context.Context, name string) (fs.Node, error) {
	found, err := d.fs.Lookup(d.n, name)
	if err != nil {
		return nil, MapErr(err)
	}

	attrs, err := d.fs.Attrs(found)
	if err != nil {
		return nil, MapErr(err)
	}

	switch attrs.Mode & os.ModeType {
	case os.ModeDir:
		return Dir{n: found, fs: d.fs}, nil
	default:
		return File{n: found, fs: d.fs}, nil
	}

}

// Attr populates a with this file's metadata.
// Implements fs.Node.
func (f File) Attr(ctx context.Context, a *fuse.Attr) error {
	attrs, err := f.fs.Attrs(f.n)
	if err != nil {
		return MapErr(err)
	}

	a.Inode = attrs.Inode
	a.Mode = attrs.Mode
	a.Nlink = attrs.Nlink
	a.Size = attrs.Size
	a.Blocks = attrs.Blocks
	a.Uid = attrs.Uid
	a.Gid = attrs.Gid
	a.Ctime = attrs.Ctime
	a.Atime = attrs.Atime
	a.Mtime = attrs.Mtime
	return nil
}

// Getattr populates resp with this file's metadata.
// Implements fs.NodeGetattrer.
func (f File) Getattr(ctx context.Context, req *fuse.GetattrRequest, resp *fuse.GetattrResponse) error {
	attrs, err := f.fs.Attrs(f.n)
	if err != nil {
		return MapErr(err)
	}

	resp.Attr.Inode = attrs.Inode
	resp.Attr.Mode = attrs.Mode
	resp.Attr.Size = attrs.Size
	resp.Attr.Blocks = attrs.Blocks
	resp.Attr.Uid = attrs.Uid
	resp.Attr.Gid = attrs.Gid
	resp.Attr.Ctime = attrs.Ctime
	resp.Attr.Atime = attrs.Atime
	resp.Attr.Mtime = attrs.Mtime
	resp.Attr.Nlink = attrs.Nlink
	return nil
}

// Setattr applies the attribute changes in req to this file.
// Implements fs.NodeSetattrer.
func (f File) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) error {
	attrs, err := f.fs.Attrs(f.n)
	if err != nil {
		return MapErr(err)
	}
	if req.Valid.Mode() {
		err := f.fs.SetMode(f.n, req.Mode)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if req.Valid.Uid() {
		err := f.fs.SetOwner(f.n, req.Uid, attrs.Gid)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if req.Valid.Gid() {
		err := f.fs.SetOwner(f.n, attrs.Uid, req.Gid)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if req.Valid.Mtime() {
		err := f.fs.SetMTime(f.n, req.Mtime)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if req.Valid.Atime() {
		err := f.fs.SetATime(f.n, req.Atime)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if req.Valid.Size() {
		err := f.fs.TruncateFile(f.n, req.Size)
		if err != nil {
			return MapErr(err)
		}
	}
	attrs, err = f.fs.Attrs(f.n) // re-read attrs after mutations
	if err != nil {
		return MapErr(err)
	}

	resp.Attr.Inode = attrs.Inode
	resp.Attr.Mode = attrs.Mode
	resp.Attr.Size = attrs.Size
	resp.Attr.Uid = attrs.Uid
	resp.Attr.Gid = attrs.Gid
	resp.Attr.Ctime = attrs.Ctime
	resp.Attr.Atime = attrs.Atime
	resp.Attr.Mtime = attrs.Mtime
	resp.Attr.Nlink = attrs.Nlink
	return nil
}

// Open opens f and returns a FileHandle.
// Implements fs.NodeOpener.
func (f File) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	return FileHandle{n: f.n, fs: f.fs, Flags: req.Flags}, nil
}

// ReadDirAll returns all entries in this directory.
// Implements fs.HandleReadDirAller.
func (dh DirHandle) ReadDirAll(ctx context.Context) ([]fuse.Dirent, error) {
	var entries []fuse.Dirent
	contents, err := dh.fs.ReadDir(dh.n)
	if err != nil {
		return nil, MapErr(err)
	}

	for _, entry := range contents {
		var dt fuse.DirentType
		switch entry.Type {
		case os.ModeDir:
			dt = fuse.DT_Dir
		default:
			dt = fuse.DT_File
		}
		entries = append(entries, fuse.Dirent{
			Inode: entry.Inode,
			Name:  entry.Name,
			Type:  dt,
		})
	}
	return entries, nil
}

// Read returns a chunk of the file's contents starting at req.Offset.
// Implements fs.HandleReader.
func (fh FileHandle) Read(ctx context.Context, req *fuse.ReadRequest, resp *fuse.ReadResponse) error {
	n, err := fh.fs.ReadFileAt(fh.n, uint64(req.Offset), resp.Data)
	if err != nil {
		return MapErr(err)
	}
	resp.Data = resp.Data[:n]
	return nil
}

// Write writes req.Data into the file starting at req.Offset.
// Implements fs.HandleWriter.
func (fh FileHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	n, err := fh.fs.WriteFileAt(fh.n, uint64(req.Offset), req.Data)
	if err != nil {
		return MapErr(err)
	}
	resp.Size = n
	return nil
}

// ReadAll returns the file's entire contents.
// Implements fs.HandleReadAller.
func (fh FileHandle) ReadAll(ctx context.Context) ([]byte, error) {
	data, err := fh.fs.ReadFile(fh.n)
	if err != nil {
		return nil, MapErr(err)
	}
	return data, nil
}

// MapErr converts an error from the core filesystem into a syscall.Errno
// that bazil can return to the kernel.
func MapErr(err error) error {
	if err == nil {
		return nil
	}

	switch {
	case errors.Is(err, core.ErrNotFound):
		return syscall.ENOENT
	case errors.Is(err, core.ErrNotEmpty):
		return syscall.ENOTEMPTY
	case errors.Is(err, core.ErrNotDir):
		return syscall.ENOTDIR
	case errors.Is(err, core.ErrIsDir):
		return syscall.EISDIR
	case errors.Is(err, core.ErrExists):
		return syscall.EEXIST
	case errors.Is(err, core.ErrNotFile):
		return syscall.EISDIR
	case errors.Is(err, core.ErrNoSpace):
		return syscall.ENOSPC
	case errors.Is(err, core.ErrFileTooBig):
		return syscall.EFBIG
	case errors.Is(err, core.ErrNotSupported):
		return syscall.ENOSYS
	case errors.Is(err, core.ErrInvalidOp):
		return syscall.EPERM
	case errors.Is(err, core.ErrInvalidVal):
		return syscall.EINVAL
	case errors.Is(err, core.ErrRead):
		return syscall.EIO
	case errors.Is(err, core.ErrWrite):
		return syscall.EIO
	default:
		return syscall.EIO // generic "I/O error" for unexpected errors
	}
}
