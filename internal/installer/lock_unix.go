//go:build unix

package installer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// errLockGone means that the file was removed after it was opened: the update that had the
// lock ended. A lock on that file stops nobody else.
var errLockGone = errors.New("the lock file was removed")

// lockDir lets only one update at a time work on the installation in dir. The lock ends
// with the process, so an update that was killed leaves a file that nobody holds.
func lockDir(dir string) (unlock func(), err error) {
	for {
		unlock, err := lockPath(filepath.Join(dir, lockFile))
		if !errors.Is(err, errLockGone) {
			return unlock, err
		}
	}
}

// lockPath locks the file at path, and creates it if it is not there.
func lockPath(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- the folder the user chose
	if err != nil {
		return nil, fmt.Errorf("lock the folder: %w", err)
	}
	defer func() {
		if err != nil {
			_ = f.Close() // nothing was written
		}
	}()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, errLocked
	}
	if err != nil {
		return nil, fmt.Errorf("lock the folder: %w", err)
	}
	if !holdsPath(f, path) {
		return nil, errLockGone
	}
	// Removed while it is locked: later the file could be that of another update.
	return func() { _ = errors.Join(os.Remove(path), f.Close()) }, nil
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
