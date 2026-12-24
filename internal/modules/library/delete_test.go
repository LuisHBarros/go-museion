package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/apitest"
)

// put stores a file on a backend.
func (a *testAPI) put(t *testing.T, backend, key string) {
	t.Helper()
	store, err := a.svc.stores.Get(backend)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), key, strings.NewReader("x"), 1); err != nil {
		t.Fatal(err)
	}
}

func (a *testAPI) checkStored(t *testing.T, backend, key string, want bool) {
	t.Helper()
	store, err := a.svc.stores.Get(backend)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := store.Exists(t.Context(), key); ok != want || err != nil {
		t.Errorf("%s on %s: exists = %v, %v; want %v", key, backend, ok, err, want)
	}
}

// The file and the covers go from the backends that the book records, and only from them.
func TestDeleteBookDeletesItsFiles(t *testing.T) {
	const local, s3 = api.BackendLocal, api.BackendS3
	for _, backends := range [][2]string{{local, local}, {s3, s3}, {s3, local}, {local, s3}} {
		file, cover := backends[0], backends[1]
		t.Run(file+" file and "+cover+" cover", func(t *testing.T) {
			a := newTestAPI(t)
			d := draft("aa")
			d.StorageKey, d.StorageBackend = "books/aa/aa.epub", file
			b, other := a.imports(t, d), a.imports(t, draft("bb"))
			large := api.CoverKey(b.UID, "v", api.CoverLargeWidth)
			small := api.CoverKeyNextTo(large, api.CoverSmallWidth)
			if err := a.svc.SetCover(t.Context(), b.ID, b.UID, large, cover); err != nil {
				t.Fatal(err)
			}
			keep := api.CoverKey(other.UID, "v", api.CoverLargeWidth)
			for _, backend := range []string{local, s3} {
				for _, key := range []string{b.StorageKey, large, small, keep} {
					a.put(t, backend, key)
				}
			}
			a.do(t, "DELETE", fmt.Sprintf("books/%d", b.ID), "", http.StatusNoContent, nil)
			a.do(t, "GET", fmt.Sprintf("books/%d", b.ID), "", http.StatusNotFound, nil)
			for _, backend := range []string{local, s3} {
				a.checkStored(t, backend, b.StorageKey, backend != file)
				a.checkStored(t, backend, large, backend != cover)
				a.checkStored(t, backend, small, backend != cover)
				a.checkStored(t, backend, keep, true)
			}
			a.do(t, "DELETE", fmt.Sprintf("books/%d", b.ID), "", http.StatusNotFound, nil)
		})
	}
}

func TestDeleteManualEntryKeepsItsFile(t *testing.T) {
	a := newTestAPI(t)
	a.put(t, api.BackendLocal, "manual.pdf")
	var b bookResponse
	a.do(t, "POST", "books", `{"title":"Manual","format":"pdf","storage_key":"manual.pdf"}`, http.StatusCreated, &b)
	a.do(t, "DELETE", fmt.Sprintf("books/%d", b.ID), "", http.StatusNoContent, nil)
	a.checkStored(t, api.BackendLocal, "manual.pdf", true)
}

// The book is gone, whatever happens to its files.
func TestDeleteBookWithoutItsStorage(t *testing.T) {
	a := newTestAPI(t)
	d := draft("aa")
	d.StorageKey, d.StorageBackend = "books/aa/aa.epub", api.BackendS3
	b := a.imports(t, d)
	if err := a.svc.stores.Set(api.BackendS3, nil); err != nil {
		t.Fatal(err)
	}
	a.do(t, "DELETE", fmt.Sprintf("books/%d", b.ID), "", http.StatusNoContent, nil)
	a.checkCount(t, 0, "books")
}

func TestKeysInUse(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	if err := a.svc.SetCover(t.Context(), b.ID, b.UID, "covers/u/v/600.jpg", api.BackendS3); err != nil {
		t.Fatal(err)
	}
	keys := []string{b.StorageKey, "covers/u/v/600.jpg", "covers/u/v/300.jpg", "covers/u/v/.put-1.tmp", "covers/u/old/600.jpg", "books/other"}
	for backend, want := range map[string]map[string]bool{
		api.BackendLocal: {b.StorageKey: true},
		api.BackendS3:    {"covers/u/v/600.jpg": true, "covers/u/v/300.jpg": true},
	} {
		got, err := a.svc.KeysInUse(t.Context(), backend, keys)
		maps.DeleteFunc(got, func(_ string, used bool) bool { return !used })
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("in use on %s = %v, %v; want %v", backend, got, err, want)
		}
	}
	if got, err := a.svc.KeysInUse(t.Context(), api.BackendLocal, nil); len(got) != 0 || err != nil {
		t.Errorf("no keys: %v, %v", got, err)
	}
	if _, err := a.svc.KeysInUse(t.Context(), "S3", keys); err == nil {
		t.Error("unknown backend: no error")
	}
}

func TestTotalSize(t *testing.T) {
	a := newTestAPI(t)
	if n, err := a.svc.TotalSize(t.Context()); n != 0 || err != nil {
		t.Errorf("empty library: %d, %v", n, err)
	}
	a.imports(t, draft("aa"))
	a.imports(t, draft("bb"))
	if n, err := a.svc.TotalSize(t.Context()); n != 10<<30 || err != nil {
		t.Errorf("two books of 5 GB: %d, %v", n, err)
	}
}

// A delete gives up on the lock of a file that somebody else holds, for example an import
// that is uploading it.
func TestDeleteStopsWaiting(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	unlock, err := a.svc.stores.LockKey(t.Context(), b.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.svc.Books.Delete(ctx, b.ID) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Delete = %v, want the error of its context", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Delete still waits after its context ended")
	}

	// A request that goes on waiting is told to come back.
	path := "books/" + strconv.FormatInt(b.ID, 10)
	w := apitest.Serve(t, a.mux, httptest.NewRequestWithContext(t.Context(), "DELETE", "/library/"+path, nil))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Errorf("DELETE of a locked book = %d %s, want 503 with Retry-After", w.Code, w.Body)
	}
}
