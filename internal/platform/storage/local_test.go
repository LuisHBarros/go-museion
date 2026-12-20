package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func mustPut(t *testing.T, s *Local, key, content string) {
	t.Helper()
	if err := s.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func checkContent(t *testing.T, s *Local, key, want string) {
	t.Helper()
	f, info, err := s.Open(t.Context(), key)
	if err != nil {
		t.Fatalf("Open(%q): %v", key, err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("content of %q = %q, want %q", key, got, want)
	}
	if info.Size != int64(len(want)) {
		t.Errorf("size of %q = %d, want %d", key, info.Size, len(want))
	}
	if info.ModTime.IsZero() {
		t.Errorf("%q has no modification time", key)
	}
}

// checkFiles fails unless dir has exactly these files, so no temporary ones.
func checkFiles(t *testing.T, dir string, want ...string) {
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
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("stored files = %q, want %q", got, want)
	}
}

func TestLocalPutAndOpen(t *testing.T) {
	s, dir := newTestLocal(t)
	mustPut(t, s, "books/ab/cd/x.epub", "hello world")
	checkContent(t, s, "books/ab/cd/x.epub", "hello world")

	mustPut(t, s, "books/ab/cd/x.epub", "new")
	checkContent(t, s, "books/ab/cd/x.epub", "new")

	mustPut(t, s, "empty", "")
	checkContent(t, s, "empty", "")

	if err := s.Put(t.Context(), "unknown", strings.NewReader("no size"), -1); err != nil {
		t.Fatal(err)
	}
	checkContent(t, s, "unknown", "no size")
	checkFiles(t, dir, "books/ab/cd/x.epub", "empty", "unknown")
}

func TestLocalReopen(t *testing.T) {
	s, dir := newTestLocal(t)
	mustPut(t, s, "a/b", "kept")
	again, err := NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkContent(t, again, "a/b", "kept")
}

func TestLocalOpenSeeks(t *testing.T) {
	s, _ := newTestLocal(t)
	mustPut(t, s, "a", "0123456789")
	f, _, err := s.Open(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Seek(-3, io.SeekEnd); err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(f); string(got) != "789" {
		t.Errorf("read after seek = %q, want 789", got)
	}
}

// failingReader returns some bytes and then err, or panics if err is nil.
type failingReader struct {
	data io.Reader
	err  error
}

func (r *failingReader) Read(p []byte) (int, error) {
	n, err := r.data.Read(p)
	if err == nil {
		return n, nil
	}
	if r.err == nil {
		panic("broken reader")
	}
	return n, r.err
}

func TestLocalFailedPutKeepsPreviousContent(t *testing.T) {
	errRead := errors.New("read failed")
	tests := []struct {
		name    string
		r       io.Reader
		size    int64
		wantErr error // nil means any
	}{
		{"too short", strings.NewReader("abc"), 4, nil},
		{"too long", strings.NewReader("abc"), 2, nil},
		{"not empty", strings.NewReader("abc"), 0, nil},
		{"reader fails", &failingReader{strings.NewReader("abc"), errRead}, 10, errRead},
		{"reader fails without a size", &failingReader{strings.NewReader("abc"), errRead}, -1, errRead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, dir := newTestLocal(t)
			mustPut(t, s, "a/b", "previous")
			for _, key := range []string{"a/b", "a/new"} {
				err := s.Put(t.Context(), key, tt.r, tt.size)
				if err == nil {
					t.Fatalf("Put(%q) succeeded", key)
				}
				if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
					t.Errorf("Put(%q) = %v, want %v", key, err, tt.wantErr)
				}
			}
			checkContent(t, s, "a/b", "previous")
			checkFiles(t, dir, "a/b")
		})
	}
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

// cancelReader is endless and cancels the context on its second read.
type cancelReader struct {
	cancel context.CancelFunc
	reads  int
}

func (r *cancelReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 2 {
		r.cancel()
	}
	return len(p), nil
}

func TestLocalPutStopsOnCancel(t *testing.T) {
	s, dir := newTestLocal(t)
	ctx, cancel := context.WithCancel(t.Context())
	r := &cancelReader{cancel: cancel}
	if err := s.Put(ctx, "a", r, -1); !errors.Is(err, context.Canceled) {
		t.Errorf("Put = %v, want context.Canceled", err)
	}
	if r.reads != 2 {
		t.Errorf("read %d times, want 2", r.reads)
	}
	if err := s.Put(ctx, "a", strings.NewReader(""), 0); !errors.Is(err, context.Canceled) {
		t.Errorf("Put with a cancelled context = %v, want context.Canceled", err)
	}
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

func TestLocalDelete(t *testing.T) {
	s, dir := newTestLocal(t)
	mustPut(t, s, "a/b", "x")
	mustPut(t, s, "a/c", "y")
	for range 2 { // the second time it is missing
		if err := s.Delete(t.Context(), "a/b"); err != nil {
			t.Fatal(err)
		}
	}
	checkFiles(t, dir, "a/c")

	for _, key := range []string{"a", "a/c/d", "no/such"} {
		if err := s.Delete(t.Context(), key); err != nil {
			t.Errorf("Delete(%q) = %v, want nil", key, err)
		}
	}
	checkFiles(t, dir, "a/c")

	// An empty directory is not an object either.
	if err := s.Delete(t.Context(), "a/c"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); err != nil {
		t.Errorf("Delete removed a directory: %v", err)
	}
}

func TestLocalMissing(t *testing.T) {
	s, _ := newTestLocal(t)
	mustPut(t, s, "a/b", "x")
	for _, key := range []string{"missing", "no/such/key", "a", "a/b/c"} {
		f, _, err := s.Open(t.Context(), key)
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q) = %v, want ErrNotFound", key, err)
		}
		if f != nil {
			t.Errorf("Open(%q) returned a file with the error", key)
		}
		if ok, err := s.Exists(t.Context(), key); ok || err != nil {
			t.Errorf("Exists(%q) = %v, %v, want false", key, ok, err)
		}
	}
	if ok, err := s.Exists(t.Context(), "a/b"); !ok || err != nil {
		t.Errorf("Exists of a stored key = %v, %v, want true", ok, err)
	}
}

func TestLocalInvalidKeys(t *testing.T) {
	s, dir := newTestLocal(t)
	keys := []string{
		"", ".", "..", "/", "/etc/passwd", "../x", "a/../b", "a/..", "./a", "a/./b",
		"a//b", "a/", `a\b`, `..\x`, "a\x00b", "a\xffb",
	}
	for _, key := range keys {
		if err := s.Put(t.Context(), key, strings.NewReader("x"), 1); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Put(%q) = %v, want ErrInvalidKey", key, err)
		}
		if _, _, err := s.Open(t.Context(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Open(%q) = %v, want ErrInvalidKey", key, err)
		}
		if err := s.Delete(t.Context(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v, want ErrInvalidKey", key, err)
		}
		if _, err := s.Exists(t.Context(), key); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Exists(%q) = %v, want ErrInvalidKey", key, err)
		}
	}
	checkFiles(t, dir)
}

// Names that only look dangerous are fine.
func TestLocalUnusualKeys(t *testing.T) {
	s, _ := newTestLocal(t)
	for _, key := range []string{"..a", "a..b/c", "...", "livro é 本.pdf", ".hidden"} {
		mustPut(t, s, key, key)
		checkContent(t, s, key, key)
	}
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

func TestLocalCancelledContext(t *testing.T) {
	s, _ := newTestLocal(t)
	mustPut(t, s, "a", "x")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.Open(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Open = %v, want context.Canceled", err)
	}
	if _, err := s.Exists(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Exists = %v, want context.Canceled", err)
	}
	if err := s.Delete(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Delete = %v, want context.Canceled", err)
	}
	checkContent(t, s, "a", "x")
}

func TestLocalConcurrentPuts(t *testing.T) {
	s, dir := newTestLocal(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			content := bytes.Repeat([]byte{byte('a' + i)}, 100_000)
			if err := s.Put(t.Context(), "x/y", bytes.NewReader(content), int64(len(content))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	f, _, err := s.Open(t.Context(), "x/y")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100_000 || bytes.Count(got, got[:1]) != len(got) {
		t.Error("the stored object mixes several writes")
	}
	checkFiles(t, dir, "x/y")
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
