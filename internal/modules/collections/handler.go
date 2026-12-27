package collections

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/router"
)

const defaultPageSize = 50

// Handler exposes the collections service over HTTP.
type Handler struct {
	svc *Service
	log *slog.Logger
}

// NewHandler returns a Handler for svc. Clients only see a generic message for
// unexpected errors; the cause goes to log.
func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// Routes registers the collection endpoints on mux. They act on the collections of
// the current user; those of others answer 404:
//
//	GET    /collections?limit=50&offset=0&contains={bookId} -> 200 {items, total}
//	POST   /collections              {name, description}    -> 201 collection
//	GET    /collections/{id}?limit=50&offset=0 -> 200 {collection, books: {items, total}}
//	PUT    /collections/{id}         {name, description}    -> 200 collection
//	DELETE /collections/{id}                                -> 204
//	PUT    /collections/{id}/books/{bookId}                 -> 204; added at the end
//	DELETE /collections/{id}/books/{bookId}                 -> 204
//	PUT    /collections/{id}/order   {book_ids}             -> 204
//
// and on their favorites:
//
//	PUT    /library/books/{id}/favorite -> 204, also if it already was one
//	DELETE /library/books/{id}/favorite -> 204, also if it was not
//	GET    /me/favorites?limit=50&offset=0 -> 200 {items, total}, newest first
//	GET    /me/favorites/ids?book_id=1&book_id=2 -> 200 {book_ids}, those that are
//	       favorites; at most 200
//
// requireAuth must put the current user in the context as an auth/api.Principal.
func (h *Handler) Routes(mux router.Router, requireAuth func(http.Handler) http.Handler) {
	for pattern, serve := range map[string]func(http.ResponseWriter, *http.Request, int64){
		"GET /collections":                        h.list,
		"POST /collections":                       h.create,
		"GET /collections/{id}":                   h.get,
		"PUT /collections/{id}":                   h.update,
		"DELETE /collections/{id}":                h.delete,
		"PUT /collections/{id}/books/{bookId}":    h.addBook,
		"DELETE /collections/{id}/books/{bookId}": h.removeBook,
		"PUT /collections/{id}/order":             h.reorder,
		"PUT /library/books/{id}/favorite":        h.addFavorite,
		"DELETE /library/books/{id}/favorite":     h.removeFavorite,
		"GET /me/favorites":                       h.listFavorites,
		"GET /me/favorites/ids":                   h.favoritesAmong,
	} {
		mux.Handle(pattern, requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := authapi.PrincipalFrom(r.Context())
			if !ok {
				httpjson.Error(w, http.StatusUnauthorized, "authentication required")
				return
			}
			serve(w, r, p.UserID)
		})))
	}
}

type collectionRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type collectionResponse struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	BookCount   int64     `json:"book_count"`
	CoverURLs   []string  `json:"cover_urls,omitzero"`
	Contains    *bool     `json:"contains,omitempty"` // only in a list with ?contains=
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type detailResponse struct {
	Collection collectionResponse                    `json:"collection"`
	Books      httpjson.List[libraryapi.BookSummary] `json:"books"`
}

func toResponse(c *Collection) collectionResponse {
	return collectionResponse{
		ID:          c.ID,
		Name:        c.Name,
		Description: c.Description,
		BookCount:   c.BookCount,
		CreatedAt:   c.CreatedAt,
		UpdatedAt:   c.UpdatedAt,
	}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request, userID int64) {
	limit, offset, ok := httpjson.Page(w, r, defaultPageSize)
	if !ok {
		return
	}
	var bookID int64
	if s := r.URL.Query().Get("contains"); s != "" {
		var err error
		if bookID, err = strconv.ParseInt(s, 10, 64); err != nil || bookID < 1 {
			httpjson.Error(w, http.StatusBadRequest, "contains must be the id of a book")
			return
		}
	}
	items, total, err := h.svc.List(r.Context(), userID, bookID, limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]collectionResponse, len(items)) // never nil, so no items is [] and not null
	for i := range items {
		out[i] = toResponse(&items[i].Collection)
		out[i].CoverURLs = items[i].CoverURLs
		if bookID != 0 {
			out[i].Contains = &items[i].Contains
		}
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[collectionResponse]{Items: out, Total: total})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request, userID int64) {
	var req collectionRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	c, err := h.svc.Create(r.Context(), userID, req.Name, req.Description)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, toResponse(c))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request, userID int64) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	limit, offset, ok := httpjson.Page(w, r, defaultPageSize)
	if !ok {
		return
	}
	c, books, err := h.svc.Get(r.Context(), userID, id, limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if books == nil {
		books = []libraryapi.BookSummary{}
	}
	httpjson.Write(w, http.StatusOK, detailResponse{
		Collection: toResponse(c),
		Books:      httpjson.List[libraryapi.BookSummary]{Items: books, Total: c.BookCount},
	})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request, userID int64) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req collectionRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	c, err := h.svc.Update(r.Context(), userID, id, req.Name, req.Description)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, toResponse(c))
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request, userID int64) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	h.done(w, r, h.svc.Delete(r.Context(), userID, id))
}

func (h *Handler) addBook(w http.ResponseWriter, r *http.Request, userID int64) {
	if id, bookID, ok := bookPath(w, r); ok {
		h.done(w, r, h.svc.AddBook(r.Context(), userID, id, bookID))
	}
}

func (h *Handler) removeBook(w http.ResponseWriter, r *http.Request, userID int64) {
	if id, bookID, ok := bookPath(w, r); ok {
		h.done(w, r, h.svc.RemoveBook(r.Context(), userID, id, bookID))
	}
}

func bookPath(w http.ResponseWriter, r *http.Request) (id, bookID int64, ok bool) {
	if id, ok = httpjson.PathID(w, r, "id"); !ok {
		return 0, 0, false
	}
	bookID, ok = httpjson.PathID(w, r, "bookId")
	return id, bookID, ok
}

func (h *Handler) reorder(w http.ResponseWriter, r *http.Request, userID int64) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		BookIDs *[]int64 `json:"book_ids"` // a pointer, so that {} is not the order of no books
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.BookIDs == nil {
		httpjson.Error(w, http.StatusBadRequest, "book_ids is required")
		return
	}
	h.done(w, r, h.svc.Reorder(r.Context(), userID, id, *req.BookIDs))
}

// done answers 204, or the error if there is one.
func (h *Handler) done(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fail maps service errors to HTTP status codes. Anything unexpected is
// logged and answered with a generic 500 so internals don't leak.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if inputErr, ok := errors.AsType[*InputError](err); ok {
		httpjson.Error(w, http.StatusBadRequest, inputErr.Error())
		return
	}
	switch {
	case errors.Is(err, ErrNotFound):
		httpjson.Error(w, http.StatusNotFound, "collection not found")
	case errors.Is(err, ErrBookNotFound):
		httpjson.Error(w, http.StatusNotFound, "book not found")
	case errors.Is(err, ErrNameTaken):
		httpjson.Error(w, http.StatusConflict, "you already have a collection with this name")
	case errors.Is(err, ErrTooManyCollections):
		httpjson.Error(w, http.StatusUnprocessableEntity, "you have the maximum of "+strconv.Itoa(maxCollections)+" collections")
	case errors.Is(err, ErrTooManyBooks):
		httpjson.Error(w, http.StatusUnprocessableEntity, "the collection has the maximum of "+strconv.Itoa(maxBooks)+" books")
	default:
		h.log.ErrorContext(r.Context(), "collections request failed",
			"method", r.Method, "path", r.URL.Path, "err", err)
		httpjson.Error(w, http.StatusInternalServerError, "internal error")
	}
}
