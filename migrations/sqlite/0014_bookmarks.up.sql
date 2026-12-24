-- Bookmarks: places that a user marked in a book, with an optional note. Deleting the
-- user or the book removes them.
--
-- locator is as in reading_progress. percent, from 0 to 1, gives the order: the
-- locators of EPUBs cannot be sorted in SQL. Two bookmarks can be at the same place.

CREATE TABLE bookmarks (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL,
    book_id    INTEGER NOT NULL,
    locator    TEXT NOT NULL,
    percent    REAL NOT NULL,
    note       TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    CONSTRAINT bookmarks_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT bookmarks_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT bookmarks_percent_check CHECK (percent >= 0 AND percent <= 1)
);

CREATE INDEX bookmarks_place_idx ON bookmarks (user_id, book_id, percent);
CREATE INDEX bookmarks_book_id_idx ON bookmarks (book_id); -- for deleting a book
