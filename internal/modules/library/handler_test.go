package library

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/storage"
)

// The named kinds share their code, so one test covers the life of each.
func TestNamedCRUD(t *testing.T) {
	tests := []struct {
		path, singular string
		create, update string
		field          string // a field besides the name; "" if there is none
		created        string // its value after create; update leaves it out
	}{
		{"authors", "author", `{"name":" Ursula K. Le Guin ","image":"u.jpg","nationality":"us"}`, `{"name":"Machado de Assis"}`, "nationality", "US"},
		{"genres", "genre", `{"name":"Fantasy","description":"Dragons"}`, `{"name":"Horror"}`, "description", "Dragons"},
		{"publishers", "publisher", `{"name":"Penguin","logo":"p.png"}`, `{"name":"Ace"}`, "logo", "p.png"},
		{"series", "series", `{"name":"Earthsea"}`, `{"name":"Dune"}`, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			a := newTestAPI(t)
			var created, got, updated map[string]any
			a.do(t, "POST", tt.path, tt.create, http.StatusCreated, &created)
			item := fmt.Sprintf("%s/%v", tt.path, created["id"])
			if name := created["name"].(string); name == "" || name != strings.TrimSpace(name) {
				t.Errorf("name = %q, want it trimmed", name)
			}
			checkField(t, created, tt.field, tt.created)

			a.do(t, "GET", item, "", http.StatusOK, &got)
			if !reflect.DeepEqual(got, created) {
				t.Errorf("get = %v, want what create returned: %v", got, created)
			}

			a.do(t, "PUT", item, tt.update, http.StatusOK, &updated)
			if updated["slug"] == created["slug"] || updated["created_at"] != created["created_at"] || updated["updated_at"] == created["updated_at"] {
				t.Errorf("updated = %v, want a new slug and updated_at but the same created_at as %v", updated, created)
			}
			checkField(t, updated, tt.field, "") // left out, so cleared

			a.do(t, "DELETE", item, "", http.StatusNoContent, nil)
			notFound := tt.singular + " not found"
			a.fails(t, "GET", item, "", http.StatusNotFound, notFound)
			a.fails(t, "PUT", item, tt.update, http.StatusNotFound, notFound)
			a.fails(t, "DELETE", item, "", http.StatusNotFound, notFound)
		})
	}
}

// checkField checks one field of a decoded answer, unless field is "".
func checkField(t *testing.T, item map[string]any, field, want string) {
	t.Helper()
	if field != "" && item[field] != want {
		t.Errorf("%s = %v, want %q", field, item[field], want)
	}
}

func TestDuplicateSlugIsConflict(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "authors", `{"name":"J.R.R. Tolkien"}`, http.StatusCreated, nil)
	a.do(t, "POST", "authors", `{"name":"Isaac Asimov"}`, http.StatusCreated, nil)
	const want = "author already exists"
	a.fails(t, "POST", "authors", `{"name":"Tolkien, J.R.R."}`, http.StatusConflict, want)
	a.fails(t, "PUT", "authors/2", `{"name":"Tolkien, J.R.R."}`, http.StatusConflict, want)
	a.do(t, "PUT", "authors/1", `{"name":"Tolkien, J.R.R."}`, http.StatusOK, nil) // itself is no duplicate
}

func TestInvalidInput(t *testing.T) {
	a := newTestAPI(t)
	book := func(fields string) string {
		return `{"title":"T","format":"epub","storage_key":"k"` + fields + `}`
	}
	tests := []struct{ name, path, body, want string }{
		{"blank author", "authors", `{"name":" "}`, "name is required"},
		{"blank genre", "genres", `{"name":" "}`, "name is required"},
		{"blank publisher", "publishers", `{"name":" "}`, "name is required"},
		{"blank series", "series", `{"name":" "}`, "name is required"},
		{"name without slug", "series", `{"name":"???"}`, "name must have a letter or a digit"},
		{"long name", "genres", `{"name":"` + strings.Repeat("é", 256) + `"}`, "name is too long (maximum 255 characters)"},
		{"NUL", "genres", `{"name":"a\u0000"}`, "name has an invalid character"},
		{"nationality", "authors", `{"name":"a","nationality":"BRA"}`, "nationality must be a two-letter country code"},
		{"blank title", "books", `{"title":" ","format":"epub","storage_key":"k"}`, "title is required"},
		{"unknown format", "books", `{"title":"T","format":"mobi","storage_key":"k"}`, "format must be epub, pdf, cbz or cbr"},
		{"no storage key", "books", `{"title":"T","format":"epub"}`, "storage_key is required"},
		{"bad date", "books", book(`,"published_at":"21/09/1937"`), "published_at must be a date such as 1937-09-21"},
		{"unknown author", "books", book(`,"author_ids":[9]`), "unknown author, genre, series or publisher"},
		{"unknown genre", "books", book(`,"genre_ids":[9]`), "unknown author, genre, series or publisher"},
		{"unknown series", "books", book(`,"series_id":9`), "unknown author, genre, series or publisher"},
		{"unknown publisher", "books", book(`,"publisher_id":9`), "unknown author, genre, series or publisher"},
		{"unknown field", "books", book(`,"slug":"x"`), "invalid JSON body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a.fails(t, "POST", tt.path, tt.body, http.StatusBadRequest, tt.want)
		})
	}
	// In particular, a book whose links fail must not stay behind.
	var list httpjson.List[bookResponse]
	if a.do(t, "GET", "books", "", http.StatusOK, &list); list.Total != 0 {
		t.Errorf("%d books stored by invalid requests", list.Total)
	}
	for _, path := range []string{"books/abc", "books/0", "books/-1"} {
		a.fails(t, "GET", path, "", http.StatusBadRequest, "invalid id")
	}
}

// seedReferences creates two authors, two genres, a publisher and a series.
func seedReferences(t *testing.T, a *testAPI) {
	t.Helper()
	for _, r := range [][2]string{
		{"authors", "Terry Pratchett"},
		{"authors", "Neil Gaiman"},
		{"genres", "Fantasy"},
		{"genres", "Comedy"},
		{"publishers", "Gollancz"},
		{"series", "Omens"},
	} {
		a.do(t, "POST", r[0], `{"name":"`+r[1]+`"}`, http.StatusCreated, nil)
	}
}

func TestBookCRUD(t *testing.T) {
	a := newTestAPI(t)
	seedReferences(t, a)

	var created, got, updated bookResponse
	a.do(t, "POST", "books", `{"title":"The Good Omens","format":"epub","storage_key":"a.epub","isbn":"9780575048003",
		"language":"en","description":"Nice and accurate","series_id":1,"series_index":1.5,"publisher_id":1,
		"author_ids":[2,1,2],"genre_ids":[1],"published_at":"1990-05-10"}`, http.StatusCreated, &created)
	if created.SortTitle != "Good Omens" || created.Slug != "the-good-omens" {
		t.Errorf("sort title, slug = %q, %q", created.SortTitle, created.Slug)
	}
	if !slices.Equal(created.AuthorIDs, []int64{2, 1}) {
		t.Errorf("author_ids = %v, want the given order without repeats", created.AuthorIDs)
	}
	if created.PublishedAt == nil || *created.PublishedAt != "1990-05-10" {
		t.Errorf("published_at = %v, want 1990-05-10", created.PublishedAt)
	}
	if created.SeriesID == nil || *created.SeriesID != 1 || created.SeriesIndex != 1.5 || created.PublisherID == nil {
		t.Errorf("book = %+v, want its series and publisher", created)
	}
	a.do(t, "GET", "books/1", "", http.StatusOK, &got)
	created.Authors = []string{"Neil Gaiman", "Terry Pratchett"}
	if !reflect.DeepEqual(got, created) {
		t.Errorf("get = %+v, want what create returned: %+v", got, created)
	}

	// The index means nothing without a series, so it is dropped.
	body := a.do(t, "PUT", "books/1", `{"title":"Good Omens","series_index":3,"genre_ids":[2]}`,
		http.StatusOK, &updated)
	if updated.Title != "Good Omens" || updated.SeriesIndex != 0 || !slices.Equal(updated.GenreIDs, []int64{2}) {
		t.Errorf("updated = %+v", updated)
	}
	for _, want := range []string{`"author_ids":[]`, `"series_id":null`, `"publisher_id":null`, `"published_at":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("updated = %s, want %s", body, want)
		}
	}

	// A failed update changes nothing, links included.
	a.fails(t, "PUT", "books/1", `{"title":"X","genre_ids":[1,9]}`,
		http.StatusBadRequest, "unknown author, genre, series or publisher")
	a.do(t, "GET", "books/1", "", http.StatusOK, &got)
	if !reflect.DeepEqual(got, updated) {
		t.Errorf("after a failed update = %+v, want %+v", got, updated)
	}
	a.fails(t, "PUT", "books/9", `{"title":"X","genre_ids":[1]}`, http.StatusNotFound, "book not found")
}

// The format and the storage key describe the stored file. A client can leave them
// out or send them back, but not change them.
func TestUpdateCannotChangeFile(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	path := fmt.Sprintf("books/%d", b.ID)
	for _, tt := range []struct{ name, fields, want string }{
		{"another key", `"storage_key":"new"`, "storage_key cannot be changed"},
		{"the key of the server's covers", `"storage_key":"covers/1/600.jpg"`, "storage_key cannot be changed"},
		{"another format", `"format":"pdf"`, "format cannot be changed"},
		{"an unknown format", `"format":"mobi"`, "format cannot be changed"},
		{"both, one the same", `"format":"epub","storage_key":"new"`, "storage_key cannot be changed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a.fails(t, "PUT", path, `{"title":"New",`+tt.fields+`}`, http.StatusBadRequest, tt.want)
			if got, err := a.svc.Books.Get(t.Context(), b.ID); err != nil || !reflect.DeepEqual(got, b) {
				t.Errorf("book = %+v, %v; want it unchanged: %+v", got, err, b)
			}
		})
	}
	for name, fields := range map[string]string{
		"left out":  ``,
		"the same":  `,"format":"epub","storage_key":"` + b.StorageKey + `"`,
		"both null": `,"format":null,"storage_key":null`,
		"empty":     `,"format":"","storage_key":""`,
	} {
		t.Run(name, func(t *testing.T) {
			var got bookResponse
			a.do(t, "PUT", path, `{"title":"New"`+fields+`}`, http.StatusOK, &got)
			if got.Title != "New" || got.Format != b.Format || got.StorageKey != b.StorageKey {
				t.Errorf("book = %+v, want the new title and the same file", got)
			}
		})
	}
}

// The server keeps its own files under these prefixes. A manual entry there would
// block a later import, or show the cover of another book.
func TestCreateRefusesServerKeys(t *testing.T) {
	a := newTestAPI(t)
	for _, key := range []string{"books/ab/cd/abcd.epub", "covers/1/600.jpg"} {
		a.fails(t, "POST", "books", `{"title":"T","format":"epub","storage_key":"`+key+`"}`,
			http.StatusBadRequest, "storage_key cannot start with books/ or covers/")
	}
	a.checkCount(t, 0, "books")
	a.do(t, "POST", "books", `{"title":"T","format":"epub","storage_key":"mybooks/covers/a.epub"}`, http.StatusCreated, nil)
}

// A key that no storage takes could never be read, nor corrected later. Whatever Create
// accepts, a storage must take.
func TestCreateRefusesKeysNoStorageTakes(t *testing.T) {
	a := newTestAPI(t)
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{
		"manual//a.pdf":            400,
		"/a.pdf":                   400,
		"manual/":                  400,
		"./a.pdf":                  400,
		"manual/../a.pdf":          400,
		"../a.pdf":                 400,
		".":                        400,
		`manual\\a.pdf`:            400, // one \, in JSON
		"a.pdf":                    201,
		"manual/a.pdf":             201,
		"manual/Tomo 1, ação.pdf":  201,
		"manual/..a.pdf":           201,
		"manual/.hidden/a...b.pdf": 201,
	} {
		body := `{"title":"T","format":"pdf","storage_key":"` + key + `"}`
		if want == 400 {
			a.fails(t, "POST", "books", body, 400, "storage_key must be a relative path such as comics/one.cbz, without empty, . or .. parts and without \\")
			continue
		}
		var b bookResponse
		a.do(t, "POST", "books", body, want, &b)
		if _, _, err := local.Open(t.Context(), b.StorageKey); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("open %q: %v, want only that it is missing", b.StorageKey, err)
		}
	}
	a.fails(t, "POST", "books", `{"title":"T","format":"pdf","storage_key":" "}`, 400, "storage_key is required")
}

// A new column of books has to be added to one of these lists: fixed if it is set
// only when the book is created or by the server, editable if PUT replaces it.
func TestBookColumnsAreClassified(t *testing.T) {
	fixed := []string{
		"uid", "created_at", "sha256", "size_bytes", "original_name", "format", "storage_key",
		"cover_key", "storage_backend", "cover_backend",
	}
	editable := []string{
		"updated_at", "title", "sort_title", "slug", "isbn", "description", "language",
		"series_id", "series_index", "publisher_id", "published_at",
	}
	check := func(name string, got, want []string) {
		t.Helper()
		got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
		if !slices.Equal(got, want) {
			t.Errorf("%s columns = %q, want %q", name, got, want)
		}
	}
	check("fixed", booksTable.columns[:booksTable.fixed], fixed)
	check("editable", booksTable.columns[booksTable.fixed:], editable)

	// The table has only two more: the id, and the text the search derives.
	a := newTestAPI(t)
	check("stored", a.bookColumns(t), slices.Concat(fixed, editable, []string{"id", "search_text"}))
}

func TestBookStorageKeyIsUnique(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "books", `{"title":"Dune","format":"epub","storage_key":"dune.epub"}`, http.StatusCreated, nil)
	a.do(t, "POST", "books", `{"title":"Dune","format":"pdf","storage_key":"dune.pdf"}`, http.StatusCreated, nil) // same slug
	a.fails(t, "POST", "books", `{"title":"Other","format":"epub","storage_key":"dune.epub"}`,
		http.StatusConflict, "book already exists")
}

func TestDeleteInUse(t *testing.T) {
	a := newTestAPI(t)
	seedReferences(t, a)
	a.do(t, "POST", "books", `{"title":"T","format":"epub","storage_key":"k","series_id":1,"publisher_id":1,"author_ids":[1],"genre_ids":[1]}`,
		http.StatusCreated, nil)

	used := map[string]string{"authors/1": "author", "genres/1": "genre", "publishers/1": "publisher", "series/1": "series"}
	for path, name := range used {
		a.fails(t, "DELETE", path, "", http.StatusConflict, name+" is still used by a book")
	}
	a.do(t, "DELETE", "books/1", "", http.StatusNoContent, nil)
	for path := range used {
		a.do(t, "DELETE", path, "", http.StatusNoContent, nil)
	}
}

func TestList(t *testing.T) {
	a := newTestAPI(t)
	seedReferences(t, a)
	if body := a.do(t, "GET", "books", "", http.StatusOK, nil); body != `{"items":[],"total":0}`+"\n" {
		t.Errorf("empty list = %s", body)
	}
	for i, title := range []string{"The Zoo", "banana", "An Apple"} {
		a.do(t, "POST", "books", fmt.Sprintf(`{"title":%q,"format":"epub","storage_key":"%d","author_ids":[%d]}`, title, i, i%2+1),
			http.StatusCreated, nil)
	}
	tests := []struct {
		query   string
		titles  []string
		authors []int64
	}{
		{"", []string{"An Apple", "banana", "The Zoo"}, []int64{1, 2, 1}},
		{"?limit=2", []string{"An Apple", "banana"}, []int64{1, 2}},
		{"?limit=2&offset=2", []string{"The Zoo"}, []int64{1}},
		{"?offset=3", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			var list httpjson.List[bookResponse]
			a.do(t, "GET", "books"+tt.query, "", http.StatusOK, &list)
			var titles []string
			var authors []int64
			for _, b := range list.Items {
				titles = append(titles, b.Title)
				authors = append(authors, b.AuthorIDs...)
				checkAuthors(t, b)
			}
			if !slices.Equal(titles, tt.titles) || !slices.Equal(authors, tt.authors) || list.Total != 3 {
				t.Errorf("list = %v by %v, total %d; want %v by %v, total 3", titles, authors, list.Total, tt.titles, tt.authors)
			}
		})
	}
	for _, q := range []string{"limit=0", "limit=201", "limit=x"} {
		a.fails(t, "GET", "books?"+q, "", http.StatusBadRequest, "limit must be a number from 1 to 200")
	}
	for _, q := range []string{"offset=-1", "offset=x"} {
		a.fails(t, "GET", "books?"+q, "", http.StatusBadRequest, "offset must be a number from 0")
	}
}

func TestDatabaseErrorIsNotShown(t *testing.T) {
	a := newTestAPI(t)
	if err := a.conn.Close(); err != nil {
		t.Fatal(err)
	}
	const body = `{"title":"T","format":"epub","storage_key":"k"}`
	for _, r := range [][3]string{
		{"GET", "books", ""},
		{"GET", "books/1", ""},
		{"POST", "books", body},
		{"PUT", "books/1", body},
		{"DELETE", "books/1", ""},
	} {
		a.fails(t, r[0], r[1], r[2], http.StatusInternalServerError, "internal error")
	}
}

// Every route must be behind the right guard.
func TestRoutesAreGuarded(t *testing.T) {
	mux := http.NewServeMux()
	stop := func(status int) Guard {
		return func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		}
	}
	const read, write = http.StatusUnauthorized, http.StatusForbidden
	NewHandler(NewService(nil, "", nil, nil), nil, nil).Routes(mux, stop(read), stop(write))
	for _, path := range []string{"authors", "genres", "publishers", "series", "books"} {
		for _, r := range []struct {
			method, path string
			want         int
		}{
			{"GET", path, read},
			{"GET", path + "/1", read},
			{"POST", path, write},
			{"PUT", path + "/1", write},
			{"DELETE", path + "/1", write},
		} {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), r.method, "/library/"+r.path, nil))
			if rec.Code != r.want {
				t.Errorf("%s %s = %d, want %d", r.method, r.path, rec.Code, r.want)
			}
		}
	}
}

func checkAuthors(t *testing.T, b bookResponse) {
	t.Helper()
	for i, id := range b.AuthorIDs {
		if len(b.Authors) <= i || b.Authors[i] != map[int64]string{1: "Terry Pratchett", 2: "Neil Gaiman"}[id] {
			t.Errorf("authors %v do not match %v", b.Authors, b.AuthorIDs)
		}
	}
}
