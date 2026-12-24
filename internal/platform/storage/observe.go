package storage

import (
	"context"
	"errors"
	"io"
	"os"
)

// ErrorObserver is told of each operation of a backend that failed: put, open, read,
// delete, exists or list.
type ErrorObserver func(backend, operation string)

// Operations are the operations an ErrorObserver can be told of.
var Operations = []string{"put", "open", "read", "delete", "exists", "list"}

// observed is a Storage that reports its errors.
type observed struct {
	Storage
	backend string
	onError ErrorObserver
}

// report counts err unless the storage is not to blame: the object is not there, the
// key is wrong or the caller gave up.
func (o *observed) report(operation string, err error) {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidKey) ||
		errors.Is(err, context.Canceled) || errors.Is(err, os.ErrClosed) {
		return
	}
	o.onError(o.backend, operation)
}

func (o *observed) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	err := o.Storage.Put(ctx, key, r, size)
	o.report("put", err)
	return err
}

func (o *observed) Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectInfo, error) {
	r, info, err := o.Storage.Open(ctx, key)
	o.report("open", err)
	if err != nil {
		return nil, info, err
	}
	// A file goes out as it is: the system can then send it without copying, and
	// archives are read at random offsets.
	if _, isFile := r.(*os.File); isFile {
		return r, info, nil
	}
	return &observedReader{ReadSeekCloser: r, storage: o}, info, nil
}

func (o *observed) Delete(ctx context.Context, key string) error {
	err := o.Storage.Delete(ctx, key)
	o.report("delete", err)
	return err
}

func (o *observed) Exists(ctx context.Context, key string) (bool, error) {
	ok, err := o.Storage.Exists(ctx, key)
	o.report("exists", err)
	return ok, err
}

func (o *observed) List(ctx context.Context, prefix string, fn func(key string, info ObjectInfo) error) error {
	var fnErr error // what fn returned, which is not the storage's fault
	err := o.Storage.List(ctx, prefix, func(key string, info ObjectInfo) error {
		fnErr = fn(key, info)
		return fnErr
	})
	if fnErr == nil {
		o.report("list", err)
	}
	return err
}

// observedReader reports the first failed read: S3 only fetches an object while it is read.
type observedReader struct {
	io.ReadSeekCloser
	storage *observed
	failed  bool
}

func (r *observedReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeekCloser.Read(p)
	if err != nil && !r.failed && !errors.Is(err, io.EOF) {
		r.failed = true
		r.storage.report("read", err)
	}
	return n, err
}
