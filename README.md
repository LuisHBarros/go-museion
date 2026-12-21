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

The first user to register becomes the administrator (`sudo`):

```sh
curl -X POST localhost:8000/auth/register \
  -d '{"username":"admin","email":"admin@example.com","password":"s3cret!"}'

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
cmd/migrate/                applies and rolls back SQL migrations
migrations/<dialect>/       SQL for sqlite, postgres and mysql
internal/
  modules/
    auth/                   users, roles, sessions, auth middleware
    library/                catalog: authors, genres, publishers, series, books
      api/                  what other modules may use of library (Catalog interface)
    ingest/                 turns files into books: upload, folder scan, covers
      metadata/             EPUB, PDF, CBZ, CBR and ComicInfo parsers
  platform/                 shared infrastructure, no business logic
    config/                 settings from the environment and .env
    db/                     connection, dialects, transactions, error mapping
    storage/                file storage (local disk; Storage interface)
    httpjson/               JSON request decoding and responses
    cors/                   CORS middleware
    slug/                   slugs for names and titles
lint/rules.go               go-ruleguard rules used by golangci-lint
scripts/check-modules.sh    enforces module boundaries
```

### Module boundaries

A module may import another module **only through its `api` package**.
`ingest` uses `library/api.Catalog` to create books and set covers; it never
imports `library` itself. `make lint-modules` (and CI) fails on any other
cross-module import.

Modules also don't import `auth` to protect their routes: `main.go` passes
guards (`RequireAuth`, `RequireRole(sudo)`) into each module's `Routes`.

```mermaid
flowchart LR
    main[main.go] --> auth
    main --> library
    main --> ingest
    ingest -->|library/api.Catalog| library
    ingest --> storage[(platform/storage)]
    auth --> db[(platform/db)]
    library --> db
```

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
- **Folder scan** — scans `LIBRARY_PATHS` every `SCAN_INTERVAL` (off when `0`).
- **Cover queue** — makes cover images after a book is added (1 worker, to keep
  memory low). On shutdown it finishes the covers already queued.

## Services

### Auth

- Usernames are lowercased and trimmed; no accents or special characters.
- Passwords: 6–256 characters, with a letter, a digit and a symbol. Hashed with
  argon2id (tuned for small machines).
- Login returns a random opaque token valid for **3 hours**. Only its SHA-256
  is stored.
- Login spends the same hashing work on unknown usernames, so they can't be
  discovered by timing.
- Changing the password ends every other session of the user.
- Roles: `user` and `sudo`. The first registered user is `sudo` (guarded by a
  serializable transaction, so two concurrent first registrations can't both
  win).

### Library

CRUD for five resources: **authors, genres, publishers, series and books**.

- Every resource gets a slug from its name or title.
- Books link to authors (ordered, main author first), genres, one publisher
  and one series (with a `series_index`).
- Deleting an author, genre, publisher or series that a book still uses
  answers `409`.
- Formats: `epub`, `pdf`, `cbz`, `cbr`.

### Ingest

Turns a file into a book, from an upload or a folder scan:

1. Stream the file to a temp folder, hashing it (SHA-256) as it is copied.
2. Detect the format from its first bytes (and the extension when needed).
3. Skip it if a book with the same hash exists (duplicate).
4. Read metadata: EPUB OPF, PDF info/XMP, ComicInfo.xml in CBZ/CBR. If that
   fails, guess from the file name (e.g. `Series Name v03 (2021).cbz`).
5. Store the file at `books/<ab>/<cd>/<sha256>.<format>`.
6. Create the book, finding or creating its authors, publisher and series by
   slug, in one transaction.
7. Queue the embedded cover; it is resized to `covers/<book id>/300.jpg` and
   `covers/<book id>/600.jpg`.

Scanned folders are only read, never changed.

## Routes

Auth: 🌐 public · 🔑 any logged-in user · 🛡️ `sudo` only

### Health

| Method | Path         | Auth | Response                      |
|--------|--------------|------|-------------------------------|
| GET    | `/health`    | 🌐   | `200 OK`                      |
| GET    | `/health/db` | 🌐   | `200 OK`, or `503` if DB down |

### Auth

| Method | Path             | Auth | Body                                    | Response                        |
|--------|------------------|------|-----------------------------------------|---------------------------------|
| POST   | `/auth/register` | 🌐   | `{username, email, password}`           | `201` user                      |
| POST   | `/auth/login`    | 🌐   | `{username, password}`                  | `200 {token, expires_at}`       |
| POST   | `/auth/logout`   | 🔑\* | —                                       | `204`                           |
| GET    | `/auth/me`       | 🔑   | —                                       | `200` user                      |
| POST   | `/auth/password` | 🔑   | `{current_password, new_password}`      | `204`                           |

\* Needs the bearer token to know which session to end.

A user is `{id, username, email, role, created_at}`.

### Library

The same five routes exist for `authors`, `genres`, `publishers`, `series` and
`books`:

| Method | Path                    | Auth | Response                                   |
|--------|-------------------------|------|--------------------------------------------|
| GET    | `/library/{resource}`   | 🔑   | `200 {items, total}` (`?limit=50&offset=0`, limit 1–200) |
| GET    | `/library/{resource}/{id}` | 🔑 | `200` item                               |
| POST   | `/library/{resource}`   | 🛡️   | `201` item                                 |
| PUT    | `/library/{resource}/{id}` | 🛡️ | `200` item (omitted fields are cleared)  |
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

### Ingest

| Method | Path                    | Auth | Body                  | Response                                    |
|--------|-------------------------|------|-----------------------|---------------------------------------------|
| POST   | `/library/books/upload` | 🛡️   | `multipart/form-data` | `201 {results: [{name, book_id, error}]}`   |
| POST   | `/library/scan`         | 🛡️   | —                     | `200 {added, skipped, failed}`              |

**Upload.** Send one or more `file` parts. An optional `genre_ids` field
(comma-separated ids) applies to every file and must come **before** them.
Each file is reported on its own: `error` is `duplicate` (with the existing
`book_id`), `too large`, `unsupported format` or `internal error`. With a single
file, its failure becomes the status: `413`, `415` or `500` (a duplicate is
still `201`).

```sh
curl -X POST localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F genre_ids=1,2 \
  -F file=@dune.epub \
  -F file=@saga-v01.cbz
```

**Scan.** Scans `LIBRARY_PATHS` now and answers when done (can take long the
first time). `409` if a scan is already running, `503` during shutdown.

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
| `CORS_ORIGINS`  | empty    | Allowed browser origins, comma-separated; empty = off  |
| `DATA_DIR`      | `./data` | Where books, covers and temp files go                  |
| `UPLOAD_MAX_MB` | `1024`   | Maximum size of one book file                          |
| `LIBRARY_PATHS` | empty    | Folders to import from, comma-separated (read only)    |
| `SCAN_INTERVAL` | `0`      | Time between scans, e.g. `6h`; `0` disables, min `1m`  |

## Development

```sh
make help          # list targets
make test          # tests with -race, writes coverage.out
make cover-check   # tests + minimum coverage (65%)
make lint          # gofmt, go vet, module boundaries, govulncheck, golangci-lint
make build         # static binary in bin/museion
make migrate-up    # apply migrations
make migrate-down  # roll back the last one (N=3 for three)
make loadtest      # load tests (build tag loadtest)
```

CI runs `tidy-check`, `lint`, `cover-check` and `build` on every push and PR,
builds the Docker image for `amd64` and `arm64`, and runs the load tests nightly.

### Docker

```sh
docker build -t museion .
docker run -p 8000:8000 -v museion-data:/data --env-file .env museion
```

The image is `distroless/static`, runs as a non-root user, and keeps its data
in the `/data` volume.
