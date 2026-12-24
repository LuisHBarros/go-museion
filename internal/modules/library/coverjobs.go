package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// addCoverJob has the cover of a book made, from now on.
func addCoverJob(ctx context.Context, tx db.Querier, d db.Dialect, bookID int64) error {
	now := db.Now()
	_, err := d.Exec(ctx, tx, "INSERT INTO cover_jobs (book_id, next_attempt_at, created_at) VALUES (?, ?, ?)", bookID, now, now)
	if err != nil {
		return fmt.Errorf("add cover job: %w", err)
	}
	return nil
}

// NextCoverJob returns the cover job that has been due for the longest at this time, if any.
func (s *Service) NextCoverJob(ctx context.Context, now time.Time) (job api.CoverJob, found bool, err error) {
	err = s.dialect.QueryRow(ctx, s.conn, `
		SELECT b.id, b.uid, b.format, b.storage_key, b.storage_backend, j.attempts
		FROM cover_jobs j JOIN books b ON b.id = j.book_id
		WHERE j.next_attempt_at <= ? ORDER BY j.next_attempt_at, j.book_id LIMIT 1`, now.UTC()).
		Scan(&job.BookID, &job.BookUID, &job.Format, &job.StorageKey, &job.StorageBackend, &job.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return api.CoverJob{}, false, nil
	}
	if err != nil {
		return api.CoverJob{}, false, fmt.Errorf("query cover job: %w", err)
	}
	return job, true, nil
}

// CoverJobStates returns how many cover jobs are due, waiting for their next attempt and
// gave_up at this time, and for how long the oldest one has been due, or 0.
//
// A job that runs is saved with its next attempt, so it is waiting, or gave_up if it is the
// last one: that is what it will be if the server crashes now.
func (s *Service) CoverJobStates(ctx context.Context, now time.Time) (states map[string]int64, oldestDue time.Duration, err error) {
	now = now.UTC()
	var due, waiting, gaveUp int64
	err = s.dialect.QueryRow(ctx, s.conn, `
		SELECT COUNT(CASE WHEN next_attempt_at <= ? THEN 1 END), COUNT(CASE WHEN next_attempt_at > ? THEN 1 END),
			COUNT(*) - COUNT(next_attempt_at)
		FROM cover_jobs`, now, now).Scan(&due, &waiting, &gaveUp)
	if err != nil {
		return nil, 0, fmt.Errorf("count cover jobs: %w", err)
	}
	// Not MIN(next_attempt_at) above: SQLite returns that as text, not as a time.
	var oldest time.Time
	err = s.dialect.QueryRow(ctx, s.conn,
		"SELECT next_attempt_at FROM cover_jobs WHERE next_attempt_at <= ? ORDER BY next_attempt_at LIMIT 1", now).Scan(&oldest)
	switch {
	case err == nil:
		oldestDue = now.Sub(oldest)
	case !errors.Is(err, sql.ErrNoRows):
		return nil, 0, fmt.Errorf("query the oldest cover job: %w", err)
	}
	return map[string]int64{"due": due, "waiting": waiting, "gave_up": gaveUp}, oldestDue, nil
}

// ofBook is the condition that a cover job is of the book with an id, given twice, and a uid.
const ofBook = "book_id = ? AND EXISTS (SELECT 1 FROM books WHERE id = ? AND uid = ?)"

// SaveCoverJob records how often the job was tried, why it failed and when to try it next.
// A nil next gives up. It does nothing if the book is gone, or if the job no longer has
// was attempts: a retry asked for meanwhile is not overwritten.
func (s *Service) SaveCoverJob(ctx context.Context, job api.CoverJob, was int, next *time.Time, lastError string) error {
	var at sql.NullTime
	if next != nil {
		at = sql.NullTime{Time: next.UTC().Truncate(time.Microsecond), Valid: true}
	}
	_, err := s.dialect.Exec(ctx, s.conn, "UPDATE cover_jobs SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE attempts = ? AND "+ofBook,
		job.Attempts, at, lastError, was, job.BookID, job.BookID, job.BookUID)
	if err != nil {
		return fmt.Errorf("save cover job: %w", err)
	}
	return nil
}

// DeleteCoverJob drops the job of a book whose file has no cover.
func (s *Service) DeleteCoverJob(ctx context.Context, job api.CoverJob) error {
	if _, err := s.dialect.Exec(ctx, s.conn, "DELETE FROM cover_jobs WHERE "+ofBook, job.BookID, job.BookID, job.BookUID); err != nil {
		return fmt.Errorf("delete cover job: %w", err)
	}
	return nil
}

// RetryCoverJobs has the jobs that gave up tried again, and returns how many there are.
func (s *Service) RetryCoverJobs(ctx context.Context) (int64, error) {
	n, err := affected(s.dialect.Exec(ctx, s.conn,
		"UPDATE cover_jobs SET attempts = 0, next_attempt_at = ?, last_error = '' WHERE next_attempt_at IS NULL", db.Now()))
	if err != nil {
		return 0, fmt.Errorf("retry cover jobs: %w", err)
	}
	return n, nil
}

// SetCover records the storage key of the book's cover and the backend that holds
// it, and deletes the job that made it. It returns ErrNotFound, changing nothing, if
// there is no book with this id and uid.
func (s *Service) SetCover(ctx context.Context, bookID int64, bookUID, coverKey, backend string) error {
	if err := checkBackend("cover_backend", backend); err != nil {
		return err
	}
	return db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		n, err := affected(s.dialect.Exec(ctx, tx, "UPDATE books SET cover_key = ?, cover_backend = ?, updated_at = ? WHERE id = ? AND uid = ?",
			coverKey, backend, db.Now(), bookID, bookUID))
		if err != nil {
			return fmt.Errorf("set cover: %w", err)
		}
		if n == 0 {
			// MySQL counts the rows that changed, so the book may still be there.
			current, err := bookUIDOf(ctx, tx, s.dialect, bookID)
			if err != nil {
				return err
			}
			if current == "" || current != bookUID {
				return ErrNotFound
			}
		}
		if _, err := s.dialect.Exec(ctx, tx, "DELETE FROM cover_jobs WHERE book_id = ?", bookID); err != nil {
			return fmt.Errorf("delete cover job: %w", err)
		}
		return nil
	})
}
