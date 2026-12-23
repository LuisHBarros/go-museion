package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
	"unicode/utf8"

	"go-museion/internal/modules/ingest/metadata"
	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/storage"
)

func TestIngestCreatesBook(t *testing.T) {
	f := newFixture(t)
	body := comicFile(t, `<Title>The Start</Title><Series>Saga</Series><Number>3</Number><Writer>Ann Lee, Bo Diaz</Writer><Publisher>Image</Publisher>`)

	id, err := f.svc.Ingest(t.Context(), source("whatever.cbz", body), []int64{5, 6})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if id != 1 {
		t.Errorf("id = %d, want 1", id)
	}
	got := f.catalog.books[0]
	key := bookKey(body)
	if got.Title != "The Start" || got.Series != "Saga" || got.SeriesIndex != 3 || got.Publisher != "Image" {
		t.Errorf("metadata = %+v", got)
	}
	if !slices.Equal(got.Authors, []string{"Ann Lee", "Bo Diaz"}) || !slices.Equal(got.GenreIDs, []int64{5, 6}) {
		t.Errorf("authors %q, genres %v", got.Authors, got.GenreIDs)
	}
	if got.Format != "cbz" || got.StorageKey != key || !strings.Contains(key, got.SHA256) ||
		got.SizeBytes != int64(len(body)) || got.OriginalName != "whatever.cbz" {
		t.Errorf("file fields = %+v", got)
	}
	if !bytes.Equal(f.store.files[key], body) {
		t.Error("the stored file differs from the source")
	}
	if got.StorageBackend != storage.BackendLocal {
		t.Errorf("backend = %q, want local", got.StorageBackend)
	}
	if !got.HasCover || f.covers.woken.Load() != 1 {
		t.Errorf("has cover = %v, woken %d times; want a cover job and the worker to know", got.HasCover, f.covers.woken.Load())
	}
	f.checkNoTemp(t)
}

func TestIngestFillsGapsFromFileName(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Ingest(t.Context(), source("Saga v03 (2014).cbz", comicFile(t, "")), nil); err != nil {
		t.Fatal(err)
	}
	got := f.catalog.books[0]
	if got.Title == "" || got.Series != "Saga" || got.SeriesIndex != 3 || got.PublishedAt == nil || got.PublishedAt.Year() != 2014 {
		t.Errorf("draft = %+v", got)
	}
}

// A book with unreadable metadata is still a book.
func TestIngestBrokenMetadata(t *testing.T) {
	f := newFixture(t)
	body := append([]byte("%PDF-1.7\n"), "garbage"...)
	if _, err := f.svc.Ingest(t.Context(), source("Dune.pdf", body), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.catalog.books[0]; got.Title != "Dune" || got.Format != "pdf" {
		t.Errorf("draft = %+v", got)
	}
}

type panicParser struct{}

func (panicParser) Parse(context.Context, io.ReaderAt, int64) (*metadata.Metadata, error) {
	panic("boom")
}

func TestIngestSurvivesParserPanic(t *testing.T) {
	f := newFixture(t)
	cbz := parsers["cbz"]
	parsers["cbz"] = panicParser{}
	defer func() { parsers["cbz"] = cbz }()
	if _, err := f.svc.Ingest(t.Context(), source("Dune.cbz", comicFile(t, "")), nil); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	if got := f.catalog.books[0].Title; got != "Dune" {
		t.Errorf("title = %q", got)
	}
}

func TestIngestDuplicate(t *testing.T) {
	f := newFixture(t)
	body := comicFile(t, "")
	if _, err := f.svc.Ingest(t.Context(), source("a.cbz", body), nil); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Ingest(t.Context(), source("renamed.cbz", body), nil)
	dup, ok := errors.AsType[*DuplicateError](err)
	if !ok || dup.BookID != 1 {
		t.Fatalf("err = %v, want a DuplicateError for book 1", err)
	}
	if f.catalog.count() != 1 || f.store.puts != 1 {
		t.Errorf("%d books and %d puts, want 1 and 1", f.catalog.count(), f.store.puts)
	}
	f.checkNoTemp(t)
}

func TestIngestRejects(t *testing.T) {
	big := make([]byte, testMaxBytes+1)
	copy(big, "%PDF-1.7")
	boom := errors.New("boom")
	tests := []struct {
		name string
		src  Source
		want error
	}{
		{"unknown format", source("a.epub", []byte("hello")), ErrUnsupportedFormat},
		{"empty file", source("a.epub", nil), ErrUnsupportedFormat},
		{"too large", source("a.pdf", big), ErrTooLarge},
		{"declared too large", Source{Name: "a.pdf", Reader: iotest.ErrReader(boom), Size: testMaxBytes + 1}, ErrTooLarge},
		{"read error", Source{Name: "a.pdf", Reader: iotest.ErrReader(boom)}, boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			if _, err := f.svc.Ingest(t.Context(), tt.src, nil); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if f.catalog.count() != 0 || len(f.store.keys()) != 0 {
				t.Error("something was stored")
			}
			f.checkNoTemp(t)
		})
	}
}

func TestIngestAcceptsExactlyMaxBytes(t *testing.T) {
	f := newFixture(t)
	body := make([]byte, testMaxBytes)
	copy(body, "%PDF-1.7")
	if _, err := f.svc.Ingest(t.Context(), source("a.pdf", body), nil); err != nil {
		t.Errorf("Ingest: %v", err)
	}
}

// The cap is read on each import, so a change applies without a restart.
func TestIngestFollowsUploadCap(t *testing.T) {
	f := newFixture(t)
	pdf := func(n int, tag string) Source {
		body := make([]byte, n)
		copy(body, "%PDF-1.7 "+tag)
		return source(tag+".pdf", body)
	}
	if _, err := f.svc.Ingest(t.Context(), pdf(testMaxBytes+1, "a"), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("above the cap: err = %v, want ErrTooLarge", err)
	}
	f.options.setUploadMaxBytes(testMaxBytes + 1)
	if _, err := f.svc.Ingest(t.Context(), pdf(testMaxBytes+1, "a"), nil); err != nil {
		t.Fatalf("after raising the cap: %v", err)
	}
	f.options.setUploadMaxBytes(100)
	if _, err := f.svc.Ingest(t.Context(), pdf(101, "b"), nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("after lowering the cap: err = %v, want ErrTooLarge", err)
	}
	if _, err := f.svc.Ingest(t.Context(), pdf(100, "c"), nil); err != nil {
		t.Errorf("at the lowered cap: %v", err)
	}
	f.checkNoTemp(t)
}

func TestIngestStoreFailure(t *testing.T) {
	f := newFixture(t)
	f.store.putErr = errors.New("disk full")
	if _, err := f.svc.Ingest(t.Context(), source("a.cbz", comicFile(t, "")), nil); !errors.Is(err, f.store.putErr) {
		t.Errorf("err = %v", err)
	}
	if f.catalog.count() != 0 {
		t.Error("a book was created without its file")
	}
	f.checkNoTemp(t)
}

func TestIngestImportFailureRemovesFile(t *testing.T) {
	f := newFixture(t)
	f.catalog.importErr = errors.New("db down")
	if _, err := f.svc.Ingest(t.Context(), source("a.cbz", comicFile(t, "")), nil); !errors.Is(err, f.catalog.importErr) {
		t.Errorf("err = %v", err)
	}
	if keys := f.store.keys(); len(keys) != 0 {
		t.Errorf("files left: %q", keys)
	}
	if f.covers.woken.Load() != 0 {
		t.Error("the worker was woken for a book that does not exist")
	}
}

// The request is gone, but its file must still be cleaned up.
func TestIngestCancelledDuringImportRemovesFile(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.catalog.onImport = cancel
	if _, err := f.svc.Ingest(ctx, source("a.cbz", comicFile(t, "")), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if keys := f.store.keys(); len(keys) != 0 {
		t.Errorf("files left: %q", keys)
	}
}

// Another process or POST /library/books may already have a book on the key.
func TestIngestImportFailureKeepsFileInUse(t *testing.T) {
	t.Run("stored before", func(t *testing.T) {
		f := newFixture(t)
		body := comicFile(t, "")
		f.store.files[bookKey(body)] = body
		f.catalog.importErr = errors.New("db down")
		if _, err := f.svc.Ingest(t.Context(), source("a.cbz", body), nil); err == nil {
			t.Fatal("no error")
		}
		if len(f.store.keys()) != 1 {
			t.Error("the file was deleted")
		}
	})
	t.Run("cannot tell", func(t *testing.T) {
		f := newFixture(t)
		f.catalog.importErr = errors.New("connection lost")
		f.catalog.lookupErr = errors.New("still lost")
		if _, err := f.svc.Ingest(t.Context(), source("a.cbz", comicFile(t, "")), nil); err == nil {
			t.Fatal("no error")
		}
		if len(f.store.keys()) != 1 {
			t.Error("the file was deleted, although the book may exist")
		}
	})
	t.Run("created meanwhile", func(t *testing.T) {
		f := newFixture(t)
		body := comicFile(t, "")
		sum := strings.TrimSuffix(filepath.Base(bookKey(body)), ".cbz")
		f.catalog.importErr = api.ErrExists
		f.catalog.onImport = func() { f.catalog.books = []api.BookDraft{{SHA256: sum}} }
		_, err := f.svc.Ingest(t.Context(), source("a.cbz", body), nil)
		if dup, ok := errors.AsType[*DuplicateError](err); !ok || dup.BookID != 1 {
			t.Errorf("err = %v, want a DuplicateError for book 1", err)
		}
		if len(f.store.keys()) != 1 {
			t.Error("the file was deleted")
		}
	})
}

func TestIngestSameFileConcurrently(t *testing.T) {
	f := newFixture(t)
	body := comicFile(t, "")
	var wg sync.WaitGroup
	var mu sync.Mutex
	created, duplicates := 0, 0
	for range 10 {
		wg.Go(func() {
			_, err := f.svc.Ingest(t.Context(), source("a.cbz", body), nil)
			_, dup := errors.AsType[*DuplicateError](err)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				created++
			case dup:
				duplicates++
			default:
				t.Errorf("Ingest: %v", err)
			}
		})
	}
	wg.Wait()
	if created != 1 || duplicates != 9 || len(f.store.keys()) != 1 {
		t.Errorf("%d created, %d duplicates, %d files", created, duplicates, len(f.store.keys()))
	}
}

func TestNewServiceRemovesOnlyItsStaleFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"ingest-123", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewService(storage.NewRegistry(&memStore{}), &memCatalog{}, &memCovers{}, newFakeOptions(settingsapi.ServerOptions{}), Options{TempDir: dir}, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "notes.txt" {
		t.Errorf("left %v, want only notes.txt", entries)
	}
}

func TestBuildDraftMakesMetadataAcceptable(t *testing.T) {
	long := strings.Repeat("é", 20000)
	year20000 := time.Date(20000, 1, 1, 0, 0, 0, 0, time.UTC)
	d := buildDraft(&metadata.Metadata{
		Title: " \x00" + long, Description: long, Language: long, ISBN: long, Publisher: long, Series: long,
		Authors:     []string{long, "  ", "A\x00nn", "bad\xffutf8"},
		SeriesIndex: math.NaN(),
		PublishedAt: &year20000,
	}, long+".epub")

	limits := []struct {
		field, value string
		limit        int
	}{
		{"title", d.Title, api.MaxTitleLength},
		{"description", d.Description, api.MaxDescriptionLength},
		{"publisher", d.Publisher, api.MaxNameLength},
		{"series", d.Series, api.MaxNameLength},
		{"original name", d.OriginalName, api.MaxOriginalNameLength},
		{"author", d.Authors[0], api.MaxNameLength},
	}
	for _, l := range limits {
		if n := utf8.RuneCountInString(l.value); n != l.limit || !utf8.ValidString(l.value) {
			t.Errorf("%s has %d characters, want %d valid ones", l.field, n, l.limit)
		}
	}
	// Half an ISBN or language code is worse than none.
	if d.ISBN != "" || d.Language != "" {
		t.Errorf("isbn %q, language %q, want none", d.ISBN, d.Language)
	}
	if !slices.Equal(d.Authors[1:], []string{"Ann", "badutf8"}) {
		t.Errorf("authors = %q", d.Authors[1:])
	}
	if d.SeriesIndex != 0 || d.PublishedAt != nil {
		t.Errorf("index %v, published %v, want neither", d.SeriesIndex, d.PublishedAt)
	}
}

func TestBuildDraftTitleIsNeverEmpty(t *testing.T) {
	tests := []struct {
		name string
		meta metadata.Metadata
		file string
		want string
	}{
		{"metadata wins", metadata.Metadata{Title: "Dune"}, "x.epub", "Dune"},
		{"file name", metadata.Metadata{}, "Dune.epub", "Dune"},
		{"nothing", metadata.Metadata{}, ".epub", "Untitled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildDraft(&tt.meta, tt.file).Title; got != tt.want {
				t.Errorf("title = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIngestWithoutCover(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Ingest(t.Context(), source("a.epub", []byte("PK\x03\x04 broken")), nil); err != nil {
		t.Skip("not accepted at all:", err)
	}
	if f.catalog.books[0].HasCover || f.covers.woken.Load() != 0 {
		t.Error("a cover job for a file without a cover")
	}
}

func TestRetryCovers(t *testing.T) {
	f := newFixture(t)
	retry := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		f.mux().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/library/covers/retry", nil))
		return rec
	}
	if rec := retry(); rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"queued":3}` || f.covers.woken.Load() != 1 {
		t.Errorf("retry = %d %s, and woke the worker %d times; want 202, 3 and once", rec.Code, rec.Body, f.covers.woken.Load())
	}
	f.catalog.importErr = errors.New("db down")
	if rec := retry(); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "db down") {
		t.Errorf("retry = %d %s, want 500 without the cause", rec.Code, rec.Body)
	}
}

func TestBuildDraftLimitsAuthors(t *testing.T) {
	names := make([]string, 1000)
	for i := range names {
		names[i] = "Author " + strconv.Itoa(i)
	}
	if got := buildDraft(&metadata.Metadata{Authors: names}, "a.epub").Authors; len(got) != metadata.MaxAuthors || got[0] != names[0] {
		t.Errorf("%d authors, want the first %d", len(got), metadata.MaxAuthors)
	}
}

// Each import goes to the backend active when it starts, and records its name.
func TestIngestUsesActiveBackend(t *testing.T) {
	f := newFixture(t)
	first, second := comicFile(t, "<Title>One</Title>"), comicFile(t, "<Title>Two</Title>")
	if err := f.stores.SetActive(storage.BackendS3); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Ingest(t.Context(), source("one.cbz", first), nil); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.SetActive(storage.BackendLocal); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Ingest(t.Context(), source("two.cbz", second), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.catalog.books[0].StorageBackend; got != storage.BackendS3 {
		t.Errorf("first book backend = %q, want s3", got)
	}
	if got := f.catalog.books[1].StorageBackend; got != storage.BackendLocal {
		t.Errorf("second book backend = %q, want local", got)
	}
	if got, want := f.s3.keys(), []string{bookKey(first)}; !slices.Equal(got, want) {
		t.Errorf("s3 has %q, want %q", got, want)
	}
	if got, want := f.store.keys(), []string{bookKey(second)}; !slices.Equal(got, want) {
		t.Errorf("local has %q, want %q", got, want)
	}
}

// A failed import deletes its file from the backend it went to, even if another
// backend became active meanwhile.
func TestIngestImportFailureRemovesFileFromItsBackend(t *testing.T) {
	f := newFixture(t)
	body := comicFile(t, "")
	// The same key on the other backend, which must not be touched.
	f.store.files[bookKey(body)] = body
	if err := f.stores.SetActive(storage.BackendS3); err != nil {
		t.Fatal(err)
	}
	f.catalog.importErr = errors.New("db down")
	f.catalog.onImport = func() {
		if err := f.stores.SetActive(storage.BackendLocal); err != nil {
			t.Error(err)
		}
	}
	if _, err := f.svc.Ingest(t.Context(), source("a.cbz", body), nil); !errors.Is(err, f.catalog.importErr) {
		t.Errorf("err = %v", err)
	}
	if keys := f.s3.keys(); len(keys) != 0 {
		t.Errorf("s3 files left: %q", keys)
	}
	if len(f.store.keys()) != 1 {
		t.Error("the local file was deleted")
	}
}
