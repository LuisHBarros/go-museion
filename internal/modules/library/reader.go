package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/router"
	"go-museion/internal/platform/storage"
)

// What a browser may do with its copy. By default it must ask before each use. The other
// two are for what a signed link gave it: the cover of a book can be made anew; its file
// never changes.
const (
	cacheAsk   = "private, no-cache"
	cacheFile  = "private, max-age=31536000, immutable"
	cacheCover = "private, max-age=86400"
)

// ReaderRoutes registers downloads, pages and covers behind a resource-specific guard.
// Their URLs only have the id of the book, which another book can get after a delete, so
// every answer starts with cacheAsk. serveContent relaxes it where that is safe.
func (h *Handler) ReaderRoutes(mux router.Router, guard func(string, http.Handler) http.Handler) {
	for path, route := range map[string]struct {
		kind  string
		serve http.HandlerFunc
	}{
		"file":      {"file", h.file},
		"cover":     {"cover", h.cover},
		"pages":     {"page", h.pages},
		"pages/{n}": {"page", h.pages},
	} {
		mux.Handle("GET /library/books/{id}/"+path, guard(route.kind, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Cache-Control", cacheAsk)
			route.serve(w, req)
		})))
	}
}

func (h *Handler) fail(w http.ResponseWriter, req *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpjson.Error(w, 404, "not found")
		return
	case errors.Is(err, errOtherBook):
		httpjson.Error(w, 401, "invalid or expired link")
		return
	}
	h.log.ErrorContext(req.Context(), "read book", "book_id", req.PathValue("id"), "err", err)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		httpjson.Error(w, 404, "file not found")
	case errors.Is(err, storage.ErrUnknownBackend):
		httpjson.Error(w, 503, "storage unavailable")
	default:
		httpjson.Error(w, 500, "could not read book")
	}
}

var mediaTypes = map[Format]string{
	FormatEPUB: "application/epub+zip", FormatPDF: "application/pdf",
	FormatCBZ: "application/vnd.comicbook+zip", FormatCBR: "application/vnd.comicbook-rar",
}

func inlineHeaders(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Content-Disposition", "inline")
}

// serveContent sends content that tag identifies, or that nothing does if tag is empty,
// as for manual catalog entries. A signed link is for one book only, so what it gives can
// be kept as bySignedLink says. With a bearer token the browser has to ask each time, and
// the tag still saves it the download.
//
// The time of the file is left out on purpose. The next book with the id can have a file
// of the same second, and a browser that only sends the time would keep the old one.
func serveContent(w http.ResponseWriter, req *http.Request, tag, bySignedLink string, content io.ReadSeeker) {
	if tag != "" {
		w.Header().Set("ETag", `"`+tag+`"`)
		if req.URL.Query().Get("sig") != "" {
			w.Header().Set("Cache-Control", bySignedLink)
		}
	}
	http.ServeContent(w, req, "", time.Time{}, content)
}

func (h *Handler) file(w http.ResponseWriter, req *http.Request) {
	id, ok := httpjson.PathID(w, req, "id")
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour))
	f, info, err := h.svc.OpenFile(req.Context(), id)
	if err != nil {
		h.fail(w, req, err)
		return
	}
	defer func() { _ = f.Close() }()
	b := info.Book
	inlineHeaders(w, mediaTypes[b.Format])
	if req.URL.Query().Get("download") == "1" {
		name := b.OriginalName
		if name == "" {
			name = path.Base(b.StorageKey)
		}
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
		// Quote simple ASCII tokens too. Keep MIME's encoding for non-ASCII names.
		if disposition == "attachment; filename="+name {
			disposition = "attachment; filename=" + strconv.Quote(name)
		}
		w.Header().Set("Content-Disposition", disposition)
	}
	serveContent(w, req, b.SHA256, cacheFile, f)
}

func (h *Handler) cover(w http.ResponseWriter, req *http.Request) {
	id, ok := httpjson.PathID(w, req, "id")
	if !ok {
		return
	}
	width, ok := httpjson.QueryInt(req, "size", api.CoverSmallWidth)
	if !ok || (width != api.CoverSmallWidth && width != api.CoverLargeWidth) {
		httpjson.Error(w, 400, "size must be 300 or 600")
		return
	}
	f, info, err := h.svc.OpenCover(req.Context(), id, width)
	if err != nil {
		h.fail(w, req, err)
		return
	}
	defer func() { _ = f.Close() }()
	inlineHeaders(w, "image/jpeg")
	b := info.Book
	tag := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", b.CoverKey, width, b.UpdatedAt.UnixNano())))
	serveContent(w, req, hex.EncodeToString(tag[:]), cacheCover, f)
}
