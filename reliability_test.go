package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"testing/fstest"

	"go-museion/internal/platform/db/dbtest"
)

// A server that ends between the import of a book and its cover makes it after the restart.
func TestCoverIsMadeAfterARestart(t *testing.T) {
	options := dbtest.Migrated(t)
	s := newTestServerOn(t, options)
	token := s.login(t, "owner")
	s.stop() // no worker from here on
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), token, 201, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/1/cover", ""), token, 404, nil)
	for _, link := range coverLinks(t, s, token) {
		if link != "" {
			t.Errorf("cover_url = %s before there is a cover, want none", link)
		}
	}

	next := newTestServerIn(t, options, s.dataDir, fstest.MapFS{})
	next.finishCovers(t)
	next.do(t, jsonRequest(t, "GET", "/library/books/1/cover", ""), token, 200, nil)
	for _, link := range coverLinks(t, next, token) {
		if link == "" {
			t.Error("no cover_url, but there is a cover")
			continue
		}
		next.do(t, jsonRequest(t, "GET", link, ""), "", 200, nil)
	}
}

// coverLinks returns the cover_url of book 1 in its details and in the list of books.
func coverLinks(t *testing.T, s *testServer, token string) []string {
	t.Helper()
	var book readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &book)
	var list struct{ Items []readerLinks }
	s.do(t, jsonRequest(t, "GET", "/library/books", ""), token, 200, &list)
	if len(list.Items) != 1 || book.File == "" {
		t.Fatalf("book = %+v, list = %+v; want one book with a link to its file", book, list)
	}
	return []string{book.Cover, list.Items[0].Cover}
}

func TestDeleteBookFreesItsFiles(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), token, 201, nil)
	s.finishCovers(t)
	for folder, want := range map[string]int{"books": 1, "covers": 2} {
		if n := countFiles(t, filepath.Join(s.dataDir, folder)); n != want {
			t.Fatalf("%d files in %s, want %d", n, folder, want)
		}
	}
	s.do(t, jsonRequest(t, "DELETE", "/library/books/1", ""), token, 204, nil)
	for _, folder := range []string{"books", "covers"} {
		if n := countFiles(t, filepath.Join(s.dataDir, folder)); n != 0 {
			t.Errorf("%d files left in %s", n, folder)
		}
	}
}

// firstBook returns the id of the only book, or 0 if there is none.
func (s *testServer) firstBook(t *testing.T, token string) int {
	t.Helper()
	var list struct {
		Items []struct{ ID int }
	}
	s.do(t, jsonRequest(t, "GET", "/library/books", ""), token, 200, &list)
	if len(list.Items) == 0 {
		return 0
	}
	return list.Items[0].ID
}

// Uploading a file while the book with the same content is deleted ends with either no
// book, or a book whose file opens. The covers are made meanwhile.
func TestUploadWhileTheSameBookIsDeleted(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testEPUB(t)
	for range 60 {
		id := s.firstBook(t, token)
		if id == 0 {
			s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", data}), token, 201, nil)
			id = s.firstBook(t, token)
		}
		s.uploadAndDelete(t, token, id, data)
		if id = s.firstBook(t, token); id == 0 {
			continue
		}
		w := s.read(t, "/library/books/"+strconv.Itoa(id)+"/file", token, nil)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
			t.Fatalf("the file of the book = %d with %d bytes, want %d", w.Code, w.Body.Len(), len(data))
		}
	}

	// Whatever is left belongs to the last book.
	s.finishCovers(t)
	books, covers := 0, 0
	if s.firstBook(t, token) != 0 {
		books, covers = 1, 2
	}
	for folder, want := range map[string]int{"books": books, "covers": covers} {
		if n := countFiles(t, filepath.Join(s.dataDir, folder)); n != want {
			t.Errorf("%d files in %s, want %d", n, folder, want)
		}
	}
}

// uploadAndDelete uploads data and deletes the book at the same time.
func (s *testServer) uploadAndDelete(t *testing.T, token string, id int, data []byte) {
	t.Helper()
	var both sync.WaitGroup
	for want, req := range map[int]*http.Request{
		201: uploadRequest(t, "", testFile{"hobbit.epub", data}),
		204: jsonRequest(t, "DELETE", "/library/books/"+strconv.Itoa(id), ""),
	} {
		both.Go(func() {
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			s.handler.ServeHTTP(w, req)
			if w.Code != want {
				t.Errorf("%s = %d %s, want %d", req.Method, w.Code, w.Body, want)
			}
		})
	}
	both.Wait()
}
