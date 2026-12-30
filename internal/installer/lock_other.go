//go:build !unix

package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// lockDir lets only one update at a time work on the installation in dir. There is no
// flock(2) here, so the file itself is the lock, and an update that was killed leaves it.
func lockDir(dir string) (unlock func(), err error) {
	path := filepath.Join(dir, lockFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600) // #nosec G304 -- the folder the user chose
	if errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%w; if none does, delete %s", errLocked, path)
	}
	if err != nil {
		return nil, fmt.Errorf("lock the folder: %w", err)
	}
	return func() { _ = errors.Join(f.Close(), os.Remove(path)) }, nil
}
