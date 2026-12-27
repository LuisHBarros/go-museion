package collections

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/platform/db"
)

// reorderChunk is how many books one UPDATE of SetOrder moves.
const reorderChunk = 500

// Repository reads and writes collections and favorites. Every query on a collection also asks
// for its owner, so the collection of another user is simply not found. The methods
// on the books of a collection take its id alone, except BookIDs: also call Owned, in
// the same transaction, or SQLite can give the id to the collection of another user in
// between.
type Repository struct {
	db db.Querier
	d  db.Dialect
}

// NewRepository returns a Repository that runs its queries on conn, which is
// either the connection pool or a transaction from db.WithTransaction.
func NewRepository(conn db.Querier, d db.Dialect) *Repository {
	return &Repository{db: conn, d: d}
}

const selectCollection = `SELECT c.id, c.user_id, c.name, c.description, c.created_at, c.updated_at,
	(SELECT COUNT(*) FROM collection_books cb WHERE cb.collection_id = c.id)`

func (c *Collection) dests() []any {
	return []any{&c.ID, &c.UserID, &c.Name, &c.Description, &c.CreatedAt, &c.UpdatedAt, &c.BookCount}
}

// inUTC undoes the zone of the server's machine, which Postgres returns.
func (c *Collection) inUTC() {
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
}

// Create inserts c and sets c.ID. It returns ErrNameTaken for a duplicate.
func (r *Repository) Create(ctx context.Context, c *Collection) error {
	id, err := r.d.InsertID(ctx, r.db,
		`INSERT INTO collections (user_id, name, name_key, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		c.UserID, c.Name, nameKey(c.Name), c.Description, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return writeError("create collection", err)
	}
	c.ID = id
	return nil
}

// Update replaces the name, description and updated_at of the collection with the
// id and owner of c. It returns ErrNameTaken for a duplicate.
func (r *Repository) Update(ctx context.Context, c *Collection) error {
	_, err := r.d.Exec(ctx, r.db,
		`UPDATE collections SET name = ?, name_key = ?, description = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		c.Name, nameKey(c.Name), c.Description, c.UpdatedAt, c.ID, c.UserID)
	return writeError("update collection", err)
}

func writeError(op string, err error) error {
	switch {
	case err == nil:
		return nil
	case db.IsUniqueViolation(err):
		return ErrNameTaken
	default:
		return fmt.Errorf("%s: %w", op, err)
	}
}

// Delete removes the collection, or returns ErrNotFound.
func (r *Repository) Delete(ctx context.Context, userID, id int64) error {
	res, err := r.d.Exec(ctx, r.db, `DELETE FROM collections WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete collection: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Get returns the collection, or ErrNotFound.
func (r *Repository) Get(ctx context.Context, userID, id int64) (*Collection, error) {
	c := new(Collection)
	err := r.d.QueryRow(ctx, r.db, selectCollection+` FROM collections c WHERE c.id = ? AND c.user_id = ?`, id, userID).
		Scan(c.dests()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query collection: %w", err)
	}
	c.inUTC()
	return c, nil
}

// Owned returns ErrNotFound unless the user has this collection.
func (r *Repository) Owned(ctx context.Context, userID, id int64) error {
	err := r.d.QueryRow(ctx, r.db, `SELECT id FROM collections WHERE id = ? AND user_id = ?`, id, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check collection owner: %w", err)
	}
	return nil
}

// Count returns how many collections the user has.
func (r *Repository) Count(ctx context.Context, userID int64) (int64, error) {
	var n int64
	if err := r.d.QueryRow(ctx, r.db, `SELECT COUNT(*) FROM collections WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count collections: %w", err)
	}
	return n, nil
}

// lockUser makes the other requests of the user that call it wait until the transaction
// ends. It must be the first statement of it.
func (r *Repository) lockUser(ctx context.Context, userID int64) error {
	return r.d.LockRow(ctx, r.db, `SELECT id FROM users WHERE id = ?`, userID)
}

// CountForUpdate is Count for a limit. No other request of the user can count here until
// the transaction ends, so it must be the first statement of it.
func (r *Repository) CountForUpdate(ctx context.Context, userID int64) (int64, error) {
	if err := r.lockUser(ctx, userID); err != nil {
		return 0, err
	}
	return r.Count(ctx, userID)
}

// Listed is a collection in a list. Contains says whether it holds the book the
// list was asked about.
type Listed struct {
	Collection
	Contains  bool
	CoverURLs []string
}

// List returns one page of the user's collections in alphabetical order. bookID is
// the book for Listed.Contains, or 0.
func (r *Repository) List(ctx context.Context, userID, bookID int64, limit, offset int) ([]Listed, error) {
	const q = selectCollection + `,
		EXISTS (SELECT 1 FROM collection_books cb WHERE cb.collection_id = c.id AND cb.book_id = ?)
		FROM collections c WHERE c.user_id = ? ORDER BY c.name_key, c.id LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, r.d.Rebind(q), bookID, userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var items []Listed
	for rows.Next() {
		var l Listed
		if err := rows.Scan(append(l.dests(), &l.Contains)...); err != nil {
			return nil, fmt.Errorf("list collections: %w", err)
		}
		l.inUTC()
		items = append(items, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list collections: %w", err)
	}
	if err := r.covers(ctx, userID, items, limit, offset); err != nil {
		return nil, fmt.Errorf("list collection covers: %w", err)
	}
	return items, nil
}

// covers reads the first four available covers per collection in one query.
// Check ownership again in case a deleted collection id has been reused.
func (r *Repository) covers(ctx context.Context, userID int64, items []Listed, limit, offset int) error {
	sign := authapi.ReaderSigner(ctx)
	if sign == nil || len(items) == 0 {
		return nil
	}
	byID := make(map[int64]*Listed, len(items))
	for i := range items {
		items[i].CoverURLs = []string{}
		byID[items[i].ID] = &items[i]
	}
	const q = `WITH page AS (
    SELECT id FROM collections WHERE user_id = ? ORDER BY name_key, id LIMIT ? OFFSET ?
  ), ranked AS (
    SELECT cb.collection_id, cb.book_id, b.uid,
      ROW_NUMBER() OVER (PARTITION BY cb.collection_id ORDER BY cb.position, cb.book_id) AS ordinal
    FROM collection_books cb JOIN page ON page.id = cb.collection_id
    JOIN books b ON b.id = cb.book_id WHERE b.cover_key <> ''
  )
  SELECT collection_id, book_id, uid FROM ranked WHERE ordinal <= 4 ORDER BY collection_id, ordinal`
	rows, err := r.db.QueryContext(ctx, r.d.Rebind(q), userID, limit, offset)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var collection, book int64
		var uid string
		if err := rows.Scan(&collection, &book, &uid); err != nil {
			return err
		}
		if item := byID[collection]; item != nil { // The page can change between queries.
			item.CoverURLs = append(item.CoverURLs, sign(book, uid, "cover"))
		}
	}
	return rows.Err()
}

// Touch sets updated_at.
func (r *Repository) Touch(ctx context.Context, userID, id int64, now time.Time) error {
	if _, err := r.d.Exec(ctx, r.db, `UPDATE collections SET updated_at = ? WHERE id = ? AND user_id = ?`, now, id, userID); err != nil {
		return fmt.Errorf("touch collection: %w", err)
	}
	return nil
}

// ---- books ----

// HasBook reports whether the book is in the collection.
func (r *Repository) HasBook(ctx context.Context, id, bookID int64) (bool, error) {
	var has bool
	err := r.d.QueryRow(ctx, r.db,
		`SELECT EXISTS (SELECT 1 FROM collection_books WHERE collection_id = ? AND book_id = ?)`, id, bookID).Scan(&has)
	if err != nil {
		return false, fmt.Errorf("check collection book: %w", err)
	}
	return has, nil
}

// CountBooksForUpdate returns how many books the collection has and its highest position,
// or 0. No other request of the user, who must be its owner, can count here until the
// transaction ends, so it must be the first statement of it.
func (r *Repository) CountBooksForUpdate(ctx context.Context, userID, id int64) (n, last int64, err error) {
	if err := r.lockUser(ctx, userID); err != nil {
		return 0, 0, err
	}
	err = r.d.QueryRow(ctx, r.db,
		`SELECT COUNT(*), COALESCE(MAX(position), 0) FROM collection_books WHERE collection_id = ?`, id).Scan(&n, &last)
	if err != nil {
		return 0, 0, fmt.Errorf("count collection books: %w", err)
	}
	return n, last, nil
}

// errAlreadyThere means a book was added while another request added it too.
var errAlreadyThere = errors.New("collections: book already there")

// AddBook inserts the book at position. It returns ErrBookNotFound if there is no
// such book.
func (r *Repository) AddBook(ctx context.Context, id, bookID, position int64, now time.Time) error {
	_, err := r.d.Exec(ctx, r.db,
		`INSERT INTO collection_books (collection_id, book_id, position, added_at) VALUES (?, ?, ?, ?)`, id, bookID, position, now)
	switch {
	case err == nil:
		return nil
	case db.IsUniqueViolation(err):
		return errAlreadyThere
	case db.IsForeignKeyViolation(err):
		return ErrBookNotFound
	default:
		return fmt.Errorf("add collection book: %w", err)
	}
}

// RemoveBook takes the book out and reports whether it was there.
func (r *Repository) RemoveBook(ctx context.Context, id, bookID int64) (bool, error) {
	res, err := r.d.Exec(ctx, r.db, `DELETE FROM collection_books WHERE collection_id = ? AND book_id = ?`, id, bookID)
	if err != nil {
		return false, fmt.Errorf("remove collection book: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("remove collection book: %w", err)
	}
	return n > 0, nil
}

// BookIDs returns one page of the books of the collection, in order. There are none if
// it is not the user's.
func (r *Repository) BookIDs(ctx context.Context, userID, id int64, limit, offset int) ([]int64, error) {
	const q = `SELECT book_id FROM collection_books
		WHERE collection_id = (SELECT id FROM collections WHERE id = ? AND user_id = ?)
		ORDER BY position, added_at, book_id LIMIT ? OFFSET ?`
	return r.ids(ctx, "list collection books", q, id, userID, limit, offset)
}

// ids returns the ids that the query q selects. op says what for, in the errors.
func (r *Repository) ids(ctx context.Context, op, q string, args ...any) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, r.d.Rebind(q), args...) //nolint:gocritic // ruleguard: the callers pass constants and placeholders.
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return ids, nil
}

// SetOrder gives the books positions 1, 2, 3... in the order of bookIDs.
func (r *Repository) SetOrder(ctx context.Context, id int64, bookIDs []int64) error {
	for start := 0; start < len(bookIDs); start += reorderChunk {
		q, args := orderQuery(id, bookIDs[start:min(start+reorderChunk, len(bookIDs))], start+1)
		//nolint:gocritic // ruleguard: orderQuery only adds placeholders and position numbers.
		if _, err := r.d.Exec(ctx, r.db, q, args...); err != nil {
			return fmt.Errorf("reorder collection: %w", err)
		}
	}
	return nil
}

// orderQuery returns the UPDATE that puts bookIDs at first, first+1... The
// positions are in the text: Postgres would take a placeholder there for a string.
func orderQuery(id int64, bookIDs []int64, first int) (q string, args []any) {
	var b strings.Builder
	b.WriteString("UPDATE collection_books SET position = CASE book_id")
	for i, bookID := range bookIDs {
		b.WriteString(" WHEN ? THEN " + strconv.Itoa(first+i))
		args = append(args, bookID)
	}
	b.WriteString(" ELSE position END WHERE collection_id = ? AND book_id IN (?" + strings.Repeat(", ?", len(bookIDs)-1) + ")")
	args = append(append(args, id), args...)
	return b.String(), args
}
