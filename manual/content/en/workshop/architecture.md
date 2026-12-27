# How it fits together

A walk from `main()` to a SQL query. After it you know which folder to open for a given change, and which imports the build refuses.

## One binary, one wiring place

The server is one Go program. [`main.go`](../../../../main.go) is the only file that knows every module. Open it and find two functions.

- `run` loads the configuration, opens the database, checks the migrations, starts the HTTP server and the background jobs, and stops them again.
- `newApp` builds every service, hands them to each other, registers all the routes, and returns the handler and `runJobs`.

Read `newApp` from top to bottom once. It is long, and it is the map. The tests in the root package call it too, so what they test is what runs.

## Modules

The code is split under `internal/modules`:

| Folder | What it owns |
|---|---|
| `auth` | users, sessions, roles, signed links, the audit log |
| `library` | books, authors, genres, publishers, series |
| `ingest` | turning a file into a book, and its cover |
| `collections` | collections and favorites |
| `reading` | progress and bookmarks |
| `settings` | what the owner changes at run time, and moving files between backends |

A module may import another one only through its `api` package, also in tests. `ingest` creates books through `library/api.Catalog` and never imports `library`. Try it the wrong way and `make lint-modules` names the import.

`internal/platform` is the plumbing that any module may use: `db`, `storage`, `httpjson`, `limit` and more. It has no rules about books or users.

## Guards are passed in

No module imports `auth` to protect a route. Each handler has a `Routes` method that takes the guard as an argument, and `newApp` chooses it:

```go main.go
libraryHandler.Routes(mux, authHandler.RequireLibrary, requireSudo)
```

The first guard wraps the reads, the second the writes. `requireSudo` is a small closure over `authHandler.RequireRole`. When a handler needs to know who is asking, it calls `PrincipalFrom` from `auth/api`.

So a test inside a module can use a stand-in guard. It also means that such a test cannot tell you whether `main.go` picked the right one. `TestEveryRouteIsGuarded` in the root package does that.

## Layers inside a module

| File | Job |
|---|---|
| `handler.go` | read the request, call the service, turn errors into status codes |
| `service.go` | rules and transactions |
| `repository.go` | SQL |
| entity files | constructors such as `NewProgress` that validate |

The `library` module bends this a little. One generic `Repository` serves all five resources, and `table.go` describes their tables.

## Where a request goes

Take `GET /library/books/5`.

1. `accesslog.Middleware` gives it a request id and logs it at the end.
2. `cors.Middleware` answers browsers from other origins, if any are configured.
3. The `http.ServeMux` matches the pattern.
4. `RequireLibrary` checks the token or cookie, and lets the answer carry signed links.
5. The `get` method of `resource` in `library/handler.go` calls the catalog.
6. The repository runs the query, and `httpjson.Write` sends the answer.

## What runs beside the requests

`runJobs` starts four jobs: the cover worker, the session cleanup, the folder scanner and the settings job for file cleanup and moves. They stop when the server does.

For the full project tree and the dependency drawing, see [Architecture](../../../../docs/reference/architecture.md). Next, follow [one upload](upload.md) through these layers.
