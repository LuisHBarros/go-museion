-- Collections: personal, ordered lists of books. Deleting a user removes their
-- collections, and deleting a book removes it from every collection.
--
-- name_key is the trimmed, lowercased name: one user cannot have both "Favorites"
-- and "favorites". Positions start at 1 and can have gaps and, after concurrent
-- adds, ties; added_at and book_id break those.

CREATE TABLE collections (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL,
    name        TEXT NOT NULL,
    name_key    TEXT NOT NULL,
    description TEXT NOT NULL,
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL,
    CONSTRAINT collections_user_name_key UNIQUE (user_id, name_key),
    CONSTRAINT collections_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE collection_books (
    collection_id INTEGER NOT NULL,
    book_id       INTEGER NOT NULL,
    position      INTEGER NOT NULL,
    added_at      DATETIME NOT NULL,
    PRIMARY KEY (collection_id, book_id),
    CONSTRAINT collection_books_collection_id_fk FOREIGN KEY (collection_id) REFERENCES collections (id) ON DELETE CASCADE,
    CONSTRAINT collection_books_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE
);

CREATE INDEX collection_books_position_idx ON collection_books (collection_id, position);
CREATE INDEX collection_books_book_id_idx ON collection_books (book_id);
