package library

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpserver"
	"go-museion/internal/platform/limit"
)

const (
	// deleteAttempts is how often deleteBook starts over because the files of the book
	// moved, or got a cover, meanwhile. That happens once or twice in the life of a book.
	deleteAttempts = 5
	// deleteFilesTimeout is below the server's write timeout, so the client gets its answer.
	deleteFilesTimeout = 7 * time.Second
	// deleteLockWait leaves time for the deleting before the server's write timeout.
	deleteLockWait = 2 * time.Second
)

// Does not compile if the client could no longer get the answer.
const _ = uint64(httpserver.WriteTimeout - deleteLockWait - time.Second)

// deleteBook deletes the book with this id, then its file and covers. A file that cannot
// be deleted is logged and left for the cleanup of files without a book. The file of a
// manual entry was not put there by the server, so it stays.
func (s *Service) deleteBook(ctx context.Context, id int64) error {
	book, err := s.BookFiles(ctx, id)
	if err != nil {
		return err
	}
	// An import of the same file waits until the old one is gone, or it could store the
	// file, or find it there, just before it is deleted here. A move waits too.
	unlock, err := s.lockForDelete(ctx, book.StorageKey)
	if err != nil {
		return err
	}
	defer unlock()
	uid := book.BookUID
	for range deleteAttempts {
		if book, err = s.BookFiles(ctx, id); err != nil {
			return err
		}
		if book.BookUID != uid {
			return ErrNotFound // deleted while this waited, and its id given to another one
		}
		// Only if its files are still where they were read to be.
		n, err := affected(s.dialect.Exec(ctx, s.conn,
			"DELETE FROM books WHERE id = ? AND uid = ? AND storage_backend = ? AND cover_key = ? AND cover_backend = ?",
			id, uid, book.StorageBackend, book.CoverKey, book.CoverBackend))
		if err != nil {
			return fmt.Errorf("delete book: %w", err)
		}
		if n > 0 {
			s.deleteFiles(ctx, book)
			return nil
		}
	}
	return fmt.Errorf("delete book %d: its files kept moving", id)
}

// lockForDelete takes the lock of key. It returns limit.ErrBusy if that takes too long,
// and the error of ctx if that ends first.
func (s *Service) lockForDelete(ctx context.Context, key string) (unlock func(), err error) {
	wait, cancel := context.WithTimeout(ctx, deleteLockWait)
	defer cancel()
	unlock, err = s.stores.LockKey(wait, key)
	if err != nil && ctx.Err() == nil {
		return nil, limit.ErrBusy
	}
	return unlock, err
}

// deleteFiles deletes the file and covers of a book that is gone.
func (s *Service) deleteFiles(ctx context.Context, book api.StoredFiles) {
	// The book is gone, so this must not stop when the client goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deleteFilesTimeout)
	defer cancel()
	if strings.HasPrefix(book.StorageKey, api.BookKeyPrefix) {
		s.deleteFile(ctx, book.StorageBackend, book.StorageKey)
	}
	if !strings.HasPrefix(book.CoverKey, api.CoverKeyPrefix) {
		return
	}
	s.deleteFile(ctx, book.CoverBackend, book.CoverKey)
	if small := api.CoverKeyNextTo(book.CoverKey, api.CoverSmallWidth); small != book.CoverKey {
		s.deleteFile(ctx, book.CoverBackend, small)
	}
}

func (s *Service) deleteFile(ctx context.Context, backend, key string) {
	store, err := s.stores.Get(backend)
	if err == nil {
		err = store.Delete(ctx, key)
	}
	if err != nil {
		s.log.WarnContext(ctx, "could not delete a file of a deleted book", "backend", backend, "key", key, "err", err)
	}
}

// KeysInUse returns which of the keys a book records on this backend. The small cover is in
// use if a book records the large one next to it. The keys must not be more than a few
// hundred.
func (s *Service) KeysInUse(ctx context.Context, backend string, keys []string) (map[string]bool, error) {
	if err := checkBackend("backend", backend); err != nil {
		return nil, err
	}
	used := make(map[string]bool, len(keys))
	if len(keys) == 0 {
		return used, nil
	}
	// The recorded key that each key depends on: itself, and for covers the large one.
	files, covers := []any{backend}, []any{backend}
	for _, key := range keys {
		files = append(files, key)
		covers = append(covers, key, api.CoverKeyNextTo(key, api.CoverLargeWidth))
	}
	recorded := make(map[string]bool, len(keys))
	err := errors.Join(
		s.addKeys(ctx, recorded, "SELECT storage_key FROM books WHERE storage_backend = ? AND storage_key IN ("+placeholders(len(files)-1)+")", files),
		s.addKeys(ctx, recorded, "SELECT cover_key FROM books WHERE cover_backend = ? AND cover_key IN ("+placeholders(len(covers)-1)+")", covers),
	)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		small := key == api.CoverKeyNextTo(key, api.CoverSmallWidth)
		used[key] = recorded[key] || small && recorded[api.CoverKeyNextTo(key, api.CoverLargeWidth)]
	}
	return used, nil
}

// addKeys adds the keys that the query returns to keys.
func (s *Service) addKeys(ctx context.Context, keys map[string]bool, query string, args []any) error {
	//nolint:gocritic // ruleguard: KeysInUse only adds placeholders to a constant.
	rows, err := s.dialect.Query(ctx, s.conn, query, args...)
	if err != nil {
		return fmt.Errorf("query keys in use: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return fmt.Errorf("query keys in use: %w", err)
		}
		keys[key] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("query keys in use: %w", err)
	}
	return nil
}

// TotalSize returns the size of the files of all books, in bytes. Manual entries, whose
// size is not known, count as 0.
func (s *Service) TotalSize(ctx context.Context) (int64, error) {
	var n int64
	if err := s.conn.QueryRowContext(ctx, "SELECT COALESCE(SUM(size_bytes), 0) FROM books").Scan(&n); err != nil {
		return 0, fmt.Errorf("sum the sizes of the books: %w", err)
	}
	return n, nil
}
