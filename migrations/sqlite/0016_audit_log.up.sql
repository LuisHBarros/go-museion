-- Audit log: what each sudo did to the accounts and the settings. The server
-- deletes old rows.
--
-- The names are copies and nothing here is a foreign key, so a row still makes sense
-- after its users are deleted. A change to the settings has no target user. detail is the
-- new role, or the names of the options that changed; it never holds a password or a token.

CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY,
    created_at  DATETIME NOT NULL,
    actor_id    INTEGER NOT NULL,
    actor_name  TEXT NOT NULL,
    action      TEXT NOT NULL,
    target_id   INTEGER, -- NULL for the settings
    target_name TEXT NOT NULL,
    detail      TEXT NOT NULL,
    client_ip   TEXT NOT NULL
);

CREATE INDEX audit_log_created_at_idx ON audit_log (created_at);
