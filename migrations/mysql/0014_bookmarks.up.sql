-- Bookmarks: places that a user marked in a book, with an optional note. Deleting the
-- user or the book removes them.
--
-- locator is as in reading_progress. percent, from 0 to 1, gives the order: the
-- locators of EPUBs cannot be sorted in SQL. Two bookmarks can be at the same place.

CREATE TABLE bookmarks (
    id         BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id    BIGINT NOT NULL,
    book_id    BIGINT NOT NULL,
    locator    VARCHAR(1024) COLLATE utf8mb4_0900_bin NOT NULL,
    percent    DOUBLE NOT NULL,
    note       VARCHAR(1000) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT bookmarks_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT bookmarks_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT bookmarks_percent_check CHECK (percent >= 0 AND percent <= 1),
    INDEX bookmarks_place_idx (user_id, book_id, percent),
    INDEX bookmarks_book_id_idx (book_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
