# Update an installed server (museion update)

- Status: APPROVED

<!-- Only a person changes the status to APPROVED. -->

## Problem

`museion install` pins an exact `MUSEION_VERSION` in `.env`, so the documented
`docker compose pull && docker compose up -d` keeps the old version, and the manual steps
are easy to get wrong (issue #39). The owner of the server downloads the newer binary and
runs `museion update` to end with that version healthy and the data intact, or with an
error that says how to go back.

## Requirements

Approved by the owner in stage 0.

- `museion update` updates a folder made by `museion install` to the version of the binary.
- The backup covers only the database. For a database server that the installer did not
  start, the owner confirms that they have a backup.
- A change of the major version of PostgreSQL or MySQL stops the update before anything
  changes, and points to the manual steps.
- If the installed or the new version is not an exact release (`latest`, `edge`, `1.4`, a
  development build), the command refuses and points to the manual steps. Pre-releases such
  as `1.0.0-rc.1` are exact.

Approved assumptions:

- A-1: the backup stays in the installation folder and is never removed automatically.
- A-2: hand edits of `compose.yaml` are not merged. The old file is kept and the output says
  to move such changes to `compose.override.yaml`.
- A-3: an installation that the installer did not finish can be updated; `museion install`
  then continues it.
- A-4: restoring is manual. The command does not roll back by itself.
- A-5: the RustFS image becomes that of the new release. RustFS data and books in object
  storage are not backed up, and the command says so.

## Acceptance Criteria

- AC-01: Updates an installer-made installation to the binary's version with SQLite,
  PostgreSQL and MySQL (container or existing server), with and without RustFS, with data in
  a volume or a folder.
- AC-02: Accounts, books, settings, secrets, `compose.override.yaml` and all other `.env`
  lines, also those that the owner added, are unchanged.
- AC-03: Asks for the folder, shows the installed and the new version, and changes nothing
  until confirmed.
- AC-04: With the same version and no unfinished update, says so and changes nothing.
- AC-05: Refuses a downgrade.
- AC-06: Refuses a folder that the installer did not make, or whose Docker project belongs to
  another folder; changes nothing; points to the manual steps.
- AC-07: New images are downloaded while the old server runs. If that fails, the server keeps
  running and the files are unchanged.
- AC-08: If the backup fails or is incomplete, nothing is updated, the files are unchanged and
  the old server is started again.
- AC-09: Before any file is replaced, the previous compose files and `.env` are kept next to
  the backup, readable only by their owner. The command says where.
- AC-10: Success is reported, with the running version, only when the new server is healthy.
  Otherwise the command exits non-zero, shows the logs, and says where the backup is and how
  to go back.
- AC-11: Running it again after a failure or an interruption at any step finishes the update,
  also when `MUSEION_VERSION` already is the new one.
- AC-12: `museion install` on a folder with an older version says so, points to
  `museion update` and changes nothing.
- AC-13: A test with real Docker updates from an older version to a newer one and checks that
  the data survived.
- AC-14: `docs/reference/deployment.md` (*Upgrades*, *Commands*), the *Upgrade* chapter of
  the manual (en, pt, es) and `scripts/release-notes.sh` describe it.

## Business Invariants

- INV-01: No new migration runs without a complete backup from before it, or the owner's
  confirmation that one exists.
- INV-02: A re-run never overwrites or deletes a backup taken before an update.
- INV-03: The server is stopped while the database is backed up.
- INV-04: No volume, book or database is ever deleted.
- INV-05: `compose.override.yaml` is never written.

## Existing Architecture

Read, not run.

- `internal/installer` is the whole installer. `docker` (docker.go) wraps the CLI through the
  `runner` interface, which tests fake. `form` asks the questions, in the wizard or as plain
  prompts (`ACCESSIBLE`), and `printer` writes the output.
- Reused: `installed`, `readEnv`, `setEnv`, `writeFile` (atomic, mode 0600), `copyFile`,
  `checkOwnProject`, `docker.check`, `docker.up`, `docker.logs`, `projectName`, `expandDir`.
- `.env` lists the compose files in `COMPOSE_FILE` and has `COMPOSE_PROJECT_NAME`.
- `compose.yaml` uses `${MUSEION_VERSION}`. `migrate` runs before `server`, which has a
  healthcheck that `up --wait` waits for.
- `commands.go` embeds the four compose files and turns the binary version into the image tag.

## Proposed Design

A new file group `internal/installer/update*.go`; no new package.

1. **Preflight**, which changes nothing: ask for the folder; `docker.check`; `installed`;
   `checkOwnProject`; take a lock on the folder (`flock` on `.museion-update.lock`); read
   `MUSEION_VERSION` and compare it with the binary's version.
2. **Stage** the new compose files of those in `COMPOSE_FILE` (never the override) and a copy
   of `.env` with the new version in `.museion-update/` (mode 0700, removed afterwards).
   `docker compose --project-directory <dir> --env-file <staged .env> -f ... config --format
   json` gives the new effective configuration, override included. A configuration that
   compose refuses stops here.
3. **Database check**: from the current effective configuration, the kind is SQLite
   (`DB_DRIVER`), a container (a `db` service and `DB_HOST=db`) or an existing server (all
   else). If the leading number of the `db` image tag differs, or the images differ and a tag
   cannot be read, stop.
4. **Confirm**: show the folder and both versions; for an existing server, also ask the owner
   to confirm that they have a backup.
5. **Download** while the old server runs: the museion image with `docker pull` only if it is
   absent (an exact tag never moves), the other services with `compose pull`.
6. **Back up**: stop `server`; write to `update-backups/<from>-to-<to>-<UTC time>/.partial`
   the database (`pg_dump` or `mysqldump` inside `db`, streamed to a file; for SQLite,
   `compose cp` of `museion.db` and of `-wal` and `-shm` if they are there), then copies of
   `.env` and of the files in `COMPOSE_FILE`; check the dump (it ends with "dump complete";
   the SQLite file has its header); rename the folder to its final name. On any failure or
   Ctrl+C, start the old server again with a context that is not cancelled.
7. **Record** `.museion-update.json` (`from`, `to`, `backup`).
8. **Switch**: first `MUSEION_VERSION` with `setEnv`, then the compose files with `copyFile`.
9. **Start** with `docker.up`. On success remove the record and the staging folder, and report
   the version, the backup folder and the note about A-2 and A-5. On failure show
   `docker.logs`, the backup folder and the link to the steps to go back.

**Running it again** (AC-11) depends on the record:

- No record, or `MUSEION_VERSION` is not its `to` (nothing was switched, or the owner went
  back): a normal update with a new backup folder.
- `MUSEION_VERSION` is `to`, and the server container is healthy and runs the image of `to`:
  the earlier update finished. Remove the record and go on as without one.
- Otherwise the switch is unfinished. If the binary's version is `to`, keep the recorded
  backup, take no new one, and go on from step 8. If it is newer, take a new backup folder
  as well, keep the old one, and name both when the start fails. If it is older, refuse.

`MUSEION_VERSION` is switched first so that "it is still `from`" proves that the command
changed no file and ran no migration.

**`museion install`** (AC-12): `resume` compares the two versions after `installed`. If both
are exact and the installed one is older, it returns an error that names `museion update`,
before it runs Docker's `up`.

**Questions**: plain prompts on the terminal (`form` in accessible mode), not the wizard,
whose step list is that of the installation. Like the installer, the command needs a
terminal unless `ACCESSIBLE` is set.

**New dependencies**: none. The version comparison is written in the package.

## Alternatives Considered

- The wizard for the questions: one look for both commands, but its steps are fixed to the
  installation, and update asks only two or three questions.
- `golang.org/x/mod/semver`: tested code, but a new direct dependency and a change of
  `.golangci.yml`, a gate path, for about 30 lines.
- Reading the image of `db` from the YAML of the embedded files: no staging, but it misses
  what the override changes, and needs a YAML dependency.
- An alpine container to archive the SQLite files, as `backup.md` does: a new external image.
  `compose cp` needs none.
- The state of the update as keys in `.env`: `setEnv` cannot remove a line.

## Affected Components

- `internal/installer`: new `update.go`, `update_backup.go`, `version.go`, `lock_unix.go`,
  `lock_other.go`; changed `install.go` (`resume`), `installer.go`, `docker.go`,
  `form_questions.go`.
- `commands.go`, `commands_test.go`.
- `.github/workflows/ci.yml` (gate path).
- `scripts/release-notes.sh`, `scripts/release-notes_test.sh`.
- `docs/reference/deployment.md`, `architecture.md` (project tree comment of `commands.go`),
  `development.md` (command table, CI), `manual/content/{en,pt,es}/manual/upgrades.md`,
  `README.md`.

Change together: no route, no new package, no new environment variable, no Go version change.
`release-notes.sh` changes with its test.

## API and Data Contracts

<!-- Name every new function or type that the tests will call. Stage 2 may declare only those. -->

The command `museion update`, without arguments. Usage text:
`usage: server [migrate ... | install | update | healthcheck | version]`.

A declaration of stage 2 returns an error or a zero value; it does not panic, so that the
other tests of the package still report.

- `func Update(ctx context.Context, opts Options) error`
- `func (in *installer) update(ctx context.Context) error`
- `type updateQuestions interface`, implemented by `*form`, and the field
  `installer.askUpdate`:
  - `updateFolder(ctx context.Context, dir *string) error`
  - `confirmUpdate(ctx context.Context, dir, from, to string) error`
  - `confirmBackup(ctx context.Context) error`
- `type release`, `func parseRelease(s string) (release, bool)`,
  `func (r release) compare(other release) int`
- `runner.stream(ctx context.Context, dir string, w io.Writer, args ...string) error`: stdout
  of docker goes to `w`; implemented by `terminalRunner` and by the fakes.
- `type updateState struct { From, To, Backup string }`,
  `func readUpdateState(dir string) (updateState, bool, error)`,
  `func writeUpdateState(dir string, s updateState) error`
- `func lockDir(dir string) (unlock func(), err error)`
- `func majorChanged(oldImage, newImage string) bool`

Files in the installation folder: `.museion-update.json`
(`{"from":"1.2.3","to":"1.3.0","backup":"update-backups/..."}`), `.museion-update.lock`,
`.museion-update/` (temporary), `update-backups/<from>-to-<to>-<time>/`.

## Failure Scenarios

| Failure | Result |
| --- | --- |
| Docker missing, not answering or too old | Error before anything changes |
| Another update of this folder runs | Error, nothing changes |
| New configuration refused (override conflict, missing variable) | Error before the download |
| Pull fails | Server keeps running, files unchanged |
| Disk full or dump cut short | No final backup folder, old server started, files unchanged |
| Existing database server not confirmed | Stops before the server is stopped |
| Ctrl+C before the switch | Old server started again |
| Ctrl+C or power cut after the switch | The next run finishes with the recorded backup |
| Migration fails, or the server is not healthy | Non-zero exit, logs, backup folder, how to go back |
| Record unreadable, or its backup folder gone | Stops and says so; changes nothing |

## Test Strategy

- Unit tests with the fake runner and fake questions (`install_test.go` bench): every refusal
  (AC-04 to AC-06), the order of the docker commands and the files after each failure (AC-07,
  AC-08, AC-10, INV-01 to INV-05), every branch of the re-run (AC-11), modes of the backup
  (AC-09), no secret in output or arguments.
- `make cover-check` needs 50% of each function.
- **AC-13** is `internal/installer/update_docker_test.go`, build tag `installtest`, as cases
  of `TestInstall`: `update-sqlite`, `update-postgres`, `update-mysql`,
  `update-existing-postgres`, `update-rustfs-folder`. The case tags the built image as
  `0.0.1` and `0.0.2`, installs `0.0.1` (SQLite with a data folder in one case), uploads a
  book, adds a line to `.env`, stops the server and runs `migrate down 1`, then updates to
  `0.0.2` with compose files that differ by a comment. It checks that the server is healthy,
  that the last migration is applied again, that the account and the book are there, that
  `.env` and the override are otherwise unchanged and that the backup exists.
  - The repository has no release, so "older version" is the same image under an older tag
    with the database one migration back. It does not prove an update between two different
    binaries.
- **How AC-13 is verified**: `check.sh` and the test report do not run it. The session that
  builds T05 builds the image
  (`docker build -t ghcr.io/luishbarros/go-museion:install-test .`), runs
  `make install-test` and reports the result of each case. The CI job `install` runs the new
  cases on the pull request, after the matrix in `.github/workflows/ci.yml` names them. A
  person or the review stage checks that job; a green check.sh says nothing about AC-13.

## Risks

- High: a wrong rule for re-runs loses the only good backup, or migrates without one. Covered
  by a test for every branch; old backup folders are never written again.
- `compose cp` reports a missing `-wal` or `-shm` only by its message. A change of that text
  would make the backup fail, which stops the update safely.
- A newer compose may need a newer Docker Compose than 2.17 for `config --format json` with
  two files and `--env-file`; not checked on 2.17.
- The questions look unlike the installer's wizard.

## Migration and Rollback

The feature adds no database migration. Going back after an update is manual (A-4):
`deployment.md` gets the steps for each database, from the files of `update-backups/`.
Reverting the feature removes the command; folders keep their backups.

## Out of Scope

Updating from the web app; automatic updates and version checks; a binary that downloads
releases; installations set up by hand; automatic rollback; major upgrades of a database.

## Definition of Done

Every criterion has a passing test or, for AC-14's manual text, `make manual manual-check`
and a review; `.production-line/check.sh` passes; `make install-test` passes locally and the
CI job `install` passes with the new cases.
