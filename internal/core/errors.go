package core

import "errors"

var (
	ErrNotFound   = errors.New("not found")
	ErrIsDir      = errors.New("is a directory")
	ErrNotDir     = errors.New("not a directory")
	ErrIsFile     = errors.New("is a file")
	ErrNotFile    = errors.New("not a file")
	ErrExists     = errors.New("already exists")
	ErrNotEmpty   = errors.New("directory not empty")
	ErrInvalidOp  = errors.New("invalid operation")
	ErrInvalidVal = errors.New("invalid value")
)
