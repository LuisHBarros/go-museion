-- SQLite refuses to drop a column that an index uses.
DROP INDEX IF EXISTS books_sha256_key;
ALTER TABLE books DROP COLUMN cover_key;
ALTER TABLE books DROP COLUMN original_name;
ALTER TABLE books DROP COLUMN size_bytes;
ALTER TABLE books DROP COLUMN sha256;
