-- Ingest: the file each book was imported from, and its cover.
-- sha256 is NULL for books that were not imported from a file; any number of
-- rows can be NULL.

ALTER TABLE books
    ADD COLUMN sha256        TEXT,
    ADD COLUMN size_bytes    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN original_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN cover_key     TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT books_sha256_key UNIQUE (sha256);
