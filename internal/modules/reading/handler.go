package reading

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

const defaultPageSize = 20

// Handler exposes the reading service over HTTP.
type Handler struct {
	svc *Service
	log *slog.Logger
}

// NewHandler returns a Handler for svc. Clients only see a generic message for
// unexpected errors; the cause goes to log.
func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// Routes registers the reading endpoints on mux. They act on the progress and the
// bookmarks of the current user; the bookmarks of others answer 404:
//
//	PUT    /library/books/{id}/progress {locator, percent, finished} -> 204; 429
//	       above 2 saves a second
//	GET    /library/books/{id}/progress -> 200 progress
//	DELETE /library/books/{id}/progress -> 204
//	GET    /me/reading?status=in_progress&limit=20&offset=0 -> 200 {items, total}
//	GET    /library/books/{id}/bookmarks?limit=100&offset=0 -> 200 {items, total}
//	POST   /library/books/{id}/bookmarks {locator, percent, note} -> 201 bookmark;
//	       422 at the limit
//	PUT    /library/books/{id}/bookmarks/{bookmarkId} {note} -> 200 bookmark
//	DELETE /library/books/{id}/bookmarks/{bookmarkId} -> 204
//
// requireAuth must put the current user in the context as an auth/api.Principal.
func (h *Handler) Routes(mux router.Router, requireAuth func(http.Handler) http.Handler) {
	for pattern, serve := range map[string]func(http.ResponseWriter, *http.Request, int64){
		"PUT /library/books/{id}/progress":                  h.save,
		"GET /library/books/{id}/progress":                  h.get,
		"DELETE /library/books/{id}/progress":               h.delete,
		"GET /me/reading":                                   h.list,
		"GET /library/books/{id}/bookmarks":                 h.listBookmarks,
		"POST /library/books/{id}/bookmarks":                h.addBookmark,
		"PUT /library/books/{id}/bookmarks/{bookmarkId}":    h.setNote,
		"DELETE /library/books/{id}/bookmarks/{bookmarkId}": h.deleteBookmark,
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

type saveRequest struct {
	Locator string `json:"locator"`
	// A pointer, so that leaving it out is an error and not a jump to the start.
	Percent  *float64 `json:"percent"`
	Finished bool     `json:"finished"`
}

type progressResponse struct {
	BookID    int64     `json:"book_id"`
	Locator   string    `json:"locator"`
	Percent   float64   `json:"percent"`
	Finished  bool      `json:"finished"`
	UpdatedAt time.Time `json:"updated_at"`
}

type itemResponse struct {
	progressResponse
	Book libraryapi.BookSummary `json:"book"`
}

func toResponse(p *Progress) progressResponse {
	return progressResponse{
		BookID:    p.BookID,
		Locator:   p.Locator,
		Percent:   p.Percent,
		Finished:  p.Finished,
		UpdatedAt: p.UpdatedAt,
	}
}

func (h *Handler) save(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req saveRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Percent == nil {
		httpjson.Error(w, http.StatusBadRequest, "percent is required")
		return
	}
	if err := h.svc.Save(r.Context(), userID, bookID, req.Locator, *req.Percent, req.Finished); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	p, err := h.svc.Get(r.Context(), userID, bookID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, toResponse(p))
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request, userID int64) {
	bookID, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), userID, bookID); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request, userID int64) {
	var finished bool
	switch r.URL.Query().Get("status") {
	case "", "in_progress":
	case "finished":
		finished = true
	default:
		httpjson.Error(w, http.StatusBadRequest, "status must be in_progress or finished")
		return
	}
	limit, offset, ok := httpjson.Page(w, r, defaultPageSize)
	if !ok {
		return
	}
	items, total, err := h.svc.List(r.Context(), userID, finished, limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]itemResponse, len(items)) // never nil, so no items is [] and not null
	for i := range items {
		out[i] = itemResponse{progressResponse: toResponse(&items[i].Progress), Book: items[i].Book}
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[itemResponse]{Items: out, Total: total})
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
		httpjson.Error(w, http.StatusNotFound, "no progress in this book")
	case errors.Is(err, ErrBookmarkNotFound):
		httpjson.Error(w, http.StatusNotFound, "bookmark not found")
	case errors.Is(err, ErrTooManyBookmarks):
		httpjson.Error(w, http.StatusUnprocessableEntity, "you have the maximum of "+strconv.Itoa(maxBookmarks)+" bookmarks in this book")
	case errors.Is(err, ErrBookNotFound):
		httpjson.Error(w, http.StatusNotFound, "book not found")
	case errors.Is(err, ErrTooManySaves):
		w.Header().Set("Retry-After", "1") // saveWindow
		httpjson.Error(w, http.StatusTooManyRequests, "too many saves, try again later")
	default:
		h.log.ErrorContext(r.Context(), "reading request failed",
			"method", r.Method, "path", r.URL.Path, "err", err)
		httpjson.Error(w, http.StatusInternalServerError, "internal error")
	}
}
