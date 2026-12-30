//go:build unix

package installer

import (
	"os"
	"path/filepath"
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

func TestLockDir(t *testing.T) {
	dir := t.TempDir()
	unlock := mustLock(t, dir)
	if _, err := lockDir(dir); err == nil {
		t.Error("the folder was locked twice")
	}
	mustLock(t, t.TempDir())() // another folder is free
	unlock()
	mustLock(t, dir)()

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
