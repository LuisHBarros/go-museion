package library

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db/dbtest"
)

// draft returns a valid draft whose hash and storage key are derived from sum.
func draft(sum string) api.BookDraft {
	return api.BookDraft{
		Title: "The Hobbit", Format: "epub", StorageKey: "books/" + sum + ".epub",
		SHA256: sum, SizeBytes: 5 << 30, OriginalName: "hobbit.epub",
	}
}

// imports imports d and returns the stored book.
func (a *testAPI) imports(t *testing.T, d api.BookDraft) *Book {
	t.Helper()
	id, uid, err := a.svc.ImportBook(t.Context(), d)
	if err != nil {
		t.Fatalf("import %q: %v", d.StorageKey, err)
	}
	b, err := a.svc.Books.Get(t.Context(), id)
	if err != nil || b.UID != uid || uid == "" {
		t.Fatalf("get book %d %q: %+v, %v", id, uid, b, err)
	}
	return b
}

// checkCount checks how many rows each of these tables has.
func (a *testAPI) checkCount(t *testing.T, want int, tables ...string) {
	t.Helper()
	for _, table := range tables {
		var n int
		if err := a.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s has %d rows, want %d", table, n, want)
		}
	}
}

func TestImportBook(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "genres", `{"name":"Fantasy"}`, http.StatusCreated, nil)
	a.do(t, "POST", "genres", `{"name":"Classic"}`, http.StatusCreated, nil)

	d := draft("aa")
	d.Title, d.ISBN, d.Description, d.Language = " The Hobbit ", "9780261103344", "There and back again", "en"
	d.Authors = []string{"Tolkien, J.R.R.", "Alan Lee"}
	d.Publisher, d.Series, d.SeriesIndex = "Allen & Unwin", "Middle-earth", 0.5
	d.GenreIDs = []int64{2, 1, 2}
	// 23:30 in New York is already the next day in UTC; the date must stay.
	published := time.Date(1937, 9, 21, 23, 30, 0, 0, time.FixedZone("", -5*60*60))
	d.PublishedAt = &published

	b := a.imports(t, d)
	if b.Title != "The Hobbit" || b.SortTitle != "Hobbit" || b.Slug != "the-hobbit" ||
		b.ISBN != d.ISBN || b.Description != d.Description || b.Language != "en" || b.Format != FormatEPUB {
		t.Errorf("book = %+v", b)
	}
	if b.StorageKey != d.StorageKey || b.SHA256 != "aa" || b.SizeBytes != 5<<30 || b.OriginalName != "hobbit.epub" || b.CoverKey != "" ||
		b.StorageBackend != api.BackendLocal || b.CoverBackend != api.BackendLocal {
		t.Errorf("file of the book = %+v", b)
	}
	if b.SeriesID == nil || *b.SeriesID != 1 || b.SeriesIndex != 0.5 || b.PublisherID == nil || *b.PublisherID != 1 {
		t.Errorf("series, index, publisher = %v, %v, %v", b.SeriesID, b.SeriesIndex, b.PublisherID)
	}
	// Authors are created by slug, alan-lee before jrr-tolkien, so that concurrent
	// imports don't deadlock; the book still has them in the given order.
	if !slices.Equal(b.AuthorIDs, []int64{2, 1}) || !slices.Equal(b.GenreIDs, []int64{2, 1}) {
		t.Errorf("authors, genres = %v, %v; want the given order without repeats", b.AuthorIDs, b.GenreIDs)
	}
	if b.PublishedAt == nil || b.PublishedAt.Format(time.DateOnly) != "1937-09-21" {
		t.Errorf("published at %v, want 1937-09-21", b.PublishedAt)
	}
	a.checkCount(t, 1, "publishers", "series")
}

// Authors get the slug with sorted words, the others the one in the given order.
func TestImportBookSlugs(t *testing.T) {
	a := newTestAPI(t)
	d := draft("aa")
	d.Authors, d.Publisher, d.Series = []string{"Tolkien, J.R.R."}, "Tor Books", "Wheel of Time"
	a.imports(t, d)

	author, err := a.svc.Authors.Get(t.Context(), 1)
	if err != nil || author.Name != "Tolkien, J.R.R." || author.Slug != "jrr-tolkien" {
		t.Errorf("author = %+v, %v", author, err)
	}
	publisher, err := a.svc.Publishers.Get(t.Context(), 1)
	if err != nil || publisher.Name != "Tor Books" || publisher.Slug != "tor-books" {
		t.Errorf("publisher = %+v, %v", publisher, err)
	}
	series, err := a.svc.Series.Get(t.Context(), 1)
	if err != nil || series.Name != "Wheel of Time" || series.Slug != "wheel-of-time" {
		t.Errorf("series = %+v, %v", series, err)
	}
}

func TestImportBookReusesNames(t *testing.T) {
	a := newTestAPI(t)
	// What the CRUD endpoints created is found as well.
	a.do(t, "POST", "authors", `{"name":"J.R.R. Tolkien"}`, http.StatusCreated, nil)
	a.do(t, "POST", "publishers", `{"name":"Allen & Unwin"}`, http.StatusCreated, nil)
	a.do(t, "POST", "series", `{"name":"Middle-earth"}`, http.StatusCreated, nil)

	d := draft("aa")
	d.Authors = []string{"Christopher Tolkien", "Tolkien, J.R.R.", "J.R.R. Tolkien", "tolkien christopher"}
	d.Publisher, d.Series = "allen unwin", " MIDDLE EARTH "
	first := a.imports(t, d)
	if !slices.Equal(first.AuthorIDs, []int64{2, 1}) {
		t.Errorf("authors = %v, want [2 1]", first.AuthorIDs)
	}
	d = draft("bb")
	d.Authors, d.Publisher, d.Series = []string{"J.R.R. Tolkien"}, "Allen & Unwin", "Middle-earth"
	if second := a.imports(t, d); !slices.Equal(second.AuthorIDs, []int64{1}) ||
		*second.PublisherID != 1 || *second.SeriesID != 1 {
		t.Errorf("second book = %+v, want the same author, publisher and series", second)
	}
	a.checkCount(t, 2, "authors")
	a.checkCount(t, 1, "publishers", "series")
}

func TestImportBookSkipsNamelessNames(t *testing.T) {
	a := newTestAPI(t)
	d := draft("aa")
	d.Authors, d.Publisher, d.Series, d.SeriesIndex = []string{"", " ", "???"}, "  ", "!!!", 3
	b := a.imports(t, d)
	if b.SeriesID != nil || b.SeriesIndex != 0 || b.PublisherID != nil || b.AuthorIDs != nil || b.GenreIDs != nil || b.PublishedAt != nil {
		t.Errorf("book = %+v, want no links", b)
	}
	a.checkCount(t, 0, "authors", "publishers", "series")
}

func TestImportBookInvalidInput(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "genres", `{"name":"Fantasy"}`, http.StatusCreated, nil)
	tests := []struct {
		name   string
		change func(*api.BookDraft)
		want   string
	}{
		{"unknown genre", func(d *api.BookDraft) { d.GenreIDs = []int64{1, 9} }, "genre_ids has an unknown genre: 9"},
		{"blank title", func(d *api.BookDraft) { d.Title = " " }, "title is required"},
		{"long title", func(d *api.BookDraft) { d.Title = strings.Repeat("é", 501) }, "title is too long (maximum 500 characters)"},
		{"format", func(d *api.BookDraft) { d.Format = "mobi" }, "format must be epub, pdf, cbz or cbr"},
		{"storage key", func(d *api.BookDraft) { d.StorageKey = "" }, "storage_key is required"},
		{"long author", func(d *api.BookDraft) { d.Authors = []string{strings.Repeat("a", 256)} }, "name is too long (maximum 255 characters)"},
		{"long publisher", func(d *api.BookDraft) { d.Publisher = strings.Repeat("a", 256) }, "name is too long (maximum 255 characters)"},
		{"long series", func(d *api.BookDraft) { d.Series = strings.Repeat("a", 256) }, "name is too long (maximum 255 characters)"},
		{"series index", func(d *api.BookDraft) { d.Series, d.SeriesIndex = "s", math.NaN() }, "series_index must be a finite number"},
		{"long hash", func(d *api.BookDraft) { d.SHA256 = strings.Repeat("a", 65) }, "sha256 is too long (maximum 64 characters)"},
		{"long file name", func(d *api.BookDraft) { d.OriginalName = strings.Repeat("a", 256) }, "original_name is too long (maximum 255 characters)"},
		{"backend", func(d *api.BookDraft) { d.StorageBackend = "ftp" }, "storage_backend must be local or s3"},
		{"not UTF-8", func(d *api.BookDraft) { d.OriginalName = "caf\xe9.epub" }, "original_name has an invalid character"},
		{"date", func(d *api.BookDraft) {
			far := time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)
			d.PublishedAt = &far
		}, "published_at must be a date such as 1937-09-21"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := draft("aa")
			d.Authors, d.Publisher, d.Series = []string{"New Author"}, "New Publisher", "New Series"
			tt.change(&d)
			id, _, err := a.svc.ImportBook(t.Context(), d)
			inputErr, ok := errors.AsType[*api.InputError](err)
			if !ok || inputErr.Error() != tt.want || id != 0 {
				t.Errorf("import = %d, %v; want input error %q", id, err, tt.want)
			}
			a.checkCount(t, 0, "books", "authors", "publishers", "series", "book_authors", "book_genres")
		})
	}
}

func TestImportBookDuplicate(t *testing.T) {
	a := newTestAPI(t)
	a.imports(t, draft("aa"))
	sameHash, sameKey := draft("aa"), draft("bb")
	sameHash.StorageKey = "other"
	sameKey.StorageKey = draft("aa").StorageKey
	for name, d := range map[string]api.BookDraft{"hash": sameHash, "storage key": sameKey} {
		d.Authors = []string{"New Author"}
		if id, _, err := a.svc.ImportBook(t.Context(), d); !errors.Is(err, api.ErrExists) || id != 0 {
			t.Errorf("same %s: import = %d, %v; want ErrExists", name, id, err)
		}
	}
	a.checkCount(t, 1, "books")
	a.checkCount(t, 0, "authors")
}

func TestBookIDBySHA256(t *testing.T) {
	a := newTestAPI(t)
	// Books without a hash don't clash, and an empty hash finds none of them.
	a.do(t, "POST", "books", `{"title":"A","format":"epub","storage_key":"a"}`, http.StatusCreated, nil)
	a.do(t, "POST", "books", `{"title":"B","format":"epub","storage_key":"b"}`, http.StatusCreated, nil)
	noHash := draft("")
	if b := a.imports(t, noHash); b.SHA256 != "" {
		t.Errorf("hash = %q, want none", b.SHA256)
	}
	var nulls int
	if err := a.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM books WHERE sha256 IS NULL").Scan(&nulls); err != nil || nulls != 3 {
		t.Errorf("%d books with a NULL hash, %v; want 3", nulls, err)
	}
	want := a.imports(t, draft("aa")).ID
	for sum, wantID := range map[string]int64{"aa": want, "bb": 0, "": 0} {
		id, found, err := a.svc.BookIDBySHA256(t.Context(), sum)
		if err != nil || id != wantID || found != (wantID != 0) {
			t.Errorf("book with hash %q = %d, %v, %v; want %d", sum, id, found, err, wantID)
		}
	}
}

// An edit replaces what a client can set, and nothing the client cannot see.
func TestUpdateKeepsFile(t *testing.T) {
	a := newTestAPI(t)
	before := a.imports(t, draft("aa"))
	if err := a.svc.SetCover(t.Context(), before.ID, before.UID, "covers/1/600.jpg", api.BackendS3); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("books/%d", before.ID)
	body := a.do(t, "PUT", path, `{"title":"New"}`, http.StatusOK, nil)
	if strings.Contains(body, "sha256") || strings.Contains(body, "cover_key") || strings.Contains(body, "cover_backend") {
		t.Errorf("response has new fields: %s", body)
	}
	after, err := a.svc.Books.Get(t.Context(), before.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Title != "New" || !after.CreatedAt.Equal(before.CreatedAt) {
		t.Errorf("updated = %+v", after)
	}
	if after.StorageKey != before.StorageKey || after.Format != FormatEPUB || after.SHA256 != "aa" || after.SizeBytes != 5<<30 || after.OriginalName != "hobbit.epub" || after.CoverKey != "covers/1/600.jpg" ||
		after.CoverBackend != api.BackendS3 {
		t.Errorf("updated = %+v, want the file columns kept", after)
	}
}

func TestSetCover(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	for range 2 { // the same key again is not an error
		if err := a.svc.SetCover(t.Context(), b.ID, b.UID, "c.jpg", api.BackendS3); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.svc.Books.Get(t.Context(), b.ID)
	if err != nil || got.CoverKey != "c.jpg" || got.CoverBackend != api.BackendS3 || !got.UpdatedAt.After(b.UpdatedAt) || got.Title != b.Title {
		t.Errorf("book = %+v, %v; want the cover and a later updated_at", got, err)
	}
	if err := a.svc.SetCover(t.Context(), 99, b.UID, "c.jpg", api.BackendLocal); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("cover of an unknown book: %v, want ErrNotFound", err)
	}
	err = a.svc.SetCover(t.Context(), b.ID, b.UID, "d.jpg", "S3")
	if inputErr, ok := errors.AsType[*api.InputError](err); !ok || inputErr.Error() != "cover_backend must be local or s3" {
		t.Errorf("cover on an unknown backend: %v, want an input error", err)
	}
}

func TestImportBookConcurrently(t *testing.T) {
	a := newTestAPI(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			d := draft(fmt.Sprintf("%02d", i))
			d.Authors, d.Publisher, d.Series = []string{"Same Author"}, "Same Publisher", "Same Series"
			if _, _, err := a.svc.ImportBook(t.Context(), d); err != nil {
				t.Errorf("import %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	a.checkCount(t, 8, "books", "book_authors")
	a.checkCount(t, 1, "authors", "publishers", "series")
}

// Losing the race for an author every time must end, and not be mistaken for a
// duplicate book. The trigger plays the other import: SQLite has none.
func TestImportBookGivesUp(t *testing.T) {
	dbtest.SQLiteOnly(t, "the trigger that wins the race is in its syntax, and MySQL has no such trigger")
	a := newTestAPI(t)
	if _, err := a.conn.ExecContext(t.Context(), `CREATE TRIGGER race BEFORE INSERT ON authors WHEN NEW.image = '' BEGIN
		INSERT INTO authors (name, slug, image, nationality, created_at, updated_at)
		VALUES (NEW.name, NEW.slug, 'race', '', NEW.created_at, NEW.updated_at); END`); err != nil {
		t.Fatal(err)
	}
	d := draft("aa")
	d.Authors = []string{"New Author"}
	if _, _, err := a.svc.ImportBook(t.Context(), d); !errors.Is(err, errLostRace) || errors.Is(err, api.ErrExists) {
		t.Errorf("import = %v, want errLostRace", err)
	}
	a.checkCount(t, 0, "books", "authors")
}

func TestImportDatabaseErrors(t *testing.T) {
	a := newTestAPI(t)
	if err := a.conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, importErr := a.svc.ImportBook(t.Context(), draft("aa"))
	_, _, findErr := a.svc.BookIDBySHA256(t.Context(), "aa")
	coverErr := a.svc.SetCover(t.Context(), 1, "uid", "c.jpg", api.BackendLocal)
	for _, err := range []error{importErr, findErr, coverErr} {
		if err == nil || errors.Is(err, api.ErrNotFound) || errors.Is(err, api.ErrExists) {
			t.Errorf("error = %v, want the cause", err)
		}
	}
}

func TestIngestMigrationDownAndUp(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	// The index of a later migration is on a column that goes.
	dbtest.Migrate(t, a.conn, a.dialect, "0013_cleanup_interval.down.sql", "0003_ingest.down.sql")
	for _, column := range []string{"sha256", "size_bytes", "original_name", "cover_key"} {
		if slices.Contains(a.bookColumns(t), column) {
			t.Errorf("column %s is left", column)
		}
	}
	dbtest.Migrate(t, a.conn, a.dialect, "0003_ingest.up.sql")
	got, err := a.svc.Books.Get(t.Context(), b.ID)
	if err != nil || got.Title != b.Title || got.SHA256 != "" || got.SizeBytes != 0 || got.OriginalName != "" || got.CoverKey != "" {
		t.Errorf("book = %+v, %v; want it kept, with the defaults", got, err)
	}
}
