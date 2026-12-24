-- A uid for every book: random, unique and never used again. What must not outlive its
-- book, such as a signed link, names the uid: on SQLite, the next book can get the id
-- of a deleted one. It is an identity, not a secret.
--
-- The binary collation compares it exactly, as on the other databases.

ALTER TABLE books ADD COLUMN uid VARCHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '';
UPDATE books SET uid = MD5(CONCAT(UUID(), id)) WHERE LENGTH(uid) = 0;
CREATE UNIQUE INDEX books_uid_key ON books (uid);
