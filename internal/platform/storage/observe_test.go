package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// brokenStore fails every operation with err, except Open if reader is set.
type brokenStore struct {
	err    error
	reader io.ReadSeekCloser
}

func (s brokenStore) Put(context.Context, string, io.Reader, int64) error { return s.err }
func (s brokenStore) Delete(context.Context, string) error                { return s.err }
func (s brokenStore) Exists(context.Context, string) (bool, error)        { return false, s.err }
func (s brokenStore) List(context.Context, string, func(string, ObjectInfo) error) error {
	return s.err
}

func (s brokenStore) Open(context.Context, string) (io.ReadSeekCloser, ObjectInfo, error) {
	if s.reader != nil {
		return s.reader, ObjectInfo{}, nil
	}
	return nil, ObjectInfo{}, s.err
}

type brokenReader struct{ io.ReadSeekCloser }

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// useAll runs every operation of the S3 backend in r and returns what was reported.
func useAll(t *testing.T, s Storage) []string {
	t.Helper()
	local, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	r := NewObservedRegistry(local, func(backend, operation string) { got = append(got, backend+" "+operation) })
	if err := r.Set(BackendS3, s); err != nil {
		t.Fatal(err)
	}
	s, err = r.Get(BackendS3)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Put(t.Context(), "k", strings.NewReader(""), 0)
	if f, _, err := s.Open(t.Context(), "k"); err == nil {
		_, _ = f.Read(make([]byte, 1))
		_, _ = f.Read(make([]byte, 1))
	}
	_ = s.Delete(t.Context(), "k")
	_, _ = s.Exists(t.Context(), "k")
	return got
}

func TestObservedErrors(t *testing.T) {
	broken := errors.New("disk on fire")
	if got, want := useAll(t, brokenStore{err: broken}), []string{"s3 put", "s3 open", "s3 delete", "s3 exists"}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	if got, want := useAll(t, brokenStore{reader: brokenReader{}}), []string{"s3 read"}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	for _, err := range []error{ErrNotFound, ErrInvalidKey, context.Canceled} {
		if got := useAll(t, brokenStore{err: err}); len(got) != 0 {
			t.Errorf("%v was reported: %v", err, got)
		}
	}
}

// The files of the local backend must stay *os.File: see observed.Open.
func TestObservedLocalFile(t *testing.T) {
	local, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, s := NewObservedRegistry(local, func(string, string) {}).Active()
	if err := s.Put(t.Context(), "k", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	f, _, err := s.Open(t.Context(), "k")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, ok := f.(*os.File); !ok {
		t.Errorf("a local file is a %T, want an *os.File", f)
	}
}
