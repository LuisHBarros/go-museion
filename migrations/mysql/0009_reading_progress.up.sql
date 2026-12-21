-- Reading progress: where each user is in each book. Deleting the user or the book
-- removes it.
--
-- locator is "cfi:<EPUB CFI>" or "page:<number>", at most 1024 characters; the app
-- checks it against the format of the book. percent goes from 0 to 1.

CREATE TABLE reading_progress (
    user_id    BIGINT NOT NULL,
    book_id    BIGINT NOT NULL,
    locator    VARCHAR(1024) COLLATE utf8mb4_0900_bin NOT NULL,
    percent    DOUBLE NOT NULL,
    finished   BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (user_id, book_id),
    INDEX reading_progress_recent_idx (user_id, finished, updated_at),
    INDEX reading_progress_book_id_idx (book_id),
    CONSTRAINT reading_progress_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT reading_progress_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT reading_progress_percent_check CHECK (percent >= 0 AND percent <= 1),
    CONSTRAINT reading_progress_finished_check CHECK (finished IN (0, 1))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
