-- Storage: which backend holds each book's file and cover, and the backend the
-- sudo user chose for new files. A background job moves files between backends,
-- so a book's file and its cover can be on different ones for a while. Existing
-- books are on the local disk.
--
-- storage_settings has exactly one row, id 1. The S3 credentials are never
-- stored: they come from the environment. The VARCHAR lengths are the limits
-- the settings take; backend names use ascii_bin so that the CHECKs are exact.
-- updated_at is in UTC, as the app writes it.

ALTER TABLE books
    ADD COLUMN storage_backend VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'local', -- NOSONAR: standalone DDL requires literal backend defaults and checks.
    ADD COLUMN cover_backend   VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'local',
    ADD CONSTRAINT books_storage_backend_check CHECK (storage_backend IN ('local', 's3')),
    ADD CONSTRAINT books_cover_backend_check   CHECK (cover_backend IN ('local', 's3')),
    -- For the job, which looks for the books not yet on the target backend.
    ADD INDEX books_storage_backend_idx (storage_backend, id),
    ADD INDEX books_cover_backend_idx (cover_backend, id);

CREATE TABLE storage_settings (
    id             TINYINT       NOT NULL PRIMARY KEY DEFAULT 1,
    active_backend VARCHAR(16)   CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'local',
    s3_bucket      VARCHAR(255)  NOT NULL DEFAULT '',
    s3_region      VARCHAR(255)  NOT NULL DEFAULT '',
    s3_endpoint    VARCHAR(2048) NOT NULL DEFAULT '',
    s3_prefix      VARCHAR(512)  COLLATE utf8mb4_0900_bin NOT NULL DEFAULT '',
    s3_path_style  BOOLEAN       NOT NULL DEFAULT FALSE,
    updated_at     DATETIME(6)   NOT NULL,
    CONSTRAINT storage_settings_single_row CHECK (id = 1),
    CONSTRAINT storage_settings_active_backend_check CHECK (active_backend IN ('local', 's3'))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

INSERT INTO storage_settings (id, updated_at) VALUES (1, UTC_TIMESTAMP(6));
