package comic

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/nwaples/rardecode/v2"
)

// ErrLimit identifies an archive or page exceeding the reader limits.
var ErrLimit = errors.New("comic exceeds reader limits")

// MaxPageSize is the most bytes that one page can have.
const MaxPageSize = 50 << 20

const (
	maxPages     = 5000
	maxDirectory = 2 << 20
)

// Page records the public reading index and the original archive position.
// Dimensions remain zero when indexing would require decoding a page.
type Page struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	position  int
	directory directory
}

// ReaderAt adapts seekable stores such as S3, preserving native random access.
func ReaderAt(r io.ReadSeeker) io.ReaderAt {
	if ra, ok := r.(io.ReaderAt); ok {
		return ra
	}
	return &seekReader{r: r}
}

type seekReader struct {
	mu sync.Mutex
	r  io.ReadSeeker
}

func (s *seekReader) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(s.r, p)
}

// Index lists visible images without opening each image.
func Index(ctx context.Context, r io.ReaderAt, size int64, format string) ([]Page, error) {
	var pages []Page
	var err error
	switch format {
	case "cbz":
		pages, err = indexZip(ctx, r, size)
	case "cbr":
		pages, err = indexRAR(ctx, r, size)
	default:
		return nil, errors.New("not a comic")
	}
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(pages, func(a, b Page) int { return ComparePages(a.Name, b.Name) })
	for i := range pages {
		pages[i].Index = i
	}
	return pages, nil
}

// Cache only the reads made by zip.NewReader, never the open storage handle.
// Replaying these reads avoids fetching the directory again on every S3 page.
type (
	directory map[int64][]byte
	zipSource struct {
		io.ReaderAt
		blocks    directory
		recording bool
		remaining int
		cancelled func() error
	}
)

func (s *zipSource) ReadAt(p []byte, off int64) (int, error) {
	if err := s.cancelled(); err != nil {
		return 0, err
	}
	if !s.recording {
		if block := s.blocks[off]; len(block) >= len(p) {
			return copy(p, block), nil
		}
		return s.ReaderAt.ReadAt(p, off)
	}
	n, err := s.ReaderAt.ReadAt(p, off)
	s.remaining -= n
	if s.remaining < 0 || (n >= 40 && bytes.HasPrefix(p[:n], []byte("PK\x06\x06")) && binary.LittleEndian.Uint64(p[32:]) > maxDirectory/46) {
		return 0, ErrLimit
	}
	s.blocks[off] = bytes.Clone(p[:n])
	return n, err
}

func indexZip(ctx context.Context, r io.ReaderAt, size int64) ([]Page, error) {
	blocks := make(directory)
	src := &zipSource{r, blocks, true, maxDirectory, ctx.Err}
	z, err := zip.NewReader(src, size)
	if err != nil {
		return nil, err
	}
	pages := make([]Page, 0) // never nil: callers take nil for not indexed
	for pos, f := range z.File {
		if !IsImage(f.Name) || f.FileInfo().IsDir() {
			continue
		}
		if len(pages) >= maxPages || f.UncompressedSize64 > MaxPageSize {
			return nil, ErrLimit
		}
		pages = append(pages, Page{Name: CleanName(f.Name), position: pos, directory: blocks})
	}
	return pages, nil
}

// Open returns one page from the same object used for Index.
func Open(ctx context.Context, r io.ReaderAt, size int64, format string, page Page) (io.ReadCloser, error) {
	if format == "cbr" {
		return openRARPage(ctx, r, size, page)
	}
	if format != "cbz" {
		return nil, errors.New("not a comic")
	}
	src := &zipSource{ReaderAt: r, blocks: page.directory, cancelled: ctx.Err}
	z, err := zip.NewReader(src, size)
	if err != nil {
		return nil, err
	}
	if page.position >= len(z.File) || CleanName(z.File[page.position].Name) != page.Name {
		return nil, zip.ErrFormat
	}
	return z.File[page.position].Open()
}

// ReadPage buffers at most one page before HTTP headers are committed.
// Never rely on uncompressed sizes from archive headers.
func ReadPage(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	n, err := io.CopyN(&buf, r, MaxPageSize+1)
	if n > MaxPageSize {
		return nil, ErrLimit
	}
	if !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf.Bytes(), nil
}

// A malformed RAR header can panic in the decoder.
func recoverRAR(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("invalid RAR: %v", p)
	}
}

type rarSource struct {
	io.Reader
	cancelled func() error
}

func (s rarSource) Read(p []byte) (n int, err error) {
	defer recoverRAR(&err)
	if err = s.cancelled(); err != nil {
		return 0, err
	}
	return s.Reader.Read(p)
}

func newRAR(ctx context.Context, r io.ReaderAt, size int64) (*rardecode.Reader, error) {
	return rardecode.NewReader(rarSource{io.NewSectionReader(r, 0, size), ctx.Err}, rardecode.MaxDictionarySize(32<<20))
}

func indexRAR(ctx context.Context, r io.ReaderAt, size int64) (pages []Page, err error) {
	defer recoverRAR(&err)
	rr, err := newRAR(ctx, r, size)
	if err != nil {
		return nil, err
	}
	pages = []Page{}
	remaining := maxDirectory
	for pos := 0; ; pos++ {
		f, err := rr.Next()
		if errors.Is(err, io.EOF) {
			return pages, nil
		}
		if err != nil {
			return nil, err
		}
		if f.IsDir || !IsImage(f.Name) {
			continue
		}
		remaining -= len(f.Name)
		if len(pages) >= maxPages || remaining < 0 || f.UnPackedSize > MaxPageSize {
			return nil, ErrLimit
		}
		pages = append(pages, Page{Name: CleanName(f.Name), position: pos})
	}
}

func openRARPage(ctx context.Context, r io.ReaderAt, size int64, page Page) (rc io.ReadCloser, err error) {
	defer recoverRAR(&err)
	rr, err := newRAR(ctx, r, size)
	if err != nil {
		return nil, err
	}
	for range page.position {
		if _, err := rr.Next(); err != nil {
			return nil, err
		}
	}
	f, err := rr.Next()
	if err != nil {
		return nil, err
	}
	if CleanName(f.Name) != page.Name {
		return nil, errors.New("RAR entry changed")
	}
	return io.NopCloser(rarSource{rr, ctx.Err}), nil
}
