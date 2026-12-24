-- Favorites: the books each user marked with a heart. Deleting the user or the book
-- removes them.

CREATE TABLE favorites (
    user_id    BIGINT NOT NULL,
    book_id    BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (user_id, book_id),
    CONSTRAINT favorites_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT favorites_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE
);

CREATE INDEX favorites_recent_idx ON favorites (user_id, created_at);
CREATE INDEX favorites_book_id_idx ON favorites (book_id); -- for deleting a book
