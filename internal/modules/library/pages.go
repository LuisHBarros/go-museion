package library

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"go-museion/internal/platform/comic"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/limit"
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

// refusal is why a comic cannot be served, with the status that says so.
type refusal struct {
	status  int
	message string
}

func (r *refusal) Error() string { return r.message }

// comicRead is what a request wants of a comic: its index, or one page.
type comicRead struct {
	pages       []comic.Page
	data        []byte // nil for the index
	contentType string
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
	n := req.PathValue("n")
	var memory *limit.Lease
	if n != "" {
		// Taken before a slot, so that a request that waits for memory holds none. The
		// size of the page is not known yet.
		memory, err = h.pageMemory.Take(ctx, comic.MaxPageSize)
		if err != nil {
			h.failComic(w, req, limit.ErrBusy)
			return
		}
		defer memory.Release()
	}
	read, err := h.readComic(ctx, b, n)
	if err != nil {
		h.failComic(w, req, err)
		return
	}
	if memory == nil {
		httpjson.Write(w, 200, struct {
			Count int          `json:"count"`
			Pages []comic.Page `json:"pages"`
		}{len(read.pages), read.pages})
		return
	}
	// The slot is free again. The page stays in memory until the client has it, so
	// keep its size.
	memory.Shrink(int64(len(read.data)))
	inlineHeaders(w, read.contentType)
	tag := b.SHA256
	if tag != "" {
		tag += "-" + n
	}
	serveContent(w, req.WithContext(ctx), tag, cacheFile, bytes.NewReader(read.data))
}

// readComic reads the index of the comic and, unless n is empty, its page n. It takes
// one of the slots and gives it back before it returns, so that a slow client holds
// none.
func (h *Handler) readComic(ctx context.Context, b *Book, n string) (comicRead, error) {
	release, err := h.comics.Acquire(ctx)
	if err != nil {
		return comicRead{}, limit.ErrBusy
	}
	defer release()
	f, info, err := h.svc.open(ctx, b, b.StorageBackend, b.StorageKey)
	if err != nil {
		return comicRead{}, err
	}
	defer func() { _ = f.Close() }()
	src := comic.ReaderAt(f)
	key := pageKey{b.ID, b.SHA256}
	pages := h.indexes.get(key)
	if pages == nil {
		pages, err = comic.Index(ctx, src, info.Size, string(b.Format))
		if err != nil {
			return comicRead{}, &refusal{422, "invalid or oversized comic"}
		}
		if key.hash != "" {
			h.indexes.put(key, pages)
		}
	}
	if n == "" {
		return comicRead{pages: pages}, nil
	}
	return readPage(ctx, src, info, pages, n)
}

func readPage(ctx context.Context, src io.ReaderAt, info FileInfo, pages []comic.Page, page string) (comicRead, error) {
	n, err := strconv.Atoi(page)
	if err != nil || n < 0 || n >= len(pages) {
		return comicRead{}, &refusal{404, "page not found"}
	}
	rc, err := comic.Open(ctx, src, info.Size, string(info.Book.Format), pages[n])
	if err != nil {
		return comicRead{}, &refusal{422, "invalid comic page"}
	}
	defer func() { _ = rc.Close() }()
	data, err := comic.ReadPage(rc)
	if err != nil {
		return comicRead{}, &refusal{422, "invalid or oversized page"}
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		return comicRead{}, &refusal{422, "invalid page image"}
	}
	// A copy without the spare room of the buffer, which the budget would not count.
	return comicRead{data: bytes.Clone(data), contentType: contentType}, nil
}

func (h *Handler) failComic(w http.ResponseWriter, req *http.Request, err error) {
	if errors.Is(err, limit.ErrBusy) {
		w.Header().Set("Retry-After", "5")
		httpjson.Error(w, 503, "the server is busy, try again later")
		return
	}
	if refused, ok := errors.AsType[*refusal](err); ok {
		httpjson.Error(w, refused.status, refused.Error())
		return
	}
	h.fail(w, req, err)
}
