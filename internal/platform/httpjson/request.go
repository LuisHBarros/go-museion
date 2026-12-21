package httpjson

import (
	"net/http"
	"strconv"
)

// MaxPageSize is the largest limit Page accepts.
const MaxPageSize = 200

// List is the answer of every endpoint that returns one page of items. Total is
// how many there are in all. Items must not be nil, or it is sent as null.
type List[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

// PathID reads the id called name from the path. If it is not a positive number,
// PathID answers 400 itself and returns false.
func PathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id < 1 {
		Error(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

// Page reads limit, which is defaultLimit when absent, and offset from the query
// string. If one is not valid, Page answers 400 itself and returns false.
func Page(w http.ResponseWriter, r *http.Request, defaultLimit int) (limit, offset int, ok bool) {
	limit, ok = QueryInt(r, "limit", defaultLimit)
	if !ok || limit < 1 || limit > MaxPageSize {
		Error(w, http.StatusBadRequest, "limit must be a number from 1 to "+strconv.Itoa(MaxPageSize))
		return 0, 0, false
	}
	offset, ok = QueryInt(r, "offset", 0)
	if !ok || offset < 0 {
		Error(w, http.StatusBadRequest, "offset must be a number from 0")
		return 0, 0, false
	}
	return limit, offset, true
}

// QueryInt reads the number called key from the query string, or def when it is
// absent. ok is false if it is not a number.
func QueryInt(r *http.Request, key string, def int) (n int, ok bool) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}
