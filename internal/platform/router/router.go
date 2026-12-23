// Package router has the part of http.ServeMux that the modules register their routes
// on. Tests put their own in its place, to compare the routes with api/openapi.yaml.
package router

import "net/http"

// Router takes routes, with the patterns of http.ServeMux.
type Router interface {
	Handle(pattern string, handler http.Handler)
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

var _ Router = (*http.ServeMux)(nil)
