package collections

import (
	"context"
	"fmt"
	"strings"
	"time"

	libraryapi "go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// maxFavoriteIDs is how many books one call of Service.FavoritesAmong can ask about: as
// many as a list of books can show.
const maxFavoriteIDs = libraryapi.MaxSummaries

// A favorite is a flag of a user on a book, and not a collection: that could be renamed
// or deleted, and whoever shows a heart on a cover would need its id.

// AddFavorite marks the book as a favorite of the user. One that already is keeps its
// place in the list. It returns ErrBookNotFound if there is no such book.
func (s *Service) AddFavorite(ctx context.Context, userID, bookID int64) error {
	return NewRepository(s.conn, s.dialect).AddFavorite(ctx, userID, bookID, db.Now())
}

// RemoveFavorite undoes AddFavorite. A book that is not a favorite is not an error.
func (s *Service) RemoveFavorite(ctx context.Context, userID, bookID int64) error {
	return NewRepository(s.conn, s.dialect).RemoveFavorite(ctx, userID, bookID)
}

// Favorites returns one page of the user's favorites, the newest first, and how many
// there are in all.
func (s *Service) Favorites(ctx context.Context, userID int64, limit, offset int) (books []libraryapi.BookSummary, total int64, err error) {
	repo := NewRepository(s.reads, s.dialect)
	if total, err = repo.CountFavorites(ctx, userID); err != nil {
		return nil, 0, err
	}
	ids, err := repo.FavoriteIDs(ctx, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	if books, err = s.books.Summaries(ctx, ids); err != nil {
		return nil, 0, err
	}
	return books, total, nil
}

// FavoritesAmong returns which of these books are favorites of the user, by id. It
// takes at most maxFavoriteIDs.
func (s *Service) FavoritesAmong(ctx context.Context, userID int64, bookIDs []int64) ([]int64, error) {
	if len(bookIDs) > maxFavoriteIDs {
		return nil, &InputError{Field: "book_id", Reason: fmt.Sprintf("can be given at most %d times", maxFavoriteIDs)}
	}
	if len(bookIDs) == 0 {
		return nil, nil
	}
	return NewRepository(s.reads, s.dialect).FavoritesAmong(ctx, userID, bookIDs)
}

// AddFavorite inserts the favorite unless it is there. It returns ErrBookNotFound if
// there is no such book.
func (r *Repository) AddFavorite(ctx context.Context, userID, bookID int64, now time.Time) error {
	_, err := r.d.Exec(ctx, r.db, `INSERT INTO favorites (user_id, book_id, created_at) VALUES (?, ?, ?)`, userID, bookID, now)
	switch {
	case err == nil, db.IsUniqueViolation(err):
		return nil
	case db.IsForeignKeyViolation(err):
		return ErrBookNotFound
	default:
		return fmt.Errorf("add favorite: %w", err)
	}
}

// RemoveFavorite deletes the favorite, if it is there.
func (r *Repository) RemoveFavorite(ctx context.Context, userID, bookID int64) error {
	if _, err := r.d.Exec(ctx, r.db, `DELETE FROM favorites WHERE user_id = ? AND book_id = ?`, userID, bookID); err != nil {
		return fmt.Errorf("remove favorite: %w", err)
	}
	return nil
}

// CountFavorites returns how many favorites the user has.
func (r *Repository) CountFavorites(ctx context.Context, userID int64) (int64, error) {
	var n int64
	if err := r.d.QueryRow(ctx, r.db, `SELECT COUNT(*) FROM favorites WHERE user_id = ?`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count favorites: %w", err)
	}
	return n, nil
}

// FavoriteIDs returns one page of the user's favorite books, the newest first.
func (r *Repository) FavoriteIDs(ctx context.Context, userID int64, limit, offset int) ([]int64, error) {
	return r.ids(ctx, "list favorites",
		`SELECT book_id FROM favorites WHERE user_id = ? ORDER BY created_at DESC, book_id DESC LIMIT ? OFFSET ?`,
		userID, limit, offset)
}

// FavoritesAmong returns which of these books, one at least, are favorites of the user.
func (r *Repository) FavoritesAmong(ctx context.Context, userID int64, bookIDs []int64) ([]int64, error) {
	args := []any{userID}
	for _, id := range bookIDs {
		args = append(args, id)
	}
	return r.ids(ctx, "check favorites", `SELECT book_id FROM favorites WHERE user_id = ? AND book_id IN (?`+
		strings.Repeat(", ?", len(bookIDs)-1)+`) ORDER BY book_id`, args...)
}
