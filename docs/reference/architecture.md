# Architecture

This page describes how the code is organized: the modules, the web app, the database and the background jobs.
It is for contributors, and for anyone who wants to know how the server works inside.

The project is a **modular monolith**: one binary, split into modules that only
talk to each other through a small `api` package.

## Project tree

```
main.go                     wires config, database, storage and modules; runs the HTTP server
api/                        the OpenAPI specification, served at /openapi.yaml
commands.go                 the subcommands: install, update, migrate, healthcheck, version
cmd/migrate/                runs the migrations of a folder, for development
migrations/                 SQL for sqlite, postgres and mysql, built into the server
deploy/prometheus/          alert rules
compose.yaml                deployment with SQLite; also compose.{postgres,mysql,rustfs}.yaml
Dockerfile                  builds the web app and the binary into a distroless image
internal/
  installer/                sets up a Docker Compose deployment from questions in the terminal
  modules/
    auth/                   users, roles, sessions, signed links, audit log, auth middleware
      api/                  what other modules may use of auth (the current user, the audit log, signed links)
    library/                catalog: authors, genres, publishers, series, books
      api/                  what other modules may use of library (Catalog and Books interfaces)
    ingest/                 turns files into books: upload, folder scan, covers
      metadata/             EPUB, PDF, CBZ, CBR and ComicInfo parsers
    collections/            personal, ordered lists of books, and favorites
    reading/                where each user is in each book, and their bookmarks
    settings/               sudo settings: server options, storage backend, moving and cleaning up files
      api/                  what other modules may use of settings (the server options in effect)
  platform/                 shared infrastructure, no business logic
    config/                 settings from the environment and .env
    db/                     connection, dialects, transactions, error mapping
    migrate/                applies, rolls back and checks migrations
    accesslog/              the logger, and one log line per request
    metrics/                the numbers for Prometheus
    storage/                file storage: local disk and S3, behind a Storage interface
    comic/                  the pages of CBZ and CBR files
    httpjson/               JSON request decoding and responses
    httpserver/             the write timeout, which every wait must stay below
    limit/                  limits on work at once, memory and disk space
    router/                 what the modules need of a router to register their routes
    cors/                   CORS middleware
    slug/                   slugs for names and titles
web/                        serves the web app, embedded from web/dist
  src/                      the source of the web app (React and TypeScript)
  e2e/                      browser tests
bruno/                      a Bruno collection of the API requests
docs/reference/             these pages
manual/                     builds the manual, a static site, from its chapters and these pages
lint/rules.go               go-ruleguard rules used by golangci-lint
tools/go.mod                locks the versions of the lint tools
scripts/check-modules.sh    enforces module boundaries
scripts/check-tree.sh       checks this tree against the packages
scripts/check-deploy.sh     checks the compose files, the Dockerfile and the workflows
scripts/check-dialect-tests.sh  runs the tests that need PostgreSQL or MySQL
scripts/smoke.sh            runs an image with the compose files and checks it
scripts/release-notes.sh    writes the upgrade notes of a release
scripts/previous-tag.sh     finds the tag a release is compared with
```

## Module boundaries

A module may import another module **only through its `api` package**, also in tests.
`ingest` uses `library/api.Catalog` to create books and set covers; it never
imports `library` itself. `make lint-modules` (and CI) fails on any other
cross-module import. The packages in `internal/platform` have no business logic.

`main.go` is the only place that knows every module: it builds the services,
passes them to each other and registers the routes.

Modules also don't import `auth` to protect their routes: `main.go` passes
guards into each module's `Routes`. `RequireLibrary` needs a logged-in user,
`requireSudo` needs the `sudo` role, and `RequireReader` also accepts a signed
link to a file, a cover or a page (see [Auth](auth.md)). A module
that needs to know who the user is reads it with `auth/api.PrincipalFrom`.

```mermaid
flowchart LR
    main[main.go] --> auth
    main --> library
    main --> ingest
    main --> settings
    main --> collections
    main --> reading
    auth -->|settings/api| settings
    library -->|auth/api| auth
    library -->|settings/api| settings
    ingest -->|library/api.Catalog| library
    ingest -->|settings/api| settings
    settings -->|library/api.Catalog| library
    settings -->|auth/api| auth
    collections -->|library/api.Books| library
    collections -->|auth/api| auth
    reading -->|library/api.Books| library
    reading -->|auth/api| auth
    library --> storage[(platform/storage)]
    ingest --> storage
    settings --> storage
    auth --> db[(platform/db)]
    library --> db
    settings --> db
    collections --> db
    reading --> db
```

## Web app

The binary also serves a web app: every file in `web/dist` when it is built is embedded
in it (hidden files are left out). The app has `/` and everything under `/app/`, which all
answer `index.html`, and one route for each of its other files, such as
`/assets/main-1a2b.js`. Any other path belongs to the API, so a wrong one still answers
`404`, or `405` for a wrong method. The app is served with a `Content-Security-Policy`,
and in Brotli or gzip when the browser accepts it.

Use Node 26 for development. Run `make web build` to embed the browser app in
`bin/museion`. The Docker build includes this step automatically. The server needs
no Node runtime. With a clean checkout, `make build` alone produces an API-only binary.

For local development, run `make migrate-up` and `make start`, then
`cd web && npm ci && npm run dev` in another terminal (`make web-dev` also starts
Vite). Open the localhost URL printed by Vite. It proxies the API to port 8000. Use
HTTPS outside localhost because the browser session uses a secure cookie. WebKit may
also need HTTPS on localhost.

Run `make web-check` for generated API types, Biome, unit tests, the build and compressed
size limits. After changing [`api/openapi.yaml`](../../api/openapi.yaml), run
`cd web && npm ci --prefix tools && npm run types`.

For the browser tests, run `make web build`, then
`cd web && npx playwright install --with-deps && npx playwright test`. They run in
Chromium, Firefox and WebKit. They start the binary with a temporary SQLite database,
behind an HTTPS proxy on port 38764 (`E2E_PORT`) with a temporary certificate made by
OpenSSL. The binary itself uses the next port.

## Layers inside a module

The modules follow the same shape:

| File            | Role                                                      |
|-----------------|-----------------------------------------------------------|
| `handler.go`    | HTTP: decodes requests, maps errors to status codes       |
| `service.go`    | business rules and transactions                           |
| `repository.go` | SQL, written once and rebound per dialect                 |
| entity files    | constructors (`NewUser`, `NewBook`, ...) that validate    |

`ingest` has no `repository.go`: it creates books through `library/api.Catalog`.
In `library`, one generic `Repository` serves all the resources, and `table.go`
describes their tables.

Unexpected errors are logged and answered with a generic `500 internal error`,
so internals never leak to clients.

The server gives each request 10 seconds to be answered
(`httpserver.WriteTimeout`), and a wait for a lock or a slot must end before
that. Slow transfers, such as uploads and book files, set a longer deadline of their own.

## Database

SQLite, PostgreSQL and MySQL are supported (`DB_DRIVER`, see
[Configuration](configuration.md)). Each has its own
migration folder, built into the server, which picks the one that matches the driver.

The server never migrates on its own. It refuses to start if a migration is
missing or did not finish, or if the database has one from a newer version. Two
migrations at once are safe on PostgreSQL and MySQL: the second waits for the
first. SQLite has no such lock, so only one process should migrate it.

The same SQL runs on all three databases:

- Queries are written with `?` placeholders and run through `db.Dialect`, which rebinds them.
- Transactions use `db.WithTransaction`. Inside one, use its `tx`, never the pool.
- `Dialect.LockRow` must be the first statement of its transaction.
- Times come from `db.Now()`.
- A schema change needs an up and a down file with the same number in each of
  `migrations/{sqlite,postgres,mysql}`.

SQLite uses one connection, so its transactions never overlap. Race bugs only show
on PostgreSQL and MySQL.

## Background jobs

Started by `main.go` and stopped cleanly on `SIGINT`/`SIGTERM`:

- **Session cleanup**: deletes expired sessions at startup and then every 30 minutes.
  It also forgets failed logins older than the lockout window, and
  deletes the entries of the audit log older than 180 days.
- **Folder scan**: runs only when `LIBRARY_PATHS` is set. It checks every minute and
  scans them once the scan interval has passed since the start of the last scheduled
  scan; the first scan is right after startup. The interval comes from
  the [server options](settings.md), so a change applies within a minute, and
  `0` turns scans off. See [Ingest](ingest.md).
- **Covers**: makes the covers of new books, one at a time to keep memory low. The
  jobs are rows of `cover_jobs`, created with their book, so a crash loses none. A
  storage or database error is tried again after 1 min, 5 min, 30 min, 2 h and 12 h;
  a broken image gives up at once.
- **Storage cleanup**: deletes files that no book uses, when sudo asks for it or
  every `cleanup_interval_hours` (off by default). The first scheduled cleanup comes
  a whole interval after startup. See [Storage](storage.md#cleanup).
- **File move**: moves book files and covers to another storage backend when
  sudo starts it (see [Storage](storage.md)). Cancelled on shutdown; start it
  again to resume.
