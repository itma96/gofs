package core

import (
	"errors"
)

// ---------------------------------------------------------------------------
// Core errors
// ---------------------------------------------------------------------------

var (
	ErrIsDir        = errors.New("Is a directory")
	ErrNotDir       = errors.New("Not a directory")
	ErrIsFile       = errors.New("Is a file")
	ErrNotFile      = errors.New("Not a file")
	ErrExists       = errors.New("Already exists")
	ErrNotFound     = errors.New("Not found")
	ErrNotEmpty     = errors.New("Directory not empty")
	ErrNoSpace      = errors.New("No space left on device")
	ErrFileTooBig   = errors.New("File too large")
	ErrNotSupported = errors.New("Operation not supported")
	ErrInvalidOp    = errors.New("Invalid operation")
	ErrInvalidVal   = errors.New("Invalid value")
	ErrRead         = errors.New("Read error")
	ErrWrite        = errors.New("Write error")
	ErrUnexpected   = errors.New("Unexpected error")
)
