-- Storage: which backend holds each book's file and cover, and the backend the
-- sudo user chose for new files. A background job moves files between backends,
-- so a book's file and its cover can be on different ones for a while. Existing
-- books are on the local disk.
--
-- storage_settings has exactly one row, id 1. The S3 credentials are never
-- stored: they come from the environment. Booleans are 0 or 1.

ALTER TABLE books ADD COLUMN storage_backend TEXT NOT NULL DEFAULT 'local' -- NOSONAR: standalone DDL requires literal backend defaults and checks.
    CONSTRAINT books_storage_backend_check CHECK (storage_backend IN ('local', 's3'));
ALTER TABLE books ADD COLUMN cover_backend TEXT NOT NULL DEFAULT 'local'
    CONSTRAINT books_cover_backend_check CHECK (cover_backend IN ('local', 's3'));

-- For the job, which looks for the books not yet on the target backend.
CREATE INDEX books_storage_backend_idx ON books (storage_backend, id);
CREATE INDEX books_cover_backend_idx   ON books (cover_backend, id);

CREATE TABLE storage_settings (
    id             INTEGER  PRIMARY KEY,
    active_backend TEXT     NOT NULL DEFAULT 'local',
    s3_bucket      TEXT     NOT NULL DEFAULT '',
    s3_region      TEXT     NOT NULL DEFAULT '',
    s3_endpoint    TEXT     NOT NULL DEFAULT '',
    s3_prefix      TEXT     NOT NULL DEFAULT '',
    s3_path_style  BOOLEAN  NOT NULL DEFAULT 0,
    updated_at     DATETIME NOT NULL,
    CONSTRAINT storage_settings_single_row CHECK (id = 1),
    CONSTRAINT storage_settings_active_backend_check CHECK (active_backend IN ('local', 's3')),
    CONSTRAINT storage_settings_s3_path_style_check CHECK (s3_path_style IN (0, 1))
);

INSERT INTO storage_settings (id, updated_at) VALUES (1, CURRENT_TIMESTAMP);
