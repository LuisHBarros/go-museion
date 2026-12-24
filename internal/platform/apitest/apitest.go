// Package apitest compares the requests and answers of tests with api/openapi.yaml.
package apitest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"go-museion/api"
)

// loadSpec reads api/openapi.yaml. No object in it says so, but a field that it does not
// describe is an error here.
var loadSpec = sync.OnceValues(func() (*openapi3.T, error) {
	file := httptest.NewRecorder()
	api.Serve(file, nil)
	doc, err := openapi3.NewLoader().LoadFromData(file.Body.Bytes())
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

// Operations returns the specification by route, such as "GET /library/books/{id}".
func Operations(t testing.TB) map[string]*routers.Route {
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

// Serve sends req to handler and checks the exchange.
func Serve(t testing.TB, handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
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
	handler.ServeHTTP(rec, req)
	Check(t, req, body, rec)
	return rec
}

// Check wants a request with this body, if the server accepted it, and every answer to be
// as api/openapi.yaml says. It skips a request that reached no route.
func Check(t testing.TB, req *http.Request, body []byte, rec *httptest.ResponseRecorder) {
	t.Helper()
	if req.Pattern == "" {
		return
	}
	route := Operations(t)[req.Pattern]
	if route == nil {
		t.Errorf("%s is not in api/openapi.yaml", req.Pattern)
		return
	}
	for _, err := range checkExchange(t.Context(), route, req, body, rec) {
		t.Errorf("%s %s = %d is not as in api/openapi.yaml: %v", req.Method, req.URL, rec.Code, err)
	}
}

const contentTypeHeader = "Content-Type"

func checkExchange(ctx context.Context, route *routers.Route, req *http.Request, body []byte, rec *httptest.ResponseRecorder) (errs []error) {
	sent := req.Clone(ctx)
	sent.Body = io.NopCloser(bytes.NewReader(body))
	if len(body) > 0 && sent.Header.Get(contentTypeHeader) == "" { // the server does not mind
		sent.Header.Set(contentTypeHeader, "application/json")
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
	contentType, _, _ := strings.Cut(rec.Header().Get(contentTypeHeader), ";")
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
