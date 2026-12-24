// Package accesslog makes the server's logger, and logs one line per request with an id
// that every other line about the request has too.
package accesslog

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

const header = "X-Request-ID"

// validID is what a client may send as the id of its request. Anything else could
// forge log lines or fill the log.
var validID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

type idKey struct{}

// NewLogger returns a logger that writes to out as JSON or, if not, as text. It adds
// the request_id to what is logged with the context of a request.
func NewLogger(out io.Writer, json bool, level slog.Level) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if json {
		return slog.New(idHandler{slog.NewJSONHandler(out, opts)})
	}
	return slog.New(idHandler{slog.NewTextHandler(out, opts)})
}

type idHandler struct{ slog.Handler }

func (h idHandler) Handle(ctx context.Context, r slog.Record) error {
	if id, ok := ctx.Value(idKey{}).(string); ok {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h idHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return idHandler{h.Handler.WithAttrs(attrs)}
}

func (h idHandler) WithGroup(name string) slog.Handler { return idHandler{h.Handler.WithGroup(name)} }

// Observer is told of each request once it is answered. route is the pattern that
// matched, such as "GET /library/books/{id}", or "none".
type Observer func(route, method string, status int, took time.Duration)

// Middleware logs each request and passes it to observe. It never logs the query string,
// which has the signature of a signed link, nor the path: a route says enough. next must
// give the same *http.Request to the http.ServeMux, which sets its Pattern.
func Middleware(log *slog.Logger, observe Observer, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(header)
		if !validID.MatchString(id) {
			id = rand.Text()
		}
		w.Header().Set(header, id)
		r = r.WithContext(context.WithValue(r.Context(), idKey{}, id))
		rec := &recorder{ResponseWriter: w}
		// Deferred, as a handler that panics is a request too. net/http then cuts the
		// connection, so the client gets no status, or not all of the body.
		status := http.StatusInternalServerError
		defer func() {
			took := time.Since(start)
			route, method := r.Pattern, knownMethod(r.Method)
			if route == "" {
				route = "none"
			}
			observe(route, method, status, took)
			level := slog.LevelInfo
			if route == "GET /health" || route == "GET /health/db" {
				level = slog.LevelDebug
			}
			log.LogAttrs(r.Context(), level, "request", slog.String("method", method), slog.String("route", route),
				slog.Int("status", status), slog.Int64("bytes", rec.bytes),
				slog.Float64("duration_ms", float64(took)/float64(time.Millisecond)))
		}()
		next.ServeHTTP(rec, r)
		status = rec.code()
	})
}

// knownMethod keeps clients from making up methods, each a new series of the metrics.
func knownMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "other"
	}
}

// recorder remembers the status and size of an answer. http.ResponseController gets to
// the real writer through Unwrap.
type recorder struct {
	http.ResponseWriter
	status int // 0 until the header is sent
	bytes  int64
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) code() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= 200 { // the final one, after any 1xx
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(p []byte) (int, error) {
	r.status = r.code()
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// ReadFrom keeps the way net/http has to send a file without copying it.
func (r *recorder) ReadFrom(src io.Reader) (int64, error) {
	r.status = r.code()
	n, err := io.Copy(r.ResponseWriter, src)
	r.bytes += n
	return n, err
}
