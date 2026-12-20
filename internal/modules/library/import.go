package library

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

var _ api.Catalog = (*Service)(nil)

// importAttempts is how many times ImportBook runs its transaction while it keeps
// losing races against other imports.
const importAttempts = 5

// errLostRace means another transaction created the same author, publisher or
// series after this one looked for it.
var errLostRace = errors.New("library: created by another transaction")

// BookIDBySHA256 returns the book whose file has this hash, if any. An empty sum
// is never found.
func (s *Service) BookIDBySHA256(ctx context.Context, sum string) (id int64, found bool, err error) {
	if sum == "" {
		return 0, false, nil
	}
	q := s.dialect.Rebind("SELECT id FROM books WHERE sha256 = ?")
	err = s.conn.QueryRowContext(ctx, q, sum).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("query book by hash: %w", err)
	}
	return id, true, nil
}

// SetCover records the storage key of the book's cover. It returns ErrNotFound if
// there is no such book.
func (s *Service) SetCover(ctx context.Context, bookID int64, coverKey string) error {
	q := s.dialect.Rebind("UPDATE books SET cover_key = ?, updated_at = ? WHERE id = ?")
	res, err := s.conn.ExecContext(ctx, q, coverKey, time.Now().UTC(), bookID)
	if err != nil {
		return fmt.Errorf("set cover: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set cover: %w", err)
	}
	if n > 0 {
		return nil
	}
	// MySQL counts the rows that changed, so the book may still be there.
	q = s.dialect.Rebind("SELECT id FROM books WHERE id = ?")
	err = s.conn.QueryRowContext(ctx, q, bookID).Scan(&bookID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set cover: %w", err)
	}
	return nil
}

// ImportBook finds or creates the authors, publisher and series of d by slug and
// creates the book with its links, all in one transaction. Names without a letter
// or digit are skipped. It returns an *InputError for invalid input, such as an
// unknown genre, and ErrExists if a book has the same hash or storage key.
func (s *Service) ImportBook(ctx context.Context, d api.BookDraft) (int64, error) {
	im, err := newBookImport(d)
	if err != nil {
		return 0, err
	}
	for range importAttempts {
		var id int64
		err = db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
			var err error
			id, err = im.run(ctx, tx, s.dialect)
			return err
		})
		if err == nil {
			return id, nil
		}
		if !canRetryImport(err) {
			return 0, err
		}
	}
	return 0, fmt.Errorf("import book: gave up after %d attempts: %w", importAttempts, err)
}

// canRetryImport reports whether err comes from a race with another transaction,
// so that importing again may succeed. A constraint violation aborts the
// transaction on Postgres, so it has to start over.
func canRetryImport(err error) bool {
	return errors.Is(err, errLostRace) ||
		// The genres, authors and so on were there a moment ago: something
		// deleted one before the book could refer to it.
		errors.Is(err, ErrUnknownReference) ||
		db.IsSerializationFailure(err)
}

// bookImport is a validated draft. publisher and series are nil if it has none.
type bookImport struct {
	book      *Book
	authors   []*Author
	publisher *Publisher
	series    *Series
}

// newBookImport validates d. It returns an *InputError if d is not valid.
func newBookImport(d api.BookDraft) (*bookImport, error) {
	im := &bookImport{}
	var err error
	if im.book, err = buildImportedBook(d); err != nil {
		return nil, err
	}
	for _, name := range d.Authors {
		if !hasSlug(name) {
			continue
		}
		a, err := buildAuthor(AuthorInput{Name: name})
		if err != nil {
			return nil, err
		}
		im.authors = append(im.authors, a)
	}
	if hasSlug(d.Publisher) {
		if im.publisher, err = buildPublisher(PublisherInput{Name: d.Publisher}); err != nil {
			return nil, err
		}
	}
	if hasSlug(d.Series) {
		if im.series, err = buildSeries(SeriesInput{Name: d.Series}); err != nil {
			return nil, err
		}
		im.book.SeriesIndex = d.SeriesIndex
	}
	return im, checkFinite("series_index", im.book.SeriesIndex)
}

// hasSlug reports whether name has a letter or digit, so that it is not blank and
// can be told apart from other names.
func hasSlug(name string) bool { return slug.ToSlug(name, false) != "" }

// buildImportedBook returns the book of d without its series, publisher and
// authors, which have no ids yet.
func buildImportedBook(d api.BookDraft) (*Book, error) {
	in := BookInput{
		Title:       d.Title,
		ISBN:        d.ISBN,
		Description: d.Description,
		Language:    d.Language,
		Format:      Format(d.Format),
		StorageKey:  d.StorageKey,
		GenreIDs:    d.GenreIDs,
	}
	if d.PublishedAt != nil {
		in.PublishedAt = d.PublishedAt.Format(time.DateOnly)
	}
	b, err := buildBook(in)
	if errors.Is(err, ErrEmptyTitle) {
		return nil, &InputError{Field: "title", Reason: "is required"}
	}
	if err != nil {
		return nil, err
	}
	b.SHA256, b.SizeBytes, b.OriginalName = d.SHA256, d.SizeBytes, d.OriginalName
	return b, firstError(
		checkText("sha256", b.SHA256, maxSHA256Length),
		checkText("original_name", b.OriginalName, maxOriginalNameLength),
	)
}

// run stores the book and what it refers to, and returns its id. It can run again
// in a new transaction after it failed.
func (im *bookImport) run(ctx context.Context, tx db.Querier, d db.Dialect) (int64, error) {
	b := im.book
	if err := checkGenres(ctx, newRepository(tx, d, genresTable), b.GenreIDs); err != nil {
		return 0, err
	}
	var err error
	if b.AuthorIDs, err = im.authorIDs(ctx, newRepository(tx, d, authorsTable)); err != nil {
		return 0, err
	}
	if p := im.publisher; p != nil {
		id, err := findOrCreate(ctx, newRepository(tx, d, publishersTable), p.Slug, p)
		if err != nil {
			return 0, err
		}
		b.PublisherID = &id
	}
	if s := im.series; s != nil {
		id, err := findOrCreate(ctx, newRepository(tx, d, seriesTable), s.Slug, s)
		if err != nil {
			return 0, err
		}
		b.SeriesID = &id
	}
	return newRepository(tx, d, booksTable).Create(ctx, b)
}

// authorIDs finds or creates the authors and returns their ids without repeats, in
// the order of the draft.
func (im *bookImport) authorIDs(ctx context.Context, repo *Repository[Author]) ([]int64, error) {
	// By slug, because two transactions that create the same authors in different
	// orders wait for each other: a deadlock.
	bySlug := slices.SortedStableFunc(slices.Values(im.authors), func(a, b *Author) int {
		return cmp.Compare(a.Slug, b.Slug)
	})
	idOf := make(map[string]int64, len(bySlug))
	for _, a := range bySlug {
		id, err := findOrCreate(ctx, repo, a.Slug, a)
		if err != nil {
			return nil, err
		}
		idOf[a.Slug] = id
	}
	ids := make([]int64, len(im.authors))
	for i, a := range im.authors {
		ids[i] = idOf[a.Slug]
	}
	return unique(ids), nil
}

// checkGenres returns an *InputError that names the first id that is not a genre.
func checkGenres(ctx context.Context, genres *Repository[Genre], ids []int64) error {
	for _, id := range ids {
		_, err := genres.Get(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return &InputError{Field: "genre_ids", Reason: fmt.Sprintf("has an unknown genre: %d", id)}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// findOrCreate returns the id of the row with this slug, creating it from item if
// there is none. It returns errLostRace if another transaction creates it first.
func findOrCreate[T any](ctx context.Context, repo *Repository[T], slug string, item *T) (int64, error) {
	id, err := repo.idBySlug(ctx, slug)
	if !errors.Is(err, ErrNotFound) {
		return id, err
	}
	id, err = repo.Create(ctx, item)
	if errors.Is(err, ErrExists) {
		return 0, errLostRace
	}
	return id, err
}
