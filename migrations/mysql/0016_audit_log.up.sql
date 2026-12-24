-- Audit log: what each sudo did to the accounts and the settings. The server
-- deletes old rows.
--
-- The names are copies and nothing here is a foreign key, so a row still makes sense
-- after its users are deleted. A change to the settings has no target user. detail is the
-- new role, or the names of the options that changed; it never holds a password or a token.

CREATE TABLE audit_log (
    id          BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    created_at  DATETIME(6) NOT NULL,
    actor_id    BIGINT NOT NULL,
    actor_name  VARCHAR(64) NOT NULL,
    action      VARCHAR(32) NOT NULL,
    target_id   BIGINT, -- NULL for the settings
    target_name VARCHAR(64) NOT NULL,
    detail      VARCHAR(255) NOT NULL,
    client_ip   VARCHAR(255) NOT NULL,
    INDEX audit_log_created_at_idx (created_at)
) ENGINE = InnoDB DEFAULT CHARSET = utf8mb4 COLLATE = utf8mb4_0900_ai_ci;
