package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
)

// recordingMux is a http.ServeMux that knows its patterns.
type recordingMux struct {
	*http.ServeMux
	patterns []string
}

func (m *recordingMux) Handle(pattern string, handler http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, handler)
}

func (m *recordingMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(handler))
}

// loadSpec reads api/openapi.yaml. No object in it says so, but a field that it does not
// describe is an error here.
var loadSpec = sync.OnceValues(func() (*openapi3.T, error) {
	data, err := os.ReadFile("api/openapi.yaml")
	if err != nil {
		return nil, err
	}
	doc, err := openapi3.NewLoader().LoadFromData(data)
	if err != nil {
		return nil, err
	}
	for _, s := range doc.Components.Schemas {
		if s.Value.Type.Is("object") {
			no := false
			s.Value.AdditionalProperties = openapi3.AdditionalProperties{Has: &no}
		}
	}
	return doc, doc.Validate(context.Background())
})

// operations returns the specification by route, such as "GET /library/books/{id}".
func operations(t *testing.T) map[string]*routers.Route {
	t.Helper()
	doc, err := loadSpec()
	if err != nil {
		t.Fatalf("api/openapi.yaml: %v", err)
	}
	out := map[string]*routers.Route{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			out[method+" "+path] = &routers.Route{Spec: doc, Path: path, PathItem: item, Method: method, Operation: op}
		}
	}
	return out
}

func TestSpecificationHasEveryRoute(t *testing.T) {
	s := newTestServer(t)
	described := operations(t)
	for _, pattern := range s.routes {
		if described[pattern] == nil {
			t.Errorf("%s is not in api/openapi.yaml", pattern)
		}
	}
	for pattern := range described {
		if !slices.Contains(s.routes, pattern) {
			t.Errorf("%s is in api/openapi.yaml, but it is not a route", pattern)
		}
	}
	rec := s.serve(t, jsonRequest(t, "GET", "/openapi.yaml", ""))
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "openapi: 3.0.3\n") {
		t.Errorf("GET /openapi.yaml = %d %.50s", rec.Code, rec.Body)
	}
}

// serve sends a request. A request that the server accepts and every answer have to be
// as api/openapi.yaml says.
func (s *testServer) serve(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if req.Body != nil {
		var err error
		if body, err = io.ReadAll(req.Body); err != nil {
			t.Fatal(err)
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)
	if req.Pattern == "" { // not a route
		return rec
	}
	route := operations(t)[req.Pattern]
	if route == nil {
		t.Errorf("%s is not in api/openapi.yaml", req.Pattern)
		return rec
	}
	for _, err := range checkExchange(t.Context(), route, req, body, rec) {
		t.Errorf("%s %s = %d is not as in api/openapi.yaml: %v", req.Method, req.URL, rec.Code, err)
	}
	if rec.Code < 400 {
		s.worked[req.Pattern] = true
	}
	checkPrivate(t, route, req, rec)
	return rec
}

// checkPrivate wants every answer that needs a login to say so to the caches: one of them
// could give what came with the cookie of a user to another.
func checkPrivate(t *testing.T, route *routers.Route, req *http.Request, rec *httptest.ResponseRecorder) {
	t.Helper()
	security, control := route.Operation.Security, rec.Header().Get("Cache-Control")
	if req.Method != http.MethodGet || rec.Code >= 400 || security != nil && len(*security) == 0 {
		return
	}
	if !strings.Contains(control, "private") && !strings.Contains(control, "no-store") {
		t.Errorf("GET %s has Cache-Control %q, want private or no-store", req.URL, control)
	}
}

func checkExchange(ctx context.Context, route *routers.Route, req *http.Request, body []byte, rec *httptest.ResponseRecorder) (errs []error) {
	sent := req.Clone(ctx)
	sent.Body = io.NopCloser(bytes.NewReader(body))
	if len(body) > 0 && sent.Header.Get("Content-Type") == "" { // the server does not mind
		sent.Header.Set("Content-Type", "application/json")
	}
	params := map[string]string{}
	for _, name := range []string{"id", "n", "bookId", "bookmarkId"} {
		if v := req.PathValue(name); v != "" {
			params[name] = v
		}
	}
	input := &openapi3filter.RequestValidationInput{
		Request: sent, PathParams: params, Route: route,
		Options: &openapi3filter.Options{
			AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
			ExcludeRequestBody: route.Path == "/library/books/upload", // a form of files
			MultiError:         true,
		},
	}
	if rec.Code < 400 {
		if err := openapi3filter.ValidateRequest(ctx, input); err != nil {
			errs = append(errs, err)
		}
	}
	contentType, _, _ := strings.Cut(rec.Header().Get("Content-Type"), ";")
	answer := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: input, Status: rec.Code, Header: rec.Header(),
		Body: io.NopCloser(bytes.NewReader(rec.Body.Bytes())),
		Options: &openapi3filter.Options{
			IncludeResponseStatus: true, MultiError: true,
			ExcludeResponseBody: contentType != "application/json" || req.Method == http.MethodHead,
		},
	}
	if err := openapi3filter.ValidateResponse(ctx, answer); err != nil {
		errs = append(errs, err)
	}
	if res := route.Operation.Responses.Status(rec.Code); res != nil && rec.Body.Len() > 0 && res.Value.Content[contentType] == nil {
		errs = append(errs, &openapi3filter.ResponseError{Input: answer, Reason: "undocumented content type " + contentType})
	}
	return errs
}

// Every route answers once with a success, which serve compares with the specification.
func TestEveryAnswerIsAsDescribed(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true") // or the storage settings look for a cloud, for seconds
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)},
		testFile{"one.cbz", zipFile(t, testFile{"1.png", pngImage(t, 20, 30)})}, testFile{"notes.txt", []byte("no book")}), sudo, 201, nil)
	// So that saving the local backend without S3 changes something.
	if _, err := s.conn.ExecContext(t.Context(), "UPDATE storage_settings SET s3_bucket = 'books' WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	const password, manual = `"password":"` + testPassword + `"`, `{"title":"Manual","format":"pdf","storage_key":"manual.pdf"}`
	for _, tt := range []struct {
		request string
		want    int
	}{
		{"GET /health", 200},
		{"GET /health/db", 200},
		{"GET /openapi.yaml", 200},
		{"GET /setup", 200},
		{"GET /auth/me", 200},

		{`POST /library/authors {"name":"Ursula K. Le Guin","nationality":"us"}`, 201},
		{`PUT /library/authors/1 {"name":"Tolkien"}`, 200},
		{"GET /library/authors/1", 200},
		{"GET /library/authors", 200},
		{"DELETE /library/authors/2", 204},
		{"DELETE /library/authors/1", 409},
		{`POST /library/genres {"name":"Fantasy","description":"Dragons"}`, 201},
		{`PUT /library/genres/1 {"name":"High fantasy"}`, 200},
		{"GET /library/genres/1", 200},
		{"GET /library/genres", 200},
		{"DELETE /library/genres/1", 204},
		{`POST /library/publishers {"name":"Ace"}`, 201},
		{`PUT /library/publishers/2 {"name":"Ace Books","logo":"ace.png"}`, 200},
		{"GET /library/publishers/2", 200},
		{"GET /library/publishers", 200},
		{"DELETE /library/publishers/2", 204},
		{`POST /library/series {"name":"Earthsea"}`, 201},
		{`PUT /library/series/2 {"name":"The Earthsea Cycle"}`, 200},
		{"GET /library/series/2", 200},
		{"GET /library/series", 200},
		{"DELETE /library/series/2", 204},
		{"POST /library/books " + manual, 201},
		{`PUT /library/books/3 {"title":"Changed","published_at":"2001-02-03","author_ids":[1],"series_id":1,"series_index":2.5}`, 200},
		{"GET /library/books/3", 200},
		{"GET /library/books?q=hobbit&author_id=1&series_id=1&format=epub&format=pdf&sort=series&limit=5", 200},
		{"DELETE /library/books/3", 204},

		{"GET /library/books/1/file", 200},
		{"GET /library/books/2/pages", 200},
		{"GET /library/books/2/pages/0", 200},

		{`PUT /library/books/1/progress {"locator":"cfi:epubcfi(/6/2)","percent":0.2}`, 204},
		{"GET /library/books/1/progress", 200},
		{"GET /me/reading?status=in_progress", 200},
		{"DELETE /library/books/1/progress", 204},
		{`POST /library/books/2/bookmarks {"locator":"page:0","percent":0,"note":"here"}`, 201},
		{`PUT /library/books/2/bookmarks/1 {"note":"there"}`, 200},
		{"GET /library/books/2/bookmarks", 200},
		{"DELETE /library/books/2/bookmarks/1", 204},
		{"PUT /library/books/1/favorite", 204},
		{"GET /me/favorites", 200},
		{"GET /me/favorites/ids?book_id=1&book_id=2", 200},
		{"DELETE /library/books/1/favorite", 204},

		{`POST /collections {"name":"To read"}`, 201},
		{`PUT /collections/1 {"name":"Reading","description":"now"}`, 200},
		{"PUT /collections/1/books/1", 204},
		{`PUT /collections/1/order {"book_ids":[1]}`, 204},
		{"GET /collections?contains=1", 200},
		{"GET /collections/1", 200},
		{"DELETE /collections/1/books/1", 204},
		{"DELETE /collections/1", 204},

		{`POST /admin/users {"username":"reader","email":"reader@example.com",` + password + `,"role":"user"}`, 201},
		{`PUT /admin/users/2/role {"role":"sudo"}`, 200},
		{`PUT /admin/users/2/disabled {"disabled":true}`, 200},
		{"POST /admin/users/2/password {" + password + "}", 204},
		{"GET /admin/users?q=read", 200},
		{"DELETE /admin/users/2", 204},
		{"GET /admin/audit", 200},

		{"POST /library/scan", 200},
		{"GET /settings/server", 200},
		{`PUT /settings/server {"server_name":"Home","registration_mode":"closed","session_ttl_hours":3,"login_max_attempts":5,"login_lockout_minutes":15}`, 200},
		{"GET /settings/storage", 200},
		{`PUT /settings/storage {"active_backend":"local"}`, 200},
		{`POST /settings/storage/migrate {"target":"local"}`, 202},
		{"GET /settings/storage/migrate", 200},
	} {
		parts := append(strings.SplitN(tt.request, " ", 3), "")
		req, before := jsonRequest(t, parts[0], parts[1], parts[2]), s.auditEntries(t)
		s.do(t, req, sudo, tt.want, nil)
		s.checkAudited(t, req, tt.want, s.auditEntries(t)-before)
	}
	s.stop() // finishes the covers
	s.do(t, jsonRequest(t, "GET", "/library/books/1/cover", ""), sudo, 200, nil)

	const newPassword = "another-password-2!"
	s.do(t, jsonRequest(t, "POST", "/auth/password", `{"current_password":"`+testPassword+`","new_password":"`+newPassword+`"}`), sudo, 204, nil)
	s.do(t, jsonRequest(t, "DELETE", "/auth/sessions", ""), sudo, 204, nil)
	s.do(t, jsonRequest(t, "POST", "/auth/logout", ""), sudo, 204, nil)

	for _, pattern := range s.routes {
		// There is nothing to cancel: the move above has nothing to do.
		if !s.worked[pattern] && pattern != "DELETE /settings/storage/migrate" {
			t.Errorf("%s was not tried: add it to this test", pattern)
		}
	}
}

func (s *testServer) auditEntries(t *testing.T) (n int) {
	t.Helper()
	if err := s.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_log").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// checkAudited wants one more entry in the audit log for each change that only sudo can
// make. The exceptions are all under /library: catalog edits, uploads and scans happen all
// the time and would bury the rest.
func (s *testServer) checkAudited(t *testing.T, req *http.Request, status, added int) {
	t.Helper()
	refusal := operations(t)[req.Pattern].Operation.Responses.Status(http.StatusForbidden)
	want := 0
	if req.Method != http.MethodGet && status < 400 && refusal != nil && path.Base(refusal.Ref) == "Forbidden" &&
		!strings.HasPrefix(req.URL.Path, "/library/") {
		want = 1
	}
	if added != want {
		t.Errorf("%s added %d entries to the audit log, want %d", req.Pattern, added, want)
	}
}

// The check itself has to find what is wrong.
func TestSpecificationCheckFindsMistakes(t *testing.T) {
	route := operations(t)["GET /me/favorites/ids"]
	for name, tt := range map[string]struct {
		status      int
		contentType string
		body        string
		ok          bool
	}{
		"right":              {200, "application/json", `{"book_ids":[1]}`, true},
		"undocumented field": {200, "application/json", `{"book_ids":[1],"more":true}`, false},
		"missing field":      {200, "application/json", `{}`, false},
		"wrong type":         {200, "application/json", `{"book_ids":null}`, false},
		"undocumented code":  {418, "application/json", `{"error":"teapot"}`, false},
		"undocumented type":  {200, "text/html", `<p>`, false},
	} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", tt.contentType)
		rec.WriteHeader(tt.status)
		_, _ = rec.WriteString(tt.body)
		errs := checkExchange(t.Context(), route, jsonRequest(t, "GET", "/me/favorites/ids?book_id=1", ""), nil, rec)
		if (len(errs) == 0) != tt.ok {
			t.Errorf("%s: %v", name, errs)
		}
	}
	bad := jsonRequest(t, "GET", "/me/favorites/ids?book_id=x", "")
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	_, _ = rec.WriteString(`{"book_ids":[]}`)
	if errs := checkExchange(t.Context(), route, bad, nil, rec); len(errs) == 0 {
		t.Error("an undocumented request that was accepted is not found")
	}
}
