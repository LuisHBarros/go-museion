-- Ingest: the file each book was imported from, and its cover.
-- sha256 is NULL for books that were not imported from a file; any number of
-- rows can be NULL.
--
-- The hash and the cover's storage key use a binary collation, as in 0002. One
-- statement, so that a failure leaves nothing half done.

ALTER TABLE books
    ADD COLUMN sha256        VARCHAR(64) COLLATE utf8mb4_0900_bin,
    ADD COLUMN size_bytes    BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN original_name VARCHAR(255) NOT NULL DEFAULT '',
    ADD COLUMN cover_key     VARCHAR(512) COLLATE utf8mb4_0900_bin NOT NULL DEFAULT '',
    ADD CONSTRAINT books_sha256_key UNIQUE (sha256);
