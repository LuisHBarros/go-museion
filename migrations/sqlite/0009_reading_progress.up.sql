-- Reading progress: where each user is in each book. Deleting the user or the book
-- removes it.
--
-- locator is "cfi:<EPUB CFI>" or "page:<number>", at most 1024 characters; the app
-- checks it against the format of the book. percent goes from 0 to 1.

CREATE TABLE reading_progress (
    user_id    INTEGER NOT NULL,
    book_id    INTEGER NOT NULL,
    locator    TEXT NOT NULL,
    percent    REAL NOT NULL,
    finished   BOOLEAN NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL,
    PRIMARY KEY (user_id, book_id),
    CONSTRAINT reading_progress_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT reading_progress_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT reading_progress_percent_check CHECK (percent >= 0 AND percent <= 1),
    CONSTRAINT reading_progress_finished_check CHECK (finished IN (0, 1))
);

CREATE INDEX reading_progress_recent_idx ON reading_progress (user_id, finished, updated_at);
CREATE INDEX reading_progress_book_id_idx ON reading_progress (book_id); -- for deleting a book
