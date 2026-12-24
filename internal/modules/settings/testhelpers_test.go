package settings

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/storage"
)

var discard = slog.New(slog.DiscardHandler)

func newTestLocal(t *testing.T) *storage.Local {
	t.Helper()
	s, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// sudoContext is the context of a request by the sudo root.
func sudoContext(t *testing.T) context.Context {
	t.Helper()
	return withSudo(t.Context())
}

func withSudo(ctx context.Context) context.Context {
	return authapi.WithPrincipal(ctx, authapi.Principal{UserID: 1, Username: "root", Role: authapi.RoleSudo, ClientIP: "192.0.2.1"})
}

// fixedOptions are server options that do not change.
type fixedOptions settingsapi.ServerOptions

func (o fixedOptions) Current() settingsapi.ServerOptions { return settingsapi.ServerOptions(o) }

// changingOptions are server options whose cleanup interval changes.
type changingOptions struct{ every atomic.Int64 }

func (o *changingOptions) set(d time.Duration) { o.every.Store(int64(d)) }

func (o *changingOptions) Current() settingsapi.ServerOptions {
	return settingsapi.ServerOptions{CleanupInterval: time.Duration(o.every.Load())}
}

// fakeS3 is a local folder that stands for an S3 bucket. Check returns checkErr.
type fakeS3 struct {
	*storage.Local
	checkErr error
}

func (f *fakeS3) Check(context.Context) error { return f.checkErr }

// testEnv is a Service over a database, a fake catalog and two local folders, the
// "local" and the "s3" backends.
type testEnv struct {
	svc      *Service
	conn     *sql.DB
	registry *storage.Registry
	catalog  *fakeCatalog
	local    *storage.Local
	localDir string
	s3       *fakeS3

	mu          sync.Mutex
	credentials bool
	newS3Err    error
	opened      []storage.S3Options
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	conn, dialect := dbtest.Open(t)
	localDir := t.TempDir()
	local, err := storage.NewLocal(localDir)
	if err != nil {
		t.Fatal(err)
	}
	e := &testEnv{
		conn:        conn,
		local:       local,
		localDir:    localDir,
		s3:          &fakeS3{Local: newTestLocal(t)},
		catalog:     newFakeCatalog(),
		credentials: true,
	}
	e.registry = storage.NewRegistry(e.local)
	e.svc = NewService(conn, dialect, e.registry, e.catalog, nil, discard)
	e.svc.newS3 = func(_ context.Context, opts storage.S3Options) (s3Storage, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.newS3Err != nil {
			return nil, e.newS3Err
		}
		e.opened = append(e.opened, opts)
		return e.s3, nil
	}
	e.svc.credentialsAvailable = func(context.Context) bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.credentials
	}
	t.Cleanup(e.svc.mover.Stop)
	return e
}

func (e *testEnv) setCredentials(ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.credentials = ok
}

func (e *testEnv) setNewS3Err(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.newS3Err = err
}

// configureS3 saves S3 settings with the bucket "books", active or not.
func (e *testEnv) configureS3(t *testing.T, active bool) {
	t.Helper()
	in := StorageSettings{ActiveBackend: storage.BackendLocal, S3: S3Settings{Bucket: "books", Region: "eu-west-1"}}
	if active {
		in.ActiveBackend = storage.BackendS3
	}
	if _, err := e.svc.Update(sudoContext(t), in); err != nil {
		t.Fatal(err)
	}
}

// fakeCatalog keeps where the files of some books are. beforeMove, if set, runs
// before each MoveFile and MoveCover, once the files are copied.
type fakeCatalog struct {
	api.Catalog // what is not implemented here panics

	mu         sync.Mutex
	books      map[int64]api.StoredFiles
	listErr    error
	beforeMove func(id int64, key string)
}

func newFakeCatalog() *fakeCatalog { return &fakeCatalog{books: map[int64]api.StoredFiles{}} }

func (c *fakeCatalog) add(f api.StoredFiles) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.books[f.BookID] = f
}

func (c *fakeCatalog) remove(id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.books, id)
}

func (c *fakeCatalog) get(t *testing.T, id int64) api.StoredFiles {
	t.Helper()
	f, err := c.BookFiles(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (c *fakeCatalog) BookIDBySHA256(context.Context, string) (int64, bool, error) {
	return 0, false, errors.New("not implemented")
}

func (c *fakeCatalog) ImportBook(context.Context, api.BookDraft) (id int64, uid string, err error) {
	return 0, "", errors.New("not implemented")
}

func (c *fakeCatalog) SetCover(_ context.Context, id int64, uid, key, backend string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.books[id]
	if !ok || f.BookUID != uid {
		return api.ErrNotFound
	}
	f.CoverKey, f.CoverBackend = key, backend
	c.books[id] = f
	return nil
}

func (c *fakeCatalog) BookFiles(_ context.Context, id int64) (api.StoredFiles, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.books[id]
	if !ok {
		return api.StoredFiles{}, api.ErrNotFound
	}
	return f, nil
}

func (c *fakeCatalog) KeysInUse(_ context.Context, backend string, keys []string) (map[string]bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listErr != nil {
		return nil, c.listErr
	}
	used := map[string]bool{}
	for _, f := range c.books {
		for _, key := range keys {
			if f.StorageBackend == backend && f.StorageKey == key ||
				f.CoverBackend == backend && f.CoverKey == api.CoverKeyNextTo(key, api.CoverLargeWidth) {
				used[key] = true
			}
		}
	}
	return used, nil
}

func notOn(f api.StoredFiles, target string) bool {
	return f.StorageBackend != target || f.CoverKey != "" && f.CoverBackend != target
}

func (c *fakeCatalog) FilesToMove(_ context.Context, target string, afterID int64, limit int) ([]api.StoredFiles, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listErr != nil {
		return nil, c.listErr
	}
	var out []api.StoredFiles
	for _, f := range c.books {
		if f.BookID > afterID && notOn(f, target) {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b api.StoredFiles) int { return int(a.BookID - b.BookID) })
	return out[:min(limit, len(out))], nil
}

func (c *fakeCatalog) CountFilesToMove(_ context.Context, target string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var n int64
	for _, f := range c.books {
		if notOn(f, target) {
			n++
		}
	}
	return n, nil
}

func (c *fakeCatalog) MoveFile(_ context.Context, book api.StoredFiles, to string) error {
	return c.move(book, book.StorageKey, func(f *api.StoredFiles) bool {
		ok := f.StorageKey == book.StorageKey && f.StorageBackend == book.StorageBackend
		if ok {
			f.StorageBackend = to
		}
		return ok
	})
}

func (c *fakeCatalog) MoveCover(_ context.Context, book api.StoredFiles, to string) error {
	return c.move(book, book.CoverKey, func(f *api.StoredFiles) bool {
		ok := f.CoverKey == book.CoverKey && f.CoverBackend == book.CoverBackend
		if ok {
			f.CoverBackend = to
		}
		return ok
	})
}

func (c *fakeCatalog) move(book api.StoredFiles, key string, change func(*api.StoredFiles) bool) error {
	if c.beforeMove != nil {
		c.beforeMove(book.BookID, key)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.books[book.BookID]
	if !ok {
		return api.ErrNotFound
	}
	if f.BookUID != book.BookUID || !change(&f) {
		return api.ErrChanged
	}
	c.books[book.BookID] = f
	return nil
}

// put stores content under key in s.
func put(t *testing.T, s storage.Storage, key, content string) {
	t.Helper()
	if err := s.Put(t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
}

// content returns what s has under key, or "" if nothing.
func content(t *testing.T, s storage.Storage, key string) string {
	t.Helper()
	r, _, err := s.Open(t.Context(), key)
	if errors.Is(err, storage.ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// waitMove waits for the running move of m to end and returns its status.
func waitMove(t *testing.T, m *Mover) MoveStatus {
	t.Helper()
	m.mu.Lock()
	done := m.done
	m.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the move did not end")
		}
	}
	return m.Status()
}

// gatedStorage wraps a Storage; a Put of the key blocks until gate is closed or
// ctx is cancelled, after telling entered.
type gatedStorage struct {
	storage.Storage
	key     string
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
}

func (g *gatedStorage) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if key == g.key {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.Storage.Put(ctx, key, r, size)
}

// corruptStorage wraps a Storage and stores the content of a Put reversed: the
// same size, another hash.
type corruptStorage struct{ storage.Storage }

func (c corruptStorage) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	slices.Reverse(b)
	return c.Storage.Put(ctx, key, bytes.NewReader(b), size)
}
