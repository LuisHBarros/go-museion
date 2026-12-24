// Package cors lets browsers on other origins (such as the docs' API
// playground) call the API. Only listed origins are allowed.
package cors

import (
	"net/http"
	"strings"
)

const (
	allowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	allowHeaders = "Authorization, Content-Type"
	maxAge       = "600" // seconds browsers may cache a preflight answer
)

// Middleware allows cross-origin requests from origins. An entry of "*"
// allows any origin; that is safe enough here. Browsers do not send the session
// cookie from other sites, since it is SameSite=Strict, nor let them read an answer to a
// request with cookies, since Access-Control-Allow-Credentials is never sent.
// With no origins, it returns next unchanged.
func Middleware(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowed, anyOrigin := parseOrigins(origins)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r) // same-origin or non-browser client
			return
		}
		h := w.Header()
		h.Add("Vary", "Origin")
		ok := anyOrigin || allowed[origin]
		if ok {
			h.Set("Access-Control-Allow-Origin", origin)
		}
		if isPreflight(r) {
			answerPreflight(w, r, ok)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// parseOrigins returns the listed origins as a set, without spaces or trailing
// slashes, and whether "*" is one of them.
func parseOrigins(origins []string) (allowed map[string]bool, anyOrigin bool) {
	allowed = make(map[string]bool, len(origins))
	for _, o := range origins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "*" {
			anyOrigin = true
		} else if o != "" {
			allowed[o] = true
		}
	}
	return allowed, anyOrigin
}

func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
}

// answerPreflight replies to a preflight here, since the router would reply 405
// to OPTIONS. If the origin is not allowed it leaves out the allow headers, and
// the browser then blocks the real request.
func answerPreflight(w http.ResponseWriter, r *http.Request, allowed bool) {
	h := w.Header()
	h.Add("Vary", "Access-Control-Request-Method")
	h.Add("Vary", "Access-Control-Request-Headers")
	if allowed {
		h.Set("Access-Control-Allow-Methods", allowMethods)
		h.Set("Access-Control-Allow-Headers", allowHeaders)
		h.Set("Access-Control-Max-Age", maxAge)
		// Chrome asks this when a public page calls a private address.
		if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
