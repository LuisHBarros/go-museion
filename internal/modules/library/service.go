package library

import (
	"context"
	"database/sql"
	"log/slog"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/storage"
)

// Service gives access to each kind of thing in the library, and implements
// api.Catalog for the other modules. It holds no
// per-request state, so one Service can be shared between goroutines.
type Service struct {
	stores     *storage.Registry
	Authors    *Catalog[Author, AuthorInput]
	Genres     *Catalog[Genre, GenreInput]
	Publishers *Catalog[Publisher, PublisherInput]
	Series     *Catalog[Series, SeriesInput]
	Books      *Catalog[Book, BookInput]

	conn    *sql.DB
	dialect db.Dialect
	log     *slog.Logger
}

// NewService returns a Service that uses conn. dialect must match the database
// behind conn; db.Open returns the two together. stores has the files of the books. What
// goes wrong after an answer is decided goes to log.
func NewService(conn *sql.DB, dialect db.Dialect, stores *storage.Registry, log *slog.Logger) *Service {
	books := newCatalog(conn, dialect, booksTable, buildBook)
	books.onCreate, books.onUpdate = checkManualKey, keepFile
	s := &Service{
		stores:     stores,
		Authors:    newCatalog(conn, dialect, authorsTable, buildAuthor),
		Genres:     newCatalog(conn, dialect, genresTable, buildGenre),
		Publishers: newCatalog(conn, dialect, publishersTable, buildPublisher),
		Series:     newCatalog(conn, dialect, seriesTable, buildSeries),
		Books:      books,
		conn:       conn,
		dialect:    dialect,
		log:        log,
	}
	books.onDelete = s.deleteBook
	return s
}

// Catalog implements create, read, update and delete for one kind of thing: T is
// the stored type and In what a client can set on it.
type Catalog[T, In any] struct {
	conn    *sql.DB
	dialect db.Dialect
	table   *table[T]
	build   func(In) (*T, error) // validates In; sets both timestamps to now

	// onCreate, if set, refuses input that only an update accepts.
	onCreate func(In) error
	// onUpdate, if set, completes in from the stored item, or refuses a change that
	// is not allowed.
	onUpdate func(in In, stored *T) (In, error)
	// onDelete, if set, deletes the item instead.
	onDelete func(ctx context.Context, id int64) error
}

func newCatalog[T, In any](conn *sql.DB, d db.Dialect, t *table[T], build func(In) (*T, error)) *Catalog[T, In] {
	return &Catalog[T, In]{conn: conn, dialect: d, table: t, build: build}
}

// Create validates in and stores it. It returns an *InputError or one of the
// ErrEmpty errors for invalid input, ErrExists for a duplicate, and
// ErrUnknownReference for a book that refers to something that does not exist.
func (c *Catalog[T, In]) Create(ctx context.Context, in In) (*T, error) {
	if c.onCreate != nil {
		if err := c.onCreate(in); err != nil {
			return nil, err
		}
	}
	item, err := c.build(in)
	if err != nil {
		return nil, err
	}
	return c.write(ctx, func(repo *Repository[T]) (int64, error) {
		return repo.Create(ctx, item)
	})
}

// Update replaces everything a client can change on the item with this id: a field
// left empty in in is cleared. What describes the file of a book stays: its format
// and storage key can be left empty, and another value is an *InputError. It returns
// ErrNotFound if there is no such item, and otherwise the same errors as Create.
func (c *Catalog[T, In]) Update(ctx context.Context, id int64, in In) (*T, error) {
	return c.write(ctx, func(repo *Repository[T]) (int64, error) {
		stored, err := repo.Get(ctx, id)
		if err != nil {
			return 0, err
		}
		if c.onUpdate != nil {
			if in, err = c.onUpdate(in, stored); err != nil {
				return 0, err
			}
		}
		item, err := c.build(in)
		if err != nil {
			return 0, err
		}
		return id, repo.Update(ctx, id, item)
	})
}

// write runs fn in a transaction and returns the item whose id fn returns, read
// back so that it is exactly what later reads will give.
func (c *Catalog[T, In]) write(ctx context.Context, fn func(*Repository[T]) (int64, error)) (*T, error) {
	var stored *T
	err := db.WithTransaction(ctx, c.conn, nil, func(tx db.Querier) error {
		repo := newRepository(tx, c.dialect, c.table)
		id, err := fn(repo)
		if err != nil {
			return err
		}
		stored, err = repo.Get(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return stored, nil
}

// Get returns the item with this id, or ErrNotFound.
func (c *Catalog[T, In]) Get(ctx context.Context, id int64) (*T, error) {
	return newRepository(c.conn, c.dialect, c.table).Get(ctx, id)
}

// list returns one page of the items that match filter, in its order, and
// how many there are in total.
func (c *Catalog[T, In]) list(ctx context.Context, limit, offset int, filter bookFilter) (items []*T, total int64, err error) {
	repo := newRepository(c.conn, c.dialect, c.table)
	repo.filter = filter
	total, err = repo.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	items, err = repo.List(ctx, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// Delete removes the item with this id. It returns ErrNotFound if there is none,
// and ErrInUse if a book still refers to it. The files of a book go with it.
func (c *Catalog[T, In]) Delete(ctx context.Context, id int64) error {
	if c.onDelete != nil {
		return c.onDelete(ctx, id)
	}
	return newRepository(c.conn, c.dialect, c.table).Delete(ctx, id)
}
