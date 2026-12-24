// Package storage keeps the library's files: books and their covers.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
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
	// List calls fn for each object whose key starts with prefix, a folder such as
	// "books/", in no particular order, until fn returns an error, which List then
	// returns. It includes what an interrupted Put may have left there. Objects
	// that come or go meanwhile may be missed.
	List(ctx context.Context, prefix string, fn func(key string, info ObjectInfo) error) error
}

// checkCall returns an error if the key is not valid or ctx is already done.
func checkCall(ctx context.Context, key string) error {
	if !ValidKey(key) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return ctx.Err()
}

// ValidKey reports whether key is a slash-separated path in its simplest form. Every
// method of a Storage returns ErrInvalidKey for one that is not.
func ValidKey(key string) bool {
	// fs.ValidPath refuses empty, absolute and unclean paths, but allows ".".
	return fs.ValidPath(key) && key != "." && !strings.ContainsAny(key, "\\\x00")
}

// sizeError is the error of a Put whose content does not have the given size.
func sizeError(size int64) error {
	return fmt.Errorf("content does not have the expected size of %d bytes", size)
}

// contextReader reads from r until cancelled, the Err method of a context, returns
// an error.
type contextReader struct {
	cancelled func() error
	r         io.Reader
}

func (c *contextReader) Read(p []byte) (int, error) {
	if err := c.cancelled(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
