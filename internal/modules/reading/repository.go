package reading

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go-museion/internal/platform/db"
)

// Repository reads and writes reading progress and bookmarks. Every query asks for the user.
type Repository struct {
	db db.Querier
	d  db.Dialect
}

// NewRepository returns a Repository that runs its queries on conn, which is
// either the connection pool or a transaction from db.WithTransaction.
func NewRepository(conn db.Querier, d db.Dialect) *Repository {
	return &Repository{db: conn, d: d}
}

var (
	keyColumns   = []string{"user_id", "book_id"}
	valueColumns = []string{"locator", "percent", "finished", "updated_at"}
)

const selectProgress = `SELECT user_id, book_id, locator, percent, finished, updated_at`

func (p *Progress) dests() []any {
	return []any{&p.UserID, &p.BookID, &p.Locator, &p.Percent, &p.Finished, &p.UpdatedAt}
}

// Save stores p in place of what the user had for the book. It returns
// ErrBookNotFound, storing nothing, if there is no book with the id of p and this uid:
// the locator would not fit the next book with that id.
func (r *Repository) Save(ctx context.Context, p *Progress, bookUID string) error {
	res, err := r.d.Exec(ctx, r.db, r.d.Upsert("reading_progress", keyColumns, valueColumns, "books WHERE id = ? AND uid = ?"),
		p.UserID, p.BookID, p.Locator, p.Percent, p.Finished, p.UpdatedAt, p.BookID, bookUID)
	if db.IsForeignKeyViolation(err) {
		return ErrBookNotFound
	}
	if err != nil {
		return fmt.Errorf("save progress: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("save progress: %w", err)
	}
	if n == 0 { // MySQL counts the rows that changed, but updated_at always does
		return ErrBookNotFound
	}
	return nil
}

// Get returns the user's progress in the book, or ErrNotFound.
func (r *Repository) Get(ctx context.Context, userID, bookID int64) (*Progress, error) {
	p := new(Progress)
	err := r.d.QueryRow(ctx, r.db, selectProgress+` FROM reading_progress WHERE user_id = ? AND book_id = ?`, userID, bookID).
		Scan(p.dests()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query progress: %w", err)
	}
	p.UpdatedAt = p.UpdatedAt.UTC() // Postgres returns the zone of the server's machine
	return p, nil
}

// Delete forgets the user's progress in the book, if there is any.
func (r *Repository) Delete(ctx context.Context, userID, bookID int64) error {
	if _, err := r.d.Exec(ctx, r.db, `DELETE FROM reading_progress WHERE user_id = ? AND book_id = ?`, userID, bookID); err != nil {
		return fmt.Errorf("delete progress: %w", err)
	}
	return nil
}

// List returns one page of the user's finished or unfinished books, the last read
// first, and how many there are in all.
func (r *Repository) List(ctx context.Context, userID int64, finished bool, limit, offset int) (items []Progress, total int64, err error) {
	items, total, err = r.page(ctx, userID, finished, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list progress: %w", err)
	}
	if len(items) == 0 && offset > 0 { // past the end, where no row carries the total
		err = r.d.QueryRow(ctx, r.db, `SELECT COUNT(*) FROM reading_progress WHERE user_id = ? AND finished = ?`, userID, finished).
			Scan(&total)
		if err != nil {
			return nil, 0, fmt.Errorf("count progress: %w", err)
		}
	}
	return items, total, nil
}

func (r *Repository) page(ctx context.Context, userID int64, finished bool, limit, offset int) (items []Progress, total int64, err error) {
	const q = selectProgress + `, COUNT(*) OVER () FROM reading_progress WHERE user_id = ? AND finished = ?
		ORDER BY updated_at DESC, book_id LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, r.d.Rebind(q), userID, finished, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var p Progress
		if err := rows.Scan(append(p.dests(), &total)...); err != nil {
			return nil, 0, err
		}
		p.UpdatedAt = p.UpdatedAt.UTC()
		items = append(items, p)
	}
	return items, total, rows.Err()
}
