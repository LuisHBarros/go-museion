package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

var _ api.Books = (*Service)(nil)

// Summaries returns the books with these ids in the same order. Unknown ids are
// skipped. It takes at most api.MaxSummaries ids.
func (s *Service) Summaries(ctx context.Context, ids []int64) ([]api.BookSummary, error) {
	return summaries(ctx, s.conn, s.dialect, ids)
}

func summaries(ctx context.Context, conn db.Querier, d db.Dialect, ids []int64) ([]api.BookSummary, error) {
	if len(ids) > api.MaxSummaries {
		return nil, fmt.Errorf("book summaries: %d ids, the maximum is %d", len(ids), api.MaxSummaries)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	books, err := querySummaries(ctx, conn, d, ids)
	if err != nil {
		return nil, fmt.Errorf("query book summaries: %w", err)
	}
	if err := loadAuthorNames(ctx, conn, d, ids, books); err != nil {
		return nil, fmt.Errorf("query authors of book summaries: %w", err)
	}
	out := make([]api.BookSummary, 0, len(books))
	for _, id := range ids {
		if b, ok := books[id]; ok {
			out = append(out, *b)
		}
	}
	return out, nil
}

// BookFormat returns the format and the uid of the book, or ErrNotFound.
func (s *Service) BookFormat(ctx context.Context, bookID int64) (format, uid string, err error) {
	err = s.dialect.QueryRow(ctx, s.conn, "SELECT format, uid FROM books WHERE id = ?", bookID).Scan(&format, &uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("query book format: %w", err)
	}
	return format, uid, nil
}
