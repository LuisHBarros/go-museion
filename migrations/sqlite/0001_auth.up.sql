-- Auth: users, sessions.
-- Usernames and emails are normalized (trimmed, lowercased) by the app before
-- they reach these tables; the UNIQUE constraints are what make duplicates
-- impossible under concurrent registrations.
--
-- Timestamps are declared DATETIME so modernc.org/sqlite parses them back
-- into time.Time. Foreign keys are only enforced when the connection enables
-- them, e.g. DSN "file:museion.db?_pragma=foreign_keys(1)".

CREATE TABLE users (
    id            INTEGER  PRIMARY KEY,  -- rowid alias, works with LastInsertId
    username      TEXT     NOT NULL UNIQUE,
    email         TEXT     NOT NULL UNIQUE,
    password_hash TEXT     NOT NULL,
    role          TEXT     NOT NULL CHECK (role IN ('user', 'sudo')),
    created_at    DATETIME NOT NULL
);

-- token_hash is the hex SHA-256 of the raw token; the raw token is never stored.
CREATE TABLE sessions (
    token_hash TEXT     PRIMARY KEY,
    user_id    INTEGER  NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at DATETIME NOT NULL
);

CREATE INDEX sessions_user_id_idx    ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
