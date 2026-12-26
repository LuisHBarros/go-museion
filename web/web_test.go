package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	err := Routes(mux, fstest.MapFS{
		".gitkeep":            {},
		".vite/manifest.json": {Data: []byte("{}")},
		"index.html":          {Data: []byte("<p>app")},
		"sw.js":               {Data: []byte("worker")},
		"app.webmanifest":     {Data: []byte("{}")},
		"assets/main-1a2b.js": {Data: []byte("code")},
		"assets/x-1a2b.odd":   {Data: []byte("odd")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return mux
}

func get(t *testing.T, h http.Handler, path, etag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), "GET", path, nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHandler(t *testing.T) {
	h := testHandler(t)
	const forever = "public, max-age=31536000, immutable"
	for _, tt := range []struct {
		path, body, contentType, cache string
		status                         int
	}{
		{"/", "<p>app", "text/html; charset=utf-8", "no-cache", 200},
		{"/index.html", "<p>app", "text/html; charset=utf-8", "no-cache", 200},
		{"/app/books/7", "<p>app", "text/html; charset=utf-8", "no-cache", 200},
		{"/app/", "<p>app", "text/html; charset=utf-8", "no-cache", 200},
		{"/sw.js", "worker", "text/javascript; charset=utf-8", "no-cache", 200},
		{"/app.webmanifest", "{}", "application/manifest+json", "no-cache", 200},
		{"/assets/main-1a2b.js", "code", "text/javascript; charset=utf-8", forever, 200},
		{"/assets/x-1a2b.odd", "odd", "application/octet-stream", forever, 200},
		{"/.gitkeep", "404 page not found\n", "text/plain; charset=utf-8", "", 404},
		{"/.vite/manifest.json", "404 page not found\n", "text/plain; charset=utf-8", "", 404},
		{"/books/7", "404 page not found\n", "text/plain; charset=utf-8", "", 404},
		{"/assets/main-old.js", "404 page not found\n", "text/plain; charset=utf-8", "", 404},
	} {
		rec := get(t, h, tt.path, "")
		header := rec.Header()
		if rec.Code != tt.status || rec.Body.String() != tt.body || header.Get("Content-Type") != tt.contentType || header.Get("Cache-Control") != tt.cache {
			t.Errorf("%s = %d %q %v", tt.path, rec.Code, rec.Body, header)
		}
		if tt.status != 200 {
			continue
		}
		if again := get(t, h, tt.path, header.Get("ETag")); again.Code != 304 {
			t.Errorf("%s unchanged = %d, want 304", tt.path, again.Code)
		}
	}
}

// What a hostile book could use must stay out of the policy that its frame inherits.
func TestContentSecurityPolicy(t *testing.T) {
	policy := get(t, testHandler(t), "/", "").Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self';") || !strings.HasPrefix(policy, "default-src 'none';") {
		t.Errorf("policy = %s", policy)
	}
	for _, bad := range []string{"http:", "https:", "*", "unsafe-eval", "script-src 'self' "} {
		if strings.Contains(policy, bad) {
			t.Errorf("the policy allows %s: %s", bad, policy)
		}
	}
}

func TestWithoutTheApp(t *testing.T) {
	mux := http.NewServeMux()
	if err := Routes(mux, fstest.MapFS{".gitkeep": {}, "sw.js": {}}); err != nil {
		t.Error(err)
	}
	for _, path := range []string{"/", "/app/", "/sw.js"} {
		if rec := get(t, mux, path, ""); rec.Code != 404 {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
	if _, err := Dist(); err != nil {
		t.Error(err)
	}
}

func TestVariants(t *testing.T) {
	mux := http.NewServeMux()
	const html = "<script>abc</script>"
	if err := Routes(mux, fstest.MapFS{
		index: {Data: []byte(html)}, index + ".br": {Data: []byte("brotli")}, index + ".gz": {Data: []byte("gzip")},
	}); err != nil {
		t.Fatal(err)
	}
	tags := map[string]string{}
	for _, tt := range []struct{ accept, encoding, body string }{
		{"", "", html}, {"gzip, br", "br", "brotli"}, {"gzip", "gzip", "gzip"}, {"br;q=0, *;q=0.5", "gzip", "gzip"}, {"br;q=0, gzip;q=0", "", html},
	} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/app/", nil)
		r.Header.Set("Accept-Encoding", tt.accept)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		h := w.Header()
		if h.Get("Vary") != "Accept-Encoding" || h.Get("Content-Encoding") != tt.encoding || w.Body.String() != tt.body {
			t.Errorf("%s: %v %s", tt.accept, h, w.Body)
		}
		policy := h.Get("Content-Security-Policy")
		if !strings.Contains(policy, "'sha256-ungWv48Bz+pBQUDeXa4iI7ADYaOWF3qctBD/YfIAFa0='") || strings.Contains(policy, "unsafe-eval") {
			t.Error(policy)
		}
		tags[h.Get("ETag")] = tt.encoding
	}
	if len(tags) != 3 || get(t, mux, "/index.html.br", "").Code != 404 {
		t.Error(tags)
	}
}
