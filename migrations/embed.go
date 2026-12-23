// Package migrations holds the SQL migrations of each dialect, built into the server.
package migrations

import "embed"

// Files has one folder per dialect, named like db.Dialect, with a pair of
// NNNN_name.up.sql and NNNN_name.down.sql files for each migration.
//
//go:embed sqlite/*.sql postgres/*.sql mysql/*.sql
var Files embed.FS
