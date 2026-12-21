package auth

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestSignedCoverExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := newTestService(t)
		user := registerTestUser(t, svc, "reader")
		key, err := svc.readerKey(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		exp := time.Now().Add(time.Hour).Unix()
		link := fmt.Sprintf("/library/books/2/cover?uid=%d&exp=%d&sig=%s", user.ID, exp, signature(key, user.ID, 2, "cover", exp))
		mux := http.NewServeMux()
		mux.Handle("GET /library/books/{id}/cover", NewHandler(svc, nil).RequireReader("cover", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })))
		check := func(want int) {
			t.Helper()
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", link, nil))
			if w.Code != want {
				t.Fatalf("got %d want %d", w.Code, want)
			}
		}
		time.Sleep(time.Hour - time.Second)
		check(200)
		time.Sleep(time.Second)
		check(401)
	})
}
