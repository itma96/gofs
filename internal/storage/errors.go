package storage

import "errors"

var (
	ErrNotFound   = errors.New("not found")
	ErrCreateFile = errors.New("error creating file")
	ErrInvalidOp  = errors.New("invalid operation")
	ErrInvalidVal = errors.New("invalid value")
)
