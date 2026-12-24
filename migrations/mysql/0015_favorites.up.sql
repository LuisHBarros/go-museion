-- Favorites: the books each user marked with a heart. Deleting the user or the book
-- removes them.

CREATE TABLE favorites (
    user_id    BIGINT NOT NULL,
    book_id    BIGINT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (user_id, book_id),
    CONSTRAINT favorites_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT favorites_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    INDEX favorites_recent_idx (user_id, created_at),
    INDEX favorites_book_id_idx (book_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
