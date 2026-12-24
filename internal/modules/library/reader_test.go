package library

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-museion/internal/platform/storage"
)

type fakeBucket struct {
	storage.Storage
	reader *rangeReader
}
type rangeReader struct {
	*bytes.Reader
	ranges [][2]int64
}

func (r *rangeReader) Close() error { return nil }
func (r *rangeReader) Read(p []byte) (int, error) {
	off := r.Size() - int64(r.Len())
	n, err := r.Reader.Read(p)
	r.ranges = append(r.ranges, [2]int64{off, int64(n)})
	return n, err
}

func (b fakeBucket) Open(context.Context, string) (io.ReadSeekCloser, storage.ObjectInfo, error) {
	if b.reader == nil {
		return nil, storage.ObjectInfo{}, storage.ErrNotFound
	}
	return b.reader, storage.ObjectInfo{Size: b.reader.Size()}, nil
}

func TestReaderS3(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "books", `{"title":"Book","format":"pdf","storage_key":"book.pdf"}`, 201, nil)
	if err := a.svc.MoveFile(t.Context(), a.files(t, 1), "s3"); err != nil {
		t.Fatal(err)
	}
	stores := storage.NewRegistry(nil)
	var logs bytes.Buffer
	h := NewHandler(a.svc, slog.New(slog.NewTextHandler(&logs, nil)), nil)
	mux := http.NewServeMux()
	a.svc.stores = stores
	h.ReaderRoutes(mux, func(_ string, next http.Handler) http.Handler { return next })
	get := func() *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/library/books/1/file", nil)
		r.Header.Set("Range", "bytes=0-99")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := get(); w.Code != 503 {
		t.Fatal(w.Code)
	}
	logs.Reset()
	if err := stores.Set("s3", fakeBucket{}); err != nil {
		t.Fatal(err)
	}
	if w := get(); w.Code != 404 || !bytes.Contains(logs.Bytes(), []byte("level=ERROR")) {
		t.Fatal(w.Code, logs.String())
	}
	data := bytes.Repeat([]byte("x"), 500)
	reader := &rangeReader{Reader: bytes.NewReader(data)}
	if err := stores.Set("s3", fakeBucket{reader: reader}); err != nil {
		t.Fatal(err)
	}
	w := get()
	if w.Code != 206 || w.Header().Get("Content-Range") != "bytes 0-99/500" || !bytes.Equal(w.Body.Bytes(), data[:100]) || len(reader.ranges) != 1 || reader.ranges[0] != [2]int64{0, 100} {
		t.Fatal(w.Code, w.Header(), reader.ranges)
	}
}

func TestOpenFile(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("ab"))
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(a.conn, a.svc.dialect, storage.NewRegistry(local), slog.New(slog.DiscardHandler))
	if err = local.Put(t.Context(), b.StorageKey, bytes.NewBufferString("file"), 4); err != nil {
		t.Fatal(err)
	}
	f, info, err := svc.OpenFile(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if info.Size != 4 || info.Book.ID != b.ID {
		t.Fatal(info)
	}
}
