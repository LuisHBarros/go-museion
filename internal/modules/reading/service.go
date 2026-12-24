package reading

import (
	"context"
	"database/sql"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// Service implements the rules of reading progress and bookmarks on top of Repository. Every
// method takes the user it acts for. One Service can be shared between goroutines.
type Service struct {
	conn    *sql.DB
	dialect db.Dialect
	repo    *Repository
	books   libraryapi.Books
	limiter *saveLimiter
}

// NewService returns a Service that uses conn. dialect must match the database
// behind conn; db.Open returns the two together. books describes the books that
// are read.
func NewService(conn *sql.DB, dialect db.Dialect, books libraryapi.Books) *Service {
	return &Service{
		conn: conn, dialect: dialect, repo: NewRepository(conn, dialect), books: books, limiter: newSaveLimiter(),
	}
}

func (s *Service) inTx(ctx context.Context, fn func(*Repository) error) error {
	return db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		return fn(NewRepository(tx, s.dialect))
	})
}

// checkPlace checks a locator against the format of the book, and returns the uid of
// the book. It returns ErrBookNotFound or an *InputError.
func (s *Service) checkPlace(ctx context.Context, bookID int64, locator string) (bookUID string, err error) {
	format, bookUID, err := s.books.BookFormat(ctx, bookID)
	if err != nil {
		return "", bookError(err)
	}
	return bookUID, checkLocator(format, locator)
}

// Save stores where the user is in a book, in place of the last save: with several
// devices, the last one wins. A percent of 0.99 or more marks the book finished.
// It returns ErrTooManySaves above 2 saves a second, ErrBookNotFound, or an
// *InputError for a bad percent or a locator that does not fit the format of the
// book. Readers save often, so it only looks up that format and writes one row.
func (s *Service) Save(ctx context.Context, userID, bookID int64, locator string, percent float64, finished bool) error {
	if !s.limiter.allow(userID) {
		return ErrTooManySaves
	}
	p, err := NewProgress(userID, bookID, locator, percent, finished)
	if err != nil {
		return err
	}
	bookUID, err := s.checkPlace(ctx, bookID, locator)
	if err != nil {
		return err
	}
	return s.repo.Save(ctx, p, bookUID)
}

// Get returns the user's progress in the book, or ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, bookID int64) (*Progress, error) {
	return s.repo.Get(ctx, userID, bookID)
}

// Delete forgets the user's progress in the book. It is not an error if there is
// none.
func (s *Service) Delete(ctx context.Context, userID, bookID int64) error {
	return s.repo.Delete(ctx, userID, bookID)
}

// Item is a book the user is reading or has finished.
type Item struct {
	Progress
	Book libraryapi.BookSummary
}

// List returns one page of the books the user has finished, or of those they have
// not, the last read first, and how many there are in all.
func (s *Service) List(ctx context.Context, userID int64, finished bool, limit, offset int) (items []Item, total int64, err error) {
	page, total, err := s.repo.List(ctx, userID, finished, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]int64, len(page))
	for i, p := range page {
		ids[i] = p.BookID
	}
	summaries, err := s.books.Summaries(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	byID := make(map[int64]libraryapi.BookSummary, len(summaries))
	for _, b := range summaries {
		byID[b.ID] = b
	}
	for _, p := range page {
		if b, ok := byID[p.BookID]; ok { // it can be deleted between the queries
			items = append(items, Item{Progress: p, Book: b})
		}
	}
	return items, total, nil
}
