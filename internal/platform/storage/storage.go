// Package storage keeps the library's files: books and their covers.
package storage

import (
	"context"
	"errors"
	"io"
	"time"
)

// Errors callers can check for with errors.Is:
//   - ErrNotFound: nothing is stored under the key.
//   - ErrInvalidKey: the key is empty, absolute or not in its simplest form.
var (
	ErrNotFound   = errors.New("storage: not found")
	ErrInvalidKey = errors.New("storage: invalid key")
)

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Size    int64
	ModTime time.Time
}

// Storage stores objects under slash-separated keys such as "covers/12/300.jpg".
type Storage interface {
	// Put stores r under key, replacing what was there. It fails if r does
	// not have exactly size bytes; a negative size means it is not known.
	// After an error the key still has its previous content, if any.
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	// Open returns the object, which the caller must close, or ErrNotFound.
	Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectInfo, error)
	// Delete removes the object. Deleting a missing one is not an error.
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
}
