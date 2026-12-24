package auth

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"go-museion/internal/platform/httpjson"
)

const (
	// sessionCookie keeps the token of a browser where its scripts cannot read it. With
	// the prefix __Host- a browser only takes it from this host, over HTTPS or from
	// localhost.
	sessionCookie = "__Host-museion"
	// clientHeader must be in each request that changes something with the cookie, with
	// any value. Another site can make a browser send the cookie, but not this header.
	clientHeader = "X-Museion-Client"
)

// errNoClientHeader means the cookie came without clientHeader, so the request can be
// from another site.
var errNoClientHeader = errors.New("auth: the cookie came without " + clientHeader)

// sessionToken returns the token of the request, or "" if it has none: the bearer token
// or, without one, that of the cookie, and then fromCookie is true. It returns
// errNoClientHeader for a request with the cookie that could change something and does not
// have clientHeader.
func sessionToken(r *http.Request) (token string, fromCookie bool, err error) {
	if token, ok := bearerToken(r); ok {
		return token, false, nil
	}
	cookies := r.CookiesNamed(sessionCookie)
	if len(cookies) == 0 || cookies[0].Value == "" {
		return "", false, nil
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(clientHeader) == "" {
		return "", false, errNoClientHeader
	}
	return cookies[0].Value, true, nil
}

// dropsSecureCookies reports whether the browser that sent r would not keep the cookie: its
// page came over plain HTTP, and not from the machine itself. Origin tells it also behind
// a proxy that is not in TRUSTED_PROXIES. Without Origin, r is not from such a browser.
func dropsSecureCookies(r *http.Request) bool {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Scheme != "http" {
		return false
	}
	host := strings.ToLower(origin.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || !ip.IsLoopback()
}

func setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

// clearSessionCookie makes the browser forget the cookie, if the session of the request came
// from it. With a bearer token, the cookie belongs to another session, which goes on.
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	if _, fromCookie, _ := sessionToken(r); !fromCookie {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

// requireSessionToken is sessionToken for a handler: without a token, it answers itself
// and returns false.
func requireSessionToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	token, _, err := sessionToken(r)
	if err != nil {
		missingClientHeader(w)
		return "", false
	}
	if token == "" {
		unauthorized(w, "missing bearer token")
		return "", false
	}
	return token, true
}

func missingClientHeader(w http.ResponseWriter) {
	httpjson.Error(w, http.StatusForbidden, "a request with the session cookie needs the header "+clientHeader)
}
