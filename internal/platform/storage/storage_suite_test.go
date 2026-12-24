package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// runStorageTests checks the Storage contract on stores made by newStore, each one
// empty. reopen returns a new store over the same objects as the given one.
func runStorageTests(t *testing.T, newStore func(t *testing.T) Storage, reopen func(t *testing.T, s Storage) Storage) {
	tests := []struct {
		name string
		test func(t *testing.T, s Storage)
	}{
		{"PutAndOpen", testPutAndOpen},
		{"OpenSeeks", testOpenSeeks},
		{"FailedPutKeepsPreviousContent", testFailedPutKeepsPreviousContent},
		{"PutStopsOnCancel", testPutStopsOnCancel},
		{"Delete", testDelete},
		{"Missing", testMissing},
		{"List", testList},
		{"InvalidKeys", testInvalidKeys},
		{"UnusualKeys", testUnusualKeys},
		{"CancelledContext", testCancelledContext},
		{"ConcurrentPuts", testConcurrentPuts},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.test(t, newStore(t)) })
	}
	t.Run("Reopen", func(t *testing.T) {
		s := newStore(t)
		mustPut(t, s, "a/b", "kept")
		checkContent(t, reopen(t, s), "a/b", "kept")
	})
}

func mustPut(t *testing.T, s Storage, key, content string) {
	t.Helper()
	if err := s.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func checkContent(t *testing.T, s Storage, key, want string) {
	t.Helper()
	f, info, err := s.Open(t.Context(), key)
	if err != nil {
		t.Fatalf("Open(%q): %v", key, err)
	}
	defer func() { _ = f.Close() }()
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

func checkMissing(t *testing.T, s Storage, key string) {
	t.Helper()
	if ok, err := s.Exists(t.Context(), key); ok || err != nil {
		t.Errorf("Exists(%q) = %v, %v, want false", key, ok, err)
	}
}

func testPutAndOpen(t *testing.T, s Storage) {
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
	if err := s.Put(t.Context(), "unknown-empty", strings.NewReader(""), -1); err != nil {
		t.Fatal(err)
	}
	checkContent(t, s, "unknown-empty", "")
}

func testOpenSeeks(t *testing.T, s Storage) {
	mustPut(t, s, "a", "0123456789")
	f, _, err := s.Open(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	read := func(n int) string {
		t.Helper()
		buf := make([]byte, n)
		n, err := io.ReadFull(f, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		return string(buf[:n])
	}
	seek := func(offset int64, whence int, want int64) {
		t.Helper()
		if got, err := f.Seek(offset, whence); err != nil || got != want {
			t.Fatalf("Seek(%d, %d) = %d, %v, want %d", offset, whence, got, err, want)
		}
	}
	seek(-3, io.SeekEnd, 7)
	if got := read(10); got != "789" {
		t.Errorf("read after seek from the end = %q, want 789", got)
	}
	seek(0, io.SeekStart, 0)
	if got := read(4); got != "0123" {
		t.Errorf("read from the start = %q, want 0123", got)
	}
	seek(2, io.SeekCurrent, 6)
	if got := read(2); got != "67" {
		t.Errorf("read after seek from here = %q, want 67", got)
	}
	seek(0, io.SeekCurrent, 8) // does not move
	if got := read(10); got != "89" {
		t.Errorf("read after seek of 0 = %q, want 89", got)
	}
	seek(20, io.SeekStart, 20)
	if n, err := f.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Errorf("read past the end = %d, %v, want io.EOF", n, err)
	}
	if _, err := f.Seek(-1, io.SeekStart); err == nil {
		t.Error("seek to a negative position succeeded")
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

func testFailedPutKeepsPreviousContent(t *testing.T, s Storage) {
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
	mustPut(t, s, "a/b", "previous")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			checkMissing(t, s, "a/new")
		})
	}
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

func testPutStopsOnCancel(t *testing.T, s Storage) {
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
	checkMissing(t, s, "a")
}

func testDelete(t *testing.T, s Storage) {
	mustPut(t, s, "a/b", "x")
	mustPut(t, s, "a/c", "y")
	for range 2 { // the second time it is missing
		if err := s.Delete(t.Context(), "a/b"); err != nil {
			t.Fatal(err)
		}
	}
	checkMissing(t, s, "a/b")

	for _, key := range []string{"a", "a/c/d", "no/such"} {
		if err := s.Delete(t.Context(), key); err != nil {
			t.Errorf("Delete(%q) = %v, want nil", key, err)
		}
	}
	checkContent(t, s, "a/c", "y")
}

func testMissing(t *testing.T, s Storage) {
	mustPut(t, s, "a/b", "x")
	for _, key := range []string{"missing", "no/such/key", "a", "a/b/c"} {
		f, _, err := s.Open(t.Context(), key)
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q) = %v, want ErrNotFound", key, err)
		}
		if f != nil {
			t.Errorf("Open(%q) returned a file with the error", key)
		}
		checkMissing(t, s, key)
	}
	if ok, err := s.Exists(t.Context(), "a/b"); !ok || err != nil {
		t.Errorf("Exists of a stored key = %v, %v, want true", ok, err)
	}
}

func testInvalidKeys(t *testing.T, s Storage) {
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
}

// Names that only look dangerous are fine.
func testUnusualKeys(t *testing.T, s Storage) {
	for _, key := range []string{"..a", "a..b/c", "...", "livro é 本.pdf", ".hidden", "a b+c%d?e#f"} {
		mustPut(t, s, key, key)
		checkContent(t, s, key, key)
	}
}

func testCancelledContext(t *testing.T, s Storage) {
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

func testConcurrentPuts(t *testing.T, s Storage) {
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
	defer func() { _ = f.Close() }()
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 100_000 || bytes.Count(got, got[:1]) != len(got) {
		t.Error("the stored object mixes several writes")
	}
}

func testList(t *testing.T, s Storage) {
	list := func(prefix string) (keys []string) {
		t.Helper()
		err := s.List(t.Context(), prefix, func(key string, info ObjectInfo) error {
			if info.Size != int64(len(key)) || time.Since(info.ModTime) > time.Hour {
				t.Errorf("%s: %+v, want its size and time", key, info)
			}
			keys = append(keys, key)
			return nil
		})
		if err != nil {
			t.Errorf("List(%q): %v", prefix, err)
		}
		slices.Sort(keys)
		return keys
	}
	if got := list("books/"); len(got) != 0 {
		t.Errorf("empty storage has %q", got)
	}
	want := []string{"books/a b", "books/ab/cd/1", "books/ab/cd/2", "books/ab/x", "books/z"}
	for _, key := range append([]string{"booksmark", "covers/1/300.jpg", "top"}, want...) {
		mustPut(t, s, key, key)
	}
	if got := list("books/"); !slices.Equal(got, want) {
		t.Errorf("List = %q, want %q", got, want)
	}
	if got := list("books/ab/cd/"); !slices.Equal(got, want[1:3]) {
		t.Errorf("List of a subfolder = %q, want %q", got, want[1:3])
	}

	errStop, calls := errors.New("stop"), 0
	err := s.List(t.Context(), "books/", func(string, ObjectInfo) error { calls++; return errStop })
	if !errors.Is(err, errStop) || calls != 1 {
		t.Errorf("fn failed: %v after %d calls, want its error after 1", err, calls)
	}
	if err := s.List(t.Context(), "../", nil); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("invalid prefix: %v, want ErrInvalidKey", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.List(ctx, "books/", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
