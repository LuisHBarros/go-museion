package reading

import (
	"net/http"
	"time"

	"go-museion/internal/platform/httpjson"
)

const defaultBookmarksPageSize = 100

type bookmarkResponse struct {
	ID        int64     `json:"id"`
	BookID    int64     `json:"book_id"`
	Locator   string    `json:"locator"`
	Percent   float64   `json:"percent"`
	Quote     string    `json:"quote"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toBookmarkResponse(b *Bookmark) bookmarkResponse {
	return bookmarkResponse{
		ID:      b.ID,
		BookID:  b.BookID,
		Locator: b.Locator,
		Percent: b.Percent,
		Note:    b.Note, Quote: b.Quote,
		CreatedAt: b.CreatedAt,
		UpdatedAt: b.UpdatedAt,
	}
}

func (h *Handler) listBookmarks(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	limit, offset, ok := httpjson.Page(w, r, defaultBookmarksPageSize)
	if !ok {
		return
	}
	items, total, err := h.svc.Bookmarks(r.Context(), userID, bookID, limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]bookmarkResponse, len(items)) // never nil, so no items is [] and not null
	for i := range items {
		out[i] = toBookmarkResponse(&items[i])
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[bookmarkResponse]{Items: out, Total: total})
}

func (h *Handler) addBookmark(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Locator string   `json:"locator"`
		Percent *float64 `json:"percent"` // a pointer for the same reason as in saveRequest
		Quote   string   `json:"quote"`
		Note    string   `json:"note"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Percent == nil {
		httpjson.Error(w, http.StatusBadRequest, "percent is required")
		return
	}
	b, err := h.svc.AddBookmark(r.Context(), userID, bookID, req.Locator, *req.Percent, req.Note, req.Quote)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, toBookmarkResponse(b))
}

func (h *Handler) setNote(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, id, ok := bookmarkPath(w, r)
	if !ok {
		return
	}
	var req struct {
		Quote *string `json:"quote"`
		Note  *string `json:"note"` // a pointer, so that {} does not erase the note
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Note == nil {
		httpjson.Error(w, http.StatusBadRequest, "note is required")
		return
	}
	b, err := h.svc.SetNote(r.Context(), userID, bookID, id, *req.Note, req.Quote)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, toBookmarkResponse(b))
}

func (h *Handler) deleteBookmark(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, id, ok := bookmarkPath(w, r)
	if !ok {
		return
	}
	if err := h.svc.DeleteBookmark(r.Context(), userID, bookID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func bookmarkPath(w http.ResponseWriter, r *http.Request) (bookID, id int64, ok bool) {
	if bookID, ok = httpjson.PathID(w, r, "id"); !ok {
		return 0, 0, false
	}
	id, ok = httpjson.PathID(w, r, "bookmarkId")
	return bookID, id, ok
}
