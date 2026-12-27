# Ingest

Ingest turns a file into a book, from an upload or a folder scan. This page is for whoever adds books to the server. Only `sudo` can do that.

## How a file becomes a book

1. Stream the file to a temp folder (`DATA_DIR/tmp`), hashing it (SHA-256) as it is copied.
2. Detect the format from its first bytes, and the extension when needed.
3. Skip it if a book with the same hash exists (duplicate).
4. Read metadata: EPUB OPF, PDF info/XMP, ComicInfo.xml in CBZ/CBR. What the file does not say (title, series, number, date) is guessed from the file name where possible (e.g. `Series Name v03 (2021).cbz`). Authors are not guessed.
5. Store the file at `books/<ab>/<cd>/<sha256>.<format>` on the [active storage backend](storage.md).
6. Create the book, finding or creating its authors, publisher and series by slug, in one transaction.
7. Have its cover made in the background.

A file whose metadata cannot be read is still added, named after the file.

## Covers

If the file has a cover, the server makes it from the stored file, as `covers/<book uid>/<random>/300.jpg` and `600.jpg`, one book at a time. Covers made by earlier versions stay where they are.

The list of covers to make is in the database, so it survives a restart. A cover that fails is tried again after 1 minute, 5 minutes, 30 minutes, 2 hours and 12 hours, and then given up. A broken file or image is given up at once. `POST /library/covers/retry` tries the ones that were given up again.

## Uploads

`POST /library/books/upload` takes a multipart form with one or more `file` parts. A `genre_ids` field, if sent, must come first and applies to all files.

- The answer says what happened to each file. An upload is not all or nothing.
- A file can have at most `upload_max_mb`, see [server options](settings.md).
- Only a few uploads run at once (`UPLOAD_MAX_CONCURRENT`); one more gets `503`.
- A file is refused when the disk or the library is full. See [Configuration](configuration.md).

## Folder scans

A scan adds the books in the folders of `LIBRARY_PATHS` and in the folders inside them. Scanned folders are only read, never changed.

- `POST /library/scan` starts a scan and answers when it ends. The server can also scan on a schedule (`scan_interval_minutes` or `SCAN_INTERVAL`).
- A scan looks at `.epub`, `.pdf`, `.cbz` and `.cbr` files. It skips hidden files and folders, and links inside the folders.
- Files that the library already has are read but not copied again.
- One scan runs at a time; a second request answers `409`.
- A scan stops when there is no room for more books.
- A book that was deleted comes back with the next scan while its file is still in the folder.
- A scan that was started with `POST /library/scan` stops if the client goes away.
