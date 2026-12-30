//go:build unix

package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func mustLock(t *testing.T, dir string) (unlock func()) {
	t.Helper()
	unlock, err := lockDir(dir)
	if err != nil {
		t.Fatalf("lockDir = %v, want the lock", err)
	}
	return unlock
}

// lockFromAllSides fails if two hold the lock at once, also while others give it back.
func lockFromAllSides(t *testing.T, dir string) {
	t.Helper()
	var holders, locked atomic.Int32
	hold := func() {
		unlock, err := lockDir(dir)
		if err != nil {
			if !errors.Is(err, errLocked) {
				t.Errorf("lockDir = %v", err)
			}
			return
		}
		defer unlock()
		if holders.Add(1) != 1 {
			t.Error("the folder was locked twice")
		}
		locked.Add(1)
		holders.Add(-1)
	}
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			for range 500 {
				hold()
			}
		})
	}
	all.Wait()
	if locked.Load() == 0 {
		t.Error("nobody got the lock")
	}
}

func TestLockDir(t *testing.T) {
	dir := t.TempDir()
	unlock := mustLock(t, dir)
	if _, err := lockDir(dir); err == nil {
		t.Error("the folder was locked twice")
	}
	mustLock(t, t.TempDir())() // another folder is free
	unlock()
	mustLock(t, dir)()
	if _, err := os.Lstat(filepath.Join(dir, testLockName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after the update the lock file is there: %v", err)
	}
	lockFromAllSides(t, dir)

	if _, err := lockDir(filepath.Join(dir, "gone")); err == nil {
		t.Error("a folder that does not exist was locked")
	}
}

// An update that was killed leaves the file, but nobody holds it.
func TestLockDirAfterAKilledUpdate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, testLockName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mustLock(t, dir)()
}
