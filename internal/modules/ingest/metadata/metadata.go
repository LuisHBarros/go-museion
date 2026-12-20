// Package metadata reads the title, authors, cover and so on out of book files.
package metadata

import (
	"context"
	"io"
	"time"
)

const (
	maxXMLBytes       = 1 << 20  // of one XML document, uncompressed
	maxCoverBytes     = 10 << 20 // of one cover image, uncompressed
	maxArchiveEntries = 10000    // looked at in one archive
)

// MaxAuthors is how many authors a Parser returns at most. A small file can name
// hundreds of thousands.
const MaxAuthors = 50

// Metadata is what a file says about itself. Fields the file does not have are
// empty. The values are trimmed but not validated: they can be of any length.
type Metadata struct {
	Title       string
	Description string // plain text
	Language    string
	ISBN        string // only digits and a final X
	Authors     []string
	Publisher   string
	Series      string
	SeriesIndex float64
	PublishedAt *time.Time
	Cover       []byte // an encoded image of any format; nil if none was found
}

// Parser reads the metadata of one file format. It fails only if the file itself
// cannot be read; broken optional fields are left empty. The files come from
// users, so a Parser must bound the memory it uses and must not panic.
type Parser interface {
	Parse(ctx context.Context, r io.ReaderAt, size int64) (*Metadata, error)
}
