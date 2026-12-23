package library

import (
	"bytes"
	"container/list"
	"context"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go-museion/internal/platform/comic"
	"go-museion/internal/platform/httpjson"
)

type pageKey struct {
	id   int64
	hash string
}

type pageIndex struct {
	key   pageKey
	pages []comic.Page
}

type pageCache struct {
	mu      sync.Mutex
	order   list.List
	entries map[pageKey]*list.Element
}

func (c *pageCache) get(key pageKey) []comic.Page {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.entries[key]; el != nil {
		c.order.MoveToFront(el)
		return el.Value.(pageIndex).pages
	}
	return nil
}

func (c *pageCache) put(key pageKey, pages []comic.Page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[pageKey]*list.Element)
	}
	if el := c.entries[key]; el != nil {
		c.order.MoveToFront(el)
		return
	}
	c.entries[key] = c.order.PushFront(pageIndex{key, pages})
	if c.order.Len() > 64 {
		last := c.order.Back()
		delete(c.entries, last.Value.(pageIndex).key)
		c.order.Remove(last)
	}
}

func (h *Handler) pages(w http.ResponseWriter, req *http.Request) {
	id, ok := httpjson.PathID(w, req, "id")
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), time.Minute)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	b, err := h.svc.readerBook(ctx, id)
	if err != nil {
		h.fail(w, req, err)
		return
	}
	if b.Format != FormatCBZ && b.Format != FormatCBR {
		httpjson.Error(w, 400, "not a comic")
		return
	}
	release, err := h.comics.Acquire(ctx)
	if err != nil {
		w.Header().Set("Retry-After", "5")
		httpjson.Error(w, 503, "the server is busy, try again later")
		return
	}
	defer release()
	f, info, err := h.svc.open(ctx, b, b.StorageBackend, b.StorageKey)
	if err != nil {
		h.fail(w, req, err)
		return
	}
	defer func() { _ = f.Close() }()
	src := comic.ReaderAt(f)
	key := pageKey{id, b.SHA256}
	pages := h.indexes.get(key)
	if pages == nil {
		pages, err = comic.Index(ctx, src, info.Size, string(b.Format))
		if err != nil {
			httpjson.Error(w, 422, "invalid or oversized comic")
			return
		}
		if key.hash != "" {
			h.indexes.put(key, pages)
		}
	}
	if req.PathValue("n") == "" {
		httpjson.Write(w, 200, struct {
			Count int          `json:"count"`
			Pages []comic.Page `json:"pages"`
		}{len(pages), pages})
		return
	}
	servePage(w, req.WithContext(ctx), src, info, pages)
}

func servePage(w http.ResponseWriter, req *http.Request, src io.ReaderAt, info FileInfo, pages []comic.Page) {
	n, err := strconv.Atoi(req.PathValue("n"))
	if err != nil || n < 0 || n >= len(pages) {
		httpjson.Error(w, 404, "page not found")
		return
	}
	rc, err := comic.Open(req.Context(), src, info.Size, string(info.Book.Format), pages[n])
	if err != nil {
		httpjson.Error(w, 422, "invalid comic page")
		return
	}
	defer func() { _ = rc.Close() }()
	data, err := comic.ReadPage(rc)
	if err != nil {
		httpjson.Error(w, 422, "invalid or oversized page")
		return
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		inlineHeaders(w, contentType)
	default:
		httpjson.Error(w, 422, "invalid page image")
		return
	}
	tag := info.Book.SHA256
	if tag != "" {
		tag += "-" + strconv.Itoa(n)
	}
	serveContent(w, req, tag, cacheFile, bytes.NewReader(data))
}
