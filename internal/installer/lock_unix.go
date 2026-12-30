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
// with the process, so an update that was killed does not keep it. The file stays: if it
// were removed, two updates could each lock a file of that name.
func lockDir(dir string) (unlock func(), err error) {
	// #nosec G304 -- the folder the user chose
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600)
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
	return func() { _ = f.Close() }, nil // which ends the lock
}
