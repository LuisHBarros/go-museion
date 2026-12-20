package httpjson

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	tests := []struct {
		name, body string
		ok         bool
	}{
		{"valid", `{"name":"a"}`, true},
		{"not JSON", `name=a`, false},
		{"unknown field", `{"name":"a","other":1}`, false},
		{"over 1 MiB", `{"name":"` + strings.Repeat("a", maxBodyBytes) + `"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dst struct {
				Name string `json:"name"`
			}
			rec := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(tt.body))
			if ok := Decode(rec, r, &dst); ok != tt.ok {
				t.Fatalf("Decode = %v, want %v", ok, tt.ok)
			}
			if tt.ok {
				return
			}
			if rec.Code != http.StatusBadRequest || rec.Body.String() != `{"error":"invalid JSON body"}`+"\n" {
				t.Errorf("answer = %d %s, want 400 and an error", rec.Code, rec.Body)
			}
		})
	}
}
