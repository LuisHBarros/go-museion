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
// allows any origin; that is safe enough here because authentication uses
// bearer tokens, not cookies, so credentials are never sent automatically.
// With no origins, it returns next unchanged.
func Middleware(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	allowed := make(map[string]bool, len(origins))
	any := false
	for _, o := range origins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "*" {
			any = true
		} else if o != "" {
			allowed[o] = true
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r) // same-origin or non-browser client
			return
		}
		h := w.Header()
		h.Add("Vary", "Origin")
		ok := any || allowed[origin]

		preflight := r.Method == http.MethodOptions &&
			r.Header.Get("Access-Control-Request-Method") != ""
		if preflight {
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")
			if ok {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Methods", allowMethods)
				h.Set("Access-Control-Allow-Headers", allowHeaders)
				h.Set("Access-Control-Max-Age", maxAge)
				// Chrome asks this when a public page calls a private address.
				if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
					h.Set("Access-Control-Allow-Private-Network", "true")
				}
			}
			// Answer the preflight here: the router would reply 405 to OPTIONS.
			// Without the allow headers the browser blocks the real request.
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if ok {
			h.Set("Access-Control-Allow-Origin", origin)
		}
		next.ServeHTTP(w, r)
	})
}
