-- Library: authors, genres, publishers, series, books.
-- Slugs are derived from names by the app. They are unique except on books,
-- since one title can have several files (say, an EPUB and a PDF).
-- Deleting a row that a book still uses fails; deleting a book removes its links.

CREATE TABLE authors (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    slug        TEXT NOT NULL,
    image       TEXT NOT NULL,
    nationality TEXT NOT NULL,
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL,
    CONSTRAINT authors_slug_key UNIQUE (slug)
);

CREATE TABLE genres (
    id          INTEGER PRIMARY KEY,
    name        TEXT NOT NULL,
    slug        TEXT NOT NULL,
    description TEXT NOT NULL,
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL,
    CONSTRAINT genres_slug_key UNIQUE (slug)
);

CREATE TABLE publishers (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    slug       TEXT NOT NULL,
    logo       TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    CONSTRAINT publishers_slug_key UNIQUE (slug)
);

CREATE TABLE series (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    slug       TEXT NOT NULL,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    CONSTRAINT series_slug_key UNIQUE (slug)
);

CREATE TABLE books (
    id           INTEGER PRIMARY KEY,
    title        TEXT NOT NULL,
    sort_title   TEXT NOT NULL,
    slug         TEXT NOT NULL,
    isbn         TEXT NOT NULL,
    description  TEXT NOT NULL,
    language     TEXT NOT NULL,
    format       TEXT NOT NULL,
    storage_key  TEXT NOT NULL,
    series_id    INTEGER,
    series_index REAL NOT NULL,
    publisher_id INTEGER,
    published_at DATE,
    created_at   DATETIME NOT NULL,
    updated_at   DATETIME NOT NULL,
    CONSTRAINT books_storage_key_key UNIQUE (storage_key),
    CONSTRAINT books_format_check CHECK (format IN ('epub', 'pdf', 'cbz', 'cbr')),
    CONSTRAINT books_series_id_fk FOREIGN KEY (series_id) REFERENCES series (id),
    CONSTRAINT books_publisher_id_fk FOREIGN KEY (publisher_id) REFERENCES publishers (id)
);

-- position keeps the order the ids were given in: the main author comes first.
CREATE TABLE book_authors (
    book_id   INTEGER NOT NULL,
    author_id INTEGER NOT NULL,
    position  INTEGER NOT NULL,
    PRIMARY KEY (book_id, author_id),
    CONSTRAINT book_authors_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT book_authors_author_id_fk FOREIGN KEY (author_id) REFERENCES authors (id)
);

CREATE TABLE book_genres (
    book_id  INTEGER NOT NULL,
    genre_id INTEGER NOT NULL,
    position INTEGER NOT NULL,
    PRIMARY KEY (book_id, genre_id),
    CONSTRAINT book_genres_book_id_fk FOREIGN KEY (book_id) REFERENCES books (id) ON DELETE CASCADE,
    CONSTRAINT book_genres_genre_id_fk FOREIGN KEY (genre_id) REFERENCES genres (id)
);

CREATE INDEX books_series_id_idx ON books (series_id);
CREATE INDEX books_publisher_id_idx ON books (publisher_id);
CREATE INDEX book_authors_author_id_idx ON book_authors (author_id);
CREATE INDEX book_genres_genre_id_idx ON book_genres (genre_id);
