// Package httpserver has what the HTTP server and the modules must agree on.
package httpserver

import "time"

// WriteTimeout is how long the server has to answer a request. A wait for something
// busy must end before it, or the client never gets the answer. Each wait is checked
// against it at compile time.
const WriteTimeout = 10 * time.Second
