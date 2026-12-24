package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-museion/internal/platform/apitest"
)

type formPart struct {
	field, fileName string // without a fileName it is a plain field
	body            []byte
}

func form(t *testing.T, parts ...formPart) (contentType string, body *bytes.Buffer) {
	t.Helper()
	body = new(bytes.Buffer)
	mw := multipart.NewWriter(body)
	for _, p := range parts {
		var err error
		if p.fileName == "" {
			err = mw.WriteField(p.field, string(p.body))
		} else {
			w, createErr := mw.CreateFormFile(p.field, p.fileName)
			if createErr != nil {
				t.Fatal(createErr)
			}
			_, err = w.Write(p.body)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return mw.FormDataContentType(), body
}

func (f *fixture) mux(paths ...string) *http.ServeMux {
	log := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()
	NewHandler(f.svc, NewScanner(f.svc, paths, log), log).
		Routes(mux, func(next http.Handler) http.Handler { return next })
	return mux
}

func (f *fixture) upload(t *testing.T, parts ...formPart) (int, uploadResponse) {
	t.Helper()
	contentType, body := form(t, parts...)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/library/books/upload", body)
	req.Header.Set("Content-Type", contentType)
	rec := apitest.Serve(t, f.mux(), req)
	var got uploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return rec.Code, got
}

func TestUpload(t *testing.T) {
	good := comicFile(t, "")
	other := comicFile(t, "<Title>Other</Title>")
	text := []byte("just text")
	big := append([]byte("%PDF-"), make([]byte, testMaxBytes)...)
	file := func(name string, body []byte) formPart { return formPart{"file", name, body} }
	genres := func(v string) formPart { return formPart{"genre_ids", "", []byte(v)} }
	tests := []struct {
		name   string
		parts  []formPart
		status int
		err    string
		want   []uploadResult
	}{
		{"one file", []formPart{file("a.cbz", good)}, 201, "", []uploadResult{{Name: "a.cbz", BookID: 1}}},
		{
			"each file reports its own result",
			[]formPart{file("a.cbz", good), file("big.pdf", big), file("a.txt", text), file("copy.cbz", good), file("b.cbz", other)},
			201, "",
			[]uploadResult{
				{Name: "a.cbz", BookID: 1},
				{Name: "big.pdf", Error: "too large"},
				{Name: "a.txt", Error: "unsupported format"},
				{Name: "copy.cbz", Error: "duplicate", BookID: 1},
				{Name: "b.cbz", BookID: 2},
			},
		},
		{"single unsupported", []formPart{file("a.txt", text)}, 415, "unsupported format", []uploadResult{{Name: "a.txt", Error: "unsupported format"}}},
		{"single too large", []formPart{file("a.pdf", big)}, 413, "too large", []uploadResult{{Name: "a.pdf", Error: "too large"}}},
		{"path in the name is dropped", []formPart{file("../../etc/a.cbz", good)}, 201, "", []uploadResult{{Name: "a.cbz", BookID: 1}}},
		{"unknown fields are ignored", []formPart{{"note", "", text}, file("a.cbz", good)}, 201, "", []uploadResult{{Name: "a.cbz", BookID: 1}}},
		{"no file", []formPart{genres("1")}, 400, "no file", []uploadResult{}},
		{"bad genres", []formPart{genres("1,x"), file("a.cbz", good)}, 400, "genre_ids must be comma-separated ids", []uploadResult{}},
		{"unknown genre", []formPart{genres("404"), file("a.cbz", good)}, 400, "genre_ids has an unknown genre", []uploadResult{}},
		{
			"genres after a file",
			[]formPart{file("a.cbz", good), genres("1"), file("b.cbz", other)},
			400, "genre_ids must come before the files",
			[]uploadResult{{Name: "a.cbz", BookID: 1}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			status, got := f.upload(t, tt.parts...)
			if status != tt.status || got.Error != tt.err || !slices.Equal(got.Results, tt.want) {
				t.Errorf("got %d %+v, want %d %q %+v", status, got, tt.status, tt.err, tt.want)
			}
			f.checkNoTemp(t)
		})
	}
}

// The cap is read on each request, so a change applies without a restart.
func TestUploadFollowsUploadCap(t *testing.T) {
	f := newFixture(t)
	body := append([]byte("%PDF-"), make([]byte, testMaxBytes)...) // above the cap
	if status, _ := f.upload(t, formPart{"file", "a.pdf", body}); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("above the cap: status %d, want 413", status)
	}
	f.options.setUploadMaxBytes(int64(len(body)))
	if status, got := f.upload(t, formPart{"file", "a.pdf", body}); status != http.StatusCreated {
		t.Fatalf("after raising the cap: %d %+v", status, got)
	}
	f.options.setUploadMaxBytes(100)
	small := append([]byte("%PDF-1"), make([]byte, 100)...)
	if status, _ := f.upload(t, formPart{"file", "b.pdf", small}); status != http.StatusRequestEntityTooLarge {
		t.Errorf("after lowering the cap: status %d, want 413", status)
	}
}

func TestUploadGenres(t *testing.T) {
	f := newFixture(t)
	status, _ := f.upload(t, formPart{"genre_ids", "", []byte(" 3, 1,")}, formPart{"file", "a.cbz", comicFile(t, "")})
	if status != http.StatusCreated {
		t.Fatalf("status = %d", status)
	}
	if got := f.catalog.books[0].GenreIDs; !slices.Equal(got, []int64{3, 1}) {
		t.Errorf("genres = %v, want [3 1]", got)
	}
}

func TestUploadInternalErrorIsNotLeaked(t *testing.T) {
	f := newFixture(t)
	f.catalog.importErr = context.DeadlineExceeded
	status, got := f.upload(t, formPart{"file", "a.cbz", comicFile(t, "")})
	if status != http.StatusInternalServerError || got.Error != "internal error" {
		t.Errorf("got %d %+v", status, got)
	}
}

func TestUploadBadBody(t *testing.T) {
	contentType, body := form(t, formPart{"file", "a.cbz", comicFile(t, "")})
	tests := []struct{ name, contentType, body string }{
		{"not multipart", "application/json", "{}"},
		{"cut off in a file", contentType, body.String()[:body.Len()/2]},
		{"cut off in a header", contentType, body.String()[:70]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/library/books/upload", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.contentType)
			rec := httptest.NewRecorder()
			f.mux().ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d %s, want 400", rec.Code, rec.Body)
			}
			if f.catalog.count() != 0 {
				t.Error("a book was created")
			}
			f.checkNoTemp(t)
		})
	}
}

func TestUploadTotalLimit(t *testing.T) {
	f := newFixture(t)
	var parts []formPart
	for i := range maxFilesPerUpload + 2 {
		body := append([]byte("%PDF-"+strconv.Itoa(i)), make([]byte, testMaxBytes-100)...)
		parts = append(parts, formPart{"file", "a.pdf", body})
	}
	// Past the total limit even if every file is within its own.
	parts = append(parts, formPart{"file", "z.pdf", make([]byte, 1<<20)})
	status, got := f.upload(t, parts...)
	if status != http.StatusRequestEntityTooLarge || got.Error != "upload too large" || len(got.Results) < maxFilesPerUpload {
		t.Errorf("got %d %q and %d results", status, got.Error, len(got.Results))
	}
}

// A slow upload must outlive the server's short timeouts.
func TestUploadOutlivesServerTimeouts(t *testing.T) {
	f := newFixture(t)
	srv := httptest.NewUnstartedServer(f.mux())
	srv.Config.ReadTimeout = 150 * time.Millisecond
	srv.Config.WriteTimeout = 150 * time.Millisecond
	srv.Start()
	defer srv.Close()

	contentType, body := form(t, formPart{"file", "a.cbz", comicFile(t, "")})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/library/books/upload", &slowReader{data: body.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		t.Errorf("status = %d, want 201", res.StatusCode)
	}
}

// slowReader hands out data in four pieces, 100 ms apart.
type slowReader struct {
	data []byte
	sent int
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.sent > 0 {
		time.Sleep(100 * time.Millisecond)
	}
	end := min(r.sent+len(r.data)/4+1, len(r.data))
	n := copy(p, r.data[r.sent:end])
	r.sent += n
	if r.sent == len(r.data) {
		return n, io.EOF
	}
	return n, nil
}
