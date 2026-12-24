-- A uid for every book: random, unique and never used again. SQLite gives the id of
-- a deleted book to the next one, so what must not outlive its book, such as a signed
-- link, names the uid. It is an identity, not a secret.
-- SQLite cannot add a UNIQUE column, so it gets an index once the rows are filled.

ALTER TABLE books ADD COLUMN uid TEXT NOT NULL DEFAULT '';
UPDATE books SET uid = lower(hex(randomblob(16))) WHERE LENGTH(uid) = 0;
CREATE UNIQUE INDEX books_uid_key ON books (uid);
