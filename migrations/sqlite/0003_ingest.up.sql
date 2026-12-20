-- Ingest: the file each book was imported from, and its cover.
-- sha256 is NULL for books that were not imported from a file; any number of
-- rows can be NULL. SQLite cannot add a UNIQUE column, so it gets an index.

ALTER TABLE books ADD COLUMN sha256 TEXT;
ALTER TABLE books ADD COLUMN size_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE books ADD COLUMN original_name TEXT NOT NULL DEFAULT '';
ALTER TABLE books ADD COLUMN cover_key TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX books_sha256_key ON books (sha256);
