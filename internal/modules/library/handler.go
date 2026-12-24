package library

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/httpserver"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/router"
)

const defaultPageSize = 50

// A comic page can take comic.MaxPageSize until it is sent. maxComics are read at once,
// and the memory of those read and sent is a server option. The wait is below the
// server's write timeout, or the client would never get the answer.
const (
	maxComics = 4
	comicWait = 5 * time.Second
)

// Does not compile if the client could no longer get the answer.
const _ = uint64(httpserver.WriteTimeout - comicWait - time.Second)

// Handler exposes the library service over HTTP.
type Handler struct {
	indexes    pageCache
	comics     *limit.Limiter // pages and indexes being read, for the whole server
	pageMemory *limit.Budget  // bytes of pages being read or sent, for the whole server
	svc        *Service
	log        *slog.Logger
}

// NewHandler returns a Handler for svc. Clients only see a generic message for
// unexpected errors; the cause goes to log. opts gives the memory for comic pages; nil
// means its default.
func NewHandler(svc *Service, log *slog.Logger, opts settingsapi.Options) *Handler {
	memory := func() int64 { return settingsapi.DefaultComicMemoryMB << 20 }
	if opts != nil {
		memory = func() int64 { return opts.Current().ComicMemoryBytes }
	}
	return &Handler{
		svc: svc, log: log,
		comics:     limit.New(maxComics, comicWait),
		pageMemory: limit.NewBudget(memory, comicWait),
	}
}

// Guard wraps a handler to decide which requests reach it.
type Guard = func(http.Handler) http.Handler

// Routes registers the library endpoints on mux. The same five exist for authors,
// genres, publishers, series and books:
//
//	GET    /library/books?limit=50&offset=0 -> 200 {items, total}
//	GET    /library/books/{id}              -> 200 book
//	POST   /library/books       {title,...} -> 201 book
//	PUT    /library/books/{id}  {title,...} -> 200 book; omitted fields are cleared,
//	                                           except the format and storage_key of a
//	                                           book, which cannot change
//	DELETE /library/books/{id}              -> 204; the file and covers of a book go too,
//	                                           unless it is a manual entry
//
// canRead guards the GET routes and canWrite the others. They are parameters
// because modules do not import each other.
func (h *Handler) Routes(mux router.Router, canRead, canWrite Guard) {
	register(mux, canRead, canWrite, resource[Author, AuthorInput, authorResponse]{
		"authors", "author", h.svc.Authors, toAuthorResponse, h.log,
	})
	register(mux, canRead, canWrite, resource[Genre, GenreInput, genreResponse]{
		"genres", "genre", h.svc.Genres, toGenreResponse, h.log,
	})
	register(mux, canRead, canWrite, resource[Publisher, PublisherInput, publisherResponse]{
		"publishers", "publisher", h.svc.Publishers, toPublisherResponse, h.log,
	})
	register(mux, canRead, canWrite, resource[Series, SeriesInput, seriesResponse]{
		"series", "series", h.svc.Series, toSeriesResponse, h.log,
	})
	register(mux, canRead, canWrite, resource[Book, BookInput, bookResponse]{
		"books", "book", h.svc.Books, toBookResponse, h.log,
	})
}

func register[T, In, Out any](mux router.Router, canRead, canWrite Guard, res resource[T, In, Out]) {
	path := "/library/" + res.path
	mux.Handle("GET "+path, canRead(http.HandlerFunc(res.list)))
	mux.Handle("GET "+path+"/{id}", canRead(http.HandlerFunc(res.get)))
	mux.Handle("POST "+path, canWrite(http.HandlerFunc(res.create)))
	mux.Handle("PUT "+path+"/{id}", canWrite(http.HandlerFunc(res.update)))
	mux.Handle("DELETE "+path+"/{id}", canWrite(http.HandlerFunc(res.delete)))
}

// resource holds the endpoints of one Catalog. Out is the JSON form of T.
type resource[T, In, Out any] struct {
	path    string
	name    string // singular, for error messages
	catalog *Catalog[T, In]
	respond func(context.Context, *T) Out
	log     *slog.Logger
}

func (res resource[T, In, Out]) list(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := httpjson.Page(w, r, defaultPageSize)
	if !ok {
		return
	}
	var filter bookFilter
	if res.catalog.table.name == "books" {
		parsed, err := parseFilter(r.URL.RawQuery, res.catalog.dialect)
		if err != nil {
			res.fail(w, r, err)
			return
		}
		filter = parsed
	}
	items, total, err := res.catalog.list(r.Context(), limit, offset, filter)
	if err != nil {
		res.fail(w, r, err)
		return
	}
	out := make([]Out, len(items)) // never nil, so no items is [] and not null
	for i, item := range items {
		out[i] = res.respond(r.Context(), item)
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[Out]{Items: out, Total: total})
}

func (res resource[T, In, Out]) get(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	item, err := res.catalog.Get(r.Context(), id)
	if err != nil {
		res.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, res.respond(r.Context(), item))
}

func (res resource[T, In, Out]) create(w http.ResponseWriter, r *http.Request) {
	var in In
	if !httpjson.Decode(w, r, &in) {
		return
	}
	item, err := res.catalog.Create(r.Context(), in)
	if err != nil {
		res.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, res.respond(r.Context(), item))
}

func (res resource[T, In, Out]) update(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var in In
	if !httpjson.Decode(w, r, &in) {
		return
	}
	item, err := res.catalog.Update(r.Context(), id, in)
	if err != nil {
		res.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, res.respond(r.Context(), item))
}

func (res resource[T, In, Out]) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	if err := res.catalog.Delete(r.Context(), id); err != nil {
		res.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fail maps service errors to HTTP status codes. Anything unexpected is
// logged and answered with a generic 500 so internals don't leak.
func (res resource[T, In, Out]) fail(w http.ResponseWriter, r *http.Request, err error) {
	if inputErr, ok := errors.AsType[*InputError](err); ok {
		httpjson.Error(w, http.StatusBadRequest, inputErr.Error())
		return
	}
	switch {
	case errors.Is(err, limit.ErrBusy):
		w.Header().Set("Retry-After", "5")
		httpjson.Error(w, http.StatusServiceUnavailable, "the server is busy, try again later")
	case errors.Is(err, ErrNotFound):
		httpjson.Error(w, http.StatusNotFound, res.name+" not found")
	case errors.Is(err, ErrExists):
		httpjson.Error(w, http.StatusConflict, res.name+" already exists")
	case errors.Is(err, ErrInUse):
		httpjson.Error(w, http.StatusConflict, res.name+" is still used by a book")
	case errors.Is(err, ErrUnknownReference):
		httpjson.Error(w, http.StatusBadRequest, "unknown author, genre, series or publisher")
	case errors.Is(err, ErrEmptyTitle):
		httpjson.Error(w, http.StatusBadRequest, "title is required")
	case errors.Is(err, ErrEmptyNameOnAuthor), errors.Is(err, ErrEmptyGenreName),
		errors.Is(err, ErrEmptyPublisherName), errors.Is(err, ErrEmptySeriesName):
		httpjson.Error(w, http.StatusBadRequest, "name is required")
	default:
		res.log.ErrorContext(r.Context(), "library request failed",
			"method", r.Method, "path", r.URL.Path, "err", err)
		httpjson.Error(w, http.StatusInternalServerError, "internal error")
	}
}
