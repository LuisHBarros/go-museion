// Package reading keeps where each user is in each book, and their bookmarks. Both are
// private: a user only ever reads and writes their own.
package reading

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go-museion/internal/platform/db"
)

// maxLocatorLength is in characters; the VARCHAR of the MySQL schema uses the same
// number.
const maxLocatorLength = 1024

// finishedAt is the part of a book after which it counts as finished: the last
// pages are often notes or adverts that nobody turns.
const finishedAt = 0.99

// Errors callers can check for with errors.Is:
//   - ErrNotFound: the user has no progress in the book.
//   - ErrBookNotFound: there is no such book.
//   - ErrTooManySaves: the user saved too often in the last second.
var (
	ErrNotFound     = errors.New("reading: no progress")
	ErrBookNotFound = errors.New("reading: book not found")
	ErrTooManySaves = errors.New("reading: too many saves")
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError struct {
	Field  string
	Reason string
}

func (e *InputError) Error() string { return e.Field + " " + e.Reason }

// Progress is where a user is in a book. Percent goes from 0 to 1. Locator is the
// exact place, in a form that depends on the format of the book: see checkLocator.
type Progress struct {
	UserID    int64
	BookID    int64
	Locator   string
	Percent   float64
	Finished  bool
	UpdatedAt time.Time
}

// NewProgress returns a validated progress with UpdatedAt set to now in UTC. It is
// finished if finished is true or percent is at least finishedAt. The locator is
// not checked, since that takes the format of the book. Invalid input gives an
// *InputError.
func NewProgress(userID, bookID int64, locator string, percent float64, finished bool) (*Progress, error) {
	if err := checkPercent(percent); err != nil {
		return nil, err
	}
	return &Progress{
		UserID:    userID,
		BookID:    bookID,
		Locator:   locator,
		Percent:   percent,
		Finished:  finished || percent >= finishedAt,
		UpdatedAt: db.Now(),
	}, nil
}

func checkPercent(percent float64) error {
	if math.IsNaN(percent) || percent < 0 || percent > 1 {
		return &InputError{Field: "percent", Reason: "must be a number from 0 to 1"}
	}
	return nil
}

// checkLocator checks a locator against the format of its book:
//
//	epub      cfi:<EPUB CFI>   not parsed
//	pdf       page:<number>    from 1
//	cbz, cbr  page:<number>    from 0
func checkLocator(format, locator string) error {
	if utf8.RuneCountInString(locator) > maxLocatorLength {
		return &InputError{Field: "locator", Reason: fmt.Sprintf("is too long (maximum %d characters)", maxLocatorLength)}
	}
	if strings.ContainsRune(locator, 0) || !utf8.ValidString(locator) { // Postgres cannot store them
		return &InputError{Field: "locator", Reason: "has an invalid character"}
	}
	if format == "epub" {
		if cfi, ok := strings.CutPrefix(locator, "cfi:"); !ok || cfi == "" {
			return &InputError{Field: "locator", Reason: "must be cfi: and an EPUB CFI for this book"}
		}
		return nil
	}
	first := uint64(0)
	if format == "pdf" {
		first = 1
	}
	page, ok := strings.CutPrefix(locator, "page:")
	// 31 bits, so any client can read it back as an int.
	if n, err := strconv.ParseUint(page, 10, 31); !ok || err != nil || n < first {
		return &InputError{Field: "locator", Reason: fmt.Sprintf("must be page: and a number from %d for this book", first)}
	}
	return nil
}
