package httpjson

import (
	"net/http/httptest"
	"testing"
)

func TestPage(t *testing.T) {
	tests := []struct {
		query         string
		limit, offset int
		ok            bool
	}{
		{"", 50, 0, true},
		{"?limit=200&offset=7", 200, 7, true},
		{"?limit=0", 0, 0, false},
		{"?limit=201", 0, 0, false},
		{"?limit=x", 0, 0, false},
		{"?offset=-1", 0, 0, false},
		{"?offset=x", 0, 0, false},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		limit, offset, ok := Page(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/"+tt.query, nil), 50)
		if limit != tt.limit || offset != tt.offset || ok != tt.ok {
			t.Errorf("Page(%q) = %d, %d, %v; want %d, %d, %v", tt.query, limit, offset, ok, tt.limit, tt.offset, tt.ok)
		}
		if !ok && rec.Code != 400 {
			t.Errorf("Page(%q) answered %d, want 400", tt.query, rec.Code)
		}
	}
}

func TestPathID(t *testing.T) {
	for value, want := range map[string]int64{"7": 7, "0": 0, "-1": 0, "x": 0, "": 0, "99999999999999999999": 0} {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
		r.SetPathValue("book", value)
		rec := httptest.NewRecorder()
		id, ok := PathID(rec, r, "book")
		if id != want || ok != (want != 0) {
			t.Errorf("PathID(%q) = %d, %v; want %d", value, id, ok, want)
		}
		if !ok && rec.Code != 400 {
			t.Errorf("PathID(%q) answered %d, want 400", value, rec.Code)
		}
	}
}
