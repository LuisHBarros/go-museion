package auth

import (
	"errors"
	"net/http"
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
// or, without one, that of the cookie. It returns errNoClientHeader for a request with
// the cookie that could change something and does not have clientHeader.
func sessionToken(r *http.Request) (string, error) {
	if token, ok := bearerToken(r); ok {
		return token, nil
	}
	cookies := r.CookiesNamed(sessionCookie)
	if len(cookies) == 0 || cookies[0].Value == "" {
		return "", nil
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(clientHeader) == "" {
		return "", errNoClientHeader
	}
	return cookies[0].Value, nil
}

func setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
}

// clearSessionCookie makes the browser forget the cookie, if the request has it.
func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	if len(r.CookiesNamed(sessionCookie)) == 0 {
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
	token, err := sessionToken(r)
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
