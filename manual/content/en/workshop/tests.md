# Tests

Where the tests are, how to run them on all three databases, and what CI will not let pass.

## Run what you need

```sh
go test ./internal/modules/reading -run TestBookmarkLimitRace -race
go test . -run TestEveryRouteIsGuarded
make cover-check
```

The first runs one test of a module. The second runs a test of the whole app. The third runs everything with the race detector and ends with a `total coverage:` line.

## Where they live

- **Module tests** sit beside the code, in `internal/modules/X`. They build one module, with a stand-in for the login.
- **App tests** are the `*_test.go` files in the root. `newTestServer` in `main_test.go` calls the real `newApp`, so the guards and wiring are the ones that ship.
- **Browser tests** are in `web/e2e`. Unit tests of the web app sit in `web/src`.

Two helpers do much of the work.

`dbtest.Open`, in `internal/platform/db/dbtest`, gives each test an empty, migrated database and drops it afterwards. Use it for every new test that needs one.

`apitest.Serve`, in `internal/platform/apitest`, sends a request to a handler and compares the request and the answer with `api/openapi.yaml`. A status or a field that the file does not describe fails the test.

## On PostgreSQL or MySQL

The tests use SQLite unless `TEST_DB_DRIVER` says otherwise. Start a throwaway server with Docker and name it in the variables. The commands are in [PostgreSQL and MySQL](../../../../docs/reference/development.md#postgresql-and-mysql). Each test creates a database there and drops it, so never point them at a server that holds anything you want.

Watch the output. A test that skipped proves nothing.

## Tests whose names end in Dialect

Some things do not exist on SQLite, such as the lock that lets two migrations wait for each other. Those tests call `dbtest.NotSQLite`, and their names end in `Dialect`. With the server variables set, this runs them and fails if one was skipped or none ran:

```sh
scripts/check-dialect-tests.sh
```

The other direction is `dbtest.SQLiteOnly`, for what is about SQLite itself.

S3 tests work the same way: they are skipped without `TEST_S3_ENDPOINT`. See [S3](../../../../docs/reference/development.md#s3).

## Coverage

`make cover-check` wants at least 65% of all statements **and** at least 50% of each function. The second limit is the one you will meet. A new function with an untested error path can fail the build while the total is fine. The output names the function.

## Browser tests

```sh
make web build
cd web
npx playwright install --with-deps
npx playwright test
```

They start the built binary with a temporary SQLite database behind an HTTPS proxy, and run in Chromium, Firefox and WebKit. Build first: they test `bin/museion`, not your source.

## Load tests

```sh
make loadtest
```

They have the build tag `loadtest`, so normal runs do not see them. One sends 20 uploads at once and checks the peak memory of the server. In CI they run at night, and when the workflow is started by hand.

Next: [change a route](routes.md), where most of these tests speak up.
