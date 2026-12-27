# Set up the workshop

You have cloned the repository and you know some Go. By the end of this chapter you have the server and the web app running, an account of your own, and every check passing on your machine.

## What to install

- **Go**, the version on the `go` line of [`go.mod`](../../../../go.mod). Now it is 1.27.5.
- **Node 26**, with npm, for the web app.
- **make** and a **C compiler** such as `gcc`. The tests run with the race detector, which needs one.
- **golangci-lint**, for the full lint. See [the traps](#traps) below.

If you use [mise](https://mise.jdx.dev), `mise install` reads [`mise.toml`](../../../../mise.toml) and gets Go and Node for you. You do not need Docker or a database server: development uses SQLite.

## Run the API

Run these in the root of the repository:

```sh
cp .env.example .env
make migrate-up
```

The last command prints one `applied` line for each migration, from `applied 0001_auth` on, and ends like this:

```text You should see
sqlite: 19 migration(s) applied
```

The number grows as the project does. Now start the server:

```sh
make start
```

It logs a warning that has a `setup_token`, and then `msg="Starting server" addr=[::]:8000`. Leave it running. In a second terminal, ask if it is well:

```sh
curl localhost:8000/health/db
```

It answers `OK`.

## Run the web app beside it

In that second terminal:

```sh
cd web
npm ci
npm run dev
```

Vite says it is ready and shows a `Local:` address, normally `http://localhost:5173/`. It serves the web app and passes the API requests to port 8000. Changes in `web/src` show at once. After a change in Go, stop `make start` and run it again.

Next time, `make web-dev` from the root is enough.

## Create the first account

Open the `Local:` address. The front page says *This library is new and has no accounts yet*. Press **Set up this library**.

Copy the value after `setup_token=` from the server's terminal into **Setup token**. Fill in a username, an email and a password. The password needs at least six characters, with a letter, a digit and a symbol.

Press **Create first account**. You are signed in, and the page says *Your shelves are empty*. This account is the `sudo`: it can do everything.

Lost the token? Restart the server. Until an account exists, each start prints a new one.

## Run one test, then all the checks

Start with a single test:

```sh
go test ./internal/modules/auth -run TestLastSudoIsProtected -race -v
```

Among the log lines you see `--- PASS: TestLastSudoIsProtected`, then `PASS` and an `ok` line for the package. Tests of the whole app are in the root package:

```sh
go test . -run TestEveryRouteIsGuarded -race
```

It prints one line that starts with `ok`. Before you push, run what CI runs for your part of the code:

```sh
make lint
make cover-check
make web-check
```

- `make lint` reports `No vulnerabilities found.` and, at the end, `0 issues.` It needs the network to fetch some of its tools.
- `make cover-check` runs every test and ends with a line such as `total coverage: 92.7% (minimum 65%)`.
- `make web-check` checks the web app: types, lint, tests, build and size limits.

CI also runs [the browser tests](../../../../docs/reference/architecture.md#web-app) and the tests on [PostgreSQL and MySQL](../../../../docs/reference/development.md#postgresql-and-mysql).

## Traps

**The lint that did not run.** Without golangci-lint, `make lint` still succeeds. It only prints `golangci-lint not installed, skipped`. Install the version that CI uses:

```sh
go -C tools install github.com/golangci/golangci-lint/v2/cmd/golangci-lint
```

It lands in `$(go env GOPATH)/bin`, which must be in your `PATH`.

**The binary with no web app.** `make build` alone makes an API-only binary: its `/` answers `404`. Build the web app first:

```sh
make web
make build
```

**Sign-in from another device.** The session cookie needs HTTPS outside `localhost`. Over plain HTTP, the sign-in is refused with *logging in from a browser needs HTTPS*.

**Another port.** The Vite proxy expects the API on port 8000. If you change `PORT`, change [`web/vite.config.ts`](../../../../web/vite.config.ts) too.

## Where to go next

Read how the [modules may talk to each other](../../../../docs/reference/architecture.md#module-boundaries) before you write code, and [what must change together](../../../../docs/reference/development.md#changing-the-code) before you open a pull request. All the targets are in [Make targets](../../../../docs/reference/development.md#make-targets).
