# Routes

This page lists every route of the server: what it takes, who may call it and what it
answers. It is for people who write a client or a script.

[`api/openapi.yaml`](../../api/openapi.yaml), which the server serves at `/openapi.yaml`,
describes every field of the API.

## How to call the API

Log in with `POST /auth/login` and send the token as `Authorization: Bearer <token>`.
A browser can ask for a cookie instead; then each request that is not a `GET` or `HEAD`
needs the header `X-Museion-Client`, with any value, or it answers `403`. See
[Auth](auth.md).

The **Who** column in the tables says who may call a route:

| Who         | Meaning |
|-------------|---------|
| public      | anyone, without a token |
| user        | any logged-in user, `sudo` too |
| sudo        | only a user with the `sudo` role |
| signed link | whoever has the link, see [Reader](#reader) |

- A request without a valid token answers `401`; one without the needed role, `403`.
- A JSON body is at most 1 MiB. A field that the route does not know answers `400`.
- An error answers `{"error": "..."}`. Only a path or a method that does not exist answers
  `404` or `405` in plain text.
- Lists take `limit` (1–200) and `offset`, and answer `{items, total}`. `total` counts
  all items, not only those of the page.
- Every `GET` route also answers `HEAD`.

## Health

| Method | Path            | Who    | Response                      |
|--------|-----------------|--------|-------------------------------|
| GET    | `/health`       | public | `200 OK`                      |
| GET    | `/health/db`    | public | `200 OK`, or `503` if DB down |
| GET    | `/openapi.yaml` | public | `200`, the [OpenAPI](../../api/openapi.yaml) 3.0 description of the API |
| GET    | `/setup`        | public | `200 {needs_setup, setup_token_required, server_name, registration_open}` |

`needs_setup` is true until the first account exists; `setup_token_required` and
`registration_open` are always true then.

## Web app

These routes serve the embedded web app. They exist only in a binary that was built with
it (see [Development](development.md)), and are not in the OpenAPI description.

| Method | Path     | Who    | Response |
|--------|----------|--------|----------|
| GET    | `/`      | public | The web app (`index.html`) |
| GET    | `/app/`  | public | The same, for every path under `/app/` |
| GET    | `/{file}` | public | Each file of the built app, such as `/assets/...` |

## Metrics

This route is on its own listener, `METRICS_ADDR`, and not on the port of the API. It
exists only if `METRICS_ADDR` is set. See [Monitoring](monitoring.md).

| Method | Path       | Who    | Response |
|--------|------------|--------|----------|
| GET    | `/metrics` | public | Metrics in the Prometheus format |

## Auth

| Method | Path             | Who    | Body                                    | Response                        |
|--------|------------------|--------|-----------------------------------------|---------------------------------|
| POST   | `/auth/register` | public | `{username, email, password}`; the first account also `setup_token` | `201` user |
| POST   | `/auth/login`    | public | `{username, password, cookie}`          | `200 {token, expires_at}`; with `cookie: true` the token is in a cookie |
| POST   | `/auth/logout`   | user\* | —                                       | `204`                           |
| DELETE | `/auth/sessions` | user   | —                                       | `204`; logs the user out everywhere, here too |
| GET    | `/auth/me`       | user   | —                                       | `200` user, with `server_name`  |
| POST   | `/auth/password` | user   | `{current_password, new_password}`      | `204`; ends the other sessions  |

\* Needs the token, as a bearer token or cookie, to know which session to end.

A user is `{id, username, email, role, created_at}`.

## User management

| Method | Path                         | Who  | Body                                | Response             |
|--------|------------------------------|------|-------------------------------------|----------------------|
| GET    | `/admin/users`               | sudo | —                                   | `200 {items, total}` (`?q=&limit=50&offset=0`; `q` searches usernames and emails) |
| POST   | `/admin/users`               | sudo | `{username, email, password, role}` | `201` user           |
| PUT    | `/admin/users/{id}/role`     | sudo | `{role}`                            | `200` user           |
| PUT    | `/admin/users/{id}/disabled` | sudo | `{disabled}`                        | `200` user; disabling ends their sessions |
| POST   | `/admin/users/{id}/password` | sudo | `{password}`                        | `204`; ends their sessions |
| DELETE | `/admin/users/{id}`          | sudo | —                                   | `204`                |
| GET    | `/admin/audit`               | sudo | —                                   | `200 {items, total}`, newest first (`?limit=50&offset=0`) |

Here a user is `{id, username, email, role, created_at, last_login_at, disabled}`,
and `role` is `user` or `sudo`.

An audit entry is `{id, created_at, actor_id, actor_name, action, target_id,
target_name, detail, client_ip}`. `action` is `create_user`, `set_role`,
`disable_user`, `enable_user`, `reset_password`, `delete_user`, `set_server_options`,
`set_storage`, `start_move`, `cancel_move` or `start_cleanup`. `detail` is the role for the first two, the
names of the options that changed (never their values) for `set_server_options` and
`set_storage`, the target for `start_move`, `force` for a `start_cleanup` with it, and empty
for the others. The last five have no target user: `target_id` is `null` and `target_name` is empty.
A request that changes nothing, such as a dry run of the cleanup, is not in the log.
Entries are kept for 180 days.

Errors: `400` invalid input, `404` no such user, `409` username or email taken, the
last active sudo, or your own account.

## Library

The same five routes exist for `authors`, `genres`, `publishers`, `series` and
`books`. See [Library](library.md).

| Method | Path                       | Who  | Response                                   |
|--------|----------------------------|------|--------------------------------------------|
| GET    | `/library/{resource}`      | user | `200 {items, total}` (`?limit=50&offset=0`, limit 1–200) |
| GET    | `/library/{resource}/{id}` | user | `200` item                                 |
| POST   | `/library/{resource}`      | sudo | `201` item                                 |
| PUT    | `/library/{resource}/{id}` | sudo | `200` item (omitted fields are cleared, except the `format` and `storage_key` of a book) |
| DELETE | `/library/{resource}/{id}` | sudo | `204`                                      |

Request bodies:

| Resource   | Fields                                                                                  |
|------------|-----------------------------------------------------------------------------------------|
| authors    | `name`, `image`, `nationality` (two-letter country code)                                |
| genres     | `name`, `description`                                                                   |
| publishers | `name`, `logo`                                                                          |
| series     | `name`                                                                                  |
| books      | `title`, `format`, `storage_key`, `isbn`, `description`, `language`, `series_id`, `series_index`, `publisher_id`, `author_ids`, `genre_ids`, `published_at` (`YYYY-MM-DD`) |

Errors: `400` invalid input, `404` not found, `409` duplicate or still in use.

## Reader

Book list and detail
responses include relative `file_url` and `cover_url` links valid for one to two hours.
`cover_url` is left out while the book has no cover: it is made shortly after the import,
and some files have none.
Use these as returned, including `uid`, `exp` and `sig`, or use a Bearer token.
Anyone with a link can read that resource until expiry. Keep query strings out
of access logs. Deleting the row in `server_secrets` rotates the signing key on
next use. Disabling an account also blocks its links. A link is for one book: once
that book is deleted it answers `401`, even if a new book gets the same id.

Browsers keep what a signed link gives them (files and pages for good, covers for a
day). With a Bearer token the URL only has the id, so the answer is
`Cache-Control: private, no-cache`: the browser asks each time, and gets a `304`
if its copy is still right. Only the `ETag` tells that; there is no `Last-Modified`,
since two files can have the same time. The file of a book created with `POST` has no
`ETag`, so it is sent in full each time.

> **Upgrading:** the `0011_book_uid` migration gives each book a `uid`, which the
> links now cover. Links issued before the upgrade stop working; clients get new
> ones with the next list or detail request. Files a browser cached with a Bearer
> token before the upgrade stay in its cache until that is cleared.

| Method    | Path                            | Who                 | Result |
|-----------|---------------------------------|---------------------|--------|
| GET, HEAD | `/library/books/{id}/file`      | user or signed link | Original file with byte ranges. Add `download=1` for an attachment. |
| GET, HEAD | `/library/books/{id}/cover`     | user or signed link | JPEG at `size=300` (default) or `size=600`, or 404 if absent. |
| GET       | `/library/books/{id}/pages`     | user or signed link | CBZ or CBR page count and ordered names. Unknown dimensions are zero. |
| GET       | `/library/books/{id}/pages/{n}` | user or signed link | JPEG, PNG, GIF or WebP image, numbered from zero. |

Comics also have a signed `pages_url`. To read an image, append `/{n}` to its
path and keep the query string. The reader accepts up to 5,000 images per
archive and 50 MiB per page. Solid RAR files can take longer to seek.

The page routes answer `400` for a book that is not a comic, `422` for a comic that is
broken or too large, and `503` with `Retry-After` when the server is busy (see
`comic_memory_mb` in [Server options](settings.md)).

## Book search

`GET /library/books?q=acao&genre_id=1&format=cbz&format=cbr` returns
`{items, total}`. The total counts all matching books before pagination.

- `q` takes 2–100 characters. The first eight words must all match the title,
  authors, series or publisher, ignoring case and accents. Punctuation separates words.
- Combine `author_id`, `series_id`, `publisher_id` and `genre_id` with one ID
  each. Repeat `format` to include any of `epub`, `pdf`, `cbz` and `cbr`.
- Use `sort=title` (default), `sort=newest`, or `sort=series` with `series_id`.
  Pagination uses `limit` (1–200, default 50) and `offset` (default 0).

After migration, startup fills the search text for existing books in batches
of 500. Metadata edits update it in the same transaction.

## Collections

| Method | Path                               | Who  | Body                  | Response                    |
|--------|------------------------------------|------|-----------------------|-----------------------------|
| GET    | `/collections`                     | user | —                     | `200 {items, total}` (`?limit=50&offset=0`) |
| POST   | `/collections`                     | user | `{name, description}` | `201` collection            |
| GET    | `/collections/{id}`                | user | —                     | `200 {collection, books: {items, total}}` (`?limit=50&offset=0`, for the books) |
| PUT    | `/collections/{id}`                | user | `{name, description}` | `200` collection            |
| DELETE | `/collections/{id}`                | user | —                     | `204`                       |
| PUT    | `/collections/{id}/books/{bookId}` | user | —                     | `204`                       |
| DELETE | `/collections/{id}/books/{bookId}` | user | —                     | `204`                       |
| PUT    | `/collections/{id}/order`          | user | `{book_ids}`          | `204`; the ids must be exactly the books of the collection |

A collection is `{id, name, description, book_count, created_at, updated_at}`.
Collection lists also return up to four signed covers in `cover_urls`.
With `GET /collections?contains={bookId}` each one also has `contains`, whether it
holds that book. Books are summaries: `{id, title, slug, format, authors, cover_url}`, with
the names of the authors. `cover_url` is a signed link valid for one to two hours, left out
if the book has no cover.

Each user has their own collections; those of others answer `404`.

Errors: `400` invalid input, `404` no such collection or book, `409` name taken,
`422` a limit is reached (500 collections for a user, 10,000 books in a collection).

## Favorites

| Method | Path                           | Who  | Response                                    |
|--------|--------------------------------|------|---------------------------------------------|
| PUT    | `/library/books/{id}/favorite` | user | `204`, also if it already was one           |
| DELETE | `/library/books/{id}/favorite` | user | `204`, also if it was not                   |
| GET    | `/me/favorites`                | user | `200 {items, total}` of book summaries, newest first (`?limit=50&offset=0`) |
| GET    | `/me/favorites/ids`            | user | `200 {book_ids}`, those of `?book_id=1&book_id=2` (at most 200) that are favorites |

Errors: `400` invalid id or too many of them, `404` no such book when you add one.

## Reading progress

| Method | Path                           | Who  | Body                           | Response             |
|--------|--------------------------------|------|--------------------------------|----------------------|
| PUT    | `/library/books/{id}/progress` | user | `{locator, percent, finished}` | `204`                |
| GET    | `/library/books/{id}/progress` | user | —                              | `200` progress, or `404` if there is none |
| DELETE | `/library/books/{id}/progress` | user | —                              | `204` (mark as unread) |
| GET    | `/me/reading`                  | user | —                              | `200 {items, total}`, last read first (`?status=in_progress&limit=20&offset=0`) |

Progress is `{book_id, locator, percent, finished, updated_at}`. In `/me/reading`
each item also has `book`, its summary; `status` is `in_progress` or `finished`.
See [Library](library.md) for what these fields mean.

Errors: `400` invalid percent or locator, `404` no such book, `429` too many saves
(more than 2 a second).

## Bookmarks

| Method | Path                                         | Who  | Body                              | Response             |
|--------|----------------------------------------------|------|-----------------------------------|----------------------|
| GET    | `/library/books/{id}/bookmarks`              | user | —                                 | `200 {items, total}`, from the start of the book to its end (`?limit=100&offset=0`) |
| POST   | `/library/books/{id}/bookmarks`              | user | `{locator, percent, note, quote}` | `201` bookmark       |
| PUT    | `/library/books/{id}/bookmarks/{bookmarkId}` | user | `{note, quote}` with `note` required | `200` bookmark    |
| DELETE | `/library/books/{id}/bookmarks/{bookmarkId}` | user | —                                 | `204`                |

A bookmark is `{id, book_id, locator, percent, note, quote, created_at, updated_at}`.
The optional `quote` stores the selected passage. Both it and the note allow up
to 1,000 characters. Omitting `quote` on update preserves the passage. Send
an empty string to clear either field.

Errors: `400` invalid percent, locator, note or quote, `404` no such book, or no such
bookmark of yours in it, `422` the limit is reached (1,000 bookmarks in a book).

## Ingest

See [Ingest](ingest.md) for what the server does with the files.

| Method | Path                    | Who  | Body                  | Response                                    |
|--------|-------------------------|------|-----------------------|---------------------------------------------|
| POST   | `/library/books/upload` | sudo | `multipart/form-data` | `201 {results: [{name, book_id, error}]}`   |
| POST   | `/library/scan`         | sudo | —                     | `200 {added, skipped, failed}`              |
| POST   | `/library/covers/retry` | sudo | —                     | `202 {queued}`                              |

**Upload.** Send one or more `file` parts. An optional `genre_ids` field
(comma-separated ids) applies to every file and must come **before** them.
Each file is reported on its own: `error` is `duplicate` (with the existing
`book_id`), `too large`, `unsupported format`, `not enough free disk space`,
`the library is full` or `internal error`. With a single
file, its failure becomes the status: `413`, `415`, `507` or `500` (a duplicate is
still `201`). A request that is wrong as a whole answers `400`, or `413` if the upload
is too large.

Only `UPLOAD_MAX_CONCURRENT` uploads run at once. One more gets `503` with
`Retry-After`, before its files are read.

```sh
curl -X POST localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F genre_ids=1,2 \
  -F file=@dune.epub \
  -F file=@saga-v01.cbz
```

**Scan.** Scans `LIBRARY_PATHS` now and answers when done (can take long the
first time). `409` if a scan is already running, `503` during shutdown,
`507` if it stopped because there is no room for more books.

**Retry covers.** Tries the covers that the server gave up on again. `queued` is how many.

## Settings

See [Storage](storage.md) for moves and cleanups, and [Server options](settings.md)
for the fields of `/settings/server`.

| Method | Path                        | Who  | Body               | Response                     |
|--------|-----------------------------|------|--------------------|------------------------------|
| GET    | `/settings/storage`         | sudo | —                  | `200` storage settings       |
| PUT    | `/settings/storage`         | sudo | `{active_backend, s3}` | `200` storage settings (omitted fields are cleared) |
| POST   | `/settings/storage/migrate` | sudo | `{target}`         | `202` move status            |
| GET    | `/settings/storage/migrate` | sudo | —                  | `200` move status            |
| DELETE | `/settings/storage/migrate` | sudo | —                  | `200` move status, once cancelled |
| POST   | `/settings/storage/cleanup` | sudo | `{dry_run, force}` | `202` cleanup status; `dry_run` is true unless you send false |
| GET    | `/settings/storage/cleanup` | sudo | —                  | `200` cleanup status         |
| GET    | `/settings/server`          | sudo | —                  | `200` server options         |
| PUT    | `/settings/server`          | sudo | all server options | `200` server options         |

`active_backend` and `target` are `local` or `s3`. `s3` is
`{bucket, region, endpoint, prefix, path_style}`; all empty means S3 is not
configured.

Storage settings are `{active_backend, backend_in_use, s3,
s3_credentials_available, s3_error, updated_at}`. A move status is `{state,
target, total, moved, failed, last_error, started_at, finished_at}`, with
`state` one of `idle`, `running`, `done`, `failed`, `cancelled`. A cleanup status is
`{state, dry_run, scanned, orphans, orphan_bytes, deleted, failed, last_error,
started_at, finished_at}`.

Errors: `400` invalid input or the bucket can't be used (the message says why),
`409` a move or cleanup is running, no move to cancel, no S3 credentials, files still on
S3, S3 still active, or the target is not the active (or a configured)
backend; `503` during shutdown.

Switching to S3 and moving the existing files there:

```sh
curl -X PUT localhost:8000/settings/storage \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"active_backend":"s3","s3":{"bucket":"my-books","region":"eu-west-1","prefix":"museion"}}'

curl -X POST localhost:8000/settings/storage/migrate \
  -H "Authorization: Bearer $TOKEN" -d '{"target":"s3"}'
# {"state":"running","target":"s3","total":120,"moved":0,"failed":0,...}

curl localhost:8000/settings/storage/migrate -H "Authorization: Bearer $TOKEN"
```

Back to the local disk: `PUT` with `"active_backend":"local"` (keep the same
`s3` so the files there stay readable), then `POST` `{"target":"local"}`.
