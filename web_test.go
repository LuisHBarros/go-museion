package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/db/dbtest"
)

// With the app, the API gives the same answers as without it, also for a wrong path or
// method. It does not see a page under /app/ that the app itself does not know.
func TestAppDoesNotHideTheAPI(t *testing.T) {
	without := newTestServer(t)
	with := newTestServerIn(t, dbtest.Migrated(t), t.TempDir(), fstest.MapFS{
		"index.html":          {Data: []byte("<p>app")},
		"assets/main-1a2b.js": {Data: []byte("code")},
	})
	send := func(s *testServer, method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handler.ServeHTTP(rec, jsonRequest(t, method, path, ""))
		return rec
	}
	for _, route := range apitest.Operations(t) {
		path := strings.NewReplacer("{id}", "1", "{n}", "0", "{bookId}", "1", "{bookmarkId}", "1").Replace(route.Path)
		for _, request := range [][2]string{{"GET", path}, {"GET", path + "/nothing"}, {"POST", path + "/nothing"}} {
			got, want := send(with, request[0], request[1]), send(without, request[0], request[1])
			if got.Code != want.Code || strings.HasPrefix(got.Header().Get("Content-Type"), "text/html") {
				t.Errorf("%s %s = %d %s with the app, want %d", request[0], request[1], got.Code, got.Header().Get("Content-Type"), want.Code)
			}
		}
	}
	for _, path := range []string{"/", "/app/", "/app/books/7"} {
		if rec := send(with, "GET", path); rec.Code != 200 || rec.Body.String() != "<p>app" {
			t.Errorf("GET %s = %d %s, want the app", path, rec.Code, rec.Body)
		}
	}
}
