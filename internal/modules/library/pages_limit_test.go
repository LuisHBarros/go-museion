package library

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/limit"
)

func TestComicPagesAreLimited(t *testing.T) {
	a := newTestAPI(t)
	d := draft("aa")
	d.Format, d.StorageKey = "cbz", "books/aa.cbz"
	a.imports(t, d)
	// An archive with no entries is a comic without pages.
	empty := append([]byte("PK\x05\x06"), make([]byte, 18)...)
	_, local := a.svc.stores.Active()
	if err := local.Put(t.Context(), d.StorageKey, bytes.NewReader(empty), int64(len(empty))); err != nil {
		t.Fatal(err)
	}
	h := NewHandler(a.svc, slog.New(slog.DiscardHandler), nil)
	h.comics = limit.New(1, 0)
	mux := http.NewServeMux()
	h.ReaderRoutes(mux, func(_ string, next http.Handler) http.Handler { return next })
	get := func() *httptest.ResponseRecorder {
		return apitest.Serve(t, mux, httptest.NewRequestWithContext(t.Context(), "GET", "/library/books/1/pages", nil))
	}
	release, err := h.comics.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if w := get(); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Errorf("busy: %d %s, want 503 with Retry-After", w.Code, w.Body)
	}
	release()
	for range 2 { // each request gives its slot back
		if w := get(); w.Code == http.StatusServiceUnavailable {
			t.Errorf("free: %d %s", w.Code, w.Body)
		}
	}
}
