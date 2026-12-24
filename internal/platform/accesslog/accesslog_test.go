package accesslog

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// line is one request as the JSON log has it.
type line struct {
	Level, Msg, Method, Route string
	Status, Bytes             int
	DurationMS                float64 `json:"duration_ms"`
	RequestID                 string  `json:"request_id"`
}

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /books/{id}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hello")) })
	mux.HandleFunc("GET /missing", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", 404) })
	mux.HandleFunc("GET /empty", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	mux.HandleFunc("GET /slow", func(http.ResponseWriter, *http.Request) { time.Sleep(20 * time.Millisecond) })
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	return mux
}

// serve answers one request and returns the answer and the only line it logged.
func serve(t *testing.T, r *http.Request) (*httptest.ResponseRecorder, line, string) {
	t.Helper()
	var logs bytes.Buffer
	observed := 0
	h := Middleware(NewLogger(&logs, true, slog.LevelDebug),
		func(string, string, int, time.Duration) { observed++ }, newMux())
	w := httptest.NewRecorder()
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(w, r)
	}()
	var l line
	if err := json.Unmarshal(logs.Bytes(), &l); err != nil {
		t.Fatalf("want one line, got %q: %v", &logs, err)
	}
	if observed != 1 {
		t.Errorf("observed %d times, want 1", observed)
	}
	return w, l, logs.String()
}

func TestMiddleware(t *testing.T) {
	for _, tt := range []struct {
		method, target string
		want           line
	}{
		{"GET", "/books/7?sig=secret", line{Level: "INFO", Route: "GET /books/{id}", Status: 200, Bytes: 5}},
		{"HEAD", "/books/7", line{Level: "INFO", Route: "GET /books/{id}", Status: 200, Bytes: 5}},
		{"GET", "/missing", line{Level: "INFO", Route: "GET /missing", Status: 404, Bytes: 3}},
		{"GET", "/empty", line{Level: "INFO", Route: "GET /empty", Status: 200}},
		{"GET", "/panic", line{Level: "INFO", Route: "GET /panic", Status: 500}},
		{"GET", "/health", line{Level: "DEBUG", Route: "GET /health", Status: 200}},
		{"BREW", "/secret-path", line{Level: "INFO", Method: "other", Route: "none", Status: 404, Bytes: 19}},
	} {
		w, got, raw := serve(t, httptest.NewRequestWithContext(t.Context(), tt.method, tt.target, nil))
		if tt.want.Method == "" {
			tt.want.Method = tt.method
		}
		tt.want.Msg, tt.want.DurationMS, tt.want.RequestID = "request", got.DurationMS, w.Header().Get("X-Request-ID")
		if got != tt.want || got.RequestID == "" || got.DurationMS <= 0 {
			t.Errorf("%s %s logged %+v, want %+v", tt.method, tt.target, got, tt.want)
		}
		if strings.Contains(raw, "secret") {
			t.Errorf("the log has the path or query: %s", raw)
		}
	}
}

func TestDurationIsInMilliseconds(t *testing.T) {
	start := time.Now()
	_, l, _ := serve(t, httptest.NewRequestWithContext(t.Context(), "GET", "/slow", nil))
	if limit := float64(time.Since(start).Milliseconds() + 1); l.DurationMS < 20 || l.DurationMS > limit {
		t.Errorf("logged %v ms, want between 20 and %v", l.DurationMS, limit)
	}
}

func TestRequestID(t *testing.T) {
	for id, keep := range map[string]bool{
		"abc-123": true, strings.Repeat("a", 64): true,
		"": false, strings.Repeat("a", 65): false, "a b": false, "a\nb": false, "é": false,
	} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/empty", nil)
		r.Header.Set("X-Request-ID", id)
		w, l, _ := serve(t, r)
		if got := w.Header().Get("X-Request-ID"); (got == id) != keep || got == "" || l.RequestID != got {
			t.Errorf("id %q: answered %q and logged %q, want it kept: %v", id, got, l.RequestID, keep)
		}
	}
}

func TestLoggerLevelAndFormat(t *testing.T) {
	var logs bytes.Buffer
	log := NewLogger(&logs, false, slog.LevelWarn).With("a", 1).WithGroup("g")
	log.Info("hidden")
	log.Warn("shown", "b", 2)
	if got := logs.String(); strings.Contains(got, "hidden") || !strings.Contains(got, "msg=shown a=1 g.b=2") {
		t.Errorf("logged %q", got)
	}
}
