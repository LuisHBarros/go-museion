package reading

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/httpjson"
)

func bookmarksPath(book int) string { return fmt.Sprintf("/library/books/%d/bookmarks", book) }

func (a *testAPI) bookmark(t *testing.T, user int64, book int, body string) (b bookmarkResponse) {
	t.Helper()
	if err := json.Unmarshal([]byte(a.do(t, user, "POST", bookmarksPath(book), body, 201)), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// checkBookmarks compares the notes of the listed bookmarks and the total with want,
// such as "a b of 2".
func (a *testAPI) checkBookmarks(t *testing.T, user int64, book int, query, want string) {
	t.Helper()
	var list httpjson.List[bookmarkResponse]
	body := a.do(t, user, "GET", bookmarksPath(book)+query, "", 200)
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, b := range list.Items {
		got += b.Note + " "
	}
	if got += fmt.Sprint("of ", list.Total); got != want || list.Items == nil {
		t.Errorf("bookmarks%s = %s, want %q", query, body, want)
	}
}

func TestBookmarkLife(t *testing.T) {
	a := newTestAPI(t)
	b := a.bookmark(t, alice, pdf, `{"locator":"page:5","percent":0.5,"note":" middle ","quote":"quoted"}`)
	if b.ID == 0 || b.BookID != pdf || b.Locator != "page:5" || b.Percent != 0.5 || b.Note != "middle" || b.CreatedAt.IsZero() {
		t.Errorf("created = %+v", b)
	}
	a.bookmark(t, alice, pdf, `{"locator":"page:9","percent":0.9,"note":"end"}`)
	a.bookmark(t, alice, pdf, `{"locator":"page:1","percent":0,"note":"start"}`)
	a.bookmark(t, alice, pdf, `{"locator":"page:5","percent":0.5,"note":"again"}`) // the same place
	a.bookmark(t, alice, cbz, `{"locator":"page:0","percent":0}`)                  // another book
	a.checkBookmarks(t, alice, pdf, "", "start middle again end of 4")
	a.checkBookmarks(t, alice, pdf, "?limit=2&offset=1", "middle again of 4")
	a.checkBookmarks(t, alice, pdf, "?offset=9", "of 4")

	path := fmt.Sprintf("%s/%d", bookmarksPath(pdf), b.ID)
	var changed bookmarkResponse
	if err := json.Unmarshal([]byte(a.do(t, alice, "PUT", path, `{"note":"half"}`, 200)), &changed); err != nil {
		t.Fatal(err)
	}
	if changed.Quote != "quoted" || changed.Note != "half" || changed.Locator != b.Locator || !changed.CreatedAt.Equal(b.CreatedAt) || changed.UpdatedAt.Before(b.UpdatedAt) {
		t.Errorf("changed = %+v, was %+v", changed, b)
	}
	a.do(t, alice, "PUT", path, `{"note":"half","quote":"`+strings.Repeat("é", 1001)+`"}`, 400)
	a.do(t, alice, "PUT", path, `{"note":"half","quote":"replacement"}`, 200)
	if !strings.Contains(a.do(t, alice, "GET", bookmarksPath(pdf), "", 200), `"quote":"replacement"`) {
		t.Error("missing updated quote")
	}
	a.checkBookmarks(t, alice, pdf, "", "start half again end of 4")
	a.do(t, alice, "DELETE", path, "", 204)
	a.do(t, alice, "DELETE", path, "", 404)
	a.do(t, alice, "PUT", path, `{"note":"x"}`, 404)
	a.checkBookmarks(t, alice, pdf, "", "start again end of 3")
	a.checkBookmarks(t, alice, epub, "", "of 0")
}

func TestBookmarkInput(t *testing.T) {
	a := newTestAPI(t)
	for _, tt := range []struct {
		book int
		body string
		want int
	}{
		{epub, `{"locator":"page:1","percent":0.5}`, 400},
		{pdf, `{"locator":"cfi:epubcfi(/6)","percent":0.5}`, 400},
		{epub, `{"locator":"cfi:epubcfi(/6)","percent":0.5}`, 201},
		{pdf, `{"locator":"page:1"}`, 400},
		{pdf, `{"locator":"page:1","percent":1.1}`, 400},
		{pdf, `{"locator":"page:1","percent":0,"color":"red"}`, 400},
		{pdf, `{"locator":"page:1","percent":0,"note":"` + strings.Repeat("é", maxNoteLength) + `"}`, 201},
		{pdf, `{"locator":"page:1","percent":0,"note":"` + strings.Repeat("é", maxNoteLength+1) + `"}`, 400},
		{pdf, `{"locator":"page:1","percent":0,"note":"\u0000"}`, 400},
		{99, `{"locator":"page:1","percent":0}`, 404},
	} {
		a.do(t, alice, "POST", bookmarksPath(tt.book), tt.body, tt.want)
	}
	a.do(t, alice, "GET", bookmarksPath(99), "", 404)
	a.do(t, alice, "GET", bookmarksPath(pdf)+"?limit=0", "", 400)
	a.do(t, alice, "GET", "/library/books/x/bookmarks", "", 400)
	a.do(t, alice, "POST", "/library/books/x/bookmarks", "{}", 400)
	a.do(t, alice, "DELETE", "/library/books/x/bookmarks/1", "", 400)
	a.do(t, alice, "PUT", bookmarksPath(pdf)+"/x", "{}", 400)
	a.do(t, alice, "PUT", bookmarksPath(pdf)+"/2", `{"note":"\u0000"}`, 400)
	a.do(t, alice, "PUT", bookmarksPath(pdf)+"/2", `{"locator":"page:2"}`, 400)
}

func TestBookmarksArePrivate(t *testing.T) {
	a := newTestAPI(t)
	b := a.bookmark(t, alice, pdf, `{"locator":"page:5","percent":0.5,"note":"mine"}`)
	path := fmt.Sprintf("%s/%d", bookmarksPath(pdf), b.ID)
	a.checkBookmarks(t, bob, pdf, "", "of 0")
	a.do(t, bob, "PUT", path, `{"note":"bob"}`, 404)
	a.do(t, bob, "DELETE", path, "", 404)
	// Nor through another book of the same user.
	a.do(t, alice, "DELETE", fmt.Sprintf("%s/%d", bookmarksPath(cbz), b.ID), "", 404)
	a.checkBookmarks(t, alice, pdf, "", "mine of 1")
}

// fillBookmarks gives alice n bookmarks in the pdf.
func (a *testAPI) fillBookmarks(t *testing.T, n int) {
	t.Helper()
	rows := make([]string, n)
	for i := range rows {
		rows[i] = `(1, 2, 'page:1', 0, '', '2026-01-01', '2026-01-01')`
	}
	a.exec(t, `INSERT INTO bookmarks (user_id, book_id, locator, percent, note, created_at, updated_at) VALUES `+strings.Join(rows, ", "))
}

func TestBookmarkLimit(t *testing.T) {
	a := newTestAPI(t)
	a.fillBookmarks(t, maxBookmarks-1)
	const body = `{"locator":"page:1","percent":0}`
	a.bookmark(t, alice, pdf, body)
	if got := a.do(t, alice, "POST", bookmarksPath(pdf), body, 422); !strings.Contains(got, "maximum of 1000 bookmarks") {
		t.Errorf("above the limit = %s", got)
	}
	a.bookmark(t, alice, cbz, body)
	a.bookmark(t, bob, pdf, body)
}

// Requests at the same time do not all see the last free place. It can only fail on
// Postgres and MySQL: on SQLite, transactions never overlap.
func TestBookmarkLimitRace(t *testing.T) {
	a := newTestAPI(t)
	a.fillBookmarks(t, maxBookmarks-1)
	var added, refused atomic.Int64
	const requests = 30 // MySQL takes 151 connections, and other packages are tested meanwhile
	dbtest.Race(t, a.conn, requests, func(int) {
		switch rec := a.send(t, alice, "POST", bookmarksPath(pdf), `{"locator":"page:1","percent":0}`); rec.Code {
		case 201:
			added.Add(1)
		case 422:
			refused.Add(1)
		default:
			t.Errorf("add = %d %s", rec.Code, rec.Body)
		}
	})
	var n int
	if err := a.conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM bookmarks`).Scan(&n); err != nil || n != maxBookmarks || added.Load() != 1 {
		t.Errorf("%d bookmarks, %d added, %d refused, %v; want %d", n, added.Load(), refused.Load(), err, maxBookmarks)
	}
}

func TestBookmarkCascades(t *testing.T) {
	a := newTestAPI(t)
	for _, user := range []int64{alice, bob} {
		a.bookmark(t, user, pdf, `{"locator":"page:1","percent":0}`)
		a.bookmark(t, user, cbz, `{"locator":"page:1","percent":0}`)
	}
	count := func(want int) {
		t.Helper()
		var n int
		if err := a.conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM bookmarks`).Scan(&n); err != nil || n != want {
			t.Errorf("%d bookmarks, %v; want %d", n, err, want)
		}
	}
	a.exec(t, `DELETE FROM books WHERE id = 2`)
	count(2)
	a.exec(t, `DELETE FROM users WHERE id = 1`)
	count(1)
}

// As TestSaveInABookGoneMeanwhile.
func TestBookmarkInABookGoneMeanwhile(t *testing.T) {
	for name, query := range map[string]string{
		"deleted":  `DELETE FROM books WHERE id = 1`,
		"replaced": `UPDATE books SET uid = 'next', format = 'pdf' WHERE id = 1`,
	} {
		t.Run(name, func(t *testing.T) {
			a := newTestAPI(t)
			a.svc.books = fakeBooks{after: func() { a.exec(t, query) }}
			a.do(t, alice, "POST", bookmarksPath(epub), `{"locator":"cfi:x","percent":0.2}`, 404)
		})
	}
}
