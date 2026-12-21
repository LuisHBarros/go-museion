DROP TABLE storage_settings;
ALTER TABLE books
    DROP INDEX books_cover_backend_idx,
    DROP INDEX books_storage_backend_idx,
    DROP CHECK books_cover_backend_check,
    DROP CHECK books_storage_backend_check,
    DROP COLUMN cover_backend,
    DROP COLUMN storage_backend;
