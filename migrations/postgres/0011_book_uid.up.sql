-- A uid for every book: random, unique and never used again. What must not outlive its
-- book, such as a signed link, names the uid: on SQLite, the next book can get the id
-- of a deleted one. It is an identity, not a secret.

ALTER TABLE books ADD COLUMN uid TEXT NOT NULL DEFAULT '';
UPDATE books SET uid = md5(random()::text || clock_timestamp()::text || id::text) WHERE LENGTH(uid) = 0;
CREATE UNIQUE INDEX books_uid_key ON books (uid);
