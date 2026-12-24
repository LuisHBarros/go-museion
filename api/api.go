// Package api holds the OpenAPI specification of the HTTP API. It is written by hand;
// the tests of the main package compare it with the routes and their answers.
package api

import (
	_ "embed" // for the specification
	"net/http"
)

//go:embed openapi.yaml
var spec []byte

// Serve answers with the specification.
func Serve(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(spec)
}
