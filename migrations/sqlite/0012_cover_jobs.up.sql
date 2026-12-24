-- Cover jobs: the books that still need a cover. The table only says which; the worker
-- reads the image again from the stored file. A job is created with its book and deleted
-- with its cover, so a crash loses neither.
--
-- next_attempt_at is NULL once the worker gave up. last_error then says why.
--
-- The covers lost before this table existed are made up for: each imported book without
-- a cover gets a job. The worker deletes those of files that have none.

CREATE TABLE cover_jobs (
    book_id         INTEGER  PRIMARY KEY,
    attempts        INTEGER  NOT NULL DEFAULT 0,
    next_attempt_at DATETIME,
    last_error      TEXT     NOT NULL DEFAULT '',
    created_at      DATETIME NOT NULL,
    CONSTRAINT cover_jobs_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE
);

CREATE INDEX cover_jobs_next_attempt_idx ON cover_jobs (next_attempt_at);

INSERT INTO cover_jobs (book_id, next_attempt_at, created_at)
SELECT id, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP FROM books WHERE sha256 IS NOT NULL AND LENGTH(cover_key) = 0;
