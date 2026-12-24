package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// scrape returns what Prometheus would read.
func (s *testServer) scrape(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.numbers.Handler().ServeHTTP(w, jsonRequest(t, "GET", "/metrics", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("scrape: %d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func TestMetrics(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "dune.pdf"), testPDF(t), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, folder)
	if strings.Contains(s.scrape(t), "\nmuseion_last_scan_timestamp_seconds") {
		t.Error("there is a last scan before the first one")
	}
	sudo := s.login(t, "owner")
	epub := testEPUB(t)
	for _, f := range []testFile{{"a.epub", epub}, {"b.epub", epub}} {
		s.do(t, uploadRequest(t, "", f), sudo, 201, nil)
	}
	s.do(t, uploadRequest(t, "", testFile{"a.txt", []byte("text")}), sudo, 415, nil)
	s.do(t, jsonRequest(t, "POST", "/library/scan", ""), sudo, 200, nil)
	s.do(t, jsonRequest(t, "POST", "/auth/login", `{"username":"owner","password":"wrong"}`), "", 401, nil)
	for id := range 100 {
		s.read(t, fmt.Sprintf("/library/books/%d", id+1000), sudo, nil)
	}
	s.do(t, jsonRequest(t, "GET", "/metrics", ""), "", 404, nil) // not on the API

	got := s.scrape(t)
	for _, want := range []string{
		`museion_http_requests_total{code="404",method="GET",route="GET /library/books/{id}"} 100`,
		`museion_http_request_duration_seconds_count{method="GET",route="GET /library/books/{id}"} 100`,
		`museion_imports_total{result="added",source="upload"} 1`,
		`museion_imports_total{result="duplicate",source="upload"} 1`,
		`museion_imports_total{result="unsupported",source="upload"} 1`,
		`museion_imports_total{result="added",source="scan"} 1`,
		`museion_login_failures_total{reason="invalid_credentials"} 1`,
		`museion_storage_errors_total{backend="local",operation="put"} 0`,
		`museion_build_info{commit="abc",version="test"} 1`,
		"\nmuseion_last_scan_timestamp_seconds ",
		"\nmuseion_disk_free_bytes ", "\nmuseion_disk_size_bytes ", "\nmuseion_library_bytes ", "\ngo_goroutines ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the metrics", want)
		}
	}
	if strings.Contains(got, "\nmuseion_library_bytes 0\n") {
		t.Error("the library has no size")
	}
	if n := strings.Count(got, `museion_http_requests_total{code="404",method="GET",route="GET /library`); n != 1 {
		t.Errorf("100 books made %d series, want 1", n)
	}
}

func TestLogsHaveNoSecrets(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.read(t, "/library/books/1/file?sig=secret&exp=1&uid=1", "", nil)
	s.read(t, "/nowhere?sig=secret", "", nil)
	logs := s.logs.String()
	if n := strings.Count(logs, "msg=request"); n != 4 {
		t.Errorf("%d requests logged, want 4:\n%s", n, logs)
	}
	for _, secret := range []string{"secret", "sig=", token, testPassword, testSetupToken} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log has %q:\n%s", secret, logs)
		}
	}
}

// A file that cannot be opened is an error of the storage; a missing one is not.
func TestStorageErrorMetric(t *testing.T) {
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), sudo, 201, nil)
	s.finishCovers(t) // or the worker could count an error too
	var book bookAnswer
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), sudo, 200, &book)
	path := filepath.Join(s.dataDir, book.StorageKey)
	check := func(want string) {
		t.Helper()
		if metric := `museion_storage_errors_total{backend="local",operation="open"} ` + want; !strings.Contains(s.scrape(t), metric) {
			t.Errorf("no %q in the metrics", metric)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.do(t, jsonRequest(t, "GET", "/library/books/1/file", ""), sudo, 404, nil)
	check("0")
	// The storage refuses links that leave its folder.
	if err := os.Symlink(t.TempDir(), path); err != nil {
		t.Fatal(err)
	}
	s.do(t, jsonRequest(t, "GET", "/library/books/1/file", ""), sudo, 500, nil)
	check("1")
}
