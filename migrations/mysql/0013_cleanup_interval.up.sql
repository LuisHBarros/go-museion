-- Cleanup of the files that no book uses: how often it runs by itself. 0, the default,
-- turns it off: after restoring an old database, every newer file looks unused.
--
-- The index is for that cleanup, which looks up the book of every cover file.

ALTER TABLE server_options ADD COLUMN cleanup_interval_hours INTEGER NOT NULL DEFAULT 0
    CONSTRAINT server_options_cleanup_interval_check CHECK (cleanup_interval_hours BETWEEN 0 AND 720);
CREATE INDEX books_cover_key_idx ON books (cover_key);
