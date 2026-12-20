package library

import (
	"errors"
	"strings"
	"time"

	"go-museion/internal/platform/slug"
)

type Format string

const (
	FormatEPUB Format = "epub"
	FormatPDF  Format = "pdf"
	FormatCBZ  Format = "cbz"
	FormatCBR  Format = "cbr"
)

type Book struct {
	ID          int64
	Title       string
	SortTitle   string
	Slug        string
	ISBN        string
	Description string
	Language    string
	Format      Format
	StorageKey  string
	SeriesID    *int64
	SeriesIndex float64
	PublisherID *int64
	AuthorIDs   []int64
	GenreIDs    []int64
	PublishedAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var ErrEmptyTitle = errors.New("book: title is required")

func NewBook(title string, format Format, storageKey string) (*Book, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ErrEmptyTitle
	}
	now := time.Now().UTC()
	return &Book{
		Title:      title,
		SortTitle:  SortTitle(title),
		Slug:       slug.ToSlug(title, false),
		Format:     format,
		StorageKey: storageKey,
		CreatedAt:  now,
		UpdatedAt:  now,
	}, nil
}

func (b *Book) InSeries() bool { return b.SeriesID != nil }

func SortTitle(t string) string {
	lower := strings.ToLower(t)
	for _, p := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(lower, p) {
			return t[len(p):]
		}
	}
	return t
}
