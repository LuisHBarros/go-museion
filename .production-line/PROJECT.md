# Project — go-museion

- Status: APPROVED
- Discovered at: ef8babe8f2a94af597bf76cff484dae9c9e50ee1

<!-- Only a person changes the status to APPROVED. That also approves the commands below. -->

Every fact names its source in parentheses: a file with a line or a name in it, or a command that
was run. What has no source goes only under Assumptions.

## Settings

- Check: .production-line/check.sh
- Test report: .production-line/test-report.sh
- Base branch: master
- Test paths: :(glob)**/*_test.go, internal/platform/db/dbtest/, internal/platform/apitest/, web/e2e/, :(glob)web/src/**/*.test.ts, deploy/prometheus/alerts_test.yml, scripts/release-notes_test.sh
- Gate paths: Makefile, .golangci.yml, lint/, .github/workflows/, :(glob)scripts/check-*.sh, tools/go.mod, tools/go.sum, web/biome.json, web/lint/, web/scripts/budget.mjs, web/playwright.config.ts, web/tsconfig.json, web/package.json, manual/biome.json, manual/check.mjs
- Allowed commands: go test, go build, go vet, gofmt, golangci-lint run, make lint, make test, make cover-check, make build, make tidy-check, make alerts, make web-check, make manual, make manual-check
- Sources: Makefile, .golangci.yml, .github/workflows/ci.yml, tools/go.mod, docs/reference/development.md
- Features: .production-line/features
- Learnings: .production-line/LEARNINGS.md

## Languages and frameworks

- Go 1.27.5: one static binary with a JSON API and the `install`, `update`, `migrate`, `healthcheck` and `version` commands (go.mod; docs/reference/development.md, "Commands of the binary").
- The installer is a terminal UI on Bubble Tea, Huh and Lip Gloss (go.mod; internal/installer/).
- TypeScript and React 19 web app built with Vite, on Node 26, embedded in the binary (web/package.json; docs/reference/architecture.md, "Web app").
- A static manual in English, Portuguese and Spanish (manual/build.mjs; `make manual`).

## Architecture and boundaries

- Modular monolith: a module in `internal/modules/X` imports another only through its `api` package, also in tests (docs/reference/architecture.md, "Module boundaries"; scripts/check-modules.sh).
- `internal/platform` has no business logic; `main.go` is the only place that knows every module (same section).
- Inside a module: `handler.go`, `service.go`, `repository.go`, entity constructors (same page, "Layers inside a module").
- `internal/installer` sets up a Docker Compose deployment and runs the real `docker` (docs/reference/architecture.md, "Project tree"; internal/installer/docker.go, `terminalRunner`).
- The same SQL runs on SQLite, PostgreSQL and MySQL. The server never migrates on its own and refuses a database with a migration of a newer version (docs/reference/architecture.md, "Database").

## Dependencies

- Go modules (go.mod, go.sum). A new direct dependency is also added to the `depguard` allow list (.golangci.yml).
- npm with lock files in web/, web/tools/ and manual/ (Makefile, `web-check` and `manual`).
- Lint tools are locked in tools/go.mod; golangci-lint is 2.16.0 (tools/go.mod).

## Commands

| Purpose | Command | Source |
| --- | --- | --- |
| Run | `cp .env.example .env`, `make migrate-up`, `make start` | docs/reference/development.md |
| Build | `make build`; with the web app `make web build` | Makefile |
| Format and lint | `make lint` | Makefile, `lint` |
| Test with coverage | `make cover-check` | Makefile, `cover-check` |
| One test | `go test ./internal/modules/auth -run TestName -race` | docs/reference/development.md, "Tests" |
| PostgreSQL or MySQL | `TEST_DB_DRIVER=postgres … go test ./... -race` | docs/reference/development.md |
| Installer with Docker | `make install-test`, needs the image `ghcr.io/luishbarros/go-museion:install-test` | Makefile, `install-test` |
| Image with compose | `make smoke` (`DB=postgres` or `mysql`) | Makefile, `smoke` |
| Manual | `make manual manual-check` | Makefile |

## Quality gates

- `make tidy-check`: go.mod and go.sum are tidy (Makefile).
- `make lint`: gofmt, go vet, module boundaries, project tree, deploy files, the release-notes test, deadcode, govulncheck, golangci-lint with the rules in lint/rules.go (Makefile, `lint`). It skips golangci-lint if it is missing; check.sh fails instead.
- `make alerts`: Prometheus rules and their tests, in Docker (Makefile).
- `make cover-check`: tests with the race detector, at least 65% in total and 50% of each function (Makefile).
- `make web-check build`: generated API types, Biome (also on the manual), web unit tests, build, size limits (Makefile; web/package.json).
- `make manual manual-check`: broken links, missing pictures, unknown routes (Makefile).
- `make cover-check` writes coverage.out, which .gitignore lists (.gitignore; `git status --short` after the run).
- Last run: exit 0, 55 s with warm caches, on ef8babe (`.production-line/check.sh`). Not part of it and not run: browser tests, PostgreSQL and MySQL, S3, `make smoke`, `make install-test`, image build, load tests.

## Tests

- Conventions: Go tests are beside the code in `*_test.go`; tests of the whole app are in the root package and go through `newApp` (docs/reference/development.md, "Tests"; main.go).
- `dbtest.Open` gives each test its own database (internal/platform/db/dbtest/dbtest.go). Tests that need PostgreSQL or MySQL end in `Dialect` (docs/reference/development.md).
- Installer tests with real Docker have the build tag `installtest` (internal/installer/install_docker_test.go).
- The report ran twice with the same results: 2026 passed, 3 skipped (`TestMigrateDialect`, `TestMigrateCancelDialect`, `storage.TestS3`). At 025631a, added failing, skipped and unloadable Go and web tests were reported as `failed`, `skipped` and `error` (.production-line/test-report.sh, run with scripts/test-report.sh of the production line).

| Kind of change | Tests it needs | What they need to run |
| --- | --- | --- |
| Go code | `go test` with `-race` | nothing (Makefile, `test`) |
| SQL or migrations | also on PostgreSQL and MySQL | a database server (docs/reference/development.md) |
| S3 storage | `TestS3` | RustFS and `TEST_S3_ENDPOINT` (docs/reference/development.md, "S3") |
| Installer, compose files | unit tests, and `make install-test` | Docker and a built image (Makefile, `install-test`) |
| Web app | Vitest; Playwright for the browser | Node; Playwright browsers (web/package.json; web/playwright.config.ts) |
| Manual | `make manual manual-check` | Node (Makefile) |

## CI

- On pull requests, pushes to master, tags and nightly (.github/workflows/ci.yml).
- Beyond the check: browser tests, the tests on PostgreSQL and MySQL, S3 tests, image for amd64 and arm64, `smoke`, the installer cases `sqlite, postgres, mysql, existing-postgres, rustfs, rustfs-folder, existing-rustfs, update-sqlite, update-postgres, update-mysql, update-existing-postgres, update-rustfs-folder`, and nightly load tests (.github/workflows/ci.yml).
- SonarCloud also reports on pull requests (`gh pr checks 38`).
- A tag publishes the image, the release with compose files and binaries, and notes from scripts/release-notes.sh (.github/workflows/release.yml).

## External services

- Docker: the installer, `alerts`, `smoke`, `install-test` (Makefile).
- PostgreSQL 18, MySQL 8.4, RustFS 1.1.0: optional for the server; unit tests use SQLite and a fake S3 (.github/workflows/ci.yml; docs/reference/development.md).
- ghcr.io holds the published image (.github/workflows/release.yml).

## Git conventions

- Branches `feature/`, `fix/`, `perf/`; commits `type(scope): summary`; merged with merge commits (`git log --format=%s -25`).
- Hooks: prepare-commit-msg, local and not in the repository, blocks an author or committer other than the owner (.git/hooks/prepare-commit-msg).

## Agent instructions

- docs/reference/, one page for each area; read the one that you change (docs/reference/README.md).
- docs/reference/development.md, "Changing the code".

## Change together

- A route: api/openapi.yaml, `TestEveryAnswerIsAsDescribed`, docs/reference/routes.md, bruno/ (docs/reference/development.md, "Changing the code").
- A package: the project tree in docs/reference/architecture.md (same section; `make lint-tree`).
- An environment variable: .env.example, the compose files, docs/reference/configuration.md (same section; `make lint-deploy`).
- A Go version: go.mod and Dockerfile (same section).
- scripts/release-notes.sh and scripts/release-notes_test.sh (Makefile, `test-scripts`).

## Prevention mechanisms

- Own lint rules in lint/rules.go, run by golangci-lint; run `golangci-lint cache clean` after editing (docs/reference/development.md).
- Scripts scripts/check-*.sh, run by `make lint` (Makefile).
- Tests of the whole app in the root package, such as `TestEveryRouteIsGuarded` (docs/reference/development.md).

## Assumptions

- `master` is the base branch; confirm that no other branch takes pull requests.
- CLAUDE.md, .claude/rules/ and .claude/skills/ exist only uncommitted in the owner's checkout, so worktrees do not have them. Commit them if sessions must follow them.
