-- Existing sessions keep their original, fixed expiration.
ALTER TABLE sessions ADD COLUMN deadline_unix BIGINT NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN ttl_seconds BIGINT NOT NULL DEFAULT 0;
