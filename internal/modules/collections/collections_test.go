package collections

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	authapi "go-museion/internal/modules/auth/api"
	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
)

const alice, bob = 1, 2

// fakeBooks describes any book by its id.
type fakeBooks struct{ libraryapi.Books }

func (fakeBooks) Summaries(_ context.Context, ids []int64) ([]libraryapi.BookSummary, error) {
	var out []libraryapi.BookSummary
	for _, id := range ids {
		out = append(out, libraryapi.BookSummary{ID: id, Title: fmt.Sprint("Book ", id), Authors: []string{}})
	}
	return out, nil
}

// testAPI is the module on an empty database with the users alice and bob and the
// books 1 to 5.
type testAPI struct {
	conn    *sql.DB
	dialect db.Dialect
	svc     *Service
	mux     *http.ServeMux
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	conn, dialect := dbtest.Open(t)
	a := &testAPI{conn: conn, dialect: dialect, svc: NewService(conn, dialect, fakeBooks{}), mux: http.NewServeMux()}
	a.exec(t, `INSERT INTO users (id, username, email, password_hash, role, created_at) VALUES
		(1, 'alice', 'a', 'h', 'user', '2026-01-01'), (2, 'bob', 'b', 'h', 'user', '2026-01-01')`)
	a.addBooks(t, 5)
	NewHandler(a.svc, slog.New(slog.DiscardHandler)).Routes(a.mux, func(next http.Handler) http.Handler { return next })
	return a
}

func (a *testAPI) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := a.dialect.Exec(t.Context(), a.conn, q, args...); err != nil {
		t.Fatal(err)
	}
}

// insert adds a row for each number from first to last, which the row can hold as
// %[1]d. It is one statement, so that thousands of rows are quick on every database.
func (a *testAPI) insert(t *testing.T, insert, row string, first, last int) {
	t.Helper()
	var rows []string
	for i := first; i <= last; i++ {
		rows = append(rows, fmt.Sprintf(row, i))
	}
	if len(rows) > 0 {
		a.exec(t, insert+strings.Join(rows, ", "))
	}
}

// addBooks adds books until there are n, with the ids 1 to n.
func (a *testAPI) addBooks(t *testing.T, n int) {
	t.Helper()
	var count int
	if err := a.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM books").Scan(&count); err != nil {
		t.Fatal(err)
	}
	a.insert(t, `INSERT INTO books (id, uid, title, sort_title, slug, isbn, description, language, format, storage_key,
		series_index, created_at, updated_at) VALUES `,
		`(%[1]d, 'uid%[1]d', 'T', 'T', 't', '', '', '', 'epub', 'key%[1]d', 0, '2026-01-01', '2026-01-01')`, count+1, n)
}

// do sends a request as the user, checks the status and returns the body. "METHOD
// /path body" is the whole request.
func (a *testAPI) do(t *testing.T, user int64, request string, wantStatus int) string {
	t.Helper()
	parts := append(strings.SplitN(request, " ", 3), "")
	ctx := authapi.WithPrincipal(t.Context(), authapi.Principal{UserID: user, Role: authapi.RoleUser})
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, parts[0], parts[1], strings.NewReader(parts[2])))
	if rec.Code != wantStatus {
		t.Fatalf("user %d: %s = %d %s, want %d", user, request, rec.Code, rec.Body, wantStatus)
	}
	return rec.Body.String()
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

// checkBooks compares the books of alice's collection 1 with want, such as "1 2 3".
func (a *testAPI) checkBooks(t *testing.T, want string) {
	t.Helper()
	got := decode[detailResponse](t, a.do(t, alice, "GET /collections/1?limit=200", 200))
	ids := make([]string, len(got.Books.Items))
	for i, b := range got.Books.Items {
		ids[i] = strconv.FormatInt(b.ID, 10)
	}
	if s := strings.Join(ids, " "); s != want || got.Books.Total != int64(len(ids)) {
		t.Errorf("books = %q, total %d; want %q", s, got.Books.Total, want)
	}
}

func TestCollectionLife(t *testing.T) {
	a := newTestAPI(t)
	created := decode[collectionResponse](t, a.do(t, alice, `POST /collections {"name":" To read ","description":" soon "}`, 201))
	if created.ID != 1 || created.Name != "To read" || created.Description != "soon" || created.CreatedAt.IsZero() {
		t.Errorf("created = %+v", created)
	}
	if body := a.do(t, alice, "GET /collections/1", 200); !strings.Contains(body, `"books":{"items":[],"total":0}`) {
		t.Errorf("empty collection = %s", body)
	}
	for _, id := range []string{"3", "1", "2", "1"} { // 1 twice
		a.do(t, alice, "PUT /collections/1/books/"+id, 204)
	}
	a.checkBooks(t, "3 1 2")
	a.do(t, alice, "DELETE /collections/1/books/1", 204)
	a.do(t, alice, "DELETE /collections/1/books/1", 204)
	a.do(t, alice, "PUT /collections/1/books/1", 204)
	a.checkBooks(t, "3 2 1")

	page := decode[detailResponse](t, a.do(t, alice, "GET /collections/1?limit=1&offset=1", 200))
	if len(page.Books.Items) != 1 || page.Books.Items[0].ID != 2 || page.Books.Total != 3 {
		t.Errorf("second page = %+v", page.Books)
	}

	renamed := decode[collectionResponse](t, a.do(t, alice, `PUT /collections/1 {"name":"to READ"}`, 200))
	if renamed.Name != "to READ" || renamed.Description != "" || renamed.BookCount != 3 ||
		!renamed.CreatedAt.Equal(created.CreatedAt) || renamed.UpdatedAt.Before(created.UpdatedAt) {
		t.Errorf("renamed = %+v", renamed)
	}
	a.do(t, alice, "DELETE /collections/1", 204)
	a.do(t, alice, "GET /collections/1", 404)
	a.do(t, alice, "DELETE /collections/1", 404)
}

func TestCollectionsOfOthersAreNotFound(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"Mine"}`, 201)
	a.do(t, alice, "PUT /collections/1/books/1", 204)
	a.do(t, alice, "PUT /collections/1/books/2", 204)
	before := a.do(t, alice, "GET /collections/1", 200)

	for _, request := range []string{
		"GET /collections/1",
		`PUT /collections/1 {"name":"Stolen"}`,
		"DELETE /collections/1",
		"PUT /collections/1/books/3",
		"PUT /collections/1/books/1",
		"DELETE /collections/1/books/1",
		`PUT /collections/1/order {"book_ids":[2,1]}`,
	} {
		if body := a.do(t, bob, request, 404); !strings.Contains(body, "collection not found") {
			t.Errorf("%s = %s", request, body)
		}
	}
	if body := a.do(t, bob, "GET /collections", 200); strings.TrimSpace(body) != `{"items":[],"total":0}` {
		t.Errorf("bob's list = %s", body)
	}
	if after := a.do(t, alice, "GET /collections/1", 200); after != before {
		t.Errorf("collection changed:\n%s\n%s", before, after)
	}
}

func TestNamesAreUniquePerUser(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"Favorites"}`, 201)
	a.do(t, alice, `POST /collections {"name":" favorites "}`, 409)
	a.do(t, bob, `POST /collections {"name":"Favorites"}`, 201)
	other := decode[collectionResponse](t, a.do(t, alice, `POST /collections {"name":"Other"}`, 201))
	a.do(t, alice, fmt.Sprintf(`PUT /collections/%d {"name":"FAVORITES"}`, other.ID), 409)
}

func TestInvalidRequests(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"Full"}`, 201)
	long := strings.Repeat("é", maxNameLength)
	a.do(t, alice, `POST /collections {"name":"`+long+`"}`, 201)
	for request, want := range map[string]int{
		`POST /collections {"name":"  "}`:              400,
		`POST /collections {"name":"` + long + `x"}`:   400,
		`POST /collections {"name":"a\u0000"}`:         400,
		`POST /collections {"name":"a","color":"red"}`: 400,
		"GET /collections/x":                           400,
		"GET /collections?limit=0":                     400,
		"GET /collections?contains=x":                  400,
		"GET /collections/1?offset=-1":                 400,
		"PUT /collections/1/books/0":                   400,
		"PUT /collections/1/books/99":                  404,
		"PUT /collections/9/books/1":                   404,
		`PUT /collections/9/order {"book_ids":[]}`:     404,
		`POST /collections {"name":"a","description":"` + strings.Repeat("x", maxDescriptionLength+1) + `"}`: 400,
	} {
		a.do(t, alice, request, want)
	}
	if body := a.do(t, alice, "PUT /collections/1/books/99", 404); !strings.Contains(body, "book not found") {
		t.Errorf("unknown book = %s", body)
	}
}

func TestNeedsPrincipal(t *testing.T) {
	a := newTestAPI(t)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/collections", nil))
	if rec.Code != 401 {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestReorder(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"c"}`, 201)
	a.do(t, alice, `PUT /collections/1/order {"book_ids":[]}`, 204)
	for _, id := range []string{"1", "2", "3"} {
		a.do(t, alice, "PUT /collections/1/books/"+id, 204)
	}
	for _, ids := range []string{"1,2", "1,2,3,4", "1,2,2", "1,2,4", ""} {
		a.do(t, alice, `PUT /collections/1/order {"book_ids":[`+ids+`]}`, 400)
		a.checkBooks(t, "1 2 3")
	}
	a.do(t, alice, `PUT /collections/1/order {"book_ids":[3,1,2]}`, 204)
	a.checkBooks(t, "3 1 2")
}

// More books than one UPDATE takes.
func TestReorderInChunks(t *testing.T) {
	const n = 2*reorderChunk + 1
	a := newTestAPI(t)
	a.addBooks(t, n)
	a.do(t, alice, `POST /collections {"name":"c"}`, 201)
	a.exec(t, `INSERT INTO collection_books SELECT 1, id, id, '2026-01-01' FROM books`)
	want := make([]int64, n)
	for i := range want {
		want[i] = int64(n - i)
	}
	if err := a.svc.Reorder(t.Context(), alice, 1, want); err != nil {
		t.Fatal(err)
	}
	got, err := NewRepository(a.conn, a.dialect).BookIDs(t.Context(), alice, 1, n+1, 0)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("order was not reversed: %v", err)
	}
}

func TestLimits(t *testing.T) {
	a := newTestAPI(t)
	a.insert(t, `INSERT INTO collections (user_id, name, name_key, description, created_at, updated_at) VALUES `,
		`(1, '%[1]d', '%[1]d', '', '2026-01-01', '2026-01-01')`, 1, maxCollections)
	a.do(t, alice, `POST /collections {"name":"one more"}`, 422)
	a.do(t, bob, `POST /collections {"name":"one more"}`, 201)

	a.addBooks(t, maxBooks+1)
	a.exec(t, `INSERT INTO collection_books SELECT 1, id, id, '2026-01-01' FROM books WHERE id <= ?`, maxBooks)
	a.do(t, alice, "PUT /collections/1/books/"+strconv.Itoa(maxBooks+1), 422)
	a.do(t, alice, "PUT /collections/1/books/1", 204) // already there
}

// Requests at the same time do not all see the last free place. It can only fail on
// Postgres and MySQL: on SQLite, transactions never overlap.
func TestLimitRaces(t *testing.T) {
	a := newTestAPI(t)
	a.insert(t, `INSERT INTO collections (user_id, name, name_key, description, created_at, updated_at) VALUES `,
		`(1, '%[1]d', '%[1]d', '', '2026-01-01', '2026-01-01')`, 1, maxCollections-1)
	const requests = 30 // MySQL takes 151 connections, and other packages are tested meanwhile
	a.addBooks(t, maxBooks+requests)
	a.exec(t, `INSERT INTO collection_books SELECT 1, id, id, '2026-01-01' FROM books WHERE id < ?`, maxBooks)

	for _, tt := range []struct {
		name, table string
		limit       int
		request     func(i int) error
	}{
		{"collections", "collections", maxCollections, func(i int) error {
			_, err := a.svc.Create(t.Context(), alice, fmt.Sprint("new ", i), "")
			return err
		}},
		{"books of a collection", "collection_books", maxBooks, func(i int) error {
			return a.svc.AddBook(t.Context(), alice, 1, int64(maxBooks+i))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dbtest.Race(t, a.conn, requests, func(i int) {
				if err := tt.request(i); err != nil && !errors.Is(err, ErrTooManyCollections) && !errors.Is(err, ErrTooManyBooks) {
					t.Error(err)
				}
			})
			var n int
			if err := a.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+tt.table).Scan(&n); err != nil || n != tt.limit {
				t.Errorf("%d rows, %v; want %d", n, err, tt.limit)
			}
		})
	}
}

func TestListContains(t *testing.T) {
	a := newTestAPI(t)
	for _, name := range []string{"b", "C", "a"} {
		a.do(t, alice, `POST /collections {"name":"`+name+`"}`, 201)
	}
	a.do(t, alice, "PUT /collections/1/books/4", 204)
	a.do(t, alice, "PUT /collections/3/books/4", 204)
	a.do(t, alice, "PUT /collections/3/books/5", 204)
	a.do(t, alice, "PUT /collections/2/books/5", 204)

	type item struct {
		Name      string `json:"name"`
		BookCount int    `json:"book_count"`
		Contains  *bool  `json:"contains"`
	}
	type list struct {
		Items []item `json:"items"`
		Total int    `json:"total"`
	}
	describe := func(l list) string {
		s := strconv.Itoa(l.Total)
		for _, i := range l.Items {
			s += fmt.Sprintf(" %s:%d", i.Name, i.BookCount)
			if i.Contains != nil {
				s += fmt.Sprintf(":%v", *i.Contains)
			}
		}
		return s
	}
	for query, want := range map[string]string{
		"":                   "3 a:2 b:1 C:1",
		"?contains=4":        "3 a:2:true b:1:true C:1:false",
		"?contains=99":       "3 a:2:false b:1:false C:1:false",
		"?limit=1&offset=1":  "3 b:1",
		"?limit=10&offset=9": "3",
	} {
		if got := describe(decode[list](t, a.do(t, alice, "GET /collections"+query, 200))); got != want {
			t.Errorf("list%s = %q, want %q", query, got, want)
		}
	}
}

func TestCascades(t *testing.T) {
	a := newTestAPI(t)
	for _, user := range []int64{alice, bob} {
		a.do(t, user, `POST /collections {"name":"c"}`, 201)
		a.do(t, user, fmt.Sprintf("PUT /collections/%d/books/1", user), 204)
		a.do(t, user, fmt.Sprintf("PUT /collections/%d/books/2", user), 204)
	}
	count := func(want string) {
		t.Helper()
		var got string
		err := a.conn.QueryRowContext(t.Context(),
			`SELECT CONCAT((SELECT COUNT(*) FROM collections), ' ', (SELECT COUNT(*) FROM collection_books))`).Scan(&got)
		if err != nil || got != want {
			t.Errorf("collections and their books = %q, %v; want %q", got, err, want)
		}
	}
	count("2 4")
	a.exec(t, `DELETE FROM books WHERE id = 1`)
	count("2 2")
	a.exec(t, `DELETE FROM users WHERE id = 2`)
	count("1 1")
}

// countingQuerier counts the queries that go through it.
type countingQuerier struct {
	db.Querier
	n int
}

func (c *countingQuerier) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	c.n++
	return c.Querier.QueryContext(ctx, q, args...)
}

func (c *countingQuerier) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	c.n++
	return c.Querier.QueryRowContext(ctx, q, args...)
}

// Two queries here and one call to Summaries, which library tests to be two more.
func TestGetQueryCount(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"c"}`, 201)
	for _, id := range []string{"1", "2", "3"} {
		a.do(t, alice, "PUT /collections/1/books/"+id, 204)
	}
	for _, limit := range []int{1, 3} {
		conn := &countingQuerier{Querier: a.conn}
		a.svc.reads = conn
		if _, books, err := a.svc.Get(t.Context(), alice, 1, limit, 0); err != nil || len(books) != limit {
			t.Fatalf("Get = %d books, %v; want %d", len(books), err, limit)
		}
		if conn.n != 2 {
			t.Errorf("%d queries for %d books, want 2", conn.n, limit)
		}
	}
}

// hookQuerier calls before ahead of each query for many rows.
type hookQuerier struct {
	db.Querier
	before func()
}

func (h *hookQuerier) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	h.before()
	return h.Querier.QueryContext(ctx, q, args...)
}

// SQLite can give the id of a deleted collection to the next one, which can be of
// another user, also between the queries of Get.
func TestGetNeverMixesOwners(t *testing.T) {
	dbtest.SQLiteOnly(t, "only SQLite gives the id of a deleted row to the next one")
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"Mine"}`, 201)
	a.do(t, alice, "PUT /collections/1/books/1", 204)
	a.svc.reads = &hookQuerier{Querier: a.conn, before: func() {
		a.do(t, alice, "DELETE /collections/1", 204)
		if c := decode[collectionResponse](t, a.do(t, bob, `POST /collections {"name":"Secret"}`, 201)); c.ID != 1 {
			t.Fatalf("bob's collection has id %d, want 1", c.ID)
		}
		a.do(t, bob, "PUT /collections/1/books/2", 204)
	}}
	if _, books, err := a.svc.Get(t.Context(), alice, 1, 10, 0); err != nil || len(books) != 0 {
		t.Errorf("alice sees %+v, %v; want none of bob's books", books, err)
	}
}

func TestCollectionCovers(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, `POST /collections {"name":"Stories"}`, 201)
	a.exec(t, "UPDATE books SET cover_key='test'")
	for _, id := range []string{"5", "1", "4", "3", "2"} {
		a.do(t, alice, "PUT /collections/1/books/"+id, 204)
	}
	ctx := authapi.WithReaderSigner(t.Context(), func(id int64, uid, kind string) string { return fmt.Sprintf("%d/%s/%s", id, uid, kind) })
	got, _, err := a.svc.List(ctx, alice, 0, 50, 0)
	if err != nil || len(got) != 1 || !slices.Equal(got[0].CoverURLs, []string{"5/uid5/cover", "1/uid1/cover", "4/uid4/cover", "3/uid3/cover"}) {
		t.Fatalf("covers %v, %v", got, err)
	}
}
