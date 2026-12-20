// Package api is what other modules can use of the library module.
package api

import (
	"context"
	"errors"
	"time"
)

// Maximum lengths in characters of the text fields of a book and of the names of
// authors, publishers and series.
const (
	MaxNameLength         = 255
	MaxTitleLength        = 500
	MaxISBNLength         = 32
	MaxLanguageLength     = 35
	MaxDescriptionLength  = 10000
	MaxOriginalNameLength = 255
)

// Errors callers can check for with errors.Is:
//   - ErrNotFound: there is no book with the id.
//   - ErrExists: another book already has the hash or the storage key.
var (
	ErrNotFound = errors.New("library: not found")
	ErrExists   = errors.New("library: already exists")
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError struct {
	Field  string
	Reason string
}

func (e *InputError) Error() string { return e.Field + " " + e.Reason }

// BookDraft is a book to import. Its authors, publisher and series are names; an
// empty Publisher or Series means it has none.
type BookDraft struct {
	Title        string
	ISBN         string
	Description  string
	Language     string
	Format       string // epub | pdf | cbz | cbr
	StorageKey   string
	SHA256       string // lowercase hex
	SizeBytes    int64
	OriginalName string
	Authors      []string // main author first
	Publisher    string
	Series       string
	SeriesIndex  float64
	PublishedAt  *time.Time
	GenreIDs     []int64
}

// Catalog is the part of the library that creates books from files.
type Catalog interface {
	// BookIDBySHA256 returns the book whose file has this hash, if any.
	BookIDBySHA256(ctx context.Context, sum string) (id int64, found bool, err error)
	// ImportBook finds or creates the authors, publisher and series by slug
	// and creates the book with its links, all in one transaction. Names
	// without a letter or digit are skipped. It returns an *InputError for
	// invalid input, such as an unknown genre, and ErrExists for a duplicate.
	ImportBook(ctx context.Context, d BookDraft) (bookID int64, err error)
	// SetCover records the storage key of the book's cover. It returns
	// ErrNotFound if there is no such book.
	SetCover(ctx context.Context, bookID int64, coverKey string) error
}
