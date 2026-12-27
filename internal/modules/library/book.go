// Package library holds the catalog types: books and their authors, series,
// genres and publishers.
package library

import (
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

// Format is the file format of a book.
type Format string

// The known formats. FormatCBZ and FormatCBR are comic book archives, packed
// with ZIP and RAR respectively.
const (
	FormatEPUB Format = "epub"
	FormatPDF  Format = "pdf"
	FormatCBZ  Format = "cbz"
	FormatCBR  Format = "cbr"
)

// Valid reports whether f is one of the known formats. The match is exact, so
// "EPUB" is not valid.
func (f Format) Valid() bool {
	switch f {
	case FormatEPUB, FormatPDF, FormatCBZ, FormatCBR:
		return true
	default:
		return false
	}
}

// Book is one book file in the library and its metadata. UID is random and never
// changes nor returns, while SQLite gives the ID of a deleted book to the next one:
// what must not outlive the book names its UID. SortTitle is the title
// to order by, without a leading article. A nil SeriesID, PublisherID or
// PublishedAt means the book has none or it is not known. SeriesIndex is the
// position in the series, with fractions for entries such as 1.5, and only has a
// meaning when SeriesID is set.
//
// SHA256, SizeBytes and OriginalName describe the file the book was imported from:
// its hash in lowercase hex, size and original file name. They are empty for other
// books. CoverKey is the storage key of the cover, or empty. StorageBackend and
// CoverBackend name the storage backend that holds the file and the cover, one of
// the api.Backend constants.
type Book struct {
	ID           int64
	UID          string
	Title        string
	SortTitle    string
	Slug         string
	ISBN         string
	Description  string
	Language     string
	Format       Format
	StorageKey   string
	SeriesID     *int64
	SeriesIndex  float64
	PublisherID  *int64
	AuthorIDs    []int64
	Authors      []string
	GenreIDs     []int64
	PublishedAt  *time.Time
	SHA256       string
	SizeBytes    int64
	OriginalName string
	CoverKey     string
	CreatedAt    time.Time
	UpdatedAt    time.Time

	StorageBackend string
	CoverBackend   string
}

// ErrEmptyTitle is returned by NewBook when the title is empty or only spaces.
var ErrEmptyTitle = errors.New("book: title is required")

// NewBook returns a book with a new UID, its title trimmed, SortTitle and Slug derived
// from it, both timestamps set to now in UTC and both backends local. It returns
// ErrEmptyTitle for a blank title; format and storageKey are not checked.
func NewBook(title string, format Format, storageKey string) (*Book, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ErrEmptyTitle
	}
	now := db.Now()
	return &Book{
		UID:        rand.Text(),
		Title:      title,
		SortTitle:  SortTitle(title),
		Slug:       slug.ToSlug(title, false),
		Format:     format,
		StorageKey: storageKey,
		CreatedAt:  now,
		UpdatedAt:  now,

		StorageBackend: api.BackendLocal,
		CoverBackend:   api.BackendLocal,
	}, nil
}

// InSeries reports whether the book belongs to a series.
func (b *Book) InSeries() bool { return b.SeriesID != nil }

// SortTitle drops one leading English article ("The", "A" or "An", in any case)
// from t, so "The Hobbit" sorts under H. Other titles are returned unchanged.
func SortTitle(t string) string {
	lower := strings.ToLower(t)
	for _, p := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(lower, p) {
			return t[len(p):]
		}
	}
	return t
}
