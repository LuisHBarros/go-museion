package reading

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go-museion/internal/platform/db"
)

const selectBookmark = `SELECT id, user_id, book_id, locator, percent, note, quote, created_at, updated_at FROM bookmarks`

func (b *Bookmark) dests() []any {
	return []any{&b.ID, &b.UserID, &b.BookID, &b.Locator, &b.Percent, &b.Note, &b.Quote, &b.CreatedAt, &b.UpdatedAt}
}

// inUTC undoes the zone of the server's machine, which Postgres returns.
func (b *Bookmark) inUTC() {
	b.CreatedAt, b.UpdatedAt = b.CreatedAt.UTC(), b.UpdatedAt.UTC()
}

// checkBook returns ErrBookNotFound unless the book with this id still has this uid.
// In the transaction of a write, it keeps a locator out of the next book with the id:
// only SQLite reuses ids, and its transactions never overlap.
func (r *Repository) checkBook(ctx context.Context, bookID int64, bookUID string) error {
	err := r.d.QueryRow(ctx, r.db, `SELECT id FROM books WHERE id = ? AND uid = ?`, bookID, bookUID).Scan(&bookID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBookNotFound
	}
	if err != nil {
		return fmt.Errorf("check book: %w", err)
	}
	return nil
}

// CreateBookmark inserts b and sets b.ID. It returns ErrBookNotFound if there is no
// such book.
func (r *Repository) CreateBookmark(ctx context.Context, b *Bookmark) error {
	id, err := r.d.InsertID(ctx, r.db,
		`INSERT INTO bookmarks (user_id, book_id, locator, percent, note, quote, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		b.UserID, b.BookID, b.Locator, b.Percent, b.Note, b.Quote, b.CreatedAt, b.UpdatedAt)
	if db.IsForeignKeyViolation(err) {
		return ErrBookNotFound
	}
	if err != nil {
		return fmt.Errorf("create bookmark: %w", err)
	}
	b.ID = id
	return nil
}

// GetBookmark returns the user's bookmark in the book, or ErrBookmarkNotFound.
func (r *Repository) GetBookmark(ctx context.Context, userID, bookID, id int64) (*Bookmark, error) {
	b := new(Bookmark)
	const q = selectBookmark + ` WHERE id = ? AND book_id = ? AND user_id = ?`
	var err error
	if r.d == db.SQLite {
		err = r.d.QueryRow(ctx, r.db, q, id, bookID, userID).Scan(b.dests()...)
	} else {
		err = r.d.QueryRow(ctx, r.db, q+" FOR UPDATE", id, bookID, userID).Scan(b.dests()...)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBookmarkNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query bookmark: %w", err)
	}
	b.inUTC()
	return b, nil
}

// UpdateNote stores the note and updated_at of b.
func (r *Repository) UpdateNote(ctx context.Context, b *Bookmark) error {
	if _, err := r.d.Exec(ctx, r.db, `UPDATE bookmarks SET note = ?, quote = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		b.Note, b.Quote, b.UpdatedAt, b.ID, b.UserID); err != nil {
		return fmt.Errorf("update bookmark: %w", err)
	}
	return nil
}

// DeleteBookmark removes the user's bookmark in the book, or returns
// ErrBookmarkNotFound.
func (r *Repository) DeleteBookmark(ctx context.Context, userID, bookID, id int64) error {
	res, err := r.d.Exec(ctx, r.db, `DELETE FROM bookmarks WHERE id = ? AND book_id = ? AND user_id = ?`, id, bookID, userID)
	if err != nil {
		return fmt.Errorf("delete bookmark: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete bookmark: %w", err)
	}
	if n == 0 {
		return ErrBookmarkNotFound
	}
	return nil
}

// CountBookmarks returns how many bookmarks the user has in the book.
func (r *Repository) CountBookmarks(ctx context.Context, userID, bookID int64) (int64, error) {
	var n int64
	err := r.d.QueryRow(ctx, r.db, `SELECT COUNT(*) FROM bookmarks WHERE user_id = ? AND book_id = ?`, userID, bookID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count bookmarks: %w", err)
	}
	return n, nil
}

// CountBookmarksForUpdate is CountBookmarks for a limit. No other request of the user can
// count here until the transaction ends, so it must be the first statement of it.
func (r *Repository) CountBookmarksForUpdate(ctx context.Context, userID, bookID int64) (int64, error) {
	if err := r.d.LockRow(ctx, r.db, `SELECT id FROM users WHERE id = ?`, userID); err != nil {
		return 0, err
	}
	return r.CountBookmarks(ctx, userID, bookID)
}

// ListBookmarks returns one page of the user's bookmarks in the book, in the order of
// their places.
func (r *Repository) ListBookmarks(ctx context.Context, userID, bookID int64, limit, offset int) ([]Bookmark, error) {
	const q = selectBookmark + ` WHERE user_id = ? AND book_id = ? ORDER BY percent, id LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, r.d.Rebind(q), userID, bookID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var items []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(b.dests()...); err != nil {
			return nil, fmt.Errorf("list bookmarks: %w", err)
		}
		b.inUTC()
		items = append(items, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}
	return items, nil
}
