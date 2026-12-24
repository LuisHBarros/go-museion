package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-museion/internal/modules/auth"
	"go-museion/internal/modules/library"
	"go-museion/internal/modules/settings"
	"go-museion/internal/platform/storage"

	"go-museion/internal/platform/db/dbtest"
)

type readerLinks struct {
	Cover string `json:"cover_url"`
	File  string `json:"file_url"`
	Pages string `json:"pages_url"`
}

func (s *testServer) read(t *testing.T, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := jsonRequest(t, "GET", path, "")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func TestReaderFile(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testEPUB(t)
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", data}), token, 201, nil)
	s.finishCovers(t)
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
	if links.File == "" || links.Cover == "" {
		t.Fatal(links)
	}
	w := s.read(t, links.File, "", map[string]string{"Range": "bytes=0-99"})
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	if w.Code != 206 || w.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-99/%d", len(data)) || !bytes.Equal(w.Body.Bytes(), data[:100]) || w.Header().Get("ETag") != tag {
		t.Fatal(w.Code, w.Header())
	}
	if w = s.read(t, links.File, "", map[string]string{"If-None-Match": tag}); w.Code != 304 {
		t.Fatal(w.Code)
	}
	s.do(t, jsonRequest(t, "GET", "/library/books/1/file", ""), "", 401, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/99/file", ""), token, 404, nil)
	w = s.read(t, links.Cover, "", nil)
	if w.Code != 200 || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(w.Code, w.Header())
	}
	s.do(t, jsonRequest(t, "HEAD", links.Cover+"&size=600", ""), "", 200, nil)
	s.do(t, jsonRequest(t, "GET", links.Cover+"&size=42", ""), "", 400, nil)
	checkSignedCover(t, s, links.Cover, token)
}

// A PUT cannot make the book point at another file, which would lose the real one.
func TestUpdateKeepsFileReadable(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testEPUB(t)
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", data}), token, 201, nil)
	s.stop()
	const path = "/library/books/1"
	var book bookAnswer
	s.do(t, jsonRequest(t, "GET", path, ""), token, 200, &book)
	put := func(wantStatus int, change func(*bookAnswer)) {
		t.Helper()
		sent := book
		change(&sent)
		body, err := json.Marshal(sent)
		if err != nil {
			t.Fatal(err)
		}
		s.do(t, jsonRequest(t, "PUT", path, string(body)), token, wantStatus, nil)
		if w := s.read(t, path+"/file", token, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
			t.Errorf("the file answers %d with %d bytes", w.Code, w.Body.Len())
		}
	}
	put(400, func(b *bookAnswer) { b.StorageKey = "gone.epub" })
	put(400, func(b *bookAnswer) { b.Format = "pdf" })
	put(200, func(b *bookAnswer) { b.Title = "Sent back as it came" })
	put(200, func(b *bookAnswer) { b.Format, b.StorageKey = "", "" }) // as if left out
}

// SQLite gives the id of the last book, once deleted, to the next one. The links to
// the old book must not open the new one.
func TestLinksDoNotSurviveTheirBook(t *testing.T) {
	dbtest.SQLiteOnly(t, "only SQLite gives the id of a deleted row to the next one")
	s := newTestServer(t)
	token := s.login(t, "owner")
	comic := func(width int) []byte { return zipFile(t, testFile{"1.png", pngImage(t, width, 3)}) }
	upload := func(name string, data []byte) (links readerLinks) {
		t.Helper()
		var got uploadAnswer
		s.do(t, uploadRequest(t, "", testFile{name, data}), token, 201, &got)
		if got.Results[0].BookID != 1 {
			t.Fatalf("%s is book %d, want 1", name, got.Results[0].BookID)
		}
		for deadline := time.Now().Add(10 * time.Second); links.Cover == ""; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no cover_url for %s", name)
			}
			s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
		}
		return links
	}
	paths := func(l readerLinks) []string {
		return []string{l.File, l.Cover, l.Pages, strings.Replace(l.Pages, "?", "/0?", 1)}
	}

	old := upload("old.cbz", comic(2))
	s.do(t, jsonRequest(t, "GET", old.File, ""), "", 200, nil)
	s.do(t, jsonRequest(t, "DELETE", "/library/books/1", ""), token, 204, nil)
	for _, link := range paths(old) {
		s.do(t, jsonRequest(t, "GET", link, ""), "", 401, nil) // no such book
	}
	current := upload("new.cbz", comic(4))
	for _, link := range paths(old) {
		s.do(t, jsonRequest(t, "GET", link, ""), "", 401, nil)
	}
	for _, link := range paths(current) {
		s.do(t, jsonRequest(t, "GET", link, ""), "", 200, nil)
	}
}

// hookBooks calls after once it has the uid of a book, when the guard has checked a link
// and before the handler reads the book.
type hookBooks struct {
	auth.Books
	after func()
}

func (b hookBooks) BookUID(ctx context.Context, id int64) (string, error) {
	uid, err := b.Books.BookUID(ctx, id)
	b.after()
	return uid, err
}

// The next book can also get the id right after the link was checked.
func TestLinkOfABookReplacedMeanwhile(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	comic := func(width int) []byte { return zipFile(t, testFile{"1.png", pngImage(t, width, 3)}) }
	s.do(t, uploadRequest(t, "", testFile{"old.cbz", comic(2)}), token, 201, nil)
	s.finishCovers(t)
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)

	local, err := storage.NewLocal(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	options, err := settings.NewServerOptions(t.Context(), s.conn, s.dialect, settings.EnvDefaults{UploadMaxMB: 1})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	lib := library.NewService(s.conn, s.dialect, storage.NewRegistry(local), slog.New(slog.DiscardHandler))
	books := &hookBooks{Books: lib, after: func() {}}
	mux := http.NewServeMux()
	library.NewHandler(lib, log, nil).ReaderRoutes(mux,
		auth.NewHandler(auth.NewService(s.conn, s.dialect, options), log).RequireReader(books))
	s.handler = mux

	// The next book has the files of the old one, so only its uid tells it apart.
	replaced := 0
	replace := func() {
		replaced++
		if _, err := s.dialect.Exec(t.Context(), s.conn, "UPDATE books SET uid = ? WHERE id = 1", fmt.Sprint("next", replaced)); err != nil {
			t.Error(err)
		}
	}
	remove := func() {
		if _, err := s.conn.ExecContext(t.Context(), "DELETE FROM books"); err != nil {
			t.Error(err)
		}
	}
	paths := []string{links.File, links.Cover, links.Pages, strings.Replace(links.Pages, "?", "/0?", 1)}
	uid := s.bookUID(t, 1)
	for _, link := range paths {
		books.after = func() {}
		s.do(t, jsonRequest(t, "GET", link, ""), "", 200, nil)
		books.after = replace
		s.do(t, jsonRequest(t, "GET", link, ""), "", 401, nil)
		if _, err := s.dialect.Exec(t.Context(), s.conn, "UPDATE books SET uid = ? WHERE id = 1", uid); err != nil {
			t.Fatal(err)
		}
	}
	if replaced != len(paths) {
		t.Errorf("the book was replaced %d times, want %d", replaced, len(paths))
	}
	books.after = remove
	s.do(t, jsonRequest(t, "GET", links.File, ""), "", 401, nil) // as for a link to a deleted book
}

func (s *testServer) bookUID(t *testing.T, id int) string {
	t.Helper()
	var uid string
	if err := s.dialect.QueryRow(t.Context(), s.conn, "SELECT uid FROM books WHERE id = ?", id).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return uid
}

// Covers made before books had a uid are in a folder named by the id.
func TestCoverFromBeforeUID(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"one.cbz", zipFile(t, testFile{"1.png", pngImage(t, 2, 3)})}), token, 201, nil)
	s.finishCovers(t)
	covers := filepath.Join(s.dataDir, "covers")
	made, err := filepath.Glob(filepath.Join(covers, s.bookUID(t, 1), "*"))
	if err != nil || len(made) != 1 {
		t.Fatalf("covers = %q, %v; want one folder", made, err)
	}
	if err := os.Rename(made[0], filepath.Join(covers, "1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.conn.ExecContext(t.Context(), "UPDATE books SET cover_key = 'covers/1/600.jpg'"); err != nil {
		t.Fatal(err)
	}
	for _, size := range []string{"300", "600"} {
		s.do(t, jsonRequest(t, "GET", "/library/books/1/cover?size="+size, ""), token, 200, nil)
	}
}

// With a bearer token the URL only has the id of the book, which another one can get
// later, so a browser must ask before it uses its copy. A signed link is for one book.
func TestCacheControl(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"one.cbz", zipFile(t, testFile{"1.png", pngImage(t, 2, 3)})}), token, 201, nil)
	s.do(t, jsonRequest(t, "POST", "/library/books", `{"title":"Manual","format":"pdf","storage_key":"manual.pdf"}`), token, 201, nil)
	s.finishCovers(t)
	if err := os.WriteFile(filepath.Join(s.dataDir, "manual.pdf"), testPDF(t), 0o600); err != nil {
		t.Fatal(err)
	}
	var links, manual readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
	s.do(t, jsonRequest(t, "GET", "/library/books/2", ""), token, 200, &manual)

	const (
		ask       = "private, no-cache"
		immutable = "private, max-age=31536000, immutable"
	)
	for _, tt := range []struct{ path, signed, wantSigned string }{
		{"/library/books/1/file", links.File, immutable},
		{"/library/books/1/pages/0", strings.Replace(links.Pages, "?", "/0?", 1), immutable},
		{"/library/books/1/cover", links.Cover, "private, max-age=86400"},
	} {
		w := s.read(t, tt.path, token, nil)
		tag := w.Header().Get("ETag")
		if got := w.Header().Get("Cache-Control"); w.Code != 200 || got != ask || tag == "" {
			t.Errorf("%s with a token = %d, %q, tag %q; want %q", tt.path, w.Code, got, tag, ask)
		}
		w = s.read(t, tt.path, token, map[string]string{"If-None-Match": tag})
		if got := w.Header().Get("Cache-Control"); w.Code != 304 || got != ask {
			t.Errorf("%s unchanged = %d, %q; want 304 and %q", tt.path, w.Code, got, ask)
		}
		w = s.read(t, tt.signed, "", nil)
		if got := w.Header().Get("Cache-Control"); w.Code != 200 || got != tt.wantSigned || w.Header().Get("ETag") != tag {
			t.Errorf("%s signed = %d, %q; want %q", tt.path, w.Code, got, tt.wantSigned)
		}
	}
	// It is the token that lets this one through, not the link.
	broken := strings.Replace(links.File, "sig=", "sig=x", 1)
	if got := s.read(t, broken, token, nil); got.Code != 200 || got.Header().Get("Cache-Control") != ask {
		t.Errorf("invalid link with a token = %d, %q; want %q", got.Code, got.Header().Get("Cache-Control"), ask)
	}
	// The file of a manual entry has no hash, so it can change behind its link.
	w := s.read(t, manual.File, "", nil)
	if got := w.Header().Get("Cache-Control"); w.Code != 200 || got != ask || w.Header().Get("ETag") != "" {
		t.Errorf("manual entry = %d, %q, tag %q; want %q and no tag", w.Code, got, w.Header().Get("ETag"), ask)
	}
}

// Every reader route asks, also for the answers that no tag identifies: the list of pages
// and the errors, which would be wrong for the next book with the id.
func TestReaderAnswersAreNotReused(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"one.cbz", zipFile(t, testFile{"1.png", pngImage(t, 2, 3)})}, testFile{"two.pdf", testPDF(t)}), token, 201, nil)
	s.finishCovers(t)
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
	for _, tt := range []struct {
		path, token string
		want        int
	}{
		{"/library/books/1/file", token, 200},
		{"/library/books/1/cover", token, 200},
		{"/library/books/1/pages", token, 200},
		{links.Pages, "", 200},
		{"/library/books/1/pages/0", token, 200},
		{"/library/books/1/pages/9", token, 404},
		{"/library/books/2/pages", token, 400},
		{"/library/books/1/cover?size=42", token, 400},
		{"/library/books/9/file", token, 404},
	} {
		w := s.read(t, tt.path, tt.token, nil)
		if got := w.Header().Get("Cache-Control"); w.Code != tt.want || got != "private, no-cache" {
			t.Errorf("%s = %d, %q; want %d and to ask each time", tt.path, w.Code, got, tt.want)
		}
	}
}

// Files put in the folder together can have the same time, so it does not tell the file
// of a book from that of the next one with its id.
func TestSameTimeIsNotTheSameFile(t *testing.T) {
	dbtest.SQLiteOnly(t, "only SQLite gives the id of a deleted row to the next one")
	s := newTestServer(t)
	token := s.login(t, "owner")
	modified := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	add := func(name, format string, data []byte) {
		t.Helper()
		path := filepath.Join(s.dataDir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
		var book struct{ ID int }
		s.do(t, jsonRequest(t, "POST", "/library/books", `{"title":"Manual","format":"`+format+`","storage_key":"`+name+`"}`), token, 201, &book)
		if book.ID != 1 {
			t.Fatalf("%s is book %d, want 1", name, book.ID)
		}
	}
	since := map[string]string{"If-Modified-Since": modified.Format(http.TimeFormat)}
	check := func(path string, want []byte) {
		t.Helper()
		w := s.read(t, path, token, since)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) || w.Header().Get("Last-Modified") != "" {
			t.Errorf("%s = %d with %d bytes, Last-Modified %q; want 200 with %d and no time",
				path, w.Code, w.Body.Len(), w.Header().Get("Last-Modified"), len(want))
		}
		// Part of the old file and part of the new one would be neither.
		w = s.read(t, path, token, map[string]string{"Range": "bytes=1-", "If-Range": modified.Format(http.TimeFormat)})
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("the rest of %s = %d with %d bytes, want 200 with %d", path, w.Code, w.Body.Len(), len(want))
		}
	}
	pdf, img := testPDF(t), pngImage(t, 2, 3)
	add("one.pdf", "pdf", pdf)
	check("/library/books/1/file", pdf)
	s.do(t, jsonRequest(t, "DELETE", "/library/books/1", ""), token, 204, nil)
	cbz := zipFile(t, testFile{"1.png", img})
	add("two.cbz", "cbz", cbz)
	check("/library/books/1/file", cbz)
	check("/library/books/1/pages/0", img)
}

func checkSignedCover(t *testing.T, s *testServer, cover, token string) {
	s.openRegistration(t, token)
	other := s.login(t, "reader")
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), other, 200, &links)
	u, err := url.Parse(cover)
	if err != nil {
		t.Fatal(err)
	}
	otherURL, err := url.Parse(links.Cover)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(cover, "/1/", "/2/", 1), strings.Replace(cover, "/cover", "/file", 1), strings.Replace(cover, u.Query().Get("sig"), otherURL.Query().Get("sig"), 1), strings.Replace(cover, "exp="+u.Query().Get("exp"), "exp=1", 1)} {
		s.do(t, jsonRequest(t, "GET", bad, ""), "", 401, nil)
	}
	for _, query := range []string{"UPDATE users SET disabled_at = CURRENT_TIMESTAMP WHERE id=1", "DELETE FROM users WHERE id=1", "DELETE FROM server_secrets"} {
		if _, err := s.conn.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
		s.do(t, jsonRequest(t, "GET", cover, ""), "", 401, nil)
	}
	s.do(t, jsonRequest(t, "GET", links.Cover, ""), "", 401, nil)
}

func TestFileHeaders(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testPDF(t)
	s.do(t, uploadRequest(t, "", testFile{"original.pdf", data}), token, 201, nil)
	path := "/library/books/1/file"
	req := jsonRequest(t, "HEAD", path, "")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	h := w.Header()
	if w.Code != 200 || w.Body.Len() != 0 || h.Get("Content-Type") != "application/pdf" || h.Get("Content-Disposition") != "inline" || h.Get("Content-Security-Policy") != "sandbox" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Length") != fmt.Sprint(len(data)) {
		t.Fatal(w.Code, h)
	}
	w = s.read(t, path+"?download=1", token, nil)
	if w.Header().Get("Content-Disposition") != `attachment; filename="original.pdf"` {
		t.Fatal(w.Header())
	}
}
