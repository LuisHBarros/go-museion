DROP TABLE storage_settings;
DROP INDEX books_cover_backend_idx;
DROP INDEX books_storage_backend_idx;
ALTER TABLE books
    DROP CONSTRAINT books_cover_backend_check,
    DROP CONSTRAINT books_storage_backend_check,
    DROP COLUMN cover_backend,
    DROP COLUMN storage_backend;
