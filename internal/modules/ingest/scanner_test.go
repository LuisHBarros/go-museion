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
	one, two := comic(t, "<Title>One</Title>"), comic(t, "<Title>Two</Title>")
	files := map[string][]byte{
		"one.cbz":             one,
		"deep/er/TWO.CBZ":     two,
		"copy of one.cbz":     one,
		"fake.epub":           []byte("not an epub"),
		"huge.pdf":            append([]byte("%PDF-"), make([]byte, testMaxBytes)...),
		"notes.txt":           []byte("text"),
		".hidden.cbz":         comic(t, "<Title>Hidden</Title>"),
		".trash/deleted.cbz":  comic(t, "<Title>Deleted</Title>"),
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
		"1.cbz": comic(t, "<Title>1</Title>"), "2.cbz": comic(t, "<Title>2</Title>"), "3.cbz": comic(t, "<Title>3</Title>"),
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
	root := writeTree(t, map[string][]byte{"1.cbz": comic(t, "")})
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

func TestScannerRun(t *testing.T) {
	root := writeTree(t, map[string][]byte{"1.cbz": comic(t, "")})

	t.Run("off", func(t *testing.T) {
		f := newFixture(t)
		f.scanner(root).Run(t.Context(), 0) // returns at once
		f.scanner().Run(t.Context(), time.Hour)
		if f.catalog.count() != 0 {
			t.Error("a disabled scanner scanned")
		}
	})
	t.Run("scans right away and again", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); f.scanner(root).Run(ctx, 10*time.Millisecond) }()
		waitFor(t, func() bool { return f.catalog.count() == 1 })
		if err := os.WriteFile(filepath.Join(root, "2.cbz"), comic(t, "<Title>New</Title>"), 0o600); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool { return f.catalog.count() == 2 })
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return")
		}
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
	}
}

func TestScanFollowsLinkedLibraryPath(t *testing.T) {
	root := writeTree(t, map[string][]byte{"1.cbz": comic(t, "")})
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
	root := writeTree(t, map[string][]byte{"1.cbz": comic(t, "<Title>1</Title>"), "2.cbz": comic(t, "<Title>2</Title>")})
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
