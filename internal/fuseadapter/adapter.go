package fuseadapter

import (
	"context"
	"gofs/internal/core"
	"gofs/internal/util"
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

var _ fs.NodeGetattrer = File{}
var _ fs.NodeSetattrer = File{}
var _ fs.NodeOpener = File{}

var _ fs.HandleReadDirAller = DirHandle{}

var _ fs.HandleReader = FileHandle{}
var _ fs.HandleWriter = FileHandle{}
var _ fs.HandleReadAller = FileHandle{}

func NewAdapter(fs *core.FS) *Adapter {
	if fs == nil {
		fs = core.NewFS()
	}
	return &Adapter{fs: fs}
}

// Root returns the root directory of the filesystem.
func (a *Adapter) Root() (fs.Node, error) { return Dir{n: a.fs.Root(), fs: a.fs}, nil }

// Attr reports this node's metadata. `getattr` is the single most-called
// operation — the kernel asks for it constantly to validate its caches. The
// os.ModeDir bit is what tells the kernel "treat this node as a directory".
// (fs.Node interface)
func (d Dir) Attr(ctx context.Context, a *fuse.Attr) error {
	attrs := d.fs.Attrs(d.n)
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

// Create creates a new file or directory within this directory.
// The kernel calls this when you do `open("newfile", O_CREAT|O_RDWR)` or `mkdir("newdir")`.
// The kernel expects you to return a handle to the new file/directory, which it will use for subsequent read/write operations on that file/directory.
// (fs.NodeCreater interface)
func (d Dir) Create(ctx context.Context, req *fuse.CreateRequest, resp *fuse.CreateResponse) (fs.Node, fs.Handle, error) {
	if req.Mode&os.ModeDir != 0 { // it's a directory
		newNode, err := d.fs.CreateDir(d.n, req.Name, req.Mode)
		if err != nil {
			return nil, nil, util.MapErr(err)
		}
		return Dir{n: newNode, fs: d.fs}, DirHandle{n: newNode, fs: d.fs}, nil
	}

	newNode, err := d.fs.CreateFile(d.n, req.Name, req.Mode)
	if err != nil {
		return nil, nil, util.MapErr(err)
	}
	return File{n: newNode, fs: d.fs}, FileHandle{n: newNode, fs: d.fs, Flags: req.Flags}, nil
}

// Remove deletes a file or directory from this directory.
// The kernel calls this when you do `rm("name")` or `rmdir("name")`.
// (fs.NodeRemover interface)
func (d Dir) Remove(ctx context.Context, req *fuse.RemoveRequest) error {
	if req.Dir { // it's a directory
		err := d.fs.RemoveDir(d.n, req.Name)
		if err != nil {
			return util.MapErr(err)
		}
	} else {
		err := d.fs.RemoveFile(d.n, req.Name)
		if err != nil {
			return util.MapErr(err)
		}
	}
	return nil
}

// Rename moves a file or directory from this directory to another directory.
// The kernel calls this when you do `mv("oldname", "newdir/newname")`.
// (fs.NodeRenamer interface)
func (d Dir) Rename(ctx context.Context, req *fuse.RenameRequest, newDir fs.Node) error {
	targetDir, ok := newDir.(Dir)
	if !ok {
		return syscall.EIO
	}
	err := d.fs.Rename(d.n, req.OldName, targetDir.n, req.NewName)
	if err != nil {
		return util.MapErr(err)
	}
	return nil
}

// Mkdir creates a new directory within this directory.
// The kernel calls this when you do `mkdir("newdir")`.
// (fs.NodeMkdirer interface)
func (d Dir) Mkdir(ctx context.Context, req *fuse.MkdirRequest) (fs.Node, error) {
	newDir, err := d.fs.MkDir(d.n, req.Name, req.Mode)
	if err != nil {
		return nil, util.MapErr(err)
	}
	return Dir{n: newDir, fs: d.fs}, nil
}

func (d Dir) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	return DirHandle{n: d.n, fs: d.fs}, nil
}

// Getattr reports this node's metadata. `getattr` is the single most-called
// operation — the kernel asks for it constantly to validate its caches. The
// os.ModeDir bit is what tells the kernel "treat this node as a directory".
// (fs.Node interface)
func (d Dir) Getattr(ctx context.Context, req *fuse.GetattrRequest, resp *fuse.GetattrResponse) error {
	attrs := d.fs.Attrs(d.n)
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

// Setattr changes this node's metadata.
// The kernel calls this when you do `chmod` or `chown` or `truncate`.
// (fs.NodeSetattrer interface)
func (d Dir) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) error {
	attrs := d.fs.Attrs(d.n)
	if req.Valid.Mode() {
		err := d.fs.SetMode(d.n, req.Mode)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Uid() {
		err := d.fs.SetOwner(d.n, req.Uid, attrs.Gid)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Gid() {
		err := d.fs.SetOwner(d.n, attrs.Uid, req.Gid)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Mtime() {
		err := d.fs.SetMTime(d.n, req.Mtime)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Atime() {
		err := d.fs.SetATime(d.n, req.Atime)
		if err != nil {
			return util.MapErr(err)
		}
	}

	attrs = d.fs.Attrs(d.n) // re-read attrs after mutations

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

// Lookup resolves ONE path component within this directory. This is the
// "walk the directory table" step of path resolution. Returning ENOENT is how
// you say "there is no such name here".
// (fs.NodeStringLookuper interface)
func (d Dir) Lookup(ctx context.Context, name string) (fs.Node, error) {
	found, err := d.fs.Lookup(d.n, name)
	if err != nil {
		return nil, util.MapErr(err)
	}

	attrs := d.fs.Attrs(found)
	switch attrs.Mode & os.ModeType {
	case os.ModeDir:
		return Dir{n: found, fs: d.fs}, nil
	default:
		return File{n: found, fs: d.fs}, nil
	}

}

// Attr reports this node's metadata. `getattr` is the single most-called
// operation — the kernel asks for it constantly to validate its caches. The
// os.ModeDir bit is what tells the kernel "treat this node as a directory".
// (fs.Node interface)
func (f File) Attr(ctx context.Context, a *fuse.Attr) error {
	attrs := f.fs.Attrs(f.n)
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

// Getattr reports this node's metadata. `getattr` is the single most-called
// operation — the kernel asks for it constantly to validate its caches. The
// os.ModeDir bit is what tells the kernel "treat this node as a directory".
// (fs.Node interface)
func (f File) Getattr(ctx context.Context, req *fuse.GetattrRequest, resp *fuse.GetattrResponse) error {
	attrs := f.fs.Attrs(f.n)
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

// Setattr changes this node's metadata.
// The kernel calls this when you do `chmod` or `chown` or `truncate`.
// (fs.NodeSetattrer interface)
func (f File) Setattr(ctx context.Context, req *fuse.SetattrRequest, resp *fuse.SetattrResponse) error {
	attrs := f.fs.Attrs(f.n)
	if req.Valid.Mode() {
		err := f.fs.SetMode(f.n, req.Mode)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Uid() {
		err := f.fs.SetOwner(f.n, req.Uid, attrs.Gid)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Gid() {
		err := f.fs.SetOwner(f.n, attrs.Uid, req.Gid)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Mtime() {
		err := f.fs.SetMTime(f.n, req.Mtime)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Atime() {
		err := f.fs.SetATime(f.n, req.Atime)
		if err != nil {
			return util.MapErr(err)
		}
	}
	if req.Valid.Size() {
		err := f.fs.SetSize(f.n, req.Size)
		if err != nil {
			return util.MapErr(err)
		}
	}

	attrs = f.fs.Attrs(f.n) // re-read attrs after mutations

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

// Open opens this file and returns a handle.
// The kernel calls this when you do `open("file", O_RDWR)` or similar.
// (fs.NodeOpener interface)
func (f File) Open(ctx context.Context, req *fuse.OpenRequest, resp *fuse.OpenResponse) (fs.Handle, error) {
	return FileHandle{n: f.n, fs: f.fs, Flags: req.Flags}, nil
}

// ReadDirAll lists this directory's entries — it's what backs `ls`. Note we
// don't list "." or ".."; the kernel synthesizes those.
// (fs.HandleReadDirAller interface)
func (dh DirHandle) ReadDirAll(ctx context.Context) ([]fuse.Dirent, error) {
	var entries []fuse.Dirent
	contents, err := dh.fs.ReadDir(dh.n)
	if err != nil {
		return nil, util.MapErr(err)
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

// Read return a chunk of the file's contents, starting at the given offset.
// (fs.HandleReader interface)
func (fh FileHandle) Read(ctx context.Context, req *fuse.ReadRequest, resp *fuse.ReadResponse) error {
	n, err := fh.fs.ReadFileAt(fh.n, req.Offset, int64(req.Size), resp.Data)
	if err != nil {
		return util.MapErr(err)
	}
	resp.Data = resp.Data[:n]
	return nil
}

// Write writes a chunk of data to the file, starting at the given offset.
// (fs.HandleWriter interface)
func (fh FileHandle) Write(ctx context.Context, req *fuse.WriteRequest, resp *fuse.WriteResponse) error {
	n, err := fh.fs.WriteFileAt(fh.n, req.Offset, req.Data)
	if err != nil {
		return util.MapErr(err)
	}
	resp.Size = n
	return nil
}

// ReadAll returns the file's entire contents. For small files bazil lets you
// implement this instead of the lower-level Read(offset, size)
// (fs.HandleReadAller interface)
func (fh FileHandle) ReadAll(ctx context.Context) ([]byte, error) {
	data, err := fh.fs.ReadFile(fh.n)
	if err != nil {
		return nil, util.MapErr(err)
	}
	return data, nil
}
