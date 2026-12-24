package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-museion/internal/platform/db"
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
	s.finishCovers(t)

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
		`museion_cover_jobs{state="due"} 0`, `museion_cover_jobs{state="waiting"} 0`, `museion_cover_jobs{state="gave_up"} 0`,
		"\nmuseion_cover_oldest_due_seconds 0\n",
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

func TestCoverJobMetrics(t *testing.T) {
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.stop() // so the jobs stay as they are
	epub := testEPUB(t)
	for i, next := range []any{db.Now().Add(-2 * time.Hour), db.Now().Add(-time.Hour), db.Now().Add(time.Hour), nil} {
		// Bytes after the end of a ZIP file make it another book.
		s.do(t, uploadRequest(t, "", testFile{"a.epub", append(epub, byte(i))}), sudo, 201, nil)
		if _, err := s.dialect.Exec(t.Context(), s.conn, "UPDATE cover_jobs SET next_attempt_at = ? WHERE book_id = ?", next, i+1); err != nil {
			t.Fatal(err)
		}
	}
	got := s.scrape(t)
	for _, want := range []string{
		`museion_cover_jobs{state="due"} 2`, `museion_cover_jobs{state="waiting"} 1`, `museion_cover_jobs{state="gave_up"} 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the metrics", want)
		}
	}
	_, value, _ := strings.Cut(got, "\nmuseion_cover_oldest_due_seconds ")
	value, _, _ = strings.Cut(value, "\n")
	if age, err := strconv.ParseFloat(value, 64); err != nil || age < 7200 || age > 7260 {
		t.Errorf("the oldest due job waits %q seconds, want 2 hours", value)
	}

	// Without a database, the metrics that do not need it still get through.
	if err := s.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if got := s.scrape(t); strings.Contains(got, "museion_cover_") || !strings.Contains(got, "\nmuseion_disk_free_bytes ") {
		t.Errorf("without a database, the metrics are:\n%s", got)
	}
	if !strings.Contains(s.logs.String(), "could not read the cover jobs") {
		t.Error("the error is not logged")
	}
}

// promtool cannot tell that a name in alerts.yml is wrong, as its tests make up their
// series: the alert would just never fire.
func TestAlertsUseRealMetrics(t *testing.T) {
	rules, err := os.ReadFile("deploy/prometheus/alerts.yml")
	if err != nil {
		t.Fatal(err)
	}
	names := regexp.MustCompile(`\bmuseion_\w+`).FindAllString(string(rules), -1)
	if len(names) == 0 {
		t.Fatal("alerts.yml has no metrics of go-museion")
	}

	// A counter is not there before it has counted something, so each counts something here.
	// A new one that an alert uses needs the same.
	s := newTestServer(t, t.TempDir())
	sudo := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"a.epub", testEPUB(t)}), sudo, 201, nil)
	s.do(t, jsonRequest(t, "POST", "/library/scan", ""), sudo, 200, nil)
	s.do(t, jsonRequest(t, "POST", "/auth/login", `{"username":"owner","password":"wrong"}`), "", 401, nil)
	got := s.scrape(t)
	for _, name := range names {
		for _, suffix := range []string{"_bucket", "_sum", "_count"} { // the series of a histogram
			name = strings.TrimSuffix(name, suffix)
		}
		if !strings.Contains(got, "\n# TYPE "+name+" ") {
			t.Errorf("alerts.yml uses %s, which GET /metrics does not have", name)
		}
	}
}
