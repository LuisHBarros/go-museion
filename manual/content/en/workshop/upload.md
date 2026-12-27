# The life of an upload

Follow one EPUB from the HTTP request to a book with a cover. Every step names its function, so you can read along in the code.

## The request

`POST /library/books/upload` is registered in `ingest/upload.go`, behind `requireSudo`. `Handler.upload` does three things before it reads a file.

1. It takes a slot from `Uploads`, a `limit.Limiter`. No slot, no upload: `503`.
2. It caps the whole body with `http.MaxBytesReader`.
3. It reads the multipart form part by part, so a large file is never held in memory. `extendDeadlines` gives each part ten minutes, far more than the server's usual timeout.

For each `file` part, `upload.addFile` calls `Service.Ingest` in `ingest/service.go`.

## Temp file, hash, format

`Ingest` first reserves disk space with `Disk.Reserve`, twice the size when the active backend is the local disk. Then it creates `ingest-*` in `DATA_DIR/tmp`.

`Service.receive` copies the part into it through an `io.MultiWriter`, which computes the SHA-256 on the way. A file over the cap returns `ErrTooLarge`.

The first 512 bytes go to `detect` in `ingest/detect.go`. An EPUB is a zip whose first entry says `application/epub+zip`. The extension only decides where the bytes cannot.

## Look before storing

`Service.add` locks the storage key, `books/ab/cd/<sha256>.epub`, for the rest of the import. Without the lock, a failed import could delete the file that a second upload of the same book has just stored.

Under the lock:

- `checkNew` asks the catalog for the hash. A hit is a `DuplicateError` with the old book's id.
- `checkRoom` compares the library size with its limit.
- `parse` runs `metadata.EPUB{}.Parse`. The file came from a stranger, so a panic is recovered. Unreadable metadata is not an error.
- `buildDraft` in `ingest/draft.go` cleans the values and fills gaps from the file name.

## File first, then the book

`storeAndImport` calls `Put` on the active backend, then `ImportBook` in `library/import.go`. The order is on purpose. A file without a book is harmless. A book without its file is broken.

`ImportBook` runs one transaction, in `bookImport.run`:

1. check the genres;
2. find or create the authors, publisher and series by slug;
3. insert the book, which also writes its links and search text;
4. insert a row in `cover_jobs` with `addCoverJob`, if the file has a cover.

Two imports can race to create the same author. The loser gets `errLostRace` and the whole transaction runs again, up to five times. If the import fails for good, `storeAndImport` deletes the new file, but only when no book can be using it.

On success `Service.add` calls `covers.Wake()`, and the handler records the result for the file.

## The cover, later

The answer does not wait for the cover. `CoverWorker` in `ingest/covers.go` makes one at a time, because a large image takes a lot of memory to decode.

1. `runDue` asks `NextCoverJob` for the oldest job that is due.
2. `runJob` saves the attempt **before** it starts. An image that crashes the server does not come first again at once.
3. `readCover` opens the stored file and parses it again.
4. `decodeCover` checks the dimensions before decoding.
5. `scaleCover` makes a 600 and a 300 pixel wide image, saved as JPEG.
6. `SetCover` writes the key to the book and deletes the job.

A storage error is tried again later. A broken image gives up at once. Because the queue is a table, a restart loses nothing.

A folder scan joins the same road at `Service.Ingest`. It is in `ingest/scanner.go`.
