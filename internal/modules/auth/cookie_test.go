package auth

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const cookieLogin = `{"username":"alice","password":"` + testPassword + `","cookie":true}`

// cookieTest is the auth endpoints with a browser that alice uses.
type cookieTest struct {
	mux    *http.ServeMux
	cookie *http.Cookie
}

func newCookieTest(t *testing.T) *cookieTest {
	t.Helper()
	svc := newTestService(t)
	registerTestUser(t, svc, "root")
	registerTestUser(t, svc, "alice")
	c := &cookieTest{mux: http.NewServeMux()}
	NewHandler(svc, slog.New(slog.DiscardHandler)).Routes(c.mux)
	rec := c.send(t, "POST", "/auth/login", cookieLogin, "web")
	if rec.Code != 200 || len(rec.Result().Cookies()) != 1 { //nolint:bodyclose // a recorder
		t.Fatalf("login = %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	c.cookie = rec.Result().Cookies()[0] //nolint:bodyclose // a recorder
	if strings.Contains(rec.Body.String(), "token") || strings.Contains(rec.Body.String(), c.cookie.Value) {
		t.Errorf("the answer has the token: %s", rec.Body)
	}
	return c
}

func (c *cookieTest) send(t *testing.T, method, path, body, client string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if client != "" {
		req.Header.Set(clientHeader, client)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.mux.ServeHTTP(rec, req)
	return rec
}

func (c *cookieTest) check(t *testing.T, method, path, body, client string, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := c.send(t, method, path, body, client)
	if rec.Code != want {
		t.Errorf("%s %s, client %q = %d %s, want %d", method, path, client, rec.Code, rec.Body, want)
	}
	return rec
}

func TestCookieAttributes(t *testing.T) {
	k := newCookieTest(t).cookie
	if !k.HttpOnly || !k.Secure || k.SameSite != http.SameSiteStrictMode || k.Path != "/" || k.Domain != "" || k.Expires.IsZero() {
		t.Errorf("cookie = %+v", k)
	}
}

func TestCookieSession(t *testing.T) {
	c := newCookieTest(t)
	c.check(t, "GET", "/auth/me", "", "", 200) // changes nothing, so an <img> can do it
	const newPassword = "another-password-2!"
	change := `{"current_password":"` + testPassword + `","new_password":"` + newPassword + `"}`
	if rec := c.check(t, "POST", "/auth/password", change, "", 403); !strings.Contains(rec.Body.String(), clientHeader) {
		t.Errorf("error = %s", rec.Body)
	}
	c.check(t, "POST", "/auth/password", change, "web", 204)
	c.check(t, "GET", "/auth/me", "", "", 200) // this session goes on

	c.check(t, "POST", "/auth/logout", "", "", 403)
	c.check(t, "GET", "/auth/me", "", "", 200)
	rec := c.check(t, "POST", "/auth/logout", "", "web", 204)
	if got := rec.Header().Get("Set-Cookie"); !strings.HasPrefix(got, sessionCookie+"=;") || !strings.Contains(got, "Max-Age=0") {
		t.Errorf("logout sets %q, want no cookie left", got)
	}
	c.check(t, "GET", "/auth/me", "", "", 401)
}

func TestCookieLogoutEverywhere(t *testing.T) {
	c := newCookieTest(t)
	c.check(t, "DELETE", "/auth/sessions", "", "", 403)
	if rec := c.check(t, "DELETE", "/auth/sessions", "", "web", 204); rec.Header().Get("Set-Cookie") == "" {
		t.Error("the cookie stays")
	}
	c.check(t, "GET", "/auth/me", "", "", 401)
}

// Another site could otherwise log its visitors in as someone else.
func TestCookieLoginNeedsTheHeader(t *testing.T) {
	c := newCookieTest(t)
	if rec := c.check(t, "POST", "/auth/login", cookieLogin, "", 403); rec.Header().Get("Set-Cookie") != "" {
		t.Error("a cookie was set")
	}
}

// Clients with a bearer token do not need the header, whatever cookie comes along.
func TestBearerTokenGoesBeforeTheCookie(t *testing.T) {
	c := newCookieTest(t)
	rec := c.check(t, "POST", "/auth/login", `{"username":"alice","password":"`+testPassword+`"}`, "", 200)
	var got loginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Token == "" || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("login = %s, %v, %v", rec.Body, rec.Header(), err)
	}
	req := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+got.Token)
	req.AddCookie(c.cookie)
	rec = httptest.NewRecorder()
	c.mux.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Errorf("logout = %d %s", rec.Code, rec.Body)
	}
	c.check(t, "GET", "/auth/me", "", "", 200) // the session of the cookie
}
