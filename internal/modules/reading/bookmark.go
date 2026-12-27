package reading

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

const (
	maxNoteLength = 1000 // in characters, as the VARCHAR of the MySQL schema
	maxBookmarks  = 1000 // per user and book
)

// Errors of bookmarks, besides ErrBookNotFound:
//   - ErrBookmarkNotFound: the user has no such bookmark in the book. It may exist and
//     belong to someone else; callers are not told.
//   - ErrTooManyBookmarks: the user has maxBookmarks in the book.
var (
	ErrBookmarkNotFound = errors.New("reading: bookmark not found")
	ErrTooManyBookmarks = errors.New("reading: too many bookmarks in the book")
)

// Bookmark is a place that a user marked in a book. Locator and Percent are as in
// Progress; Percent gives the order of the bookmarks.
type Bookmark struct {
	ID        int64
	UserID    int64
	BookID    int64
	Locator   string
	Percent   float64
	Note      string
	Quote     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewBookmark returns a validated bookmark with its note trimmed and both timestamps
// set to now in UTC. Like NewProgress, it does not check the locator.
func NewBookmark(userID, bookID int64, locator string, percent float64, note string) (*Bookmark, error) {
	if err := checkPercent(percent); err != nil {
		return nil, err
	}
	note, err := cleanText("note", note)
	if err != nil {
		return nil, err
	}
	now := db.Now()
	return &Bookmark{
		UserID: userID, BookID: bookID, Locator: locator, Percent: percent, Note: note, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func cleanText(field, note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxNoteLength {
		return "", &InputError{Field: field, Reason: fmt.Sprintf("is too long (maximum %d characters)", maxNoteLength)}
	}
	if strings.ContainsRune(note, 0) || !utf8.ValidString(note) { // Postgres cannot store them
		return "", &InputError{Field: field, Reason: "has an invalid character"}
	}
	return note, nil
}

// AddBookmark stores a new bookmark. Two at the same place are allowed. It returns
// ErrBookNotFound, ErrTooManyBookmarks at the limit, or an *InputError, also for a
// locator that does not fit the format of the book.
func (s *Service) AddBookmark(ctx context.Context, userID, bookID int64, locator string, percent float64, note, quote string) (*Bookmark, error) {
	b, err := NewBookmark(userID, bookID, locator, percent, note)
	if err != nil {
		return nil, err
	}
	b.Quote, err = cleanText("quote", quote)
	if err != nil {
		return nil, err
	}
	bookUID, err := s.checkPlace(ctx, bookID, locator)
	if err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(repo *Repository) error {
		n, err := repo.CountBookmarksForUpdate(ctx, userID, bookID) // first, for its lock
		if err != nil {
			return err
		}
		if err := repo.checkBook(ctx, bookID, bookUID); err != nil {
			return err
		}
		if n >= maxBookmarks {
			return ErrTooManyBookmarks
		}
		return repo.CreateBookmark(ctx, b)
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// SetNote replaces the note of a bookmark. It returns ErrBookmarkNotFound, or an
// *InputError.
func (s *Service) SetNote(ctx context.Context, userID, bookID, id int64, note string, quote *string) (*Bookmark, error) {
	note, err := cleanText("note", note)
	if err != nil {
		return nil, err
	}
	var b *Bookmark
	err = s.inTx(ctx, func(repo *Repository) (err error) {
		if b, err = repo.GetBookmark(ctx, userID, bookID, id); err != nil {
			return err
		}
		if quote != nil {
			b.Quote, err = cleanText("quote", *quote)
			if err != nil {
				return err
			}
		}
		b.Note, b.UpdatedAt = note, db.Now()
		return repo.UpdateNote(ctx, b)
	})
	if err != nil {
		return nil, err
	}
	return b, nil
}

// DeleteBookmark removes the bookmark, or returns ErrBookmarkNotFound.
func (s *Service) DeleteBookmark(ctx context.Context, userID, bookID, id int64) error {
	return s.repo.DeleteBookmark(ctx, userID, bookID, id)
}

// Bookmarks returns one page of the user's bookmarks in the book, from its start to
// its end, and how many there are in all. It returns ErrBookNotFound if there is no
// such book.
func (s *Service) Bookmarks(ctx context.Context, userID, bookID int64, limit, offset int) (items []Bookmark, total int64, err error) {
	if _, _, err := s.books.BookFormat(ctx, bookID); err != nil {
		return nil, 0, bookError(err)
	}
	if total, err = s.repo.CountBookmarks(ctx, userID, bookID); err != nil {
		return nil, 0, err
	}
	if items, err = s.repo.ListBookmarks(ctx, userID, bookID, limit, offset); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// bookError is the error of this module for one of library/api.Books.
func bookError(err error) error {
	if errors.Is(err, libraryapi.ErrNotFound) {
		return ErrBookNotFound
	}
	return err
}
