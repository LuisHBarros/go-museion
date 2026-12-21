-- Server options: what a sudo user can change while the server runs, apart from
-- storage. server_options has exactly one row, id 1.
--
-- upload_max_mb and scan_interval_minutes are NULL until sudo saves a value: the
-- server then uses UPLOAD_MAX_MB and SCAN_INTERVAL from the environment. A
-- scan_interval_minutes of 0 turns scheduled scans off.
--
-- Existing installs get registration_mode 'closed': once a user exists, new
-- accounts need sudo to open registration.
--
-- server_name holds at most 60 characters, the limit the app checks;
-- registration_mode uses ascii_bin so that its CHECK is exact. updated_at is in
-- UTC, as the app writes it.

CREATE TABLE server_options (
    id                    TINYINT     NOT NULL PRIMARY KEY DEFAULT 1,
    server_name           VARCHAR(60) NOT NULL DEFAULT 'Museion',
    registration_mode     VARCHAR(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT 'closed',
    upload_max_mb         INTEGER,
    scan_interval_minutes INTEGER,
    session_ttl_hours     INTEGER     NOT NULL DEFAULT 3,
    login_max_attempts    INTEGER     NOT NULL DEFAULT 5,
    login_lockout_minutes INTEGER     NOT NULL DEFAULT 15,
    updated_at            DATETIME(6) NOT NULL,
    CONSTRAINT server_options_single_row CHECK (id = 1),
    CONSTRAINT server_options_registration_mode_check CHECK (registration_mode IN ('open', 'closed')),
    CONSTRAINT server_options_upload_max_mb_check CHECK (upload_max_mb >= 1),
    CONSTRAINT server_options_scan_interval_check CHECK (scan_interval_minutes = 0 OR scan_interval_minutes BETWEEN 15 AND 10080),
    CONSTRAINT server_options_session_ttl_check CHECK (session_ttl_hours BETWEEN 1 AND 720),
    CONSTRAINT server_options_login_attempts_check CHECK (login_max_attempts BETWEEN 3 AND 50),
    CONSTRAINT server_options_lockout_check CHECK (login_lockout_minutes BETWEEN 1 AND 1440)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;

INSERT INTO server_options (id, updated_at) VALUES (1, UTC_TIMESTAMP(6));
