package library

import (
	"archive/zip"
	"bufio"
	"bytes"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	settingsapi "go-museion/internal/modules/settings/api"
)

// slowPage is larger than what the two sockets of a connection take in, so that the
// server is still sending it to a client that reads nothing.
const slowPage = 8 << 20

// newComicServer serves, over real connections, a comic with one page of slowPage.
func newComicServer(t *testing.T, opts settingsapi.Options) *httptest.Server {
	t.Helper()
	a := newTestAPI(t)
	d := draft("aa")
	d.Format, d.StorageKey = "cbz", "books/aa.cbz"
	a.imports(t, d)
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	f, err := z.CreateHeader(&zip.FileHeader{Name: "001.png", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	page := make([]byte, slowPage)
	copy(page, "\x89PNG\r\n\x1a\n")
	if _, err := f.Write(page); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	_, local := a.svc.stores.Active()
	if err := local.Put(t.Context(), d.StorageKey, bytes.NewReader(archive.Bytes()), int64(archive.Len())); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	NewHandler(a.svc, slog.New(slog.DiscardHandler), opts).
		ReaderRoutes(mux, func(_ string, next http.Handler) http.Handler { return next })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// slowReader asks for the page, reads the status line and nothing more.
func slowReader(t *testing.T, server *httptest.Server) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() }) // before server.Close, which waits for the answer
	if err := conn.(*net.TCPConn).SetReadBuffer(4 << 10); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "GET /library/books/1/pages/0 HTTP/1.1\r\nHost: museion\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	status, err := bufio.NewReaderSize(conn, 16).ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatalf("slow reader: %q, %v", status, err)
	}
}

func getStatus(t *testing.T, server *httptest.Server, path string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}

func TestSlowReadersDoNotBlockOthers(t *testing.T) {
	server := newComicServer(t, nil)
	for range maxComics {
		slowReader(t, server)
	}
	for _, path := range []string{"/library/books/1/pages", "/library/books/1/pages/0"} {
		if status := getStatus(t, server, path); status != http.StatusOK {
			t.Errorf("GET %s with %d slow readers = %d, want 200", path, maxComics, status)
		}
	}
}

// comicMemory is a comic_memory_mb that a test changes.
type comicMemory struct{ mb atomic.Int64 }

func (m *comicMemory) Current() settingsapi.ServerOptions {
	return settingsapi.ServerOptions{ComicMemoryBytes: m.mb.Load() << 20}
}

// Pages being sent count against comic_memory_mb, and a new value applies at once.
func TestComicMemoryOption(t *testing.T) {
	memory := &comicMemory{}
	memory.mb.Store(50) // no room to read a page while another is being sent
	server := newComicServer(t, memory)
	slowReader(t, server)
	if status := getStatus(t, server, "/library/books/1/pages"); status != http.StatusOK {
		t.Errorf("index with no memory left = %d, want 200", status)
	}
	if status := getStatus(t, server, "/library/books/1/pages/0"); status != http.StatusServiceUnavailable {
		t.Errorf("page with no memory left = %d, want 503", status)
	}
	memory.mb.Store(100)
	if status := getStatus(t, server, "/library/books/1/pages/0"); status != http.StatusOK {
		t.Errorf("page with a larger budget = %d, want 200", status)
	}
}
