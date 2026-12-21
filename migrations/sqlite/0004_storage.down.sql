DROP TABLE storage_settings;
-- SQLite refuses to drop a column that an index uses.
DROP INDEX IF EXISTS books_cover_backend_idx;
DROP INDEX IF EXISTS books_storage_backend_idx;
ALTER TABLE books DROP COLUMN cover_backend;
ALTER TABLE books DROP COLUMN storage_backend;
