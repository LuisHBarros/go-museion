package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"go-museion/internal/platform/apitest"
)

// requiredTest sends bodies to a server that has one of everything.
type requiredTest struct {
	*testServer
	sudo   string
	number int // of requests
}

const passwordField = `"password":"` + testPassword + `"`

// The server wants the fields that api/openapi.yaml says are required, and no others. For
// each route with a JSON body, it starts from a body with every field and leaves out one at
// a time. It does not look into the objects of a body, nor at the limits on values.
func TestRequiredFieldsAreRequired(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true") // or the storage settings look for a cloud, for seconds
	s := newRequiredTest(t)
	bodies, routes := fullBodies(), apitest.Operations(t)
	for _, pattern := range slices.Sorted(maps.Keys(routes)) {
		body := routes[pattern].Operation.RequestBody
		if body == nil || body.Value.Content["application/json"] == nil {
			continue
		}
		var full map[string]json.RawMessage
		if err := json.Unmarshal([]byte(bodies[pattern]), &full); err != nil {
			t.Errorf("%s: add a body with every field to fullBodies: %v", pattern, err)
			continue
		}
		s.checkRequired(t, pattern, body.Value.Content["application/json"].Schema.Value, full)
	}
}

func newRequiredTest(t *testing.T) *requiredTest {
	t.Helper()
	s := newTestServer(t)
	sudo := s.login(t, "owner")
	s.openRegistration(t, sudo)
	for _, request := range []string{
		`POST /library/authors {"name":"Tolkien"}`,
		`POST /library/genres {"name":"Fantasy"}`,
		`POST /library/publishers {"name":"Ace"}`,
		`POST /library/series {"name":"Earthsea"}`,
		`POST /library/books {"title":"Manual","format":"pdf","storage_key":"manual.pdf"}`,
		`POST /library/books/1/bookmarks {"locator":"page:1","percent":0,"note":"mine"}`,
		`POST /collections {"name":"Empty"}`, // {} could pass for the order of no books
		`POST /admin/users {"username":"reader","email":"reader@example.com",` + passwordField + `,"role":"user"}`,
	} {
		parts := strings.SplitN(request, " ", 3)
		s.do(t, jsonRequest(t, parts[0], parts[1], parts[2]), sudo, 201, nil)
	}
	return &requiredTest{testServer: s, sudo: sudo}
}

// fullBodies returns a body with every field for each route that takes JSON. A # is another
// number in each request, for what has to be unique.
func fullBodies() map[string]string {
	return map[string]string{
		"POST /auth/register":             `{"username":"user#","email":"user#@example.com",` + passwordField + `,"setup_token":"x"}`,
		"POST /auth/login":                `{"username":"owner",` + passwordField + `,"cookie":true}`,
		"POST /auth/password":             `{"current_password":"` + testPassword + `","new_password":"` + testPassword + `"}`,
		"POST /admin/users":               `{"username":"admin#","email":"admin#@example.com",` + passwordField + `,"role":"user"}`,
		"PUT /admin/users/{id}/role":      `{"role":"user"}`,
		"PUT /admin/users/{id}/disabled":  `{"disabled":false}`,
		"POST /admin/users/{id}/password": `{` + passwordField + `}`,

		"POST /library/authors":            `{"name":"Author #","image":"a.png","nationality":"us"}`,
		"PUT /library/authors/{id}":        `{"name":"Author #","image":"a.png","nationality":"us"}`,
		"POST /library/genres":             `{"name":"Genre #","description":"Dragons"}`,
		"PUT /library/genres/{id}":         `{"name":"Genre #","description":"Dragons"}`,
		"POST /library/publishers":         `{"name":"Publisher #","logo":"a.png"}`,
		"PUT /library/publishers/{id}":     `{"name":"Publisher #","logo":"a.png"}`,
		"POST /library/series":             `{"name":"Series #"}`,
		"PUT /library/series/{id}":         `{"name":"Series #"}`,
		"PUT /library/books/{id}":          `{"title":"T","isbn":"","description":"d","language":"en","series_id":1,"series_index":1,"publisher_id":1,"author_ids":[1],"genre_ids":[1],"published_at":"2001-02-03","format":"pdf","storage_key":"manual.pdf"}`,
		"POST /library/books":              `{"title":"T","isbn":"","description":"d","language":"en","series_id":1,"series_index":1,"publisher_id":1,"author_ids":[1],"genre_ids":[1],"published_at":"2001-02-03","format":"pdf","storage_key":"#.pdf"}`,
		"PUT /library/books/{id}/progress": `{"locator":"page:1","percent":0.5,"finished":false}`,

		"POST /library/books/{id}/bookmarks":             `{"locator":"page:1","percent":0.5,"note":"n","quote":"q"}`,
		"PUT /library/books/{id}/bookmarks/{bookmarkId}": `{"note":"n","quote":"q"}`,
		"POST /collections":                              `{"name":"List #","description":"d"}`,
		"PUT /collections/{id}":                          `{"name":"List #","description":"d"}`,
		"PUT /collections/{id}/order":                    `{"book_ids":[]}`,

		"PUT /settings/server": `{"server_name":"Home","registration_mode":"open","session_ttl_hours":3,"login_max_attempts":50,
			"login_lockout_minutes":15,"upload_max_mb":1,"scan_interval_minutes":0,"cleanup_interval_hours":24,"comic_memory_mb":100}`,
		"PUT /settings/storage":          `{"active_backend":"local","s3":{}}`,
		"POST /settings/storage/migrate": `{"target":"local"}`,
		"POST /settings/storage/cleanup": `{"dry_run":true,"force":false}`,
	}
}

func (s *requiredTest) checkRequired(t *testing.T, pattern string, schema *openapi3.Schema, full map[string]json.RawMessage) {
	t.Helper()
	if got, want := slices.Sorted(maps.Keys(full)), slices.Sorted(maps.Keys(schema.Properties)); !slices.Equal(got, want) {
		t.Errorf("%s: the body in fullBodies has the fields %v, want %v", pattern, got, want)
	}
	if code := s.send(t, pattern, full); code >= 400 {
		t.Errorf("%s with every field = %d", pattern, code)
	}
	for field := range full {
		body := maps.Clone(full)
		delete(body, field)
		required := slices.Contains(schema.Required, field)
		if code := s.send(t, pattern, body); (code >= 400) != required || code >= 500 {
			t.Errorf("%s without %s = %d, required: %v", pattern, field, code, required)
		}
	}
}

// send returns the status for this body, on the first of whatever the path is about.
func (s *requiredTest) send(t *testing.T, pattern string, body map[string]json.RawMessage) int {
	t.Helper()
	s.number++
	method, path, _ := strings.Cut(pattern, " ")
	id := "1"
	if strings.HasPrefix(path, "/admin/") {
		id = "2" // the reader
	}
	text, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	url := strings.NewReplacer("{id}", id, "{bookmarkId}", "1").Replace(path)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		req := jsonRequest(t, method, url, strings.ReplaceAll(string(text), "#", strconv.Itoa(s.number)))
		req.Header.Set("Authorization", "Bearer "+s.sudo)
		req.Header.Set("X-Museion-Client", "test")
		code := s.serve(t, req).Code
		if code == http.StatusAccepted {
			s.waitForFiles(t, s.sudo)
		}
		if code != 429 || time.Now().After(deadline) { // progress takes two saves a second
			return code
		}
	}
}

// waitForFiles waits until no move and no cleanup runs, which refuse each other and new
// settings.
func (s *testServer) waitForFiles(t *testing.T, sudo string) {
	t.Helper()
	for _, job := range []string{"migrate", "cleanup"} {
		waitFor(t, func() bool {
			var status struct{ State string }
			s.do(t, jsonRequest(t, "GET", "/settings/storage/"+job, ""), sudo, 200, &status)
			return status.State != "running"
		})
	}
}
