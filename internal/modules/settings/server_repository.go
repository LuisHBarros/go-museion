package settings

import (
	"context"
	"database/sql"
	"fmt"

	"go-museion/internal/platform/db"
)

// ServerRepository reads and writes the single row of server_options. It does
// not validate what it is given; that is up to ServerOptions.
type ServerRepository struct {
	db db.Querier
	d  db.Dialect
}

// NewServerRepository returns a ServerRepository that runs its queries on conn,
// which is either the connection pool or a transaction from db.WithTransaction.
func NewServerRepository(conn db.Querier, d db.Dialect) *ServerRepository {
	return &ServerRepository{db: conn, d: d}
}

// Load returns the saved server options. The migration creates their row, so a
// missing one is an error.
func (r *ServerRepository) Load(ctx context.Context) (SavedServerOptions, error) {
	var (
		s                  SavedServerOptions
		uploadMB, scanMins sql.NullInt64
	)
	err := r.d.QueryRow(ctx, r.db, `
		SELECT server_name, registration_mode, upload_max_mb, scan_interval_minutes,
			session_ttl_hours, login_max_attempts, login_lockout_minutes, cleanup_interval_hours,
			comic_memory_mb, updated_at
		FROM server_options WHERE id = 1`).
		Scan(&s.ServerName, &s.RegistrationMode, &uploadMB, &scanMins,
			&s.SessionTTLHours, &s.LoginMaxAttempts, &s.LoginLockoutMinutes, &s.CleanupIntervalHours,
			&s.ComicMemoryMB, &s.UpdatedAt)
	if err != nil {
		return SavedServerOptions{}, fmt.Errorf("load server options: %w", err)
	}
	if uploadMB.Valid {
		s.UploadMaxMB = &uploadMB.Int64
	}
	if scanMins.Valid {
		s.ScanIntervalMinutes = &scanMins.Int64
	}
	return s, nil
}

// Save replaces the server options with s, including UpdatedAt.
func (r *ServerRepository) Save(ctx context.Context, s SavedServerOptions) error {
	_, err := r.d.Exec(ctx, r.db, `
		UPDATE server_options SET server_name = ?, registration_mode = ?, upload_max_mb = ?,
			scan_interval_minutes = ?, session_ttl_hours = ?, login_max_attempts = ?,
			login_lockout_minutes = ?, cleanup_interval_hours = ?,
			comic_memory_mb = ?, updated_at = ?
		WHERE id = 1`,
		s.ServerName, s.RegistrationMode, nullInt(s.UploadMaxMB), nullInt(s.ScanIntervalMinutes),
		s.SessionTTLHours, s.LoginMaxAttempts, s.LoginLockoutMinutes, s.CleanupIntervalHours,
		s.ComicMemoryMB, s.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("save server options: %w", err)
	}
	return nil
}

func nullInt(p *int64) sql.NullInt64 {
	if p == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *p, Valid: true}
}
