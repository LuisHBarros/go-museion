package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"go-museion/internal/platform/storage"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/library/api"
)

// checkBackend returns an *InputError if name is not a storage backend.
func checkBackend(field, name string) error {
	if !api.ValidBackend(name) {
		return &InputError{Field: field, Reason: "must be local or s3"}
	}
	return nil
}

// otherBackend returns the backend that is not target. There are two; asking for
// the other one, rather than for <> target, lets the database use the backend
// indexes. A third backend would need an IN list in the queries that use it.
func otherBackend(target string) string {
	if target == api.BackendLocal {
		return api.BackendS3
	}
	return api.BackendLocal
}

// SetCover records the storage key of the book's cover and the backend that holds
// it. It returns ErrNotFound if there is no book with this id and uid.
func (s *Service) SetCover(ctx context.Context, bookID int64, bookUID, coverKey, backend string) error {
	if err := checkBackend("cover_backend", backend); err != nil {
		return err
	}
	n, err := affected(s.dialect.Exec(ctx, s.conn, "UPDATE books SET cover_key = ?, cover_backend = ?, updated_at = ? WHERE id = ? AND uid = ?",
		coverKey, backend, time.Now().UTC(), bookID, bookUID))
	if err != nil {
		return fmt.Errorf("set cover: %w", err)
	}
	if n > 0 {
		return nil
	}
	// MySQL counts the rows that changed, so the book may still be there.
	current, err := s.BookUID(ctx, bookID)
	if err != nil {
		return err
	}
	if current == "" || current != bookUID {
		return ErrNotFound
	}
	return nil
}

// MoveFile records that the file of book moved to another backend. It returns
// ErrNotFound if no book has its id, and ErrChanged, changing nothing, if another book
// has it now, or if the key or the backend is not the one in book any more. The book's
// updated_at stays.
func (s *Service) MoveFile(ctx context.Context, book api.StoredFiles, to string) error {
	if err := firstError(checkBackend("storage_backend", book.StorageBackend), checkBackend("storage_backend", to)); err != nil {
		return err
	}
	n, err := affected(s.dialect.Exec(ctx, s.conn, "UPDATE books SET storage_backend = ? WHERE id = ? AND uid = ? AND storage_key = ? AND storage_backend = ?",
		to, book.BookID, book.BookUID, book.StorageKey, book.StorageBackend))
	if err != nil {
		return fmt.Errorf("move file: %w", err)
	}
	return s.checkMoved(ctx, book.BookID, n)
}

// MoveCover is MoveFile for the cover.
func (s *Service) MoveCover(ctx context.Context, book api.StoredFiles, to string) error {
	if err := firstError(checkBackend("cover_backend", book.CoverBackend), checkBackend("cover_backend", to)); err != nil {
		return err
	}
	n, err := affected(s.dialect.Exec(ctx, s.conn, "UPDATE books SET cover_backend = ? WHERE id = ? AND uid = ? AND cover_key = ? AND cover_backend = ?",
		to, book.BookID, book.BookUID, book.CoverKey, book.CoverBackend))
	if err != nil {
		return fmt.Errorf("move cover: %w", err)
	}
	return s.checkMoved(ctx, book.BookID, n)
}

// checkMoved tells why a move changed no book, if n, the number that it did, is 0.
func (s *Service) checkMoved(ctx context.Context, bookID, n int64) error {
	if n > 0 {
		return nil
	}
	uid, err := s.BookUID(ctx, bookID)
	if err != nil {
		return err
	}
	if uid == "" {
		return ErrNotFound
	}
	return api.ErrChanged
}

// affected returns how many rows a statement changed. It takes what Exec returns.
func affected(res sql.Result, err error) (int64, error) {
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const storedFilesColumns = "SELECT id, uid, storage_key, storage_backend, cover_key, cover_backend FROM books"

// BookFiles returns where the file and cover of the book are, or ErrNotFound.
func (s *Service) BookFiles(ctx context.Context, bookID int64) (api.StoredFiles, error) {
	var f api.StoredFiles
	err := s.dialect.QueryRow(ctx, s.conn, storedFilesColumns+" WHERE id = ?", bookID).
		Scan(&f.BookID, &f.BookUID, &f.StorageKey, &f.StorageBackend, &f.CoverKey, &f.CoverBackend)
	if errors.Is(err, sql.ErrNoRows) {
		return api.StoredFiles{}, ErrNotFound
	}
	if err != nil {
		return api.StoredFiles{}, fmt.Errorf("query files of book: %w", err)
	}
	return f, nil
}

// notOnBackend is the condition that a book's file or cover is not on a backend.
// Its two arguments are both the other backend.
const notOnBackend = "(storage_backend = ? OR (cover_key <> '' AND cover_backend = ?))"

// FilesToMove returns at most limit books, by id after afterID, whose file or
// cover is not on the target backend.
func (s *Service) FilesToMove(ctx context.Context, target string, afterID int64, limit int) ([]api.StoredFiles, error) {
	if err := checkBackend("target", target); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	other := otherBackend(target)
	const filesToMoveSQL = storedFilesColumns + " WHERE id > ? AND " + notOnBackend + " ORDER BY id LIMIT ?"
	rows, err := s.dialect.Query(ctx, s.conn, filesToMoveSQL, afterID, other, other, limit)
	if err != nil {
		return nil, fmt.Errorf("list files to move: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var files []api.StoredFiles
	for rows.Next() {
		var f api.StoredFiles
		if err := rows.Scan(&f.BookID, &f.BookUID, &f.StorageKey, &f.StorageBackend, &f.CoverKey, &f.CoverBackend); err != nil {
			return nil, fmt.Errorf("list files to move: %w", err)
		}
		files = append(files, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list files to move: %w", err)
	}
	return files, nil
}

// CountFilesToMove returns how many books have their file or cover on another
// backend than target.
func (s *Service) CountFilesToMove(ctx context.Context, target string) (int64, error) {
	if err := checkBackend("target", target); err != nil {
		return 0, err
	}
	other := otherBackend(target)
	var n int64
	if err := s.dialect.QueryRow(ctx, s.conn, "SELECT COUNT(*) FROM books WHERE "+notOnBackend, other, other).Scan(&n); err != nil {
		return 0, fmt.Errorf("count files to move: %w", err)
	}
	return n, nil
}

// FileInfo describes the open object and its owning book.
type FileInfo struct {
	storage.ObjectInfo
	Book *Book
}

// errOtherBook means that the book of the request's signed link is gone, and maybe that
// another one has its id.
var errOtherBook = errors.New("library: the link is for a book that is gone")

// readerBook returns the book to read. Page requests do not need author or genre links.
//
// The guard checked a signed link against the book that had the id then. This row can be
// of the next one, so its uid must be the same, or it returns errOtherBook.
func (s *Service) readerBook(ctx context.Context, id int64) (*Book, error) {
	b, err := newRepository(s.conn, s.dialect, booksTable).getRow(ctx, id)
	linked := authapi.LinkedBook(ctx)
	if linked != "" && (errors.Is(err, ErrNotFound) || err == nil && b.UID != linked) {
		return nil, errOtherBook
	}
	return b, err
}

// BookUID returns the uid of the book, or "" if there is no such book.
func (s *Service) BookUID(ctx context.Context, bookID int64) (string, error) {
	var uid string
	err := s.dialect.QueryRow(ctx, s.conn, "SELECT uid FROM books WHERE id = ?", bookID).Scan(&uid)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("query uid of book: %w", err)
	}
	return uid, nil
}

func (s *Service) open(ctx context.Context, b *Book, backend, key string) (io.ReadSeekCloser, FileInfo, error) {
	store, err := s.stores.Get(backend)
	if err != nil {
		return nil, FileInfo{}, err
	}
	f, info, err := store.Open(ctx, key)
	return f, FileInfo{ObjectInfo: info, Book: b}, err
}

// OpenFile opens the book's original file. The caller must close it.
func (s *Service) OpenFile(ctx context.Context, id int64) (io.ReadSeekCloser, FileInfo, error) {
	b, err := s.readerBook(ctx, id)
	if err != nil {
		return nil, FileInfo{}, err
	}
	return s.open(ctx, b, b.StorageBackend, b.StorageKey)
}

// OpenCover opens one of the two sizes generated by the cover queue.
func (s *Service) OpenCover(ctx context.Context, id int64, width int) (io.ReadSeekCloser, FileInfo, error) {
	b, err := s.readerBook(ctx, id)
	if err != nil {
		return nil, FileInfo{}, err
	}
	if b.CoverKey == "" {
		return nil, FileInfo{}, ErrNotFound
	}
	key := b.CoverKey
	if width == api.CoverSmallWidth {
		key = api.CoverKeyNextTo(b.CoverKey, width)
	}
	return s.open(ctx, b, b.CoverBackend, key)
}

// TotalBytes returns the size of all book files. Manual entries, whose size is not
// known, count as 0.
func (s *Service) TotalBytes(ctx context.Context) (int64, error) {
	var n int64
	if err := s.dialect.QueryRow(ctx, s.conn, "SELECT COALESCE(SUM(size_bytes), 0) FROM books").Scan(&n); err != nil {
		return 0, fmt.Errorf("sum the size of the books: %w", err)
	}
	return n, nil
}
