-- Auth: users, sessions, API keys. Needs MySQL 8.0.16+ (enforced CHECK).
-- Usernames and emails are normalized (trimmed, lowercased) by the app before
-- they reach these tables; the UNIQUE constraints are what make duplicates
-- impossible under concurrent registrations.
--
-- The DSN needs parseTime=true so DATETIME columns scan into time.Time.
-- Hashes use ascii_bin: they are case-sensitive and never need utf8mb4.

CREATE TABLE users (
    id            BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    username      VARCHAR(64)  NOT NULL,
    email         VARCHAR(254) NOT NULL,
    password_hash VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    role          VARCHAR(16)  NOT NULL,
    created_at    DATETIME(6)  NOT NULL,
    CONSTRAINT users_username_key UNIQUE (username),
    CONSTRAINT users_email_key    UNIQUE (email),
    CONSTRAINT users_role_check   CHECK (role IN ('user', 'sudo'))
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

-- token_hash is the hex SHA-256 of the raw token; the raw token is never stored.
CREATE TABLE sessions (
    token_hash CHAR(64)    CHARACTER SET ascii COLLATE ascii_bin NOT NULL PRIMARY KEY,
    user_id    BIGINT      NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    INDEX sessions_user_id_idx (user_id),
    INDEX sessions_expires_at_idx (expires_at),
    CONSTRAINT sessions_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

CREATE TABLE api_keys (
    id           BIGINT       NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id      BIGINT       NOT NULL,
    name         VARCHAR(255) NOT NULL,
    key_hash     VARCHAR(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    last_used_at DATETIME(6)  NOT NULL,
    CONSTRAINT api_keys_key_hash_key UNIQUE (key_hash),
    INDEX api_keys_user_id_idx (user_id),
    CONSTRAINT api_keys_user_id_fk FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
