package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go-museion/internal/platform/accesslog"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/metrics"
)

const testPassword = "Correct-Horse-9-Battery"

// testSetupToken lets the first account of a test server register.
const testSetupToken = "setup-token-for-tests"

// testServer is the whole application on an empty database.
type testServer struct {
	routes  []string        // the patterns of the API
	worked  map[string]bool // those of them that answered with a success
	numbers *metrics.Metrics
	logs    *syncBuffer
	conn    *sql.DB
	dialect db.Dialect
	handler http.Handler
	dataDir string
	stop    func() // waits for the background jobs
}

func newTestServer(t *testing.T, libraryPaths ...string) *testServer {
	return newTestServerOn(t, dbtest.Migrated(t), libraryPaths...)
}

// newTestServerOn is newTestServer on a migrated database.
func newTestServerOn(t *testing.T, options db.Options, libraryPaths ...string) *testServer {
	t.Helper()
	return newTestServerIn(t, options, filepath.Join(t.TempDir(), "data"), fstest.MapFS{}, libraryPaths...)
}

// newTestServerIn is newTestServerOn with the files of another server, and with the web app
// in dist. The others have none, whatever is in web/dist.
func newTestServerIn(t *testing.T, options db.Options, dataDir string, dist fs.FS, libraryPaths ...string) *testServer {
	t.Helper()
	conn, dialect := dbtest.Connect(t, options)
	cfg := config.Config{DataDir: dataDir, UploadMaxMB: 1, UploadMaxConcurrent: 2, LibraryPaths: libraryPaths, SetupToken: testSetupToken}
	ctx, cancel := context.WithCancel(t.Context())
	routes := &recordingMux{ServeMux: http.NewServeMux()}
	numbers, logs := metrics.New("test", "abc"), new(syncBuffer)
	handler, runJobs, err := newApp(ctx, routes, cfg, conn, dialect, dist, accesslog.NewLogger(logs, false, slog.LevelDebug), numbers)
	if err != nil {
		t.Fatal(err)
	}
	var jobs sync.WaitGroup
	jobs.Go(func() { runJobs(ctx) })
	s := &testServer{numbers: numbers, logs: logs, routes: routes.patterns, worked: map[string]bool{}, conn: conn, dialect: dialect, handler: handler, dataDir: cfg.DataDir, stop: func() { cancel(); jobs.Wait() }}
	t.Cleanup(s.stop)
	return s
}

// syncBuffer is a log that can be read while the server, or a job, writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// finishCovers waits until no cover has to be made, then stops the background jobs. A
// cover that failed is not waited for.
func (s *testServer) finishCovers(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var n int
		err := s.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM cover_jobs WHERE last_error IN ('', 'interrupted')").Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d covers are not made", n)
		}
	}
	s.stop()
}

// do sends a request, checks the status and decodes the answer into dst. It also checks
// the request and the answer against api/openapi.yaml.
func (s *testServer) do(t *testing.T, req *http.Request, token string, wantStatus int, dst any) {
	t.Helper()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := s.serve(t, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d %s, want %d", req.Method, req.URL, rec.Code, rec.Body, wantStatus)
	}
	if dst != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
	}
}

func jsonRequest(t *testing.T, method, path, body string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
}

// login registers a user and returns its token. The first one is sudo.
func (s *testServer) login(t *testing.T, name string) string {
	t.Helper()
	s.do(t, jsonRequest(t, "POST", "/auth/register",
		`{"username":"`+name+`","email":"`+name+`@example.com","password":"`+testPassword+`","setup_token":"`+testSetupToken+`"}`), "", 201, nil)
	var got struct {
		Token string `json:"token"`
	}
	s.do(t, jsonRequest(t, "POST", "/auth/login", `{"username":"`+name+`","password":"`+testPassword+`"}`), "", 200, &got)
	return got.Token
}

// openRegistration lets new accounts sign up; sudo is the sudo user's token.
func (s *testServer) openRegistration(t *testing.T, sudo string) {
	t.Helper()
	s.do(t, jsonRequest(t, "PUT", "/settings/server", `{"server_name":"Museion","registration_mode":"open",
		"upload_max_mb":null,"scan_interval_minutes":null,"session_ttl_hours":3,"login_max_attempts":5,
		"login_lockout_minutes":15}`), sudo, 200, nil)
}

type testFile struct {
	name string
	body []byte
}

func uploadRequest(t *testing.T, genres string, files ...testFile) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("genre_ids", genres); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		w, err := mw.CreateFormFile("file", f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/library/books/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// zipFile packs name and content pairs, uncompressed, in this order.
func zipFile(t *testing.T, entries ...testFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngImage(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testEPUB(t *testing.T) []byte {
	t.Helper()
	return zipFile(
		t,
		testFile{"mimetype", []byte("application/epub+zip")},
		testFile{"META-INF/container.xml", []byte(`<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles>
			<rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)},
		testFile{"OEBPS/content.opf", []byte(`<package xmlns="http://www.idpf.org/2007/opf" xmlns:dc="http://purl.org/dc/elements/1.1/" version="3.0">
			<metadata><dc:title>The Hobbit</dc:title><dc:creator>Tolkien, J.R.R.</dc:creator><dc:publisher>Allen &amp; Unwin</dc:publisher>
			<dc:date>1937-09-21</dc:date><meta name="calibre:series" content="Middle-earth"/><meta name="calibre:series_index" content="1"/></metadata>
			<manifest><item id="c" href="cover.png" media-type="image/png" properties="cover-image"/></manifest></package>`)},
		testFile{"OEBPS/cover.png", pngImage(t, 700, 1000)},
	)
}

// testCBR packs entries, uncompressed, in the RAR 4 format.
func testCBR(entries ...testFile) []byte {
	block := func(kind byte, flags uint16, body []byte) []byte {
		b := binary.LittleEndian.AppendUint16([]byte{kind}, flags)
		b = append(binary.LittleEndian.AppendUint16(b, uint16(7+len(body))), body...)
		return append(binary.LittleEndian.AppendUint16(nil, uint16(crc32.ChecksumIEEE(b))), b...)
	}
	rar := append([]byte("Rar!\x1a\x07\x00"), block(0x73, 0, make([]byte, 6))...)
	for _, e := range entries {
		size := uint32(len(e.body))
		h := binary.LittleEndian.AppendUint32(nil, size)
		h = append(binary.LittleEndian.AppendUint32(h, size), 3) // made on Unix
		h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE(e.body))
		h = append(h, 0, 0, 0, 0, 20, 0x30) // no date, version 2.0, stored
		h = binary.LittleEndian.AppendUint16(h, uint16(len(e.name)))
		h = append(binary.LittleEndian.AppendUint32(h, 0o100644), e.name...)
		rar = append(append(rar, block(0x74, 0x8000, h)...), e.body...)
	}
	return append(rar, block(0x7b, 0, nil)...)
}

// testPDF has a title, an author and a page filled by a JPEG.
func testPDF(t *testing.T) []byte {
	t.Helper()
	var cover bytes.Buffer
	if err := jpeg.Encode(&cover, image.NewGray(image.Rect(0, 0, 300, 400)), nil); err != nil {
		t.Fatal(err)
	}
	const draw = "q 600 0 0 800 0 0 cm /Im0 Do Q"
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, object := range []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Contents 4 0 R /Resources << /XObject << /Im0 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw),
		fmt.Sprintf("<< /Subtype /Image /Width 300 /Height 400 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /DCTDecode /Length %d >>\nstream\n%s\nendstream",
			cover.Len(), cover.String()),
		"<< /Title (Dune) /Author (Frank Herbert) >>",
	} {
		offsets = append(offsets, b.Len())
		_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	b.WriteString("xref\n0 7\n0000000000 65535 f \n")
	for _, off := range offsets {
		_, _ = fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	_, _ = fmt.Fprintf(&b, "trailer\n<< /Size 7 /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

type uploadAnswer struct {
	Results []struct {
		Name   string `json:"name"`
		BookID int64  `json:"book_id"`
		Error  string `json:"error"`
	} `json:"results"`
}

type bookAnswer struct {
	Title       string  `json:"title"`
	Format      string  `json:"format"`
	StorageKey  string  `json:"storage_key"`
	SeriesID    *int64  `json:"series_id"`
	SeriesIndex float64 `json:"series_index"`
	PublisherID *int64  `json:"publisher_id"`
	AuthorIDs   []int64 `json:"author_ids"`
	GenreIDs    []int64 `json:"genre_ids"`
	PublishedAt string  `json:"published_at"`
}

// checkBook compares the title and format of a book with want.
func (s *testServer) checkBook(t *testing.T, token string, id int, want string) {
	t.Helper()
	var b bookAnswer
	s.do(t, jsonRequest(t, "GET", "/library/books/"+strconv.Itoa(id), ""), token, 200, &b)
	if got := b.Title + " (" + b.Format + ")"; got != want {
		t.Errorf("book %d is %q, want %q", id, got, want)
	}
}

func TestUploadEndToEnd(t *testing.T) {
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.do(t, jsonRequest(t, "POST", "/library/genres", `{"name":"Fantasy"}`), sudo, 201, nil)
	s.do(t, jsonRequest(t, "POST", "/library/authors", `{"name":"J.R.R. Tolkien"}`), sudo, 201, nil)

	epub := testEPUB(t)
	files := []testFile{
		{"hobbit.epub", epub},
		{"Saga v02 (2013).cbz", zipFile(t, testFile{"1.png", pngImage(t, 200, 300)})},
		{"scan0001.pdf", testPDF(t)},
		{"akira.cbr", testCBR(
			testFile{"ComicInfo.xml", []byte(`<ComicInfo><Title>Tetsuo</Title><Series>Akira</Series><Number>1</Number><Writer>Katsuhiro Otomo</Writer><Publisher>Kodansha</Publisher></ComicInfo>`)},
			testFile{"1.png", pngImage(t, 200, 300)},
		)},
		{"again.epub", epub},
	}
	var got uploadAnswer
	s.do(t, uploadRequest(t, "1", files...), sudo, 201, &got)
	if len(got.Results) != 5 || got.Results[4].Error != "duplicate" || got.Results[4].BookID != got.Results[0].BookID {
		t.Fatalf("results = %+v", got.Results)
	}
	s.checkBook(t, sudo, 2, "Saga v02 (cbz)")
	s.checkBook(t, sudo, 3, "Dune (pdf)")
	s.checkBook(t, sudo, 4, "Tetsuo (cbr)")

	var book bookAnswer
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), sudo, 200, &book)
	if book.Title != "The Hobbit" || book.Format != "epub" || book.PublishedAt != "1937-09-21" ||
		book.SeriesID == nil || book.SeriesIndex != 1 || book.PublisherID == nil || len(book.GenreIDs) != 1 {
		t.Errorf("book = %+v", book)
	}
	if len(book.AuthorIDs) != 1 || book.AuthorIDs[0] != 1 {
		t.Errorf("authors = %v, want the one that existed", book.AuthorIDs)
	}
	stored, err := os.ReadFile(filepath.Join(s.dataDir, book.StorageKey))
	if err != nil || !bytes.Equal(stored, epub) {
		t.Errorf("stored file differs: %v", err)
	}

	s.finishCovers(t)
	for id := 1; id <= 4; id++ {
		if n := countFiles(t, filepath.Join(s.dataDir, "covers", s.bookUID(t, id))); n != 2 {
			t.Errorf("book %d has %d cover files, want 2", id, n)
		}
	}
	if n := countFiles(t, filepath.Join(s.dataDir, "books")); n != 4 {
		t.Errorf("%d stored books, want 4", n)
	}
	if n := countFiles(t, filepath.Join(s.dataDir, "tmp")); n != 0 {
		t.Errorf("%d temporary files left", n)
	}
}

func TestIngestNeedsSudo(t *testing.T) {
	s := newTestServer(t)
	s.openRegistration(t, s.login(t, "owner"))
	user := s.login(t, "reader")
	for _, path := range []string{"/library/books/upload", "/library/scan", "/library/covers/retry"} {
		s.do(t, jsonRequest(t, "POST", path, ""), "", 401, nil)
		s.do(t, jsonRequest(t, "POST", path, ""), user, 403, nil)
	}
}

func TestScanEndToEnd(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "hobbit.epub"), testEPUB(t), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, folder)
	sudo := s.login(t, "owner")
	type counts struct{ Added, Skipped, Failed int }
	for _, want := range []counts{{Added: 1}, {Skipped: 1}} {
		var got counts
		s.do(t, jsonRequest(t, "POST", "/library/scan", ""), sudo, 200, &got)
		if got != want {
			t.Errorf("scan = %+v, want %+v", got, want)
		}
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	// A folder is only made with its first file.
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// The deadlines an upload sets must reach the connection through the middleware.
func TestUploadOutlivesServerTimeouts(t *testing.T) {
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	srv := httptest.NewUnstartedServer(s.handler)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Config.WriteTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()

	form := uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)})
	pr, pw := io.Pipe()
	go func() {
		_, err := io.CopyN(pw, form.Body, 100)
		time.Sleep(400 * time.Millisecond)
		if err == nil {
			_, err = io.Copy(pw, form.Body)
		}
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(t.Context(), "POST", srv.URL+"/library/books/upload", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.Header.Get("Content-Type"))
	req.Header.Set("Authorization", "Bearer "+sudo)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		t.Errorf("status = %d, want 201", res.StatusCode)
	}
}

func TestSetupAndServerOptions(t *testing.T) {
	s := newTestServer(t)
	type setup struct {
		NeedsSetup         bool   `json:"needs_setup"`
		SetupTokenRequired bool   `json:"setup_token_required"`
		ServerName         string `json:"server_name"`
		RegistrationOpen   bool   `json:"registration_open"`
	}
	var got setup
	s.do(t, jsonRequest(t, "GET", "/setup", ""), "", 200, &got)
	if got != (setup{NeedsSetup: true, SetupTokenRequired: true, ServerName: "Museion", RegistrationOpen: true}) {
		t.Errorf("fresh database: %+v", got)
	}

	owner := s.login(t, "owner")
	s.do(t, jsonRequest(t, "GET", "/setup", ""), "", 200, &got)
	if got.NeedsSetup || got.SetupTokenRequired || got.RegistrationOpen {
		t.Errorf("after the first user: %+v", got)
	}

	reader := `{"username":"reader","email":"reader@example.com","password":"` + testPassword + `"}`
	s.do(t, jsonRequest(t, "POST", "/auth/register", reader), "", 403, nil) // closed by default

	body := `{"server_name":"Home","registration_mode":"open","upload_max_mb":1,"scan_interval_minutes":null,
		"session_ttl_hours":3,"login_max_attempts":5,"login_lockout_minutes":15}`
	s.do(t, jsonRequest(t, "PUT", "/settings/server", body), "", 401, nil)
	s.do(t, jsonRequest(t, "PUT", "/settings/server", strings.Replace(body, `"upload_max_mb":1`, `"upload_max_mb":2`, 1)),
		owner, 400, nil) // above UPLOAD_MAX_MB
	s.do(t, jsonRequest(t, "PUT", "/settings/server", body), owner, 200, nil)
	s.do(t, jsonRequest(t, "GET", "/setup", ""), "", 200, &got)
	if got != (setup{NeedsSetup: false, ServerName: "Home", RegistrationOpen: true}) {
		t.Errorf("after opening: %+v", got)
	}

	user := s.login(t, "reader")
	s.do(t, jsonRequest(t, "GET", "/settings/server", ""), user, 403, nil)
	s.do(t, jsonRequest(t, "PUT", "/settings/server", body), user, 403, nil)
}

// Whoever finds a new server first must not become its sudo.
func TestFirstAccountNeedsSetupToken(t *testing.T) {
	s := newTestServer(t)
	register := func(name, token string, wantStatus int) (got struct{ Role, Error string }) {
		t.Helper()
		s.do(t, jsonRequest(t, "POST", "/auth/register",
			`{"username":"`+name+`","email":"`+name+`@example.com","password":"`+testPassword+`"`+token+`}`), "", wantStatus, &got)
		return got
	}
	for _, token := range []string{``, `,"setup_token":""`, `,"setup_token":"wrong"`} {
		if got := register("mallory", token, 403); got.Error != "a valid setup token is required" {
			t.Errorf("register with %q: %+v", token, got)
		}
	}
	var setup struct {
		NeedsSetup bool `json:"needs_setup"`
	}
	s.do(t, jsonRequest(t, "GET", "/setup", ""), "", 200, &setup)
	if !setup.NeedsSetup {
		t.Fatal("a refused registration made a user")
	}
	if got := register("owner", `,"setup_token":"`+testSetupToken+`"`, 201); got.Role != "sudo" {
		t.Errorf("first user: %+v, want sudo", got)
	}

	// The token has no use any more: it opens nothing, and a wrong one does not matter.
	if got := register("reader", `,"setup_token":"`+testSetupToken+`"`, 403); got.Error != "registration is closed" {
		t.Errorf("second user while closed: %+v", got)
	}
	var sudo struct{ Token string }
	s.do(t, jsonRequest(t, "POST", "/auth/login", `{"username":"owner","password":"`+testPassword+`"}`), "", 200, &sudo)
	s.openRegistration(t, sudo.Token)
	if got := register("reader", `,"setup_token":"wrong"`, 201); got.Role != "user" {
		t.Errorf("second user: %+v, want user", got)
	}
}

// Sudo adds a user while registration is closed; deleting that user also removes
// their collections and progress, which belong to other modules.
func TestUserLifeAcrossModules(t *testing.T) {
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), sudo, 201, nil)
	s.finishCovers(t)
	s.do(t, jsonRequest(t, "POST", "/admin/users",
		`{"username":"reader","email":"reader@example.com","password":"`+testPassword+`","role":"user"}`), sudo, 201, nil)
	var session struct {
		Token string `json:"token"`
	}
	s.do(t, jsonRequest(t, "POST", "/auth/login", `{"username":"reader","password":"`+testPassword+`"}`), "", 200, &session)
	reader := session.Token
	s.do(t, jsonRequest(t, "GET", "/admin/users", ""), reader, 403, nil)

	for _, path := range []string{"/collections", "/me/reading", "/library/books/1/progress"} {
		s.do(t, jsonRequest(t, "GET", path, ""), "", 401, nil)
	}
	s.do(t, jsonRequest(t, "POST", "/collections", `{"name":"To read"}`), reader, 201, nil)
	s.do(t, jsonRequest(t, "PUT", "/collections/1/books/1", ""), reader, 204, nil)
	s.do(t, jsonRequest(t, "PUT", "/library/books/1/progress", `{"locator":"cfi:epubcfi(/6/2)","percent":0.2}`), reader, 204, nil)

	type books struct {
		Items []struct {
			Title   string   `json:"title"`
			Authors []string `json:"authors"`
			Cover   string   `json:"cover_url"`
		} `json:"items"`
	}
	var collection struct {
		Books books `json:"books"`
	}
	s.do(t, jsonRequest(t, "GET", "/collections/1", ""), reader, 200, &collection)
	if b := collection.Books.Items; len(b) != 1 || b[0].Title != "The Hobbit" || len(b[0].Authors) != 1 {
		t.Fatalf("books of the collection = %+v", b)
	}
	s.do(t, jsonRequest(t, "GET", "/collections/1", ""), sudo, 404, nil)
	var progress struct {
		Items []struct {
			Book struct {
				Cover string `json:"cover_url"`
			} `json:"book"`
		} `json:"items"`
	}
	s.do(t, jsonRequest(t, "GET", "/me/reading", ""), reader, 200, &progress)
	if len(progress.Items) != 1 {
		t.Fatalf("reading = %+v", progress)
	}
	covers := []string{collection.Books.Items[0].Cover, progress.Items[0].Book.Cover}
	for _, url := range covers { // signed, so without a token
		s.do(t, jsonRequest(t, "GET", url, ""), "", 200, nil)
	}
	s.do(t, jsonRequest(t, "PUT", "/admin/users/2/disabled", `{"disabled":true}`), sudo, 200, nil)
	for _, url := range covers {
		s.do(t, jsonRequest(t, "GET", url, ""), "", 401, nil)
	}
	s.do(t, jsonRequest(t, "PUT", "/admin/users/2/disabled", `{"disabled":false}`), sudo, 200, nil)
	s.do(t, jsonRequest(t, "GET", covers[0], ""), "", 200, nil)

	s.do(t, jsonRequest(t, "DELETE", "/admin/users/2", ""), sudo, 204, nil)
	s.do(t, jsonRequest(t, "GET", "/collections", ""), reader, 401, nil)
	for _, table := range []string{"collections", "collection_books", "reading_progress"} {
		var n int
		if err := s.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%d rows left in %s, %v", n, table, err)
		}
	}
}
