-- SQLite refuses to drop a column that an index uses.
DROP INDEX IF EXISTS books_uid_key;
ALTER TABLE books DROP COLUMN uid;
