-- Library: authors, genres, publishers, series, books.
-- Slugs are derived from names by the app. They are unique except on books,
-- since one title can have several files (say, an EPUB and a PDF).
-- Deleting a row that a book still uses fails; deleting a book removes its links.
--
-- Slugs and storage keys use a binary collation, so they compare exactly, as on
-- the other databases. VARCHAR lengths match the limits in library/input.go.

CREATE TABLE authors (
    id          BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    name        VARCHAR(255) NOT NULL,
    slug        VARCHAR(255) COLLATE utf8mb4_0900_bin NOT NULL,
    image       VARCHAR(512) NOT NULL,
    nationality VARCHAR(2) NOT NULL,
    created_at  DATETIME(6) NOT NULL,
    updated_at  DATETIME(6) NOT NULL,
    CONSTRAINT authors_slug_key UNIQUE (slug)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE genres (
    id          BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    name        VARCHAR(255) NOT NULL,
    slug        VARCHAR(255) COLLATE utf8mb4_0900_bin NOT NULL,
    description TEXT NOT NULL,
    created_at  DATETIME(6) NOT NULL,
    updated_at  DATETIME(6) NOT NULL,
    CONSTRAINT genres_slug_key UNIQUE (slug)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE publishers (
    id         BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    name       VARCHAR(255) NOT NULL,
    slug       VARCHAR(255) COLLATE utf8mb4_0900_bin NOT NULL,
    logo       VARCHAR(512) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT publishers_slug_key UNIQUE (slug)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE series (
    id         BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    name       VARCHAR(255) NOT NULL,
    slug       VARCHAR(255) COLLATE utf8mb4_0900_bin NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    CONSTRAINT series_slug_key UNIQUE (slug)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE books (
    id           BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    title        VARCHAR(500) NOT NULL,
    sort_title   VARCHAR(500) NOT NULL,
    slug         VARCHAR(500) COLLATE utf8mb4_0900_bin NOT NULL,
    isbn         VARCHAR(32) NOT NULL,
    description  TEXT NOT NULL,
    language     VARCHAR(35) NOT NULL,
    format       VARCHAR(16) NOT NULL,
    storage_key  VARCHAR(512) COLLATE utf8mb4_0900_bin NOT NULL,
    series_id    BIGINT,
    series_index DOUBLE NOT NULL,
    publisher_id BIGINT,
    published_at DATE,
    created_at   DATETIME(6) NOT NULL,
    updated_at   DATETIME(6) NOT NULL,
    CONSTRAINT books_storage_key_key UNIQUE (storage_key),
    CONSTRAINT books_format_check CHECK (format IN ('epub', 'pdf', 'cbz', 'cbr')),
    CONSTRAINT books_series_id_fk FOREIGN KEY (series_id) REFERENCES series (id),
    CONSTRAINT books_publisher_id_fk FOREIGN KEY (publisher_id) REFERENCES publishers (id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

-- position keeps the order the ids were given in: the main author comes first.
CREATE TABLE book_authors (
    book_id   BIGINT NOT NULL,
    author_id BIGINT NOT NULL,
    position  INTEGER NOT NULL,
    PRIMARY KEY (book_id, author_id),
    CONSTRAINT book_authors_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT book_authors_author_id_fk FOREIGN KEY (author_id) REFERENCES authors (id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE book_genres (
    book_id  BIGINT NOT NULL,
    genre_id BIGINT NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (book_id, genre_id),
    CONSTRAINT book_genres_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT book_genres_genre_id_fk FOREIGN KEY (genre_id) REFERENCES genres (id)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
