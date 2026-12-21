package settings

import (
	"context"
	"fmt"

	"go-museion/internal/platform/db"
)

// Repository reads and writes the single row of storage_settings. It does not
// validate what it is given; that is up to Service.
type Repository struct {
	db db.Querier
	d  db.Dialect
}

// NewRepository returns a Repository that runs its queries on conn, which is
// either the connection pool or a transaction from db.WithTransaction.
func NewRepository(conn db.Querier, d db.Dialect) *Repository {
	return &Repository{db: conn, d: d}
}

// Load returns the storage settings. The migration creates their row, so a
// missing one is an error.
func (r *Repository) Load(ctx context.Context) (StorageSettings, error) {
	var s StorageSettings
	err := r.d.QueryRow(ctx, r.db, `
		SELECT active_backend, s3_bucket, s3_region, s3_endpoint, s3_prefix, s3_path_style, updated_at
		FROM storage_settings WHERE id = 1`).
		Scan(&s.ActiveBackend, &s.S3.Bucket, &s.S3.Region, &s.S3.Endpoint, &s.S3.Prefix, &s.S3.PathStyle, &s.UpdatedAt)
	if err != nil {
		return StorageSettings{}, fmt.Errorf("load storage settings: %w", err)
	}
	return s, nil
}

// Save replaces the storage settings with s, including UpdatedAt.
func (r *Repository) Save(ctx context.Context, s StorageSettings) error {
	_, err := r.d.Exec(ctx, r.db, `
		UPDATE storage_settings SET active_backend = ?, s3_bucket = ?, s3_region = ?, s3_endpoint = ?,
			s3_prefix = ?, s3_path_style = ?, updated_at = ?
		WHERE id = 1`,
		s.ActiveBackend, s.S3.Bucket, s.S3.Region, s.S3.Endpoint, s.S3.Prefix, s.S3.PathStyle, s.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("save storage settings: %w", err)
	}
	return nil
}
