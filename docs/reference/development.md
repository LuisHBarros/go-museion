# Development

This page shows how to run, test and release the server from source.
It is for contributors. See [Architecture](architecture.md) for how the code is organized.

You need Go (the version in [`go.mod`](../../go.mod)). The web app also needs Node 26,
see [Web app](architecture.md#web-app).

```sh
cp .env.example .env     # SQLite by default
make migrate-up          # create the tables
make start               # serve on :8000
```

## Commands of the binary

The binary has its own commands, for a server without the repository. In the Docker
image it is `/server`; `make build` writes it to `bin/museion`.

| Command                                   | Does                                            |
|-------------------------------------------|-------------------------------------------------|
| `server`                                  | Serves the API and the web app                  |
| `server install`                          | Sets up a server here with Docker Compose       |
| `server update`                           | Updates a server that `server install` set up to the version of the binary |
| `server migrate up`, `down [N]`, `status` | Applies, rolls back or lists the migrations     |
| `server healthcheck`                      | Exits 0 if the server on this machine and its database answer, or 1 |
| `server version`                          | Prints the version, commit and build date       |

## Make targets

```sh
make help          # list targets
make test          # tests with -race, writes coverage.out
make cover-check   # tests + minimum coverage (65% in total, 50% per function)
make lint          # gofmt, go vet, module boundaries, project tree, deploy files, scripts, dead code, govulncheck, golangci-lint
make tidy-check    # fail if go.mod or go.sum are not tidy
make build         # static binary in bin/museion
make web           # build the web app; then make build embeds it
make web-dev       # run Vite, with a proxy to the API on port 8000
make web-check     # API types, web lint, unit tests, build and size limits
make manual        # build the manual into manual/dist; fails on a broken link or a missing picture
make manual-check  # the routes in the manual and the reference exist
make manual-serve  # show the built manual on localhost:8080
make manual-shots  # take the pictures of the manual again
make migrate-up    # apply migrations
make migrate-down  # roll back the last one (N=3 for three)
make loadtest      # load tests (build tag loadtest)
make alerts        # check the Prometheus alert rules (needs Docker)
make smoke         # build the image and check it with compose (DB=postgres or mysql)
make install-test  # run the installer (needs Docker and an image tagged install-test)
```

`make lint` skips golangci-lint, with only a message, if it is not installed. To build
the version that CI uses, locked in [`tools/go.mod`](../../tools/go.mod):

```sh
go -C tools install github.com/golangci/golangci-lint/v2/cmd/golangci-lint
```

The project has its own lint rules in [`lint/rules.go`](../../lint/rules.go). Run
`golangci-lint cache clean` after editing them, or the old results stay.

## Tests

```sh
go test ./internal/modules/auth -run TestName -race   # one test
go test . -run TestEveryRouteIsGuarded                # tests of the whole app are in the root package
```

### S3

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

### PostgreSQL and MySQL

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

SQLite skips the tests of what only Postgres and MySQL have, such as the lock of the
migrations. Their names end in `Dialect`, and with the same variables
`scripts/check-dialect-tests.sh` runs them and fails if one was skipped.

## Changing the code

[`api/openapi.yaml`](../../api/openapi.yaml) is written by hand, and the tests keep it true:
they fail for a route that is not in it, or an answer with a status or a field that it
does not describe. A new route also goes in `TestEveryAnswerIsAsDescribed`, and one with a
JSON body in `TestRequiredFieldsAreRequired`. What only sudo can change has to be in the
audit log, unless it is under `/library/`. An answer that is hard to provoke here, such as
`503`, is compared in the test of its module, with `apitest.Serve`.

Some things must change together:

- A new or changed route: [`api/openapi.yaml`](../../api/openapi.yaml), the tests above,
  the [route tables](routes.md) and the Bruno collection in [`bruno/`](../../bruno).
- A new package: the [project tree](architecture.md#project-tree) (`make lint-tree`).
- A new environment variable: [`.env.example`](../../.env.example), the compose files
  (`make lint-deploy`) and [Configuration](configuration.md).
- A new direct dependency: the `depguard` allow list in [`.golangci.yml`](../../.golangci.yml).
- A new Go version: `go.mod` and the `Dockerfile` together (`make lint-deploy`).

Commands that owners paste, in the README, [Deployment](deployment.md),
[Backup](backup.md) and the manual, have no comments: zsh takes the `#` as an argument or a
command. Put the explanation in the text (`TestCommandsForOwnersHaveNoComments`).

Before you write what survives a delete, a restore or going back to an older version, do it
with an uploaded, a scanned and a manual book. Look at both the list and the file: nothing
else checks such a sentence.

## CI

[CI](../../.github/workflows/ci.yml) runs on every pull request, on pushes to `master`,
on version tags and nightly. It:

- runs `web-check`, builds the binary and runs the browser tests;
- builds the manual and runs `manual-check`;
- runs `tidy-check`, `lint`, `alerts`, `cover-check` (with the S3 tests) and `build`;
- runs the tests on Postgres and MySQL and checks that none of the `Dialect` ones was skipped;
- builds the Docker image for `amd64` and `arm64`;
- runs `scripts/smoke.sh` on the image with each database, and checks that it starts on `arm64`;
- runs `make install-test`, the installer against Docker.

The load tests run only in the nightly run, or when the workflow is started by hand.

## Releases

A push to `master` publishes the `edge` image. A tag publishes a version, once CI has
passed, and creates its GitHub release with the compose files, the binaries `museion-linux-amd64`
and `museion-linux-arm64`, their `SHA256SUMS` and upgrade notes, which list the new
migrations:

```sh
git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0
```

A tag such as `v1.0.0-rc.1` is a pre-release: it does not move `latest`, `1` or `1.0`.
Versions before 1.0 have no major tag (`0`).

## Docker

```sh
docker build --pull -t museion .
docker run --rm -v museion-data:/data museion migrate up
docker run -p 127.0.0.1:8000:8000 -v museion-data:/data museion
```

To deploy with compose, see [Deployment](deployment.md).
