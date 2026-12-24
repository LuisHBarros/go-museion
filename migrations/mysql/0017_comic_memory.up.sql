-- The most memory, in MiB, that comic pages take while they are read and sent. The
-- least is 50, the largest page.

ALTER TABLE server_options ADD COLUMN comic_memory_mb INTEGER NOT NULL DEFAULT 200
    CONSTRAINT server_options_comic_memory_check CHECK (comic_memory_mb BETWEEN 50 AND 4096);
