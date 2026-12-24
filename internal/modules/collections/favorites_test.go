package collections

import (
	"fmt"
	"strings"
	"testing"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
)

// checkFavorites compares the ids of the listed books and the total with want, such as
// "3 1 of 2".
func (a *testAPI) checkFavorites(t *testing.T, user int64, query, want string) {
	t.Helper()
	body := a.do(t, user, "GET /me/favorites"+query, 200)
	list := decode[httpjson.List[libraryapi.BookSummary]](t, body)
	got := ""
	for _, b := range list.Items {
		got += fmt.Sprint(b.ID, " ")
	}
	if got += fmt.Sprint("of ", list.Total); got != want || list.Items == nil {
		t.Errorf("favorites%s = %s, want %q", query, body, want)
	}
}

func TestFavorites(t *testing.T) {
	a := newTestAPI(t)
	a.checkFavorites(t, alice, "", "of 0")
	for _, id := range []string{"3", "1", "2", "3"} { // 3 twice: it keeps its place
		a.do(t, alice, "PUT /library/books/"+id+"/favorite", 204)
	}
	a.checkFavorites(t, alice, "", "2 1 3 of 3")
	a.checkFavorites(t, alice, "?limit=1&offset=1", "1 of 3")
	a.checkFavorites(t, alice, "?offset=5", "of 3")
	a.do(t, alice, "DELETE /library/books/1/favorite", 204)
	a.do(t, alice, "DELETE /library/books/1/favorite", 204)
	a.checkFavorites(t, alice, "", "2 3 of 2")

	a.checkFavorites(t, bob, "", "of 0")
	a.do(t, bob, "DELETE /library/books/2/favorite", 204) // not alice's
	a.do(t, bob, "PUT /library/books/3/favorite", 204)
	a.checkFavorites(t, alice, "", "2 3 of 2")

	a.exec(t, `DELETE FROM books WHERE id = 2`)
	a.checkFavorites(t, alice, "", "3 of 1")
	a.exec(t, `DELETE FROM users WHERE id = 1`)
	a.checkFavorites(t, alice, "", "of 0")
	a.checkFavorites(t, bob, "", "3 of 1")
}

func TestFavoritesAmong(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, "PUT /library/books/4/favorite", 204)
	a.do(t, alice, "PUT /library/books/2/favorite", 204)
	a.do(t, bob, "PUT /library/books/1/favorite", 204)
	for query, want := range map[string]string{
		"?book_id=1&book_id=2&book_id=4&book_id=99": "[2,4]",
		"?book_id=1": "[]",
		"":           "[]",
		"?book_id=2" + strings.Repeat("&book_id=5", maxFavoriteIDs-1): "[2]",
	} {
		if got := strings.TrimSpace(a.do(t, alice, "GET /me/favorites/ids"+query, 200)); got != `{"book_ids":`+want+`}` {
			t.Errorf("ids%.50s = %s, want %s", query, got, want)
		}
	}
	a.do(t, alice, "GET /me/favorites/ids?book_id=1"+strings.Repeat("&book_id=5", maxFavoriteIDs), 400)
	a.do(t, alice, "GET /me/favorites/ids?book_id=x", 400)
	a.do(t, alice, "GET /me/favorites/ids?book_id=0", 400)
}

func TestFavoriteInput(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, alice, "PUT /library/books/99/favorite", 404)
	a.do(t, alice, "PUT /library/books/x/favorite", 400)
	a.do(t, alice, "DELETE /library/books/x/favorite", 400)
	a.do(t, alice, "GET /me/favorites?limit=201", 400)
}
