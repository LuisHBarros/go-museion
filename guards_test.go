package main

import (
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/routers"

	"go-museion/internal/platform/apitest"
)

// guardedTest is a server with the credentials of a user who is not sudo.
type guardedTest struct {
	*testServer
	cookie *http.Cookie
}

// Each route lets in whom api/openapi.yaml says: a login unless security is [], sudo where
// 403 is Forbidden, and for a change with the cookie, only with X-Museion-Client. The
// modules test their routes with guards of their own; here are those that main.go picks.
//
// It trusts the specification: a route for sudo that is described without Forbidden is not
// checked for the role.
func TestEveryRouteIsGuarded(t *testing.T) {
	s := &guardedTest{testServer: newTestServer(t)}
	sudo := s.login(t, "owner")
	s.do(t, jsonRequest(t, "POST", "/admin/users",
		`{"username":"reader","email":"reader@example.com","password":"`+testPassword+`","role":"user"}`), sudo, 201, nil)
	login := jsonRequest(t, "POST", "/auth/login", `{"username":"reader","password":"`+testPassword+`","cookie":true}`)
	login.Header.Set("X-Museion-Client", "test")
	cookies := s.serve(t, login).Result().Cookies() //nolint:bodyclose // a recorder
	if len(cookies) != 1 {
		t.Fatalf("login set %d cookies, want 1", len(cookies))
	}
	s.cookie = cookies[0]

	checked := 0
	for pattern, route := range apitest.Operations(t) {
		if security := route.Operation.Security; security != nil && len(*security) == 0 {
			continue // public
		}
		checked++
		s.checkGuard(t, pattern, route)
	}
	if checked < 60 {
		t.Errorf("only %d routes need a login, so the specification was not read well", checked)
	}
}

func (s *guardedTest) checkGuard(t *testing.T, pattern string, route *routers.Route) {
	t.Helper()
	s.refuses(t, pattern, "without credentials", s.request(t, route, false, false), 401, "")
	if route.Method != http.MethodGet {
		s.refuses(t, pattern, "with only the cookie", s.request(t, route, true, false), 403, "X-Museion-Client")
	}
	refusal := route.Operation.Responses.Status(http.StatusForbidden)
	if refusal != nil && path.Base(refusal.Ref) == "Forbidden" {
		s.refuses(t, pattern, "as a user who is not sudo", s.request(t, route, true, true), 403, "insufficient role")
	}
}

func (s *guardedTest) request(t *testing.T, route *routers.Route, cookie, header bool) *http.Request {
	t.Helper()
	url := strings.NewReplacer("{id}", "1", "{n}", "0", "{bookId}", "1", "{bookmarkId}", "1").Replace(route.Path)
	req := jsonRequest(t, route.Method, url, "")
	if cookie {
		req.AddCookie(s.cookie)
	}
	if header {
		req.Header.Set("X-Museion-Client", "test")
	}
	return req
}

func (s *guardedTest) refuses(t *testing.T, pattern, who string, req *http.Request, status int, message string) {
	t.Helper()
	if rec := s.serve(t, req); rec.Code != status || !strings.Contains(rec.Body.String(), message) {
		t.Errorf("%s %s = %d %s, want %d %s", pattern, who, rec.Code, rec.Body, status, message)
	}
}
