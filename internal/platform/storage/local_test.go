package storage

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var _ Storage = (*Local)(nil)

func newTestLocal(t *testing.T) (store *Local, dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "data", "library")
	store, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return store, dir
}

// listFiles returns the files below dir, as slash-separated relative paths.
func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		got = append(got, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// checkFiles fails unless dir has exactly these files, so no temporary ones.
func checkFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := listFiles(t, dir); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("stored files = %q, want %q", got, want)
	}
}

func TestLocal(t *testing.T) {
	dirs := map[Storage]string{}
	newStore := func(t *testing.T) Storage {
		s, dir := newTestLocal(t)
		dirs[s] = dir
		t.Cleanup(func() {
			for _, name := range listFiles(t, dir) {
				if strings.Contains(name, ".put-") {
					t.Errorf("temporary file %q left behind", name)
				}
			}
		})
		return s
	}
	reopen := func(t *testing.T, s Storage) Storage {
		again, err := NewLocal(dirs[s])
		if err != nil {
			t.Fatal(err)
		}
		return again
	}
	runStorageTests(t, newStore, reopen)
}

func TestLocalPutRemovesTempOnPanic(t *testing.T) {
	s, dir := newTestLocal(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		_ = s.Put(t.Context(), "a", &failingReader{data: strings.NewReader("abc")}, -1)
	}()
	checkFiles(t, dir)
}

func TestLocalPutOverDirectory(t *testing.T) {
	s, dir := newTestLocal(t)
	mustPut(t, s, "a/b", "x")
	if err := s.Put(t.Context(), "a", strings.NewReader("y"), 1); err == nil {
		t.Error("Put replaced a directory")
	}
	if err := s.Put(t.Context(), "a/b/c", strings.NewReader("y"), 1); err == nil {
		t.Error("Put stored an object below another one")
	}
	checkFiles(t, dir, "a/b")
}

func TestLocalDeleteKeepsDirectories(t *testing.T) {
	s, dir := newTestLocal(t)
	mustPut(t, s, "a/c", "y")
	if err := s.Delete(t.Context(), "a/c"); err != nil {
		t.Fatal(err)
	}
	// An empty directory is not an object either.
	if err := s.Delete(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); err != nil {
		t.Errorf("Delete removed a directory: %v", err)
	}
	checkFiles(t, dir)
}

func TestLocalDoesNotFollowSymlinksOut(t *testing.T) {
	s, dir := newTestLocal(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	if _, _, err := s.Open(t.Context(), "link/secret"); err == nil {
		t.Error("Open read a file outside the directory")
	}
	if err := s.Put(t.Context(), "link/new", strings.NewReader("x"), 1); err == nil {
		t.Error("Put wrote outside the directory")
	}
	if err := s.Delete(t.Context(), "link/secret"); err == nil {
		t.Error("Delete reached outside the directory")
	}
	checkFiles(t, outside, "secret")
}

func TestNewLocalFails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{file, filepath.Join(file, "sub"), ""} {
		if _, err := NewLocal(dir); err == nil {
			t.Errorf("NewLocal(%q) succeeded", dir)
		}
	}
}
