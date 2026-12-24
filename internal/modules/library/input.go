package library

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

// Maximum lengths in characters. The VARCHAR columns of the MySQL schema use the
// same numbers.
const (
	maxNameLength         = api.MaxNameLength
	maxTitleLength        = api.MaxTitleLength
	maxKeyLength          = 512 // image, logo and storage_key
	maxISBNLength         = api.MaxISBNLength
	maxLanguageLength     = api.MaxLanguageLength
	maxDescriptionLength  = api.MaxDescriptionLength
	maxOriginalNameLength = api.MaxOriginalNameLength
	maxSHA256Length       = 64
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError = api.InputError

// AuthorInput is what a client can set on an author. Nationality is a two-letter
// country code in any case, or empty.
type AuthorInput struct {
	Name        string `json:"name"`
	Image       string `json:"image"`
	Nationality string `json:"nationality"`
}

// GenreInput is what a client can set on a genre.
type GenreInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// PublisherInput is what a client can set on a publisher.
type PublisherInput struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
}

// SeriesInput is what a client can set on a series.
type SeriesInput struct {
	Name string `json:"name"`
}

// BookInput is what a client can set on a book. PublishedAt is a date such as
// "1937-09-21", or empty. SeriesIndex is ignored without a SeriesID. Format and
// StorageKey are set once, when the book is created.
type BookInput struct {
	Title       string  `json:"title"`
	ISBN        string  `json:"isbn"`
	Description string  `json:"description"`
	Language    string  `json:"language"`
	Format      Format  `json:"format"`
	StorageKey  string  `json:"storage_key"`
	SeriesID    *int64  `json:"series_id"`
	SeriesIndex float64 `json:"series_index"`
	PublisherID *int64  `json:"publisher_id"`
	AuthorIDs   []int64 `json:"author_ids"`
	GenreIDs    []int64 `json:"genre_ids"`
	PublishedAt string  `json:"published_at"`
}

func buildAuthor(in AuthorInput) (*Author, error) {
	a, err := NewAuthor(strings.TrimSpace(in.Name), strings.TrimSpace(in.Image))
	if err != nil {
		return nil, err
	}
	a.Nationality = strings.ToUpper(strings.TrimSpace(in.Nationality))
	if a.Nationality != "" && !isCountryCode(a.Nationality) {
		return nil, &InputError{Field: "nationality", Reason: "must be a two-letter country code"}
	}
	return a, firstError(
		checkName(a.Name, a.Slug),
		checkText("image", a.Image, maxKeyLength),
	)
}

func buildGenre(in GenreInput) (*Genre, error) {
	g, err := NewGenre(strings.TrimSpace(in.Name), strings.TrimSpace(in.Description))
	if err != nil {
		return nil, err
	}
	return g, firstError(
		checkName(g.Name, g.Slug),
		checkText("description", g.Description, maxDescriptionLength),
	)
}

func buildPublisher(in PublisherInput) (*Publisher, error) {
	p, err := NewPublisher(strings.TrimSpace(in.Name), strings.TrimSpace(in.Logo))
	if err != nil {
		return nil, err
	}
	return p, firstError(
		checkName(p.Name, p.Slug),
		checkText("logo", p.Logo, maxKeyLength),
	)
}

func buildSeries(in SeriesInput) (*Series, error) {
	s, err := NewSeries(strings.TrimSpace(in.Name))
	if err != nil {
		return nil, err
	}
	return s, checkName(s.Name, s.Slug)
}

func buildBook(in BookInput) (*Book, error) {
	b, err := NewBook(in.Title, in.Format, in.StorageKey)
	if err != nil {
		return nil, err
	}
	if !b.Format.Valid() {
		return nil, &InputError{Field: "format", Reason: "must be epub, pdf, cbz or cbr"}
	}
	if strings.TrimSpace(b.StorageKey) == "" {
		return nil, &InputError{Field: "storage_key", Reason: "is required"}
	}
	b.PublishedAt, err = parseDate("published_at", in.PublishedAt)
	if err != nil {
		return nil, err
	}
	b.ISBN = strings.TrimSpace(in.ISBN)
	b.Description = strings.TrimSpace(in.Description)
	b.Language = strings.TrimSpace(in.Language)
	b.SeriesID = in.SeriesID
	if b.InSeries() {
		b.SeriesIndex = in.SeriesIndex
	}
	b.PublisherID = in.PublisherID
	b.AuthorIDs = unique(in.AuthorIDs)
	b.GenreIDs = unique(in.GenreIDs)
	return b, firstError(
		checkText("title", b.Title, maxTitleLength),
		checkText("storage_key", b.StorageKey, maxKeyLength),
		checkText("isbn", b.ISBN, maxISBNLength),
		checkText("language", b.Language, maxLanguageLength),
		checkText("description", b.Description, maxDescriptionLength),
	)
}

// checkManualKey refuses the storage keys that no storage takes: the book could never be
// read, and its key cannot be changed later. It also refuses those the server gives to
// its own files. A client's book there would block a later import of the same file, or
// show the cover of another book. Without a key there is nothing to check here: buildBook
// says that it is required.
func checkManualKey(in BookInput) error {
	if strings.TrimSpace(in.StorageKey) != "" && !storage.ValidKey(in.StorageKey) {
		return &InputError{Field: "storage_key", Reason: "must be a relative path such as comics/one.cbz, without empty, . or .. parts and without \\"}
	}
	if strings.HasPrefix(in.StorageKey, api.BookKeyPrefix) || strings.HasPrefix(in.StorageKey, api.CoverKeyPrefix) {
		return &InputError{Field: "storage_key", Reason: "cannot start with " + api.BookKeyPrefix + " or " + api.CoverKeyPrefix}
	}
	return nil
}

// keepFile fills in the format and the storage key of the stored book. They describe
// its file, so in may repeat them or leave them out, but not change them. An empty one
// counts as left out: no book has one, so it cannot be meant as a new value.
func keepFile(in BookInput, stored *Book) (BookInput, error) {
	if in.Format != "" && in.Format != stored.Format {
		return in, &InputError{Field: "format", Reason: "cannot be changed"}
	}
	if in.StorageKey != "" && in.StorageKey != stored.StorageKey {
		return in, &InputError{Field: "storage_key", Reason: "cannot be changed"}
	}
	in.Format, in.StorageKey = stored.Format, stored.StorageKey
	return in, nil
}

// checkName also rejects names such as "???", whose empty slug would make them
// all duplicates of each other.
func checkName(name, slug string) error {
	if slug == "" {
		return &InputError{Field: "name", Reason: "must have a letter or a digit"}
	}
	return checkText("name", name, maxNameLength)
}

func checkText(field, s string, maxLength int) error {
	if utf8.RuneCountInString(s) > maxLength {
		return &InputError{Field: field, Reason: fmt.Sprintf("is too long (maximum %d characters)", maxLength)}
	}
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) { // Postgres cannot store them
		return &InputError{Field: field, Reason: "has an invalid character"}
	}
	return nil
}

// checkFinite rejects NaN and infinities, which not every database can store.
func checkFinite(field string, f float64) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return &InputError{Field: field, Reason: "must be a finite number"}
	}
	return nil
}

func isCountryCode(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

// parseDate reads a YYYY-MM-DD date. An empty s gives nil.
func parseDate(field, s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, &InputError{Field: field, Reason: "must be a date such as 1937-09-21"}
	}
	return &t, nil
}

// unique returns ids without repeats, in the order they first appear.
func unique(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	var out []int64
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
