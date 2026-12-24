DROP INDEX books_cover_key_idx ON books;
ALTER TABLE server_options DROP CHECK server_options_cleanup_interval_check;
ALTER TABLE server_options DROP COLUMN cleanup_interval_hours;
