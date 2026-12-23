package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strconv"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/storage"
)

// How long a browser may use what a signed link gave it without asking again. The
// cover of a book can be made anew; its file never changes.
const (
	cacheFile  = "private, max-age=31536000, immutable"
	cacheCover = "private, max-age=86400"
)

// ReaderRoutes registers downloads, pages and covers behind a resource-specific guard.
func (h *Handler) ReaderRoutes(mux *http.ServeMux, guard func(string, http.Handler) http.Handler) {
	mux.Handle("GET /library/books/{id}/file", guard("file", http.HandlerFunc(h.file)))
	mux.Handle("GET /library/books/{id}/cover", guard("cover", http.HandlerFunc(h.cover)))
	mux.Handle("GET /library/books/{id}/pages", guard("page", http.HandlerFunc(h.pages)))
	mux.Handle("GET /library/books/{id}/pages/{n}", guard("page", http.HandlerFunc(h.pages)))
}

func (h *Handler) fail(w http.ResponseWriter, req *http.Request, err error) {
	if errors.Is(err, ErrNotFound) {
		httpjson.Error(w, 404, "not found")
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

// cacheHeaders sets the caching headers of content that tag identifies, or that
// nothing does if tag is empty, as for manual catalog entries. A signed link is for one
// book only, so its content can be kept as bySignedLink says. With a bearer token the
// URL only has the id, which another book can get after a delete: the browser then has
// to ask each time, and the tag still saves it the download.
func cacheHeaders(w http.ResponseWriter, req *http.Request, tag, bySignedLink string) {
	policy := "private, no-cache"
	if tag != "" {
		w.Header().Set("ETag", `"`+tag+`"`)
		if req.URL.Query().Get("sig") != "" {
			policy = bySignedLink
		}
	}
	w.Header().Set("Cache-Control", policy)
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
	cacheHeaders(w, req, b.SHA256, cacheFile)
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
	http.ServeContent(w, req, "", info.ModTime, f)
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
	cacheHeaders(w, req, hex.EncodeToString(tag[:]), cacheCover)
	http.ServeContent(w, req, "", info.ModTime, f)
}
