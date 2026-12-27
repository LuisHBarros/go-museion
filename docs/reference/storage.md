# Storage

Book files and covers go to the local disk (`DATA_DIR`) or to an S3 bucket. This page is for whoever runs the server.

The `sudo` user picks the **active** backend through the API (`PUT /settings/storage`); new files and covers go there. Each book records which backend holds its file and which holds its cover, so existing files stay readable after a switch.

## S3

- S3 works with AWS and S3-compatible services (MinIO, R2, B2, ...) through `endpoint` and `path_style`. Without an endpoint, a region is needed (in the settings or from `AWS_REGION`).
- The credentials are **never stored in the database nor sent over the API**. They come from the standard AWS sources: `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, `~/.aws`, or an IAM role.
- Changing the S3 settings or making S3 active first checks the bucket: it must be reachable and writable (a small probe object is written and deleted). Nothing is saved if that fails.
- The bucket, endpoint and prefix can't change while files are on S3 (`409`): make local active and move them back first. The S3 settings can't be removed while S3 is active.
- If S3 can't be used at startup, the error is logged and new files go to the local disk; `backend_in_use` and `s3_error` show it until the settings are saved again.
- Large files are sent as multipart uploads. On a production bucket, add a lifecycle rule that aborts incomplete multipart uploads, to clean up any whose abort failed.

## Moving files

A background job moves every book's file and covers to the active backend (the target must be the active one). `sudo` starts it with `POST /settings/storage/migrate`, reads its progress with `GET` and cancels it with `DELETE`.

- Each file is copied, its size (and SHA-256, for book files) checked, the book updated, and only then is the original deleted.
- A book that fails is left where it is and counted; the job goes on. If the local disk gets full, the whole move stops as `failed`.
- If a book's file or cover changes during its move, both copies are kept and the book counts as failed; start the move again to retry.
- One move runs at a time, and the storage settings can't change meanwhile.
- A cancelled or interrupted move resumes where it stopped when started again. A shutdown cancels the move.
- The files of manual entries move too.

## Deleting files

Deleting a book deletes its file and covers. The file of a manual entry is not the server's, so it stays. If the storage fails, the book is gone and its files are left for the cleanup.

## Cleanup

Crashes, failed deletes and interrupted moves leave files that no book uses. `POST /settings/storage/cleanup` counts them, and with `"dry_run": false` deletes them. `GET` on the same path shows the progress.

- It only looks under `books/` and `covers/`.
- It keeps every file from the last 24 hours.
- It stops without deleting anything if over 20% of the files of a backend would go, and either that is over 50 files or no file there older than 24 hours has a book. Set `force` to true to delete them anyway.
- A cleanup and a file move never run together.

> **Warning:** the cleanup trusts the database. After restoring an old backup, every newer file looks unused: turn `cleanup_interval_hours` off right after the start, see [Restore](backup.md#restore). Never let two servers share a bucket **and** prefix, or a `DATA_DIR`: each would delete the other's files.

The server can also clean up by itself, every `cleanup_interval_hours` (off by default, see [server options](settings.md)). The first scheduled cleanup comes a whole interval after the server starts, and a restart begins the wait again. So a server that is restarted more often than `cleanup_interval_hours` never cleans up by itself.
