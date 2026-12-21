-- Collections: personal, ordered lists of books. Deleting a user removes their
-- collections, and deleting a book removes it from every collection.
--
-- name_key is the trimmed, lowercased name: one user cannot have both "Favorites"
-- and "favorites". Positions start at 1 and can have gaps and, after concurrent
-- adds, ties; added_at and book_id break those.
--
-- name_key has a binary collation, so "Café" and "Cafe" differ, as on the other
-- databases.

CREATE TABLE collections (
    id          BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id     BIGINT NOT NULL,
    name        VARCHAR(100) NOT NULL,
    name_key    VARCHAR(100) COLLATE utf8mb4_0900_bin NOT NULL,
    description TEXT NOT NULL,
    created_at  DATETIME(6) NOT NULL,
    updated_at  DATETIME(6) NOT NULL,
    CONSTRAINT collections_user_name_key UNIQUE (user_id, name_key),
    CONSTRAINT collections_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE collection_books (
    collection_id BIGINT NOT NULL,
    book_id       BIGINT NOT NULL,
    position      INTEGER NOT NULL,
    added_at      DATETIME(6) NOT NULL,
    PRIMARY KEY (collection_id, book_id),
    CONSTRAINT collection_books_collection_id_fk FOREIGN KEY (collection_id) REFERENCES collections (id) ON DELETE CASCADE,
    CONSTRAINT collection_books_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    INDEX collection_books_position_idx (collection_id, position),
    INDEX collection_books_book_id_idx (book_id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
