package metadata

import (
	"context"
	"fmt"
	"io"
	"time"

	"go-museion/internal/platform/comic"

	"github.com/nwaples/rardecode/v2"
)

const (
	// maxRARDictionary is the memory that decompressing may use. It is the default
	// of WinRAR; files that need more are not read.
	maxRARDictionary = 32 << 20
	// maxRARTime is for solid archives, which must be decompressed from the start
	// to reach any file, and can expand to far more than their size.
	maxRARTime = time.Minute
)

// CBR reads a comic in a RAR archive: its ComicInfo.xml and its first page.
type CBR struct{}

// Parse implements Parser. It returns what it has found if it gets to a part of
// the archive that it cannot read.
func (CBR) Parse(ctx context.Context, r io.ReaderAt, size int64) (*Metadata, error) {
	limited, cancel := context.WithTimeout(ctx, maxRARTime)
	defer cancel()
	src := &archiveSource{cancelled: limited.Err, r: r}

	rr, err := openRAR(io.NewSectionReader(src, 0, size))
	if err != nil {
		return nil, fmt.Errorf("opening rar: %w", err)
	}
	var archive rarComic
	_ = archive.read(rr) // what was read before the error is still good
	if err := src.failure(ctx); err != nil {
		return nil, err
	}
	m := parseComicInfo(archive.info)
	m.Cover = archive.cover
	return m, nil
}

func openRAR(r io.Reader) (rr *rardecode.Reader, err error) {
	defer recoverRAR(&err)
	return rardecode.NewReader(r, rardecode.MaxDictionarySize(maxRARDictionary))
}

// recoverRAR turns a panic of rardecode into an error. It panics, for example, if
// a header has a negative size.
func recoverRAR(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("rardecode panicked: %v", p)
	}
}

// rarComic collects the parts of a comic in one pass over the archive. It keeps
// the best ComicInfo.xml and the best image so far, so its memory is bounded.
type rarComic struct {
	info      []byte
	infoDepth int
	cover     []byte
	coverName string
}

func (c *rarComic) read(rr *rardecode.Reader) (err error) {
	defer recoverRAR(&err)
	for range maxArchiveEntries {
		header, err := rr.Next()
		if err != nil {
			return err
		}
		if !header.IsDir {
			c.visit(comic.CleanName(header.Name), header.UnPackedSize, rr)
		}
	}
	return nil
}

// visit reads the file if it is better than the one there is. One that cannot be
// read, such as an encrypted one, is ignored. size is what its header claims.
func (c *rarComic) visit(name string, size int64, r io.Reader) {
	switch {
	case comic.IsImage(name) && size <= maxCoverBytes && (c.cover == nil || comic.ComparePages(name, c.coverName) < 0):
		if data, err := readCover(r); err == nil {
			c.cover, c.coverName = data, name
		}
	case isComicInfo(name) && (c.info == nil || comicDepth(name) < c.infoDepth):
		if data := readXML(r); len(data) > 0 {
			c.info, c.infoDepth = data, comicDepth(name)
		}
	}
}
