package reading

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

const alice, bob = 1, 2

// The books of the tests, one of each format.
const epub, pdf, cbz, cbr = 1, 2, 3, 4

// fakeBooks has the books above. after, if set, runs once BookFormat has its answer.
type fakeBooks struct{ after func() }

func (b fakeBooks) BookFormat(_ context.Context, id int64) (format, uid string, err error) {
	format, ok := map[int64]string{epub: "epub", pdf: "pdf", cbz: "cbz", cbr: "cbr"}[id]
	if !ok {
		return "", "", libraryapi.ErrNotFound
	}
	if b.after != nil {
		b.after()
	}
	return format, "uid" + strconv.FormatInt(id, 10), nil
}

func (fakeBooks) Summaries(_ context.Context, ids []int64) ([]libraryapi.BookSummary, error) {
	var out []libraryapi.BookSummary
	for _, id := range ids {
		out = append(out, libraryapi.BookSummary{ID: id, Title: fmt.Sprint("Book ", id), Authors: []string{}})
	}
	return out, nil
}

type testAPI struct {
	conn *sql.DB
	svc  *Service
	mux  *http.ServeMux
}

// newTestAPI is the module on an SQLite database with the users alice and bob and
// the books of fakeBooks. Saves are not limited until limited is called.
func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	// Through db.Open, which is what turns foreign keys on.
	conn, dialect, err := db.Open(t.Context(), db.Options{Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a := &testAPI{conn: conn, svc: NewService(conn, dialect, fakeBooks{}), mux: http.NewServeMux()}
	for _, f := range []string{"0001_auth.up.sql", "0002_library.up.sql", "0009_reading_progress.up.sql", "0011_book_uid.up.sql"} {
		body, err := os.ReadFile(filepath.Join("../../../migrations/sqlite", f))
		if err != nil {
			t.Fatal(err)
		}
		a.exec(t, string(body))
	}
	a.exec(t, `INSERT INTO users (id, username, email, password_hash, role, created_at) VALUES
		(1, 'alice', 'a', 'h', 'user', '2026-01-01'), (2, 'bob', 'b', 'h', 'user', '2026-01-01');
		INSERT INTO books (id, uid, title, sort_title, slug, isbn, description, language, format, storage_key, series_index, created_at, updated_at)
		SELECT column1, 'uid' || column1, 'T', 'T', 't', '', '', '', column2, 'key' || column1, 0, '2026-01-01', '2026-01-01'
		FROM (VALUES (1, 'epub'), (2, 'pdf'), (3, 'cbz'), (4, 'cbr'))`)
	NewHandler(a.svc, slog.New(slog.DiscardHandler)).Routes(a.mux, func(next http.Handler) http.Handler { return next })
	return a
}

func (a *testAPI) exec(t *testing.T, q string) {
	t.Helper()
	if _, err := a.conn.ExecContext(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

func (a *testAPI) send(t *testing.T, user int64, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	ctx := authapi.WithPrincipal(t.Context(), authapi.Principal{UserID: user, Role: authapi.RoleUser})
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body)))
	return rec
}

// do is send without the limit on saves. It checks the status and returns the body.
func (a *testAPI) do(t *testing.T, user int64, method, path, body string, wantStatus int) string {
	t.Helper()
	a.svc.limiter = newSaveLimiter()
	rec := a.send(t, user, method, path, body)
	if rec.Code != wantStatus {
		t.Fatalf("user %d: %s %s %s = %d %s, want %d", user, method, path, body, rec.Code, rec.Body, wantStatus)
	}
	return rec.Body.String()
}

func progressPath(book int) string { return fmt.Sprintf("/library/books/%d/progress", book) }

func (a *testAPI) save(t *testing.T, user int64, book int, body string) {
	t.Helper()
	a.do(t, user, "PUT", progressPath(book), body, 204)
}

func (a *testAPI) get(t *testing.T, user int64, book int) (p progressResponse) {
	t.Helper()
	if err := json.Unmarshal([]byte(a.do(t, user, "GET", progressPath(book), "", 200)), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// checkList compares the ids of the listed books and the total with want, such as
// "2 1 of 2".
func (a *testAPI) checkList(t *testing.T, user int64, query, want string) {
	t.Helper()
	var list struct {
		Items []struct {
			BookID int64 `json:"book_id"`
			Book   struct {
				ID    int64  `json:"id"`
				Title string `json:"title"`
			} `json:"book"`
		} `json:"items"`
		Total int `json:"total"`
	}
	body := a.do(t, user, "GET", "/me/reading"+query, "", 200)
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, i := range list.Items {
		if i.Book.ID != i.BookID || i.Book.Title == "" {
			t.Errorf("item without its book: %s", body)
		}
		_, _ = fmt.Fprintf(&got, "%d ", i.BookID)
	}
	_, _ = fmt.Fprintf(&got, "of %d", list.Total)
	if got.String() != want {
		t.Errorf("list%s = %q, want %q", query, got.String(), want)
	}
}

func TestSaveKeepsTheLatest(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, "GET", progressPath(pdf), "", 404)
	a.save(t, alice, pdf, `{"locator":"page:3","percent":0.1}`)
	a.save(t, alice, pdf, `{"locator":"page:42","percent":0.42}`)
	got := a.get(t, alice, pdf)
	if got.BookID != pdf || got.Locator != "page:42" || got.Percent != 0.42 || got.Finished || got.UpdatedAt.IsZero() {
		t.Errorf("progress = %+v", got)
	}
	a.checkList(t, alice, "", "2 of 1")
	a.do(t, alice, "DELETE", progressPath(pdf), "", 204)
	a.do(t, alice, "DELETE", progressPath(pdf), "", 204)
	a.do(t, alice, "GET", progressPath(pdf), "", 404)
	if body := a.do(t, alice, "GET", "/me/reading", "", 200); strings.TrimSpace(body) != `{"items":[],"total":0}` {
		t.Errorf("empty list = %s", body)
	}
}

func TestLocatorsFitTheFormat(t *testing.T) {
	long := "cfi:" + strings.Repeat("é", maxLocatorLength-len("cfi:"))
	tests := []struct {
		book    int
		locator string
		want    int
	}{
		{epub, "cfi:epubcfi(/6/14!/4/2/1:10)", 204},
		{epub, long, 204},
		{epub, long + "x", 400},
		{epub, "cfi:", 400},
		{epub, "page:1", 400},
		{epub, `cfi:\u0000`, 400},
		{pdf, "page:1", 204},
		{pdf, "page:0", 400},
		{pdf, "cfi:epubcfi(/6)", 400},
		{cbz, "page:0", 204},
		{cbr, "page:17", 204},
		{cbz, "page:-1", 400},
		{cbz, "page:+1", 400},
		{cbz, "page:1.5", 400},
		{cbz, "page:", 400},
		{cbz, "page:99999999999", 400},
		{cbz, "17", 400},
		{cbz, "", 400},
		{99, "page:1", 404},
	}
	a := newTestAPI(t)
	for _, tt := range tests {
		a.do(t, alice, "PUT", progressPath(tt.book), `{"locator":"`+tt.locator+`","percent":0.5}`, tt.want)
	}
}

func TestInvalidRequests(t *testing.T) {
	a := newTestAPI(t)
	for _, body := range []string{
		`{"locator":"page:1","percent":1.2}`,
		`{"locator":"page:1","percent":-0.1}`,
		`{"locator":"page:1"}`,
		`{"locator":"page:1","percent":0.5,"page":1}`,
	} {
		a.do(t, alice, "PUT", progressPath(pdf), body, 400)
	}
	a.do(t, alice, "PUT", "/library/books/x/progress", `{}`, 400)
	a.do(t, alice, "GET", "/me/reading?status=unread", "", 400)
	a.do(t, alice, "GET", "/me/reading?limit=201", "", 400)
	a.do(t, alice, "GET", progressPath(pdf), "", 404)
}

func TestNeedsPrincipal(t *testing.T) {
	a := newTestAPI(t)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/me/reading", nil))
	if rec.Code != 401 {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestFinished(t *testing.T) {
	a := newTestAPI(t)
	a.save(t, alice, pdf, `{"locator":"page:42","percent":0.98}`)
	a.save(t, alice, cbz, `{"locator":"page:7","percent":0.995}`)
	a.save(t, alice, epub, `{"locator":"cfi:x","percent":0.3,"finished":true}`)
	a.checkList(t, alice, "", "2 of 1")
	a.checkList(t, alice, "?status=in_progress", "2 of 1")
	a.checkList(t, alice, "?status=finished", "1 3 of 2")
	if got := a.get(t, alice, epub); !got.Finished || got.Locator != "cfi:x" || got.Percent != 0.3 {
		t.Errorf("finished by hand = %+v", got)
	}
	a.save(t, alice, cbz, `{"locator":"page:0","percent":0}`) // reading it again
	a.checkList(t, alice, "", "3 2 of 2")
	a.checkList(t, alice, "?limit=1&offset=1", "2 of 2")
	a.checkList(t, alice, "?offset=5", "of 2")
}

func TestProgressIsPrivate(t *testing.T) {
	a := newTestAPI(t)
	a.save(t, alice, pdf, `{"locator":"page:42","percent":0.42}`)
	a.do(t, bob, "GET", progressPath(pdf), "", 404)
	a.checkList(t, bob, "", "of 0")
	a.save(t, bob, pdf, `{"locator":"page:1","percent":0}`)
	a.do(t, bob, "DELETE", progressPath(pdf), "", 204)
	if got := a.get(t, alice, pdf); got.Locator != "page:42" {
		t.Errorf("alice's progress = %+v", got)
	}
}

func TestCascades(t *testing.T) {
	a := newTestAPI(t)
	for _, user := range []int64{alice, bob} {
		a.save(t, user, pdf, `{"locator":"page:1","percent":0}`)
		a.save(t, user, cbz, `{"locator":"page:1","percent":0}`)
	}
	a.exec(t, `DELETE FROM books WHERE id = 2`)
	a.checkList(t, alice, "", "3 of 1")
	a.exec(t, `DELETE FROM users WHERE id = 1`)
	a.checkList(t, alice, "", "of 0")
	a.checkList(t, bob, "", "3 of 1")
}

// The book can be deleted after its format was read, and SQLite can give its id to the
// next one, whose format can be another: the locator would not fit it.
func TestSaveInABookGoneMeanwhile(t *testing.T) {
	for name, after := range map[string]string{
		"deleted":  `DELETE FROM books WHERE id = 1`,
		"replaced": `UPDATE books SET uid = 'next', format = 'pdf' WHERE id = 1; DELETE FROM reading_progress`,
	} {
		t.Run(name, func(t *testing.T) {
			a := newTestAPI(t)
			a.save(t, alice, epub, `{"locator":"cfi:old","percent":0.1}`)
			a.svc.books = fakeBooks{after: func() { a.exec(t, after) }}
			if body := a.do(t, alice, "PUT", progressPath(epub), `{"locator":"cfi:epub","percent":0.2}`, 404); !strings.Contains(body, "book not found") {
				t.Errorf("late save = %s", body)
			}
			a.do(t, alice, "GET", progressPath(epub), "", 404)
		})
	}
}

func TestTooManySaves(t *testing.T) {
	a := newTestAPI(t)
	const body = `{"locator":"page:1","percent":0}`
	start := time.Now()
	var codes []int
	for range 10 {
		rec := a.send(t, alice, "PUT", progressPath(pdf), body)
		codes = append(codes, rec.Code)
		if rec.Code == 429 && rec.Header().Get("Retry-After") != "1" {
			t.Errorf("Retry-After = %q, want 1", rec.Header().Get("Retry-After"))
		}
	}
	if time.Since(start) >= saveWindow {
		t.Skip("the machine is too slow for 10 saves in a second")
	}
	if got := fmt.Sprint(codes); got != "[204 204 429 429 429 429 429 429 429 429]" {
		t.Errorf("10 saves = %s, want the first 2 to succeed", got)
	}
	if rec := a.send(t, bob, "PUT", progressPath(pdf), body); rec.Code != 204 {
		t.Errorf("another user = %d, want 204", rec.Code)
	}
}

func TestSaveLimiterWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newSaveLimiter()
		check := func(user int64, want bool) {
			t.Helper()
			if got := l.allow(user); got != want {
				t.Errorf("allow(%d) = %v, want %v", user, got, want)
			}
		}
		check(alice, true)
		time.Sleep(600 * time.Millisecond)
		check(alice, true)
		check(alice, false)
		time.Sleep(400 * time.Millisecond) // the first save leaves the window
		check(alice, true)
		check(alice, false)
		time.Sleep(time.Minute)
		check(bob, true)
		if len(l.saves) != 1 {
			t.Errorf("%d users tracked, want only the last", len(l.saves))
		}
	})
}
