package ingest

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeTree(t *testing.T, files map[string][]byte) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func (f *fixture) scanner(paths ...string) *Scanner {
	return NewScanner(f.svc, paths, slog.New(slog.DiscardHandler))
}

func TestScan(t *testing.T) {
	one, two := comicFile(t, "<Title>One</Title>"), comicFile(t, "<Title>Two</Title>")
	files := map[string][]byte{
		"one.cbz":             one,
		"deep/er/TWO.CBZ":     two,
		"copy of one.cbz":     one,
		"fake.epub":           []byte("not an epub"),
		"huge.pdf":            append([]byte("%PDF-"), make([]byte, testMaxBytes)...),
		"notes.txt":           []byte("text"),
		".hidden.cbz":         comicFile(t, "<Title>Hidden</Title>"),
		".trash/deleted.cbz":  comicFile(t, "<Title>Deleted</Title>"),
		"folder.cbz/page.jpg": []byte("a folder named like a book"),
	}
	root := writeTree(t, files)
	f := newFixture(t)
	s := f.scanner(root, filepath.Join(root, "missing"))

	got, err := s.Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Failed: fake.epub, huge.pdf and the missing folder.
	if want := (ScanResult{Added: 2, Skipped: 1, Failed: 3}); got != want {
		t.Errorf("first scan = %+v, want %+v", got, want)
	}
	got, err = s.Scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := (ScanResult{Skipped: 3, Failed: 3}); got != want {
		t.Errorf("second scan = %+v, want %+v", got, want)
	}
	if f.catalog.count() != 2 || f.store.puts != 2 {
		t.Errorf("%d books and %d puts, want 2 and 2", f.catalog.count(), f.store.puts)
	}
	for name, body := range files {
		if left, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(left) != string(body) {
			t.Errorf("%s was changed: %v", name, err)
		}
	}
	f.checkNoTemp(t)
}

func TestScanStopsWhenCancelled(t *testing.T) {
	f := newFixture(t)
	root := writeTree(t, map[string][]byte{
		"1.cbz": comicFile(t, "<Title>1</Title>"), "2.cbz": comicFile(t, "<Title>2</Title>"), "3.cbz": comicFile(t, "<Title>3</Title>"),
	})
	ctx, cancel := context.WithCancel(t.Context())
	f.catalog.onImport = cancel
	if _, err := f.scanner(root).Scan(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if f.catalog.count() != 0 {
		t.Errorf("%d books, want 0", f.catalog.count())
	}
}

func TestScanHTTP(t *testing.T) {
	f := newFixture(t)
	root := writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "")})
	started, release := make(chan struct{}), make(chan struct{})
	f.catalog.onImport = func() { close(started); <-release }
	mux := f.mux(root)
	post := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/library/scan", nil))
		return rec
	}

	first := make(chan *httptest.ResponseRecorder)
	go func() { first <- post() }()
	<-started
	if rec := post(); rec.Code != http.StatusConflict {
		t.Errorf("second scan = %d %s, want 409", rec.Code, rec.Body)
	}
	close(release)
	rec := <-first
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != 200 || got != `{"added":1,"skipped":0,"failed":0}` {
		t.Errorf("first scan = %d %s", rec.Code, got)
	}
}

// fakeClock drives Scanner.Run: tick wakes it up as the minute ticker would.
type fakeClock struct {
	mu    sync.Mutex
	t     time.Time
	ticks chan time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// tick moves the clock forward by d and wakes Run up. It returns once Run has
// handled the tick, including the scan it may start.
func (c *fakeClock) tick(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
	c.ticks <- c.t
	// Run reads the next tick only after the scan of this one. The time has not
	// moved, so this tick cannot start a scan of its own.
	c.ticks <- c.t
}

// runScanner starts Run with a fake clock. It stops Run at the end of the test.
func (f *fixture) runScanner(t *testing.T, paths ...string) *fakeClock {
	t.Helper()
	c := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), ticks: make(chan time.Time)}
	s := f.scanner(paths...)
	s.now = c.now
	s.newTicker = func(d time.Duration) (<-chan time.Time, func()) {
		if d != time.Minute {
			t.Errorf("ticker every %v, want a minute", d)
		}
		return c.ticks, func() {}
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run did not return")
		}
	})
	c.ticks <- c.t // Run has made its first check
	return c
}

func TestScannerRunWithNothingToScan(t *testing.T) {
	f := newFixture(t)
	f.options.setScanInterval(time.Minute)
	f.scanner().Run(t.Context()) // returns at once
}

func TestScannerRunOff(t *testing.T) {
	f := newFixture(t)
	c := f.runScanner(t, writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "")}))
	for range 5 {
		c.tick(24 * time.Hour)
	}
	if n := f.catalog.lookupCount(); n != 0 {
		t.Errorf("%d scans, want none", n)
	}
}

func TestScannerRunEveryInterval(t *testing.T) {
	root := writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "")})
	f := newFixture(t)
	f.options.setScanInterval(15 * time.Minute)
	c := f.runScanner(t, root)
	if n := f.catalog.count(); n != 1 {
		t.Fatalf("%d books after the first check, want 1", n)
	}
	first := f.catalog.lookupCount()
	for range 14 {
		c.tick(time.Minute)
	}
	if n := f.catalog.lookupCount() - first; n != 0 {
		t.Fatalf("%d scans before the interval passed, want 0", n)
	}
	c.tick(time.Minute)
	if n := f.catalog.lookupCount() - first; n != 1 {
		t.Fatalf("%d scans once the interval passed, want 1", n)
	}
}

// The interval is read every minute, so a change applies without a restart.
func TestScannerRunFollowsChangedInterval(t *testing.T) {
	root := writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "")})
	f := newFixture(t)
	f.options.setScanInterval(time.Hour)
	c := f.runScanner(t, root) // the first scan, at minute 0, adds the book
	// Each later scan looks the book up once and skips it.
	first := f.catalog.lookupCount()
	rescans := func() int { return f.catalog.lookupCount() - first }
	c.tick(10 * time.Minute)
	if n := rescans(); n != 0 {
		t.Fatalf("%d scans before the hour, want 0", n)
	}
	f.options.setScanInterval(15 * time.Minute)
	c.tick(5 * time.Minute) // minute 15
	if n := rescans(); n != 1 {
		t.Fatalf("%d scans after shortening the interval, want 1", n)
	}
	f.options.setScanInterval(0)
	for range 4 {
		c.tick(time.Hour)
	}
	if n := rescans(); n != 1 {
		t.Fatalf("%d scans after turning scans off, want 1", n)
	}
	f.options.setScanInterval(30 * time.Minute)
	c.tick(time.Minute) // long past the last scan
	if n := rescans(); n != 2 {
		t.Errorf("%d scans after turning scans back on, want 2", n)
	}
}

func TestScanFollowsLinkedLibraryPath(t *testing.T) {
	root := writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "")})
	link := filepath.Join(t.TempDir(), "books")
	if err := os.Symlink(root, link); err != nil {
		t.Skip(err)
	}
	f := newFixture(t)
	got, err := f.scanner(link).Scan(t.Context())
	if want := (ScanResult{Added: 1}); err != nil || got != want {
		t.Errorf("scan = %+v, %v; want %+v", got, err, want)
	}
}

// A scan asked for over HTTP has the context of its request, which a shutdown
// does not cancel.
func TestScannerStop(t *testing.T) {
	f := newFixture(t)
	root := writeTree(t, map[string][]byte{"1.cbz": comicFile(t, "<Title>1</Title>"), "2.cbz": comicFile(t, "<Title>2</Title>")})
	started, release := make(chan struct{}), make(chan struct{})
	f.catalog.onImport = func() { close(started); <-release }
	s := f.scanner(root)
	scanned := make(chan error, 1)
	go func() {
		_, err := s.Scan(t.Context())
		scanned <- err
	}()
	<-started
	stopped := make(chan struct{})
	go func() { defer close(stopped); s.Stop() }()
	select {
	case <-stopped:
		t.Error("Stop did not wait for the scan")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	<-stopped
	if err := <-scanned; !errors.Is(err, ErrScannerStopped) {
		t.Errorf("stopped scan: err = %v, want ErrScannerStopped", err)
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, ErrScannerStopped) {
		t.Errorf("scan after Stop: err = %v, want ErrScannerStopped", err)
	}
	if n := f.catalog.count(); n > 1 {
		t.Errorf("%d books, want the scan to stop after the first", n)
	}
}
