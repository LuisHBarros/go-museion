package auth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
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

// A browser drops the cookie of a page on plain HTTP, unless it is from the same machine.
func TestCookieLoginNeedsHTTPS(t *testing.T) {
	c := newCookieTest(t)
	for origin, want := range map[string]int{
		"http://museion.lan":        400,
		"http://192.168.1.20:8000":  400,
		"http://localhost.evil.com": 400,
		"http://localhost:8000":     200,
		"http://127.0.0.1:8000":     200,
		"http://[::1]:8000":         200,
		"https://books.example.com": 200,
		"":                          200, // not a browser
	} {
		for _, cookie := range []bool{true, false} {
			body := cookieLogin
			if !cookie { // the token is in the answer, so any origin will do
				body, want = strings.Replace(body, `"cookie":true`, `"cookie":false`, 1), 200
			}
			req := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/login", strings.NewReader(body))
			req.Header.Set(clientHeader, "web")
			req.Header.Set("Origin", origin)
			rec := httptest.NewRecorder()
			c.mux.ServeHTTP(rec, req)
			if rec.Code != want || (rec.Header().Get("Set-Cookie") != "") != (cookie && want == 200) {
				t.Errorf("login from %q, cookie %v = %d %s %v, want %d", origin, cookie, rec.Code, rec.Body, rec.Header(), want)
			}
			if want == 400 && !strings.Contains(rec.Body.String(), "HTTPS") {
				t.Errorf("error = %s", rec.Body)
			}
		}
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
	for _, request := range [][2]string{{"POST", "/auth/logout"}, {"GET", "/auth/me"}} {
		req := httptest.NewRequestWithContext(t.Context(), request[0], request[1], nil)
		req.Header.Set("Authorization", "Bearer "+got.Token)
		req.AddCookie(c.cookie)
		rec = httptest.NewRecorder()
		c.mux.ServeHTTP(rec, req)
		if want := map[string]int{"POST": 204, "GET": 401}[request[0]]; rec.Code != want || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("%s = %d %s %v, want %d and the cookie left alone", request[1], rec.Code, rec.Body, rec.Header(), want)
		}
	}
	c.check(t, "GET", "/auth/me", "", "", 200) // the session of the cookie
}

func TestCookieRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCookieTest(t)
		time.Sleep(testSessionTTL / 2)
		if rec := c.check(t, "GET", "/auth/me", "", "", 200); rec.Header().Get("Set-Cookie") != "" {
			t.Fatal("premature renewal")
		}
		time.Sleep(time.Minute)
		rec := c.check(t, "GET", "/auth/me", "", "", 200)
		cookie := rec.Result().Cookies() //nolint:bodyclose // a recorder
		if len(cookie) != 1 || cookie[0].Value != c.cookie.Value || !cookie[0].Expires.Equal(time.Now().Add(testSessionTTL)) {
			t.Fatalf("unexpected renewal: %v", cookie)
		}
		time.Sleep(2 * time.Hour)
		c.check(t, "GET", "/auth/me", "", "", 200)
		time.Sleep(testSessionTTL)
		c.check(t, "GET", "/auth/me", "", "", 401)
	})
}

func TestSessionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := newTestService(t)
		testOptions(svc).set(func(o *settingsapi.ServerOptions) { o.SessionTTL = 20 * 24 * time.Hour })
		registerTestUser(t, svc, "reader")
		token, _, err := svc.Login(t.Context(), "reader", testPassword, testIP)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * 24 * time.Hour)
		_, next, err := svc.authenticate(t.Context(), token)
		if err != nil || !next.Equal(time.Now().Add(15*24*time.Hour)) {
			t.Fatalf("deadline %v, %v", next, err)
		}
		time.Sleep(15 * 24 * time.Hour)
		if _, err := svc.Authenticate(t.Context(), token); !errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("at deadline: %v", err)
		}
	})
}
