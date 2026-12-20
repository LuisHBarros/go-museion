ALTER TABLE books
    DROP INDEX books_sha256_key,
    DROP COLUMN cover_key,
    DROP COLUMN original_name,
    DROP COLUMN size_bytes,
    DROP COLUMN sha256;
