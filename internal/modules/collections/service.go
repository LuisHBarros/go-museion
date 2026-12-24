package collections

import (
	"context"
	"database/sql"
	"errors"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// Service implements the rules of collections on top of Repository. Every method
// takes the user it acts for, and answers ErrNotFound for the collections of
// others. It holds no per-request state, so one Service can be shared between
// goroutines.
type Service struct {
	conn    *sql.DB
	reads   db.Querier // conn; tests count the queries on it
	dialect db.Dialect
	books   libraryapi.Books
}

// NewService returns a Service that uses conn. dialect must match the database
// behind conn; db.Open returns the two together. books describes the books of a
// collection.
func NewService(conn *sql.DB, dialect db.Dialect, books libraryapi.Books) *Service {
	return &Service{conn: conn, reads: conn, dialect: dialect, books: books}
}

func (s *Service) inTx(ctx context.Context, fn func(*Repository) error) error {
	return db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		return fn(NewRepository(tx, s.dialect))
	})
}

// Create stores a new, empty collection. It returns an *InputError for invalid
// input, ErrNameTaken for a duplicate and ErrTooManyCollections at the limit.
func (s *Service) Create(ctx context.Context, userID int64, name, description string) (*Collection, error) {
	c, err := NewCollection(userID, name, description)
	if err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(repo *Repository) error {
		n, err := repo.CountForUpdate(ctx, userID)
		if err != nil {
			return err
		}
		if n >= maxCollections {
			return ErrTooManyCollections
		}
		return repo.Create(ctx, c)
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Update replaces the name and description. It returns the same errors as Create,
// or ErrNotFound.
func (s *Service) Update(ctx context.Context, userID, id int64, name, description string) (*Collection, error) {
	c, err := NewCollection(userID, name, description)
	if err != nil {
		return nil, err
	}
	c.ID = id
	err = s.inTx(ctx, func(repo *Repository) error {
		old, err := repo.Get(ctx, userID, id)
		if err != nil {
			return err
		}
		c.CreatedAt, c.BookCount = old.CreatedAt, old.BookCount
		return repo.Update(ctx, c)
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Delete removes the collection; its books stay in the library.
func (s *Service) Delete(ctx context.Context, userID, id int64) error {
	return NewRepository(s.conn, s.dialect).Delete(ctx, userID, id)
}

// List returns one page of the user's collections in alphabetical order, and how
// many there are in all. bookID is the book for Listed.Contains, or 0.
func (s *Service) List(ctx context.Context, userID, bookID int64, limit, offset int) (items []Listed, total int64, err error) {
	repo := NewRepository(s.reads, s.dialect)
	total, err = repo.Count(ctx, userID)
	if err != nil {
		return nil, 0, err
	}
	items, err = repo.List(ctx, userID, bookID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Get returns the collection and one page of its books, in order.
func (s *Service) Get(ctx context.Context, userID, id int64, limit, offset int) (*Collection, []libraryapi.BookSummary, error) {
	repo := NewRepository(s.reads, s.dialect)
	c, err := repo.Get(ctx, userID, id)
	if err != nil {
		return nil, nil, err
	}
	ids, err := repo.BookIDs(ctx, userID, id, limit, offset)
	if err != nil {
		return nil, nil, err
	}
	books, err := s.books.Summaries(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	return c, books, nil
}

// AddBook puts the book at the end of the collection. A book that is already there
// stays where it is. It returns ErrBookNotFound if there is no such book, and
// ErrTooManyBooks at the limit.
func (s *Service) AddBook(ctx context.Context, userID, id, bookID int64) error {
	err := s.inTx(ctx, func(repo *Repository) error {
		n, last, err := repo.CountBooksForUpdate(ctx, userID, id) // first, for its lock
		if err != nil {
			return err
		}
		if err := repo.Owned(ctx, userID, id); err != nil {
			return err
		}
		has, err := repo.HasBook(ctx, id, bookID)
		if err != nil || has {
			return err
		}
		if n >= maxBooks {
			return ErrTooManyBooks
		}
		now := db.Now()
		if err := repo.AddBook(ctx, id, bookID, last+1, now); err != nil {
			return err
		}
		return repo.Touch(ctx, userID, id, now)
	})
	if errors.Is(err, errAlreadyThere) {
		return nil // another request added it after HasBook
	}
	return err
}

// RemoveBook takes the book out of the collection. A book that is not there is not
// an error.
func (s *Service) RemoveBook(ctx context.Context, userID, id, bookID int64) error {
	return s.inTx(ctx, func(repo *Repository) error {
		if err := repo.Owned(ctx, userID, id); err != nil {
			return err
		}
		removed, err := repo.RemoveBook(ctx, id, bookID)
		if err != nil || !removed {
			return err
		}
		return repo.Touch(ctx, userID, id, db.Now())
	})
}

// Reorder puts the books of the collection in the order of bookIDs, which must be
// exactly its books, each once; otherwise it returns an *InputError and changes
// nothing.
func (s *Service) Reorder(ctx context.Context, userID, id int64, bookIDs []int64) error {
	return s.inTx(ctx, func(repo *Repository) error {
		if err := repo.Owned(ctx, userID, id); err != nil {
			return err
		}
		current, err := repo.BookIDs(ctx, userID, id, maxBooks+1, 0)
		if err != nil {
			return err
		}
		if !samePermutation(current, bookIDs) {
			return &InputError{Field: "book_ids", Reason: "must be exactly the books of the collection, each once"}
		}
		if err := repo.SetOrder(ctx, id, bookIDs); err != nil {
			return err
		}
		return repo.Touch(ctx, userID, id, db.Now())
	})
}

// samePermutation reports whether ids has the same elements as current, which has
// no repeats.
func samePermutation(current, ids []int64) bool {
	if len(current) != len(ids) {
		return false
	}
	left := make(map[int64]bool, len(current))
	for _, id := range current {
		left[id] = true
	}
	for _, id := range ids {
		if !left[id] {
			return false
		}
		delete(left, id)
	}
	return true
}
