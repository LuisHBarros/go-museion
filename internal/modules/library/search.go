package library

import (
	"context"
	"strings"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

// BackfillSearch fills missing search data in short, restartable transactions.
func (s *Service) BackfillSearch(ctx context.Context) error {
	var after int64
	for {
		var n int
		err := db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
			repo := newRepository(tx, s.dialect, booksTable)
			var err error
			after, n, err = repo.searchBatch(ctx, "search_text = '' AND id > ?", after)
			return err
		})
		if err != nil || n < 500 {
			return err
		}
	}
}

// refreshSearch runs after links have been written, in the same transaction.
func (r *Repository[T]) refreshSearch(ctx context.Context, id int64) error {
	var where string
	switch r.t.name {
	case "books":
		_, _, err := r.searchBatch(ctx, "id = ?", id)
		return err
	case "authors":
		where = "id IN (SELECT book_id FROM book_authors WHERE author_id = ?)"
	case "series":
		where = "series_id = ?"
	case "publishers":
		where = "publisher_id = ?"
	default:
		return nil
	}
	var after int64
	for {
		last, n, err := r.searchBatch(ctx, where+" AND id > ?", id, after)
		if err != nil || n < 500 {
			return err
		}
		after = last
	}
}

type searchBook struct {
	id                int64
	fields            []string
	series, publisher string
}

func (r *Repository[T]) searchBatch(ctx context.Context, where string, args ...any) (int64, int, error) {
	books, err := r.searchBooks(ctx, where, args...)
	if err != nil || len(books) == 0 {
		return 0, 0, err
	}
	for _, b := range books {
		normalized := slug.SearchText(strings.Join(append(b.fields, b.series, b.publisher), " "))
		if normalized == "" {
			// Reserve the empty string for unprocessed rows.
			normalized = " "
		}
		if _, err := r.d.Exec(ctx, r.db, "UPDATE books SET search_text = ? WHERE id = ?", normalized, b.id); err != nil {
			return 0, 0, err
		}
	}
	return books[len(books)-1].id, len(books), nil
}

// Close rows before writing on the transaction's connection.
func (r *Repository[T]) searchBooks(ctx context.Context, where string, args ...any) ([]searchBook, error) {
	rows, err := r.searchRows(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var books []searchBook
	for rows.Next() {
		var id int64
		var title, series, publisher, author string
		if err := rows.Scan(&id, &title, &series, &publisher, &author); err != nil {
			return nil, err
		}
		if len(books) == 0 || books[len(books)-1].id != id {
			books = append(books, searchBook{id: id, fields: []string{title}, series: series, publisher: publisher})
		}
		b := &books[len(books)-1]
		b.fields = append(b.fields, author)
	}
	return books, rows.Err()
}
