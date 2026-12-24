package collections

import (
	"net/http"
	"strconv"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
)

func (h *Handler) addFavorite(w http.ResponseWriter, r *http.Request, userID int64) {
	if bookID, ok := httpjson.PathID(w, r, "id"); ok {
		h.done(w, r, h.svc.AddFavorite(r.Context(), userID, bookID))
	}
}

func (h *Handler) removeFavorite(w http.ResponseWriter, r *http.Request, userID int64) {
	if bookID, ok := httpjson.PathID(w, r, "id"); ok {
		h.done(w, r, h.svc.RemoveFavorite(r.Context(), userID, bookID))
	}
}

func (h *Handler) listFavorites(w http.ResponseWriter, r *http.Request, userID int64) {
	limit, offset, ok := httpjson.Page(w, r, defaultPageSize)
	if !ok {
		return
	}
	books, total, err := h.svc.Favorites(r.Context(), userID, limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if books == nil {
		books = []libraryapi.BookSummary{}
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[libraryapi.BookSummary]{Items: books, Total: total})
}

func (h *Handler) favoritesAmong(w http.ResponseWriter, r *http.Request, userID int64) {
	var bookIDs []int64
	for _, s := range r.URL.Query()["book_id"] {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id < 1 {
			httpjson.Error(w, http.StatusBadRequest, "book_id must be the id of a book")
			return
		}
		bookIDs = append(bookIDs, id)
	}
	ids, err := h.svc.FavoritesAmong(r.Context(), userID, bookIDs)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if ids == nil {
		ids = []int64{}
	}
	httpjson.Write(w, http.StatusOK, map[string][]int64{"book_ids": ids})
}
