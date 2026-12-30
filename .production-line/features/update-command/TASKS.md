# Tasks — update-command

A task is done when its test was seen failing and then passing,
and the quality gates pass.

<!-- Keep "- [ ] ID — title" on one line: ralph.sh reads it.
     "May change" is for Gate paths of PROJECT.md. Any other gate path stays as it is.
     "Red exceptions" lists test IDs of the test report, each on its own line with "- ". -->

## Implementation

- [x] T01 — Refuse what cannot be updated

  Requirements: AC-03, AC-04, AC-05, AC-06
  Depends on: none
  Risk: Medium
  May change: none
  Red exceptions: none

  Expected behavior:
  - `update` asks for the folder and refuses, changing nothing: a folder that the installer
    did not make, the project of another folder, a version that is not exact, a downgrade,
    the same version, and a second update of the same folder at once.
  - Otherwise it shows both versions and waits for a confirmation. Until T03 and T04 it then
    ends with an error that the update is not available.

  Verification:
  - Unit tests of `parseRelease`, `compare` (pre-releases), `lockDir` and each refusal, with
    the folder compared before and after.

- [ ] T02 — Check the new files and download the new images

  Requirements: AC-07
  Depends on: T01
  Risk: Medium
  May change: none
  Red exceptions: none

  Expected behavior:
  - The new compose files are staged and checked with the override; the installation's files
    stay as they are.
  - A change of the major version of the database image stops the update.
  - A failed download leaves the server running and the files unchanged.

  Verification:
  - Unit tests of `majorChanged` and, with the fake runner, of the staged commands, the pull
    failure and a refused configuration.

- [ ] T03 — Back up the database and the files

  Requirements: AC-08, AC-09
  Depends on: T02
  Risk: High
  May change: none
  Red exceptions: none

  Expected behavior:
  - The server is stopped, then the database (SQLite, PostgreSQL, MySQL) and the files are
    written to a new private folder. An existing database server needs the owner's
    confirmation instead of a dump.
  - A failed or incomplete backup, or Ctrl+C, leaves the files unchanged and starts the old
    server.

  Verification:
  - Unit tests for each database kind, a cut dump, a missing and a present `-wal`, the file
    modes, the order of the commands and that no secret is an argument.

- [ ] T04 — Switch the version, start, and continue an unfinished update

  Requirements: AC-02, AC-10, AC-11
  Depends on: T03
  Risk: High
  May change: none
  Red exceptions: none

  Expected behavior:
  - `MUSEION_VERSION` changes first, then the compose files; the override and the other lines
    of `.env` stay.
  - Success only after `up --wait` succeeds; else logs, backup folder and how to go back.
  - A second run behaves as PLAN.md says under "Running it again".

  Verification:
  - Unit tests of the files after success, of a failed start, and of each branch of the
    re-run, including that no earlier backup folder is changed.

- [ ] T05 — Add the command, point install to it, and test it with Docker

  Requirements: AC-01, AC-12, AC-13
  Depends on: T04
  Risk: High
  May change: .github/workflows/ci.yml
  Red exceptions:
  - go-museion/internal/installer.TestInstallResumesWhenNotOlder

  Expected behavior:
  - `museion update` runs the update; the usage text names it.
  - `museion install` on a folder with an older version says so, names `museion update` and
    changes nothing. With the same or a newer version, or one that is not exact, it continues
    as before.
  - CI runs the update cases of `TestInstall`.

  Verification:
  - Unit tests of the command and of `resume`.
  - `docker build -t ghcr.io/luishbarros/go-museion:install-test .` then `make install-test`
    (not in check.sh nor the test report; report each case), and the CI job `install`.
  - The project tree comment in architecture.md and the command table in development.md.

- [ ] T06 — Document the update

  Requirements: AC-14
  Depends on: T05
  Risk: Low
  May change: none
  Red exceptions: none

  Expected behavior:
  - deployment.md (Upgrades with the steps to go back, Commands), the Upgrade chapter in en,
    pt and es, README.md and the release notes give `museion update` for a folder of the
    installer, and keep the manual steps for the others.

  Verification:
  - `scripts/release-notes_test.sh` expects the new text and fails first;
    `make manual manual-check`.

## Review fixes
