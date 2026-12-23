-- User management. A user with a disabled_at cannot log in, and has no sessions;
-- NULL means the account is active. It replaces the disabled flag of 0006, so that
-- there is one place that says it. last_login_at is NULL until the first login
-- after this migration.

ALTER TABLE users ADD COLUMN disabled_at DATETIME(6);
ALTER TABLE users ADD COLUMN last_login_at DATETIME(6);
UPDATE users SET disabled_at = UTC_TIMESTAMP(6) WHERE disabled = TRUE;
ALTER TABLE users DROP COLUMN disabled;
