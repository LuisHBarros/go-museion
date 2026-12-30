//go:build unix

package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lockDir lets only one update at a time work on the installation in dir. The lock ends
// with the process, so an update that was killed leaves a file that nobody holds.
func lockDir(dir string) (unlock func(), err error) {
	path := filepath.Join(dir, lockFile)
	for {
		f, err := lockPath(path)
		if err != nil {
			return nil, err
		}
		if holdsPath(f, path) {
			// Removed while it is locked: later the file could be that of another update.
			return func() { _ = errors.Join(os.Remove(path), f.Close()) }, nil
		}
		// The update that had the lock removed the file after it was opened here. A lock
		// on it stops nobody else.
		_ = f.Close() // nothing was written
	}
}

// lockPath opens and locks the file, and creates it if it is not there.
func lockPath(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- the folder the user chose
	if err != nil {
		return nil, fmt.Errorf("lock the folder: %w", err)
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return f, nil
	}
	_ = f.Close() // nothing was written
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errLocked
	}
	return nil, fmt.Errorf("lock the folder: %w", err)
}

// holdsPath reports whether f is still the file at path.
func holdsPath(f *os.File, path string) bool {
	ours, err := f.Stat()
	if err != nil {
		return false
	}
	there, err := os.Stat(path)
	return err == nil && os.SameFile(ours, there)
}
