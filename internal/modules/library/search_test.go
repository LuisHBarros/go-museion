package library

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go-museion/internal/platform/httpjson"
)

func TestBookSearch(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "genres", `{"name":"Fantasy"}`, 201, nil)
	d := draft("aa")
	d.Authors = []string{"J. R. R. Tolkien"}
	d.Series = "Middle-earth"
	d.Publisher = "Allen & Unwin"
	d.SeriesIndex = 2
	d.GenreIDs = []int64{1}
	a.imports(t, d)
	a.do(t, "POST", "books", `{"title":"Ação 100%","format":"cbz","storage_key":"b","genre_ids":[1],"series_id":1,"series_index":1}`, 201, nil)
	a.do(t, "POST", "books", `{"title":"Another","format":"cbz","storage_key":"c"}`, 201, nil)
	check := func(q string, total int64, ids ...int64) {
		t.Helper()
		var list httpjson.List[bookResponse]
		a.do(t, "GET", "books?"+q, "", 200, &list)
		var got []int64
		for _, b := range list.Items {
			got = append(got, b.ID)
		}
		if list.Total != total || !slices.Equal(ids, got) {
			t.Errorf("%s got %v total %d", q, got, list.Total)
		}
	}
	check("q=tolkien", 1, 1)
	check("q=acao", 1, 2)
	check("q=100%25", 1, 2)
	check("q=HOBBIT+middle+unwin", 1, 1)
	check("author_id=1&series_id=1&publisher_id=1&genre_id=1", 1, 1)
	check("genre_id=1&format=cbz", 1, 2)
	check("format=cbz&format=epub&sort=newest&limit=1", 3, 3)
	check("series_id=1&sort=series", 2, 2, 1)
	a.do(t, "PUT", "authors/1", `{"name":"Pratchett"}`, 200, nil)
	check("q=tolkien", 0)
	check("q=pratchett", 1, 1)
	a.do(t, "PUT", "series/1", `{"name":"Discworld"}`, 200, nil)
	a.do(t, "PUT", "publishers/1", `{"name":"Editora"}`, 200, nil)
	check("q=discworld", 2, 2, 1)
	check("q=editora", 1, 1)
	a.do(t, "PUT", "books/1", `{"title":"New","format":"pdf","storage_key":"a"}`, 200, nil)
	check("q=pratchett", 0)
	check("q=new", 1, 1)
	for _, q := range []string{"q=100%", "q=x", "q=" + strings.Repeat("x", 101), "format=mobi", "sort=series", "sort=other", "genre_id=0", "author_id=1&author_id=2", "publisher_id=abc"} {
		a.do(t, "GET", "books?"+q, "", 400, nil)
	}
}

func TestBackfill(t *testing.T) {
	a := newTestAPI(t)
	for i := range 501 {
		a.imports(t, draft(fmt.Sprint(i)))
	}
	if _, err := a.conn.ExecContext(t.Context(), "UPDATE books SET search_text = ''"); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.BackfillSearch(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got httpjson.List[bookResponse]
	a.do(t, "GET", "books?q=hobbit", "", 200, &got)
	if got.Total != 501 {
		t.Fatal(got.Total)
	}
}
