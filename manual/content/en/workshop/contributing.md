# Send a change

What to run before you push, what CI will run after, and how to teach the linter a mistake you do not want to see twice.

This repository has no contributing guide and no licence file yet. This page describes only what its checks enforce.

## Work on a branch

CI runs on every pull request, on pushes to `master`, on version tags and at night. A push to `master` also publishes the `edge` image, so keep your work on a branch until it is reviewed.

## Check before you push

```sh
make tidy-check
make lint
make cover-check
make web-check
make manual manual-check
```

`tidy-check` fails if `go.mod` or `go.sum` changes under `go mod tidy`. `lint` should end with `0 issues.` If it says `golangci-lint not installed, skipped`, you have not linted. [The workshop](index.md#traps) shows how to install it. The last line builds this manual, and finds broken links and routes that do not exist.

`make lint` is more than a linter. It also checks:

- module boundaries (`scripts/check-modules.sh`);
- that the project tree in the architecture page lists every package;
- the compose files, the Dockerfile and the pinned actions;
- dead code, and known vulnerabilities.

## What CI adds

On top of your commands it runs the browser tests, the tests on PostgreSQL and MySQL, the Prometheus alert rules, and the S3 tests. It builds the image for `amd64` and `arm64` and starts it with each database. All of it is in [`ci.yml`](../../../../.github/workflows/ci.yml).

## What a good pull request has

- One change, with its tests.
- Everything that [must change together](../../../../docs/reference/development.md#changing-the-code): a route and its specification, a variable and `.env.example`, a new package and the project tree.
- A new direct dependency added to the `depguard` list in `.golangci.yml`. Without it the lint fails. Ask yourself first if you need it.
- Documentation that says what the code does now.

## The project's own lint rules

[`lint/rules.go`](../../../../lint/rules.go) has rules that no ready-made linter has. Each comes with a comment that says why. Some of them:

| Rule | Wants |
|---|---|
| `constantSQL` | queries that are constants, with values bound to `?` |
| `savedTime` | `db.Now()` in modules |
| `limitWithoutLock` | a limit counted by a `...ForUpdate` method |
| `noModTime` | served files without their modification time |
| `noURLInLogs` | no query strings in logs, they carry link signatures |

## Add a rule

When a review finds a real bug, try to catch its whole kind. A rule is a function that takes a `dsl.Matcher`:

```go
func savedTime(m dsl.Matcher) {
	m.Import("time")

	m.Match(`time.Now().UTC()`).
		Where(m.File().PkgPath.Matches(`/internal/modules/`) && !m.File().Name.Matches(`_test\.go$`)).
		Report(`use db.Now(), which has the precision that the databases keep`)
}
```

Write the comment above it, including what it does not see. Then clear the cache, or you will read old results:

```sh
golangci-lint cache clean
make lint
```

Break the rule on purpose once and see it complain. A rule that never fired may never fire. If a pattern cannot express the mistake, write a test or a script in `scripts/` instead.

## Translate a chapter

The manual is in English, Portuguese and Spanish. A translation is a file with the same name in the folder of its language, such as `manual/content/pt/manual/install.md`. Without one, the site shows the English chapter and says so. The reference is in English only.

`make manual` compares each translation with the English chapter. The code, the sections, the pictures and the addresses of the links must be the same, so a command cannot be right in one language and old in another. When you change one of these in English, change it in the other languages too.

Use the words that the app shows. They are in `web/src/messages.ts`.
