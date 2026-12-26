package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"go-museion/internal/modules/auth/api"
)

// fakeBooks has the uids of books by id. The id 500 makes it fail.
type fakeBooks map[int64]string

func (b fakeBooks) BookUID(_ context.Context, id int64) (string, error) {
	if id == 500 {
		return "", errors.New("database gone")
	}
	return b[id], nil
}

// linkTest has the cover route behind RequireReader, and signs links to it.
type linkTest struct {
	books fakeBooks
	mux   *http.ServeMux
	user  *User
	key   []byte
}

func newLinkTest(t *testing.T) *linkTest {
	t.Helper()
	svc := newTestService(t)
	l := &linkTest{books: fakeBooks{2: "book-two", 3: "book-three"}, mux: http.NewServeMux(), user: registerTestUser(t, svc, "reader")}
	var err error
	if l.key, err = svc.readerKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	guard := NewHandler(svc, slog.New(slog.DiscardHandler)).RequireReader(l.books)
	l.mux.Handle("GET /library/books/{id}/cover", guard("cover", http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if u, ok := UserFromContext(r.Context()); !ok || u.ID != l.user.ID {
			t.Errorf("user = %v, want the one of the link", u)
		}
		// Only this book may be read, also if another one gets the id now.
		if id, err := strconv.ParseInt(r.PathValue("id"), 10, 64); err != nil || api.LinkedBook(r.Context()) != l.books[id] {
			t.Errorf("linked book = %q, want the one that was checked", api.LinkedBook(r.Context()))
		}
	})))
	return l
}

// link signs a link to the cover of the book id, valid for an hour. signedID and
// signedUID are what the signature covers.
func (l *linkTest) link(id, signedID int64, signedUID, kind string) string {
	exp := time.Now().Add(readerLifetime).Unix()
	return fmt.Sprintf("/library/books/%d/cover?uid=%d&exp=%d&sig=%s", id, l.user.ID, exp,
		signature(l.key, l.user, signedID, signedUID, kind, exp))
}

func (l *linkTest) check(t *testing.T, link string, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	l.mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", link, nil))
	if w.Code != want {
		t.Errorf("%s = %d %s, want %d", link, w.Code, w.Body, want)
	}
}

func TestSignedCoverExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLinkTest(t)
		link := l.link(2, 2, "book-two", "cover")
		time.Sleep(time.Hour - time.Second)
		l.check(t, link, 200)
		time.Sleep(time.Second)
		l.check(t, link, 401)
	})
}

func TestSignedLinkIsForOneBook(t *testing.T) {
	l := newLinkTest(t)
	link := l.link(2, 2, "book-two", "cover")
	l.check(t, link, 200)
	l.check(t, l.link(3, 2, "book-two", "cover"), 401) // another id
	l.check(t, l.link(2, 2, "book-two", "file"), 401)  // another resource
	l.check(t, l.link(9, 9, "", "cover"), 401)         // no such book
	l.check(t, l.link(500, 500, "book", "cover"), 500) // not the client's fault
	l.books[2] = "next-book"                           // which got the id of the deleted one
	l.check(t, link, 401)
	l.check(t, l.link(2, 2, "next-book", "cover"), 200)
	delete(l.books, 2)
	l.check(t, link, 401)
}

func TestLibraryLinkWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := newTestService(t)
		u := registerTestUser(t, svc, "reader")
		token, _, err := svc.Login(t.Context(), "reader", testPassword, testIP)
		if err != nil {
			t.Fatal(err)
		}
		h := NewHandler(svc, slog.New(slog.DiscardHandler))
		mux := http.NewServeMux()
		mux.Handle("GET /library/books", h.RequireLibrary(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprint(w, api.ReaderSigner(r.Context())(2, "book-two", "cover"))
		})))
		mux.Handle("GET /library/books/{id}/cover", h.RequireReader(fakeBooks{2: "book-two"})("cover", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
		list := func() string {
			req := httptest.NewRequestWithContext(t.Context(), "GET", "/library/books", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatal(rec.Body)
			}
			return rec.Body.String()
		}
		time.Sleep(time.Minute)
		link := list()
		l := linkTest{mux: mux}
		l.check(t, link, 200)
		time.Sleep(50 * time.Minute)
		if list() != link {
			t.Error("links changed within one hour")
		}
		time.Sleep(10 * time.Minute)
		if list() == link {
			t.Error("links did not rotate")
		}
		l.check(t, link, 200)
		if _, err := svc.dialect.Exec(t.Context(), svc.conn, "UPDATE users SET created_at=? WHERE id=?", time.Now().UTC(), u.ID); err != nil {
			t.Fatal(err)
		}
		l.check(t, link, 401)
	})
}
