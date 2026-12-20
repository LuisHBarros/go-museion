package cors

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

const site = "https://app.example.com"

// serve sends a request through Middleware. Status 418 means it reached the
// wrapped handler.
func serve(t *testing.T, origins []string, method string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	req := httptest.NewRequestWithContext(t.Context(), method, "/", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	Middleware(origins, next).ServeHTTP(rec, req)
	return rec
}

func checkHeader(t *testing.T, rec *httptest.ResponseRecorder, name, want string) {
	t.Helper()
	if got := rec.Header().Get(name); got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func TestSimpleRequest(t *testing.T) {
	tests := []struct {
		name      string
		origins   []string
		origin    string
		wantAllow string
		wantVary  string
	}{
		{"listed origin", []string{site}, site, site, "Origin"},
		{"entry is trimmed", []string{" " + site + "/ "}, site, site, "Origin"},
		{"wildcard", []string{"*"}, site, site, "Origin"},
		{"other origin", []string{site}, "https://evil.example.com", "", "Origin"},
		{"blank entry allows nothing", []string{" "}, site, "", "Origin"},
		{"no Origin header", []string{site}, "", "", ""},
		{"CORS disabled", nil, site, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := map[string]string{}
			if tt.origin != "" {
				headers["Origin"] = tt.origin
			}
			rec := serve(t, tt.origins, http.MethodGet, headers)
			if rec.Code != http.StatusTeapot {
				t.Errorf("status = %d, want the handler's %d", rec.Code, http.StatusTeapot)
			}
			checkHeader(t, rec, "Access-Control-Allow-Origin", tt.wantAllow)
			checkHeader(t, rec, "Vary", tt.wantVary)
		})
	}
}

func TestPreflight(t *testing.T) {
	const private = "Access-Control-Request-Private-Network"
	tests := []struct {
		name                                                       string
		origin, private                                            string
		wantOrigin, wantMethods, wantHeaders, wantAge, wantPrivate string
	}{
		{"listed origin", site, "", site, allowMethods, allowHeaders, maxAge, ""},
		{"private network", site, "true", site, allowMethods, allowHeaders, maxAge, "true"},
		{"other origin", "https://evil.example.com", "true", "", "", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, []string{site}, http.MethodOptions, map[string]string{
				"Origin": tt.origin, "Access-Control-Request-Method": "POST", private: tt.private,
			})
			if rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
			checkHeader(t, rec, "Access-Control-Allow-Origin", tt.wantOrigin)
			checkHeader(t, rec, "Access-Control-Allow-Methods", tt.wantMethods)
			checkHeader(t, rec, "Access-Control-Allow-Headers", tt.wantHeaders)
			checkHeader(t, rec, "Access-Control-Max-Age", tt.wantAge)
			checkHeader(t, rec, "Access-Control-Allow-Private-Network", tt.wantPrivate)
			wantVary := []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"}
			if got := rec.Header().Values("Vary"); !slices.Equal(got, wantVary) {
				t.Errorf("Vary = %q, want %q", got, wantVary)
			}
		})
	}
}

// OPTIONS without Access-Control-Request-Method is an ordinary request.
func TestPlainOptionsReachesHandler(t *testing.T) {
	rec := serve(t, []string{site}, http.MethodOptions, map[string]string{"Origin": site})
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, want the handler's %d", rec.Code, http.StatusTeapot)
	}
	checkHeader(t, rec, "Access-Control-Allow-Origin", site)
}
