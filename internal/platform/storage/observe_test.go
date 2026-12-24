package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"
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
	_ = s.List(t.Context(), "k/", func(string, ObjectInfo) error { return nil })
	return got
}

func TestObservedErrors(t *testing.T) {
	broken := errors.New("disk on fire")
	if got, want := useAll(t, brokenStore{err: broken}), []string{"s3 put", "s3 open", "s3 delete", "s3 exists", "s3 list"}; !slices.Equal(got, want) {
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

// Whatever a Storage does can fail, so a new method needs a name in Operations and a place
// in observed, which otherwise passes it on without a word. It does not see errors that come
// later, while reading: TestObservedErrors does.
func TestEveryOperationIsObserved(t *testing.T) {
	storage, failure := reflect.TypeFor[Storage](), reflect.TypeFor[error]()
	for method := range storage.Methods() {
		if n := method.Type.NumOut(); n == 0 || method.Type.Out(n-1) != failure {
			continue
		}
		var got []string
		s := &observed{
			Storage: brokenStore{err: errors.New("disk on fire")}, backend: BackendS3,
			onError: func(_, operation string) { got = append(got, operation) },
		}
		args := []reflect.Value{reflect.ValueOf(t.Context())}
		for i := 1; i < method.Type.NumIn(); i++ {
			args = append(args, reflect.Zero(method.Type.In(i)))
		}
		reflect.ValueOf(s).MethodByName(method.Name).Call(args)
		if want := strings.ToLower(method.Name); !slices.Equal(got, []string{want}) || !slices.Contains(Operations, want) {
			t.Errorf("errors of Storage.%s are not observed: reported %v, and Operations are %v", method.Name, got, Operations)
		}
	}
}

// An error of the callback ends the list, but the storage did nothing wrong.
func TestObservedListCallback(t *testing.T) {
	local, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, s := NewObservedRegistry(local, func(_, operation string) { t.Errorf("%s was reported", operation) }).Active()
	if err := s.Put(t.Context(), "books/k", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	enough := errors.New("seen enough")
	var keys []string
	err = s.List(t.Context(), "books/", func(key string, _ ObjectInfo) error {
		keys = append(keys, key)
		return enough
	})
	if !errors.Is(err, enough) || !slices.Equal(keys, []string{"books/k"}) {
		t.Errorf("List = %v after %v, want the error of the callback after books/k", err, keys)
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
