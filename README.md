# go-museion

A self-hosted library server for e-books and comics, written in Go. It stores
EPUB, PDF, CBZ and CBR files, reads their metadata, makes their covers and keeps
a catalog of books, authors, genres, publishers and series behind a JSON API.

It is built to run on small machines (a VPS or a NAS): pure Go with
`CGO_ENABLED=0`, no external binaries, streamed uploads, and a single static
binary in a distroless Docker image.

## Quick start

```sh
cp .env.example .env     # SQLite by default
make migrate-up          # create the tables
make start               # serve on :8000
```

```sh
curl localhost:8000/health        # OK
curl localhost:8000/health/db     # OK, or 503 if the database is down
```

The first user to register becomes the administrator (`sudo`), and needs the
**setup token**. The server logs it at startup, as `setup_token=...`, while there
are no users (`docker logs` shows it too); or choose your own with `SETUP_TOKEN`:

```sh
curl -X POST localhost:8000/auth/register \
  -d '{"username":"admin","email":"admin@example.com","password":"s3cret!","setup_token":"<from the log>"}'

curl -X POST localhost:8000/auth/login \
  -d '{"username":"admin","password":"s3cret!"}'
# {"token":"...","expires_at":"..."}
```

Send the token as `Authorization: Bearer <token>` on every other request.

## Architecture

The project is a **modular monolith**: one binary, split into modules that only
talk to each other through a small `api` package.

```
main.go                     wires config, database, storage and modules; runs the HTTP server
api/                        the OpenAPI specification, served at /openapi.yaml
cmd/migrate/                applies and rolls back SQL migrations
migrations/<dialect>/       SQL for sqlite, postgres and mysql
internal/
  modules/
    auth/                   users, roles, sessions, auth middleware
      api/                  what other modules may use of auth (the current user, the audit log)
    library/                catalog: authors, genres, publishers, series, books
      api/                  what other modules may use of library (Catalog and Books interfaces)
    ingest/                 turns files into books: upload, folder scan, covers
      metadata/             EPUB, PDF, CBZ, CBR and ComicInfo parsers
    collections/            personal, ordered lists of books, and favorites
    reading/                where each user is in each book, and their bookmarks
    settings/               sudo settings: storage backend, moving files between backends
      api/                  what other modules may use of settings (the server options in effect)
  platform/                 shared infrastructure, no business logic
    config/                 settings from the environment and .env
    db/                     connection, dialects, transactions, error mapping
    storage/                file storage: local disk and S3, behind a Storage interface
    comic/                  the pages of CBZ and CBR files
    httpjson/               JSON request decoding and responses
    httpserver/             the write timeout, which every wait must stay below
    limit/                  limits on work at once, memory and disk space
    router/                 what the modules need of a router to register their routes
    cors/                   CORS middleware
    slug/                   slugs for names and titles
web/                        serves the web app, embedded from web/dist
lint/rules.go               go-ruleguard rules used by golangci-lint
scripts/check-modules.sh    enforces module boundaries
scripts/check-readme.sh     checks this tree against the packages
```

### Module boundaries

A module may import another module **only through its `api` package**.
`ingest` uses `library/api.Catalog` to create books and set covers; it never
imports `library` itself. `make lint-modules` (and CI) fails on any other
cross-module import.

Modules also don't import `auth` to protect their routes: `main.go` passes
guards (`RequireAuth`, `RequireRole(sudo)`) into each module's `Routes`. A module
that needs to know who the user is reads it with `auth/api.PrincipalFrom`.

```mermaid
flowchart LR
    main[main.go] --> auth
    main --> library
    main --> ingest
    main --> settings
    main --> collections
    main --> reading
    ingest -->|library/api.Catalog| library
    settings -->|library/api.Catalog| library
    collections -->|library/api.Books| library
    collections -->|auth/api| auth
    settings -->|auth/api| auth
    reading -->|library/api.Books| library
    reading -->|auth/api| auth
    ingest --> storage[(platform/storage)]
    settings --> storage
    auth --> db[(platform/db)]
    library --> db
    collections --> db
    reading --> db
```

### Web app

The binary also serves a web app: every file in `web/dist` when it is built is embedded
in it. The app has `/` and everything under `/app/`, which all answer `index.html`, and one
route for each of its other files, such as `/assets/main-1a2b.js`. Any other path belongs
to the API, so a wrong one still answers `404`, or `405` for a wrong method.

The app is not in this repository yet, and the server works without it: with no
`index.html` in `web/dist`, it has the API only. Its build will write to `web/dist`,
which git ignores, and has to run before `make build`.

### Layers inside a module

Each module follows the same shape:

| File            | Role                                                      |
|-----------------|-----------------------------------------------------------|
| `handler.go`    | HTTP: decodes requests, maps errors to status codes       |
| `service.go`    | business rules and transactions                           |
| `repository.go` | SQL, written once and rebound per dialect                 |
| entity files    | constructors (`NewUser`, `NewBook`, ...) that validate    |

Unexpected errors are logged and answered with a generic `500 internal error`,
so internals never leak to clients.

### Database

SQLite, PostgreSQL and MySQL are supported (`DB_DRIVER`). Each has its own
migration folder; `cmd/migrate` picks the one that matches the driver.

### Background jobs

Started by `main.go` and stopped cleanly on `SIGINT`/`SIGTERM`:

- **Session cleanup** — deletes expired sessions every 30 minutes.
- **Session cleanup** also forgets failed logins older than the lockout window, and
  deletes the entries of the audit log older than 180 days.
- **Folder scan** — checks every minute and scans `LIBRARY_PATHS` once the scan
  interval has passed since the last scan (off when `0`). The interval comes from
  the [server options](#server-options), so a change applies within a minute.
- **Covers** — makes the covers of new books, one at a time to keep memory low. The
  jobs are rows of `cover_jobs`, created with their book, so a crash loses none. A
  storage or database error is tried again after 1 min, 5 min, 30 min, 2 h and 12 h;
  a broken image gives up at once.
- **Storage cleanup** — deletes files that no book uses, when sudo asks for it or
  every `cleanup_interval_hours` (off by default).
- **File move** — moves book files and covers to another storage backend when
  sudo starts it (see [Storage](#storage)). Cancelled on shutdown; start it
  again to resume.

## Services

### Auth

- Usernames are lowercased and trimmed; no accents or special characters.
- Passwords: 6–256 characters, with a letter, a digit and a symbol. Hashed with
  argon2id (tuned for small machines).
- Login returns a random opaque token, valid for the session length in the
  [server options](#server-options) (**3 hours** by default). Only its SHA-256
  is stored. Changing the length affects new sessions only.
- A browser can ask for the token in a **cookie** instead, with `"cookie": true` in the
  login. The cookie is `HttpOnly`, `Secure` and `SameSite=Strict`, so scripts cannot read
  it and other sites cannot use it. Requests with it that are not a `GET` also need the
  header `X-Museion-Client`, with any value; without it they answer `403`. The login
  itself needs it too. Browsers only keep the cookie over HTTPS or on `localhost`, so a
  login with `"cookie": true` from a page on plain HTTP answers `400`.
- A logout ends the session of the bearer token if there is one, and then leaves the cookie
  alone.
- After `login_max_attempts` failed logins (default 5) within
  `login_lockout_minutes` (default 15), login answers `429` with `Retry-After`,
  even with the right password. Failures are counted per username and per
  client IP (with ten times the username limit). A
  successful login resets the username's count.
- The first account needs the setup token, so a stranger who finds a new server
  first can't become its `sudo`; without it, `POST /auth/register` answers `403`.
  A token the server made is only in memory: each restart logs a new one. Set
  `SETUP_TOKEN` when several instances share a database. Once an account exists,
  the token does nothing.
- Registration is closed by default. After the first account,
  `POST /auth/register` answers `403` unless sudo sets `registration_mode` to
  `open`.
- Login spends the same hashing work on unknown usernames, so they can't be
  discovered by timing.
- Changing the password ends every other session of the user. `DELETE /auth/sessions`
  ends all of them, this one included. Links already signed to books still work until
  they expire, at most an hour later.
- Roles: `user` and `sudo`. The first registered user is `sudo` (guarded by a
  serializable transaction, so two concurrent first registrations can't both
  win).
- `sudo` manages the accounts under [`/admin/users`](#user-management): adds
  people while registration is closed, changes roles, resets passwords, and
  disables or deletes users. Each action goes to the server log and to the **audit
  log**, `GET /admin/audit`, without passwords. The audit log also has the changes to the
  [settings](#settings), the moves of files and the cleanups that sudo starts, but not a
  scheduled cleanup or a dry run, edits of the catalog, uploads or
  scans, nor a request that changed nothing. It keeps the names of who did it and to whom,
  also after they are deleted, and forgets an action after 180 days.
- **There is always at least one active sudo.** There can be several, but
  demoting, disabling or deleting the last one answers `409`. No sudo can disable
  or delete their own account.
- A disabled user can't log in and loses their sessions at once; enabling the
  account undoes it. Deleting a user also deletes everything that is theirs:
  collections, favorites, bookmarks and reading progress.

### Library

CRUD for five resources: **authors, genres, publishers, series and books**.

- Every resource gets a slug from its name or title.
- Books link to authors (ordered, main author first), genres, one publisher
  and one series (with a `series_index`).
- Deleting an author, genre, publisher or series that a book still uses
  answers `409`.
- Formats: `epub`, `pdf`, `cbz`, `cbr`.
- The `format` and `storage_key` of a book describe its stored file, so they are
  set once, when the book is created. A `PUT` can leave them out, send them empty
  (which counts as left out) or send back the same values; anything else answers `400`.
- The `storage_key` of a book created with `POST` is a relative path in its simplest
  form: `comics/one.cbz`, not `/comics//one.cbz`. It can't be under `books/` or
  `covers/`, where the server keeps its own files.

### Collections

A collection is a personal, ordered list of books. Only its owner can see or
change it: for anyone else, `sudo` included, it answers `404`.

- Names are unique per user, ignoring case.
- A book added goes to the end; adding it again changes nothing.
- Deleting a book removes it from every collection; deleting a user removes
  their collections.
- Limits: 500 collections per user and 10,000 books per collection.

**Favorites** are a flag of each user on a book, not a collection, so they cannot be
renamed or deleted by mistake. They are private too. To show which books of a list are
favorites, ask `/me/favorites/ids` about the ids of that list.

### Reading progress

Where each user is in each book, for "Continue reading" and for marking books
finished. Progress is private to its user, and goes away with the user or the
book.

- `locator` is the exact place, at most 1,024 characters. Its form depends on the
  format of the book:

  | Format   | Locator                                  | Example                      |
  |----------|------------------------------------------|------------------------------|
  | epub     | `cfi:` and the EPUB CFI (not parsed)     | `cfi:epubcfi(/6/14!/4/2/1:10)` |
  | pdf      | `page:` and the page, from 1             | `page:42`                    |
  | cbz, cbr | `page:` and the page, from 0             | `page:17`                    |

- `percent` goes from 0 to 1. From 0.99 the book is marked finished.
- The last save wins, also between devices.
- Each user can save twice a second; more answers `429`. Clients should save at
  most every 5 seconds.

### Bookmarks

Places a user marked in a book, each with an optional note of up to 1,000
characters. They are private and go away with the user or the book, like progress,
and use the same `locator` and `percent`. `percent` gives their order. Several can be
at the same place; the limit is 1,000 per user in one book.

### Ingest

Turns a file into a book, from an upload or a folder scan:

1. Stream the file to a temp folder, hashing it (SHA-256) as it is copied.
2. Detect the format from its first bytes (and the extension when needed).
3. Skip it if a book with the same hash exists (duplicate).
4. Read metadata: EPUB OPF, PDF info/XMP, ComicInfo.xml in CBZ/CBR. If that
   fails, guess from the file name (e.g. `Series Name v03 (2021).cbz`).
5. Store the file at `books/<ab>/<cd>/<sha256>.<format>` on the active storage
   backend.
6. Create the book, finding or creating its authors, publisher and series by
   slug, in one transaction.
7. Have its cover made in the background, from the stored file, as
   `covers/<book uid>/<random>/300.jpg` and `600.jpg`. Older covers stay where
   they are.

Scanned folders are only read, never changed.

### Storage

Book files and covers go to the local disk (`DATA_DIR`) or to an S3 bucket. The
`sudo` user picks the **active** backend through the API; new files and covers
go there. Each book records which backend holds its file and which holds its
cover, so existing files stay readable after a switch.

- S3 works with AWS and S3-compatible services (MinIO, R2, B2, ...) through
  `endpoint` and `path_style`. Without an endpoint, a region is needed (in the
  settings or from `AWS_REGION`).
- The credentials are **never stored in the database nor sent over the API**.
  They come from the standard AWS sources: `AWS_ACCESS_KEY_ID` and
  `AWS_SECRET_ACCESS_KEY`, `~/.aws`, or an IAM role.
- Changing the S3 settings or making S3 active first checks the bucket: it
  must be reachable and writable (a small probe object is written and deleted).
  Nothing is saved if that fails.
- The bucket, endpoint and prefix can't change while files are on S3 (`409`):
  make local active and move them back first. The S3 settings can't be removed
  while S3 is active.
- If S3 can't be used at startup, the error is logged and new files go to the
  local disk; `backend_in_use` and `s3_error` show it until the settings are
  saved again.
- Large files are sent as multipart uploads. On a production bucket, add a
  lifecycle rule that aborts incomplete multipart uploads, to clean up any whose
  abort failed.

**Moving files.** A background job moves every book's file and covers to the
active backend (the target must be the active one). Each file is copied, its
size (and SHA-256, for book files) checked, the book updated, and only then is
the original deleted. A book that fails is left where it is and counted; the
job goes on. If a book's file or cover changes during its move, both copies are
kept and the book counts as failed; start the move again to retry. One move runs at a time, and settings can't change meanwhile. A
cancelled or interrupted move resumes where it stopped when started again.

**Deleting files.** Deleting a book deletes its file and covers. The file of a
manual entry is not the server's, so it stays. If the storage fails, the book is gone
and its files are left for the cleanup.

**Cleanup.** Crashes, failed deletes and interrupted moves leave files that no book
uses. `POST /settings/storage/cleanup` counts them, and with `"dry_run": false`
deletes them. It only looks under `books/` and `covers/`, and keeps every file from
the last 24 hours. If over 20% of a backend would go, and either that is over 50 files
or no file there older than 24 hours has a book, it stops without deleting anything, unless `force` is
true. A cleanup and a file move never run
together.

> **Warning:** the cleanup trusts the database. After restoring an old backup, every
> newer file looks unused: turn `cleanup_interval_hours` off first. Never let two
> servers share a bucket **and** prefix, or a `DATA_DIR`: each would delete the
> other's files.

The first scheduled cleanup comes a whole interval after the server starts, and a
restart begins the wait again. So a server that is restarted more often than
`cleanup_interval_hours` never cleans up by itself.

## Routes

Auth: 🌐 public · 🔑 any logged-in user · 🛡️ `sudo` only

### Health

| Method | Path         | Auth | Response                      |
|--------|--------------|------|-------------------------------|
| GET    | `/health`    | 🌐   | `200 OK`                      |
| GET    | `/health/db` | 🌐   | `200 OK`, or `503` if DB down |
| GET    | `/openapi.yaml` | 🌐 | `200`, the [OpenAPI](api/openapi.yaml) 3.0 description of every route here |
| GET    | `/setup`     | 🌐   | `200 {needs_setup, setup_token_required, server_name, registration_open}` |

`needs_setup` is true until the first account exists; `setup_token_required` and
`registration_open` are always true then.

### Auth

| Method | Path             | Auth | Body                                    | Response                        |
|--------|------------------|------|-----------------------------------------|---------------------------------|
| POST   | `/auth/register` | 🌐   | `{username, email, password}`; the first account also `setup_token` | `201` user |
| POST   | `/auth/login`    | 🌐   | `{username, password, cookie}`          | `200 {token, expires_at}`; with `cookie: true` the token is in a cookie |
| POST   | `/auth/logout`   | 🔑\* | —                                       | `204`                           |
| DELETE | `/auth/sessions` | 🔑   | —                                       | `204`; logs the user out everywhere, here too |
| GET    | `/auth/me`       | 🔑   | —                                       | `200` user                      |
| POST   | `/auth/password` | 🔑   | `{current_password, new_password}`      | `204`                           |

\* Needs the bearer token to know which session to end.

A user is `{id, username, email, role, created_at}`.

### User management

| Method | Path                         | Auth | Body                                | Response             |
|--------|------------------------------|------|-------------------------------------|----------------------|
| GET    | `/admin/users`               | 🛡️   | —                                   | `200 {items, total}` (`?q=&limit=50&offset=0`; `q` searches usernames and emails) |
| POST   | `/admin/users`               | 🛡️   | `{username, email, password, role}` | `201` user           |
| PUT    | `/admin/users/{id}/role`     | 🛡️   | `{role}`                            | `200` user           |
| PUT    | `/admin/users/{id}/disabled` | 🛡️   | `{disabled}`                        | `200` user; disabling ends their sessions |
| POST   | `/admin/users/{id}/password` | 🛡️   | `{password}`                        | `204`; ends their sessions |
| DELETE | `/admin/users/{id}`          | 🛡️   | —                                   | `204`                |
| GET    | `/admin/audit`               | 🛡️   | —                                   | `200 {items, total}`, newest first (`?limit=50&offset=0`) |

Here a user is `{id, username, email, role, created_at, last_login_at, disabled}`,
and `role` is `user` or `sudo`.

An audit entry is `{id, created_at, actor_id, actor_name, action, target_id,
target_name, detail, client_ip}`. `action` is `create_user`, `set_role`,
`disable_user`, `enable_user`, `reset_password`, `delete_user`, `set_server_options`,
`set_storage`, `start_move`, `cancel_move` or `start_cleanup`. `detail` is the role for the first two, the
names of the options that changed (never their values) for `set_server_options` and
`set_storage`, the target for `start_move`, `force` for a `start_cleanup` with it, and empty
for the others. The last five have no target user: `target_id` is `null` and `target_name` is empty.

Errors: `400` invalid input, `404` no such user, `409` username or email taken, the
last active sudo, or your own account.

### Library

The same five routes exist for `authors`, `genres`, `publishers`, `series` and
`books`:

| Method | Path                    | Auth | Response                                   |
|--------|-------------------------|------|--------------------------------------------|
| GET    | `/library/{resource}`   | 🔑   | `200 {items, total}` (`?limit=50&offset=0`, limit 1–200) |
| GET    | `/library/{resource}/{id}` | 🔑 | `200` item                               |
| POST   | `/library/{resource}`   | 🛡️   | `201` item                                 |
| PUT    | `/library/{resource}/{id}` | 🛡️ | `200` item (omitted fields are cleared, except the `format` and `storage_key` of a book) |
| DELETE | `/library/{resource}/{id}` | 🛡️ | `204`                                    |

Request bodies:

| Resource   | Fields                                                                                  |
|------------|-----------------------------------------------------------------------------------------|
| authors    | `name`, `image`, `nationality` (two-letter country code)                                |
| genres     | `name`, `description`                                                                   |
| publishers | `name`, `logo`                                                                          |
| series     | `name`                                                                                  |
| books      | `title`, `format`, `storage_key`, `isbn`, `description`, `language`, `series_id`, `series_index`, `publisher_id`, `author_ids`, `genre_ids`, `published_at` (`YYYY-MM-DD`) |

Errors: `400` invalid input, `404` not found, `409` duplicate or still in use.

### Reader

Run `make migrate-up` before starting the upgraded server. Book list and detail
responses include relative `file_url` and `cover_url` links valid for one hour.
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

| Method | Path | Result |
| --- | --- | --- |
| GET, HEAD | `/library/books/{id}/file` | Original file with byte ranges. Add `download=1` for an attachment. |
| GET, HEAD | `/library/books/{id}/cover` | JPEG at `size=300` (default) or `size=600`, or 404 if absent. |
| GET | `/library/books/{id}/pages` | CBZ or CBR page count and ordered names. Unknown dimensions are zero. |
| GET | `/library/books/{id}/pages/{n}` | JPEG, PNG, GIF or WebP image, numbered from zero. |

Comics also have a signed `pages_url`. To read an image, append `/{n}` to its
path and keep the query string. The reader accepts up to 5,000 images per
archive and 50 MiB per page. Solid RAR files can take longer to seek.

### Book search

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

### Collections

| Method | Path                              | Auth | Body                  | Response                    |
|--------|-----------------------------------|------|-----------------------|-----------------------------|
| GET    | `/collections`                    | 🔑   | —                     | `200 {items, total}` (`?limit=50&offset=0`) |
| POST   | `/collections`                    | 🔑   | `{name, description}` | `201` collection            |
| GET    | `/collections/{id}`               | 🔑   | —                     | `200 {collection, books: {items, total}}` (`?limit=50&offset=0`, for the books) |
| PUT    | `/collections/{id}`               | 🔑   | `{name, description}` | `200` collection            |
| DELETE | `/collections/{id}`               | 🔑   | —                     | `204`                       |
| PUT    | `/collections/{id}/books/{bookId}` | 🔑  | —                     | `204`                       |
| DELETE | `/collections/{id}/books/{bookId}` | 🔑  | —                     | `204`                       |
| PUT    | `/collections/{id}/order`         | 🔑   | `{book_ids}`          | `204`; the ids must be exactly the books of the collection |

A collection is `{id, name, description, book_count, created_at, updated_at}`.
With `GET /collections?contains={bookId}` each one also has `contains`, whether it
holds that book. Books are summaries: `{id, title, slug, format, authors, cover_url}`, with
the names of the authors. `cover_url` is a signed link valid for one hour, left out
if the book has no cover.

Errors: `400` invalid input, `404` no such collection or book, `409` name taken,
`422` a limit is reached.

### Favorites

| Method | Path                           | Auth | Response                                    |
|--------|--------------------------------|------|---------------------------------------------|
| PUT    | `/library/books/{id}/favorite` | 🔑   | `204`, also if it already was one           |
| DELETE | `/library/books/{id}/favorite` | 🔑   | `204`, also if it was not                   |
| GET    | `/me/favorites`                | 🔑   | `200 {items, total}` of book summaries, newest first (`?limit=50&offset=0`) |
| GET    | `/me/favorites/ids`            | 🔑   | `200 {book_ids}`, those of `?book_id=1&book_id=2` (at most 200) that are favorites |

Errors: `400` invalid id or too many of them, `404` no such book.

### Reading progress

| Method | Path                           | Auth | Body                           | Response             |
|--------|--------------------------------|------|--------------------------------|----------------------|
| PUT    | `/library/books/{id}/progress` | 🔑   | `{locator, percent, finished}` | `204`                |
| GET    | `/library/books/{id}/progress` | 🔑   | —                              | `200` progress, or `404` if there is none |
| DELETE | `/library/books/{id}/progress` | 🔑   | —                              | `204` (mark as unread) |
| GET    | `/me/reading`                  | 🔑   | —                              | `200 {items, total}`, last read first (`?status=in_progress&limit=20&offset=0`) |

Progress is `{book_id, locator, percent, finished, updated_at}`. In `/me/reading`
each item also has `book`, its summary; `status` is `in_progress` or `finished`.

Errors: `400` invalid percent or locator, `404` no such book, `429` too many saves.

### Bookmarks

| Method | Path                                          | Auth | Body                       | Response             |
|--------|-----------------------------------------------|------|----------------------------|----------------------|
| GET    | `/library/books/{id}/bookmarks`               | 🔑   | —                          | `200 {items, total}`, from the start of the book to its end (`?limit=100&offset=0`) |
| POST   | `/library/books/{id}/bookmarks`               | 🔑   | `{locator, percent, note}` | `201` bookmark       |
| PUT    | `/library/books/{id}/bookmarks/{bookmarkId}`  | 🔑   | `{note}`, required; `""` erases it | `200` bookmark |
| DELETE | `/library/books/{id}/bookmarks/{bookmarkId}`  | 🔑   | —                          | `204`                |

A bookmark is `{id, book_id, locator, percent, note, created_at, updated_at}`.

Errors: `400` invalid percent, locator or note, `404` no such book, or no such
bookmark of yours in it, `422` the limit is reached.

### Ingest

| Method | Path                    | Auth | Body                  | Response                                    |
|--------|-------------------------|------|-----------------------|---------------------------------------------|
| POST   | `/library/books/upload` | 🛡️   | `multipart/form-data` | `201 {results: [{name, book_id, error}]}`   |
| POST   | `/library/scan`         | 🛡️   | —                     | `200 {added, skipped, failed}`              |
| POST   | `/library/covers/retry` | 🛡️   | —                     | `202 {queued}`                              |

**Upload.** Send one or more `file` parts. An optional `genre_ids` field
(comma-separated ids) applies to every file and must come **before** them.
Each file is reported on its own: `error` is `duplicate` (with the existing
`book_id`), `too large`, `unsupported format`, `not enough free disk space`,
`the library is full` or `internal error`. With a single
file, its failure becomes the status: `413`, `415`, `507` or `500` (a duplicate is
still `201`).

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

### Settings

| Method | Path                         | Auth | Body                        | Response                     |
|--------|------------------------------|------|-----------------------------|------------------------------|
| GET    | `/settings/storage`          | 🛡️   | —                           | `200` storage settings       |
| PUT    | `/settings/storage`          | 🛡️   | `{active_backend, s3}`      | `200` storage settings (omitted fields are cleared) |
| POST   | `/settings/storage/migrate`  | 🛡️   | `{target}`                  | `202` move status            |
| GET    | `/settings/storage/migrate`  | 🛡️   | —                           | `200` move status            |
| DELETE | `/settings/storage/migrate`  | 🛡️   | —                           | `200` move status, once cancelled |
| POST   | `/settings/storage/cleanup`  | 🛡️   | `{dry_run, force}`          | `202` cleanup status; `dry_run` is true unless you send false |
| GET    | `/settings/storage/cleanup`  | 🛡️   | —                           | `200` cleanup status         |
| GET    | `/settings/server`           | 🛡️   | —                           | `200` server options         |
| PUT    | `/settings/server`           | 🛡️   | all server options          | `200` server options         |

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

#### Server options

Options sudo can change at runtime, without a restart:

| Field                   | Default  | Range                                 |
|-------------------------|----------|---------------------------------------|
| `server_name`           | `Museion`| 1–60 characters                       |
| `registration_mode`     | `closed` | `open` or `closed`                    |
| `upload_max_mb`         | `null`   | `null` (use `UPLOAD_MAX_MB`) or 1 to `UPLOAD_MAX_MB` |
| `scan_interval_minutes` | `null`   | `null` (use `SCAN_INTERVAL`), `0` (off) or 15–10080 |
| `session_ttl_hours`     | `3`      | 1–720                                 |
| `login_max_attempts`    | `5`      | 3–50                                  |
| `login_lockout_minutes` | `15`     | 1–1440                                |
| `cleanup_interval_hours` | `0`     | `0` (off) or 1–720; the first cleanup comes a whole interval after the server starts |
| `comic_memory_mb`       | `200`    | 50–4096: server RAM, in MiB, for comic pages being read or sent |

`PUT` replaces every field, so send the whole form; an omitted nullable field
counts as `null`, an omitted `cleanup_interval_hours` as `0` and an omitted
`comic_memory_mb` as `200`. `GET` and `PUT` also return `upload_max_mb_effective`,
`scan_interval_minutes_effective`, `upload_max_mb_ceiling` and `updated_at`.
Errors: `400` naming the invalid field. If `UPLOAD_MAX_MB` is later lowered
below a saved `upload_max_mb`, the lower value applies.

A comic page stays in the server's memory until the client has received it, and
`comic_memory_mb` bounds what all pages take together. Reading a page needs 50 MiB
of it free, the largest a page can be; when none is free in 5 seconds, the answer
is `503` with `Retry-After`. At most 4 comics are read at once, whatever the value.

```sh
curl -X PUT localhost:8000/settings/server -H "Authorization: Bearer $TOKEN" \
  -d '{"server_name":"Home library","registration_mode":"open","upload_max_mb":null,
       "scan_interval_minutes":360,"session_ttl_hours":24,
       "login_max_attempts":5,"login_lockout_minutes":15,
       "cleanup_interval_hours":0,"comic_memory_mb":200}'
```

> **Upgrading:** the `0005_server_options` migration creates the options with
> `registration_mode` set to `closed`, so a server that already has users stops
> accepting sign-ups until sudo opens them.

## Configuration

Read from the environment and `.env` (or `.env.example` when there is no
`.env`). Environment variables win over the file.

| Variable        | Default  | Description                                            |
|-----------------|----------|--------------------------------------------------------|
| `PORT`          | —        | HTTP port                                              |
| `DB_DRIVER`     | —        | `sqlite`, `postgresql` or `mysql`                      |
| `DB_HOST`       | —        | Database host                                          |
| `DB_PORT`       | —        | Database port                                          |
| `DB_NAME`       | —        | Database name; for SQLite, the file path               |
| `DB_USER`       | —        | Database user (not for SQLite)                         |
| `DB_PASSWORD`   | —        | Database password (not for SQLite)                     |
| `SETUP_TOKEN`   | empty    | What the first account needs to register, at least 16 characters; empty = the server makes one and logs it |
| `CORS_ORIGINS`  | empty    | Allowed browser origins, comma-separated; empty = off  |
| `TRUSTED_PROXIES` | empty | Comma-separated CIDRs of trusted reverse proxies |
| `DATA_DIR`      | `./data` | Local backend, and temp files (always needed)          |
| `UPLOAD_MAX_MB` | `1024`   | Maximum size of one book file; default and ceiling of `upload_max_mb` |
| `UPLOAD_MAX_CONCURRENT` | `2` | Uploads at once; one more gets `503`                |
| `MIN_FREE_DISK_MB` | `1024` | Free space to keep in `DATA_DIR`; a book that would use it gets `507`, and a move to local storage ends as `failed`. On local storage a book needs twice its size while it is added |
| `LIBRARY_MAX_GB` | `0`     | Maximum size of all books; over it, `507`; `0` = no limit |
| `LIBRARY_PATHS` | empty    | Folders to import from, comma-separated (read only)    |
| `SCAN_INTERVAL` | `0`      | Time between scans, e.g. `6h`; `0` disables; default of `scan_interval_minutes` |

For S3, the server reads the standard AWS variables (also from `.env`):
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION`, `AWS_PROFILE`, or
an IAM role. The bucket, endpoint and prefix are not variables: `sudo` sets them
through [`/settings/storage`](#settings). `DATA_DIR` is needed with S3 too:
uploads are staged in `DATA_DIR/tmp`.

Everything else that can change at runtime is in the
[server options](#server-options). Database settings, `SETUP_TOKEN`, `CORS_ORIGINS`, S3
credentials, `DATA_DIR` and `LIBRARY_PATHS` stay in the environment only:
they are needed before the database opens, are secret, or are host paths.

### Limits

Besides the variables above, the server makes at most 2 password hashes and reads 4
comics at once, and `comic_memory_mb` of the [server options](#server-options) bounds
the memory of comic pages. A request that waits over 5 seconds for its turn gets `503`
with `Retry-After`. The largest cover allowed takes the server to about 500 MB of memory,
however many clients there are; `make loadtest` checks it.

### Reverse proxies

With the defaults, five failures lock one username and 50 failures lock an IP
for the same sliding window. Without configuration, clients behind a reverse
proxy share its IP limit. Set `TRUSTED_PROXIES` to a comma-separated list of
proxy CIDRs (for example `127.0.0.1/32,::1/128`). Only list proxies that set
or append the connecting address to `X-Forwarded-For`. The server trusts this
header only from those networks and uses the first untrusted IP from the right.
An empty list (default) uses the connection address.

## Development

```sh
make help          # list targets
make test          # tests with -race, writes coverage.out
make cover-check   # tests + minimum coverage (65% in total, 50% per function)
make lint          # gofmt, go vet, module boundaries, README tree, dead code, govulncheck, golangci-lint
make build         # static binary in bin/museion
make migrate-up    # apply migrations
make migrate-down  # roll back the last one (N=3 for three)
make loadtest      # load tests (build tag loadtest)
```

The S3 tests run against a real S3-compatible service only when
`TEST_S3_ENDPOINT` is set; otherwise they are skipped (a fake S3 covers the
rest). To run them locally as CI does, with
[RustFS](https://rustfs.com):

```sh
docker run -d --name s3 -p 127.0.0.1:9000:9000 \
  -e RUSTFS_ACCESS_KEY=museion -e RUSTFS_SECRET_KEY=museion-secret \
  rustfs/rustfs:1.1.0

TEST_S3_ENDPOINT=http://127.0.0.1:9000 TEST_S3_BUCKET=museion-test \
AWS_ACCESS_KEY_ID=museion AWS_SECRET_ACCESS_KEY=museion-secret make test
```

The tests create the bucket.

The tests use SQLite. To run them on Postgres or MySQL, as CI also does, start an
empty server and name it in `TEST_DB_DRIVER`. Each test creates a database of its
own there and drops it, so never use a server that holds anything of value:

```sh
docker run -d --rm --name museion-pg -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=test postgres:18-alpine
TEST_DB_DRIVER=postgres TEST_DB_PORT=55432 TEST_DB_PASSWORD=test go test ./... -race

docker run -d --rm --name museion-mysql -p 127.0.0.1:53306:3306 --tmpfs /var/lib/mysql -e MYSQL_ROOT_PASSWORD=test mysql:8.4
TEST_DB_DRIVER=mysql TEST_DB_PORT=53306 TEST_DB_PASSWORD=test go test ./... -race
```

`TEST_DB_HOST` and `TEST_DB_USER` default to `127.0.0.1` and the administrator of
each database. New tests get theirs from `dbtest.Open`.

[`api/openapi.yaml`](api/openapi.yaml) is written by hand, and the tests keep it true:
they fail for a route that is not in it, or an answer with a status or a field that it
does not describe. A new route also goes in `TestEveryAnswerIsAsDescribed`, and one with a
JSON body in `TestRequiredFieldsAreRequired`. What only sudo can change has to be in the
audit log, unless it is under `/library/`. An answer that is hard to provoke here, such as
`503`, is compared in the test of its module, with `apitest.Serve`.

CI runs `tidy-check`, `lint`, `cover-check` (with the S3 tests) and `build` on
every push and PR, runs the tests on Postgres and MySQL, builds the Docker image for `amd64` and `arm64`, and runs the load tests nightly.

### Docker

```sh
docker build -t museion .
docker run -p 8000:8000 -v museion-data:/data --env-file .env museion
```

The image is `distroless/static`, runs as a non-root user, and keeps its data
in the `/data` volume.
