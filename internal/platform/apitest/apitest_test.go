package apitest

import (
	"net/http/httptest"
	"testing"
)

// The check itself has to find what is wrong.
func TestSpecificationCheckFindsMistakes(t *testing.T) {
	route := Operations(t)["GET /me/favorites/ids"]
	for name, tt := range map[string]struct {
		status      int
		contentType string
		body        string
		ok          bool
	}{
		"right":              {200, "application/json", `{"book_ids":[1]}`, true},
		"undocumented field": {200, "application/json", `{"book_ids":[1],"more":true}`, false},
		"missing field":      {200, "application/json", `{}`, false},
		"wrong type":         {200, "application/json", `{"book_ids":null}`, false},
		"undocumented code":  {418, "application/json", `{"error":"teapot"}`, false},
		"undocumented type":  {200, "text/html", `<p>`, false},
	} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", tt.contentType)
		rec.WriteHeader(tt.status)
		_, _ = rec.WriteString(tt.body)
		errs := checkExchange(t.Context(), route, httptest.NewRequestWithContext(t.Context(), "GET", "/me/favorites/ids?book_id=1", nil), nil, rec)
		if (len(errs) == 0) != tt.ok {
			t.Errorf("%s: %v", name, errs)
		}
	}
	bad := httptest.NewRequestWithContext(t.Context(), "GET", "/me/favorites/ids?book_id=x", nil)
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	_, _ = rec.WriteString(`{"book_ids":[]}`)
	if errs := checkExchange(t.Context(), route, bad, nil, rec); len(errs) == 0 {
		t.Error("an undocumented request that was accepted is not found")
	}
}
