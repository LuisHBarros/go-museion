package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

const (
	dirMode  = 0o750
	fileMode = 0o600
)

// Local is a Storage that keeps each object in a file of a local directory.
type Local struct {
	root *os.Root // refuses paths that leave the directory, also through symlinks
}

// NewLocal returns a Local that stores objects in dir, which it creates if needed.
func NewLocal(dir string) (*Local, error) {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, fmt.Errorf("create storage directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open storage directory: %w", err)
	}
	return &Local{root: root}, nil
}

// Put implements Storage. It writes to a temporary file next to the final one and
// renames it, so a crash never leaves a partly written object.
func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := checkCall(ctx, key); err != nil {
		return err
	}
	dir := path.Dir(key)
	if err := l.root.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("storage: put %q: %w", key, err)
	}
	temp := path.Join(dir, ".put-"+rand.Text()+".tmp")
	renamed := false
	defer func() {
		if !renamed {
			_ = l.root.Remove(temp)
		}
	}()
	if err := l.writeFile(ctx, temp, r, size); err != nil {
		return fmt.Errorf("storage: put %q: %w", key, err)
	}
	if err := l.root.Rename(temp, key); err != nil {
		return fmt.Errorf("storage: put %q: %w", key, err)
	}
	renamed = true
	return nil
}

// writeFile creates the file name with the content of r and syncs it to disk.
func (l *Local) writeFile(ctx context.Context, name string, r io.Reader, size int64) (err error) {
	f, err := l.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	r = &contextReader{cancelled: ctx.Err, r: r}
	if size >= 0 {
		r = io.LimitReader(r, size+1) // one more, to notice that r is too long
	}
	n, err := io.Copy(f, r)
	if err != nil {
		return err
	}
	if size >= 0 && n != size {
		return sizeError(size)
	}
	return f.Sync()
}

// Open implements Storage.
func (l *Local) Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectInfo, error) {
	if err := checkCall(ctx, key); err != nil {
		return nil, ObjectInfo{}, err
	}
	f, err := l.root.Open(key)
	if isMissing(err) {
		return nil, ObjectInfo{}, ErrNotFound
	}
	if err != nil {
		return nil, ObjectInfo{}, fmt.Errorf("storage: open %q: %w", key, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, ObjectInfo{}, fmt.Errorf("storage: open %q: %w", key, err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, ObjectInfo{}, ErrNotFound
	}
	return f, ObjectInfo{Size: info.Size(), ModTime: info.ModTime()}, nil
}

// Delete implements Storage. It leaves the directories of the key in place.
func (l *Local) Delete(ctx context.Context, key string) error {
	exists, err := l.Exists(ctx, key)
	if err != nil || !exists {
		return err
	}
	if err := l.root.Remove(key); err != nil && !isMissing(err) {
		return fmt.Errorf("storage: delete %q: %w", key, err)
	}
	return nil
}

// Exists implements Storage.
func (l *Local) Exists(ctx context.Context, key string) (bool, error) {
	if err := checkCall(ctx, key); err != nil {
		return false, err
	}
	info, err := l.root.Stat(key)
	if isMissing(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: stat %q: %w", key, err)
	}
	return !info.IsDir(), nil
}

// List implements Storage.
func (l *Local) List(ctx context.Context, prefix string, fn func(key string, info ObjectInfo) error) error {
	dir := strings.TrimSuffix(prefix, "/")
	if err := checkCall(ctx, dir); err != nil {
		return err
	}
	return fs.WalkDir(l.root.FS(), dir, func(key string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if isMissing(err) {
			return nil // nothing stored there yet, or just deleted
		}
		if err != nil {
			return fmt.Errorf("storage: list %q: %w", key, err)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if isMissing(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("storage: list %q: %w", key, err)
		}
		return fn(key, ObjectInfo{Size: info.Size(), ModTime: info.ModTime()})
	})
}

// isMissing reports whether err means there is no such file. ENOTDIR is returned
// for "a/b" when "a" is a file.
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
