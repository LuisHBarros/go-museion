package ingest

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/storage"
)

// memCatalog is an api.Catalog in memory. importErr, if set, makes every import
// fail after calling onImport. Like a real one, it fails if its context is done.
type memCatalog struct {
	api.Catalog // what is not implemented here panics

	mu        sync.Mutex
	books     []api.BookDraft // the id of a book is its index + 1
	importErr error
	imports   int   // calls to ImportBook
	lookups   int   // calls to BookIDBySHA256
	lookupErr error // of the lookups after an import
	onImport  func()
}

func (c *memCatalog) BookIDBySHA256(ctx context.Context, sum string) (int64, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lookups++
	if c.imports > 0 && c.lookupErr != nil {
		return 0, false, c.lookupErr
	}
	i := slices.IndexFunc(c.books, func(b api.BookDraft) bool { return b.SHA256 == sum })
	return int64(i + 1), i >= 0, nil
}

func (c *memCatalog) ImportBook(ctx context.Context, d api.BookDraft) (id int64, uid string, err error) {
	if c.onImport != nil {
		c.onImport()
	}
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.imports++
	if c.importErr != nil {
		return 0, "", c.importErr
	}
	if slices.Contains(d.GenreIDs, 404) {
		return 0, "", &api.InputError{Field: "genre_ids", Reason: "has an unknown genre"}
	}
	c.books = append(c.books, d)
	return int64(len(c.books)), "uid of " + d.SHA256, nil
}

// RetryCoverJobs pretends that three jobs gave up.
func (c *memCatalog) RetryCoverJobs(context.Context) (int64, error) { return 3, c.importErr }

func (c *memCatalog) TotalSize(context.Context) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var n int64
	for _, b := range c.books {
		n += b.SizeBytes
	}
	return n, c.lookupErr
}

func (c *memCatalog) lookupCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookups
}

func (c *memCatalog) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.books)
}

// memStore is a storage.Storage in memory. putErr, if set, makes Put fail.
type memStore struct {
	mu     sync.Mutex
	files  map[string][]byte
	puts   int
	putErr error
}

func (s *memStore) Put(_ context.Context, key string, r io.Reader, size int64) error {
	if s.putErr != nil {
		return s.putErr
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(b)) != size {
		return errors.New("wrong size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = b
	s.puts++
	return nil
}

func (s *memStore) Open(context.Context, string) (io.ReadSeekCloser, storage.ObjectInfo, error) {
	return nil, storage.ObjectInfo{}, storage.ErrNotFound
}

func (s *memStore) List(context.Context, string, func(string, storage.ObjectInfo) error) error {
	return nil
}

func (s *memStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, key)
	return nil
}

func (s *memStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.files[key]
	return ok, nil
}

func (s *memStore) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.files))
}

// memCovers counts how often it is woken.
type memCovers struct{ woken atomic.Int32 }

func (c *memCovers) Wake() { c.woken.Add(1) }

// fakeOptions are server options that a test can change at any time.
type fakeOptions struct {
	cur atomic.Pointer[settingsapi.ServerOptions]
}

func newFakeOptions(o settingsapi.ServerOptions) *fakeOptions {
	f := &fakeOptions{}
	f.cur.Store(&o)
	return f
}

func (f *fakeOptions) Current() settingsapi.ServerOptions { return *f.cur.Load() }

func (f *fakeOptions) setUploadMaxBytes(n int64) {
	o := f.Current()
	o.UploadMaxBytes = n
	f.cur.Store(&o)
}

func (f *fakeOptions) setScanInterval(d time.Duration) {
	o := f.Current()
	o.ScanInterval = d
	f.cur.Store(&o)
}

type fixture struct {
	catalog *memCatalog
	store   *memStore // the local backend, active at first
	s3      *memStore // the S3 backend
	stores  *storage.Registry
	covers  *memCovers
	options *fakeOptions // upload cap testMaxBytes, scans off
	tmp     string
	svc     *Service
}

const testMaxBytes = 64 << 10

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		catalog: &memCatalog{},
		store:   &memStore{files: map[string][]byte{}},
		s3:      &memStore{files: map[string][]byte{}},
		covers:  &memCovers{},
		options: newFakeOptions(settingsapi.ServerOptions{UploadMaxBytes: testMaxBytes}),
		tmp:     filepath.Join(t.TempDir(), "tmp"),
	}
	f.stores = storage.NewRegistry(f.store)
	if err := f.stores.Set(storage.BackendS3, f.s3); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(f.stores, f.catalog, f.covers, f.options, Options{TempDir: f.tmp}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	return f
}

// checkNoTemp fails if an ingest left a temporary file behind.
func (f *fixture) checkNoTemp(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(f.tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%d temporary files left, first %q", len(entries), entries[0].Name())
	}
}

// comicFile returns a CBZ with this ComicInfo.xml and one page, which is not a real
// image. An empty info leaves ComicInfo.xml out.
func comicFile(t *testing.T, info string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := [][2]string{{"1.jpg", "page one"}}
	if info != "" {
		entries = append(entries, [2]string{"ComicInfo.xml", "<ComicInfo>" + info + "</ComicInfo>"})
	}
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(w, strings.NewReader(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func source(name string, body []byte) Source {
	return Source{Name: name, Reader: bytes.NewReader(body)}
}

// bookKey returns the storage key of a CBZ file.
func bookKey(body []byte) string {
	sum := sha256.Sum256(body)
	s := hex.EncodeToString(sum[:])
	return "books/" + s[:2] + "/" + s[2:4] + "/" + s + ".cbz"
}
