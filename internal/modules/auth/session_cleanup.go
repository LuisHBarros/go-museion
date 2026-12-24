package auth

import (
	"context"
	"log/slog"
	"time"

	"go-museion/internal/platform/db"
)

// SessionCleanupInterval is how often RunSessionCleanup purges expired sessions.
const SessionCleanupInterval = 30 * time.Minute

// PurgeExpiredSessions deletes every expired session and returns how many.
func (s *Service) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	repo := NewRepository(s.conn, s.dialect)
	return repo.DeleteExpiredSessions(ctx, db.Now())
}

// RunSessionCleanup purges expired sessions once right away, then every
// interval, until ctx is cancelled. Each run also forgets failed logins that
// are older than the lockout window, and deletes old entries of the audit log. Run it in its own goroutine:
//
//	go svc.RunSessionCleanup(ctx, auth.SessionCleanupInterval, log)
//
// A failed purge is logged and retried on the next tick.
func (s *Service) RunSessionCleanup(ctx context.Context, interval time.Duration, log *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.limiter.prune(s.opts.Current().LoginLockout)
		purge(ctx, log, "expired sessions", s.PurgeExpiredSessions)
		purge(ctx, log, "old audit log entries", s.PurgeAudit)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// purge runs one purge and logs what it did. Being cancelled is not a failure.
func purge(ctx context.Context, log *slog.Logger, what string, run func(context.Context) (int64, error)) {
	n, err := run(ctx)
	switch {
	case err != nil && ctx.Err() == nil:
		log.ErrorContext(ctx, "purge "+what+" failed", "err", err)
	case n > 0:
		log.InfoContext(ctx, "purged "+what, "count", n)
	}
}
