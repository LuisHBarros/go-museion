package settings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

// cleanupTest cleans up the backends of a testEnv, whose files are older than a day unless
// they are touched.
type cleanupTest struct {
	*testEnv
	t *testing.T
}

func newCleanupTest(t *testing.T) *cleanupTest {
	t.Helper()
	c := &cleanupTest{newTestEnv(t), t}
	c.configureS3(t, false)
	c.svc.cleaner.now = func() time.Time { return time.Now().Add(orphanAge + time.Minute) }
	return c
}

func (c *cleanupTest) put(store storage.Storage, keys ...string) {
	c.t.Helper()
	for _, key := range keys {
		if err := store.Put(c.t.Context(), key, strings.NewReader("12345"), 5); err != nil {
			c.t.Fatal(err)
		}
	}
}

// run runs a cleanup to its end.
func (c *cleanupTest) run(opts CleanupOptions) CleanupStatus {
	c.t.Helper()
	if _, err := c.svc.StartCleanup(sudoContext(c.t), opts); err != nil {
		c.t.Fatal(err)
	}
	<-c.svc.cleaner.done
	return c.svc.CleanupStatus()
}

func (c *cleanupTest) check(store storage.Storage, want bool, keys ...string) {
	c.t.Helper()
	for _, key := range keys {
		if ok, err := store.Exists(c.t.Context(), key); ok != want || err != nil {
			c.t.Errorf("%s: exists = %v, %v; want %v", key, ok, err, want)
		}
	}
}

func TestCleanup(t *testing.T) {
	c := newCleanupTest(t)
	c.catalog.add(api.StoredFiles{
		BookID: 1, StorageKey: "books/a.epub", StorageBackend: storage.BackendLocal,
		CoverKey: "covers/u/v/600.jpg", CoverBackend: storage.BackendS3,
	})
	keepLocal := []string{"books/a.epub", "manual.epub", "booksmark/x.epub", "tmp/ingest-1"}
	orphansLocal := []string{"books/gone.epub", "covers/u/v/600.jpg", "covers/u/v/300.jpg", "books/.put-1.tmp"}
	keepS3 := []string{"covers/u/v/600.jpg", "covers/u/v/300.jpg", "other/books/x.epub"}
	orphansS3 := []string{"books/a.epub", "covers/u/old/600.jpg"}
	c.put(c.local, append(keepLocal, orphansLocal...)...)
	c.put(c.s3, append(keepS3, orphansS3...)...)

	want := CleanupStatus{State: MoveDone, DryRun: true, Scanned: 9, Orphans: 6, OrphanBytes: 30}
	check := func(got, want CleanupStatus) {
		t.Helper()
		if got.StartedAt == nil || got.FinishedAt == nil {
			t.Errorf("status has no times: %+v", got)
		}
		got.StartedAt, got.FinishedAt = nil, nil
		if got != want {
			t.Errorf("status = %+v, want %+v", got, want)
		}
	}
	check(c.run(CleanupOptions{DryRun: true}), want)
	c.check(c.local, true, orphansLocal...)
	c.check(c.s3, true, orphansS3...)

	want.DryRun, want.Deleted = false, 6
	check(c.run(CleanupOptions{}), want)
	c.check(c.local, false, orphansLocal...)
	c.check(c.s3, false, orphansS3...)
	c.check(c.local, true, keepLocal...)
	c.check(c.s3, true, keepS3...)
}

// keep stores an old file that a book has, so that the database does not look like the
// wrong one.
func (c *cleanupTest) keep(key string) {
	c.t.Helper()
	c.put(c.local, key)
	c.catalog.add(api.StoredFiles{BookID: 1000, StorageKey: key, StorageBackend: storage.BackendLocal})
}

func TestCleanupKeepsNewFiles(t *testing.T) {
	c := newCleanupTest(t)
	c.svc.cleaner.now = time.Now
	c.put(c.local, "books/new.epub", "books/old.epub")
	c.keep("books/used.epub")
	old := time.Now().Add(-orphanAge - time.Hour)
	for _, key := range []string{"books/old.epub", "books/used.epub"} {
		if err := os.Chtimes(filepath.Join(c.localDir, key), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if got := c.run(CleanupOptions{}); got.Scanned != 3 || got.Orphans != 1 || got.Deleted != 1 {
		t.Errorf("status = %+v", got)
	}
	c.check(c.local, true, "books/new.epub")
	c.check(c.local, false, "books/old.epub")
}

// With the wrong database every file looks unused.
// With an empty catalog, as on the wrong database, not even a small library is deleted.
func TestCleanupStopsAtManyOrphans(t *testing.T) {
	for _, files := range []int{1, 50, 100} {
		t.Run(strconv.Itoa(files)+" files", func(t *testing.T) { cleanupOfAnEmptyCatalog(t, files) })
	}
}

func cleanupOfAnEmptyCatalog(t *testing.T, files int) {
	t.Helper()
	c := newCleanupTest(t)
	for i := range files {
		c.put(c.local, fmt.Sprintf("books/%d", i))
	}
	got := c.run(CleanupOptions{})
	if got.State != MoveFailed || got.Deleted != 0 || !strings.Contains(got.LastError, "suspiciously many") {
		t.Errorf("status = %+v, want it stopped", got)
	}
	if got := c.run(CleanupOptions{DryRun: true}); got.State != MoveDone || got.Orphans != int64(files) {
		t.Errorf("dry run = %+v, want it to count them", got)
	}
	if got := c.run(CleanupOptions{Force: true}); got.State != MoveDone || got.Deleted != int64(files) {
		t.Errorf("forced = %+v, want all deleted", got)
	}
}

// Up to 50 orphans are deleted if some file has a book, whatever part of them they are.
func TestCleanupOfASmallLibrary(t *testing.T) {
	c := newCleanupTest(t)
	c.put(c.local, "books/used")
	c.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "books/used", StorageBackend: storage.BackendLocal})
	for i := range 50 {
		c.put(c.local, fmt.Sprintf("books/%d", i))
	}
	if got := c.run(CleanupOptions{}); got.State != MoveDone || got.Deleted != 50 {
		t.Errorf("status = %+v, want 50 deleted", got)
	}
}

// Over 50 orphans are fine when they are a small part of the files.
func TestCleanupOfALargeLibrary(t *testing.T) {
	c := newCleanupTest(t)
	for i := range 300 {
		key := fmt.Sprintf("books/%d", i)
		c.put(c.local, key)
		if i >= 60 { // exactly 20% are not in use
			c.catalog.add(api.StoredFiles{BookID: int64(i), StorageKey: key, StorageBackend: storage.BackendLocal})
		}
	}
	if got := c.run(CleanupOptions{}); got.State != MoveDone || got.Deleted != 60 {
		t.Errorf("status = %+v, want 60 deleted", got)
	}
}

// listHook runs after once the files are listed.
type listHook struct {
	storage.Storage
	after     func()
	deleteErr error
}

func (h *listHook) List(ctx context.Context, prefix string, fn func(string, storage.ObjectInfo) error) error {
	err := h.Storage.List(ctx, prefix, fn)
	if prefix == api.CoverKeyPrefix && h.after != nil {
		h.after()
	}
	return err
}

func (h *listHook) Delete(ctx context.Context, key string) error {
	if h.deleteErr != nil {
		return h.deleteErr
	}
	return h.Storage.Delete(ctx, key)
}

// lookupHook runs after once the first files are looked up.
type lookupHook struct {
	api.Catalog
	after func()
}

func (h *lookupHook) KeysInUse(ctx context.Context, backend string, keys []string) (map[string]bool, error) {
	used, err := h.Catalog.KeysInUse(ctx, backend, keys)
	if after := h.after; after != nil {
		h.after = nil
		after()
	}
	return used, err
}

// What was an orphan in the list can have a book, or be new, once it is its turn.
func TestCleanupChecksAgainBeforeEachDelete(t *testing.T) {
	c := newCleanupTest(t)
	c.put(c.local, "books/used", "books/gone", "books/orphan")
	c.keep("books/kept")
	lookup := &lookupHook{Catalog: c.catalog, after: func() {
		c.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "books/used", StorageBackend: storage.BackendLocal})
		if err := c.local.Delete(t.Context(), "books/gone"); err != nil {
			t.Error(err)
		}
	}}
	c.svc.cleaner.catalog = lookup
	hook := &listHook{Storage: c.local}
	if err := c.registry.Set(storage.BackendLocal, hook); err != nil {
		t.Fatal(err)
	}
	if got := c.run(CleanupOptions{}); got.State != MoveDone || got.Orphans != 3 || got.Deleted != 1 || got.Failed != 0 {
		t.Errorf("status = %+v, want 1 of 3 deleted", got)
	}
	c.check(c.local, true, "books/used")
	c.check(c.local, false, "books/orphan")

	c.put(c.local, "books/stuck")
	hook.deleteErr = errors.New("read-only disk")
	if got := c.run(CleanupOptions{}); got.State != MoveDone || got.Failed != 1 || got.LastError != "read-only disk" {
		t.Errorf("status = %+v, want 1 failed", got)
	}
	lookup.after = func() { c.svc.cleaner.now = time.Now } // as if stored again just now
	hook.deleteErr = nil
	if got := c.run(CleanupOptions{}); got.Deleted != 0 || got.Failed != 0 {
		t.Errorf("status = %+v, want the new file kept", got)
	}
	c.check(c.local, true, "books/stuck")
}

func TestCleanupDatabaseError(t *testing.T) {
	c := newCleanupTest(t)
	c.put(c.local, "books/a")
	c.catalog.listErr = errors.New("database gone")
	if got := c.run(CleanupOptions{Force: true}); got.State != MoveFailed || !strings.Contains(got.LastError, "database gone") {
		t.Errorf("status = %+v, want it failed", got)
	}
	c.check(c.local, true, "books/a")
}

// Both work on copies that no book records, so only one runs at a time.
func TestCleanupAndMoveExcludeEachOther(t *testing.T) {
	c := newCleanupTest(t)
	c.configureS3(t, true)
	addBook(t, c.testEnv, 2, c.local)
	startGated(t, c.testEnv)
	if _, err := c.svc.StartCleanup(sudoContext(t), CleanupOptions{}); !errors.Is(err, ErrMoveRunning) {
		t.Errorf("cleanup during a move: %v, want ErrMoveRunning", err)
	}
	if _, err := c.svc.CancelMove(sudoContext(t)); err != nil {
		t.Fatal(err)
	}

	listed, goOn := make(chan struct{}), make(chan struct{})
	if err := c.registry.Set(storage.BackendLocal, &listHook{Storage: c.local, after: func() { close(listed); <-goOn }}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.svc.StartCleanup(sudoContext(t), CleanupOptions{}); err != nil {
		t.Fatal(err)
	}
	<-listed
	_, moveErr := c.svc.StartMove(sudoContext(t), storage.BackendS3)
	_, againErr := c.svc.StartCleanup(sudoContext(t), CleanupOptions{})
	_, updateErr := c.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal})
	for _, err := range []error{moveErr, againErr, updateErr} {
		if !errors.Is(err, ErrCleanupRunning) {
			t.Errorf("during a cleanup: %v, want ErrCleanupRunning", err)
		}
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); c.svc.cleaner.Stop() }()
	close(goOn)
	<-stopped
	if _, err := c.svc.StartCleanup(sudoContext(t), CleanupOptions{}); !errors.Is(err, ErrMoverStopped) {
		t.Errorf("after Stop: %v, want ErrMoverStopped", err)
	}
}

func TestScheduledCleanup(t *testing.T) {
	e := newTestEnv(t)
	if err := e.local.Put(t.Context(), "books/orphan", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	if err := e.local.Put(t.Context(), "books/used", strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
	e.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "books/used", StorageBackend: storage.BackendLocal})
	synctest.Test(t, func(t *testing.T) {
		cleaner := NewCleaner(e.registry, e.catalog, discard)
		cleaner.now = func() time.Time { return time.Now().AddDate(100, 0, 0) } // synctest starts in 2000
		svc := &Service{registry: e.registry, catalog: e.catalog, log: discard, cleaner: cleaner, mover: NewMover(e.registry, e.catalog, discard)}
		opts := &changingOptions{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); svc.Run(ctx, opts) }()

		time.Sleep(1000 * time.Hour)
		synctest.Wait()
		if got := svc.CleanupStatus(); got.State != MoveIdle {
			t.Errorf("turned off, but %+v", got)
		}
		opts.set(2 * time.Hour)
		time.Sleep(119 * time.Minute)
		synctest.Wait()
		if got := svc.CleanupStatus(); got.State != MoveIdle {
			t.Errorf("before the interval: %+v", got)
		}
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		if got := svc.CleanupStatus(); got.State != MoveDone || got.DryRun || got.Deleted != 1 {
			t.Errorf("after the interval: %+v, want the orphan deleted", got)
		}
		cancel()
		<-done
	})
}

func TestCleanupEndpoints(t *testing.T) {
	a := newTestAPI(t)
	var got CleanupStatus
	a.do(t, "GET", "storage/cleanup", "", http.StatusOK, &got)
	if got.State != MoveIdle {
		t.Errorf("status = %+v", got)
	}
	a.do(t, "POST", "storage/cleanup", `{}`, http.StatusAccepted, &got)
	if got.State != MoveRunning || !got.DryRun || got.StartedAt == nil {
		t.Errorf("started %+v, want a dry run by default", got)
	}
	<-a.svc.cleaner.done
	a.do(t, "POST", "storage/cleanup", `{"dry_run":false,"force":true}`, http.StatusAccepted, &got)
	if got.DryRun {
		t.Error("dry_run false was ignored")
	}
	<-a.svc.cleaner.done
	a.do(t, "POST", "storage/cleanup", `{"dry":false}`, http.StatusBadRequest, nil)
}

func TestCleanupConflicts(t *testing.T) {
	a := newTestAPI(t)
	listed, goOn := make(chan struct{}), make(chan struct{})
	if err := a.registry.Set(storage.BackendLocal, &listHook{Storage: a.local, after: func() { close(listed); <-goOn }}); err != nil {
		t.Fatal(err)
	}
	a.do(t, "POST", "storage/cleanup", `{}`, http.StatusAccepted, nil)
	<-listed
	for request, body := range map[string]string{
		"POST storage/cleanup": `{"dry_run":false}`,
		"POST storage/migrate": `{"target":"local"}`,
		"PUT storage":          `{"active_backend":"local"}`,
	} {
		method, path, _ := strings.Cut(request, " ")
		a.fails(t, method, path, body, http.StatusConflict, "being cleaned up")
	}
	close(goOn)
	<-a.svc.cleaner.done
	checkAudit(t, a.conn) // nothing changed
}
