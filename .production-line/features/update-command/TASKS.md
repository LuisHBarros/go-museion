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

- [x] T02 — Check the new files and download the new images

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

- [x] T03 — Back up the database and the files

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

- [x] T04 — Switch the version, start, and continue an unfinished update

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

- [x] T05 — Add the command, point install to it, and test it with Docker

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

- [x] T06 — Document the update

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

- [x] FIX-001 — Say that deleted books are listed again after going back

  Finding: R-016
  Severity: P3
  Risk: Low
  Complexity: Low
  Affected files: docs/reference/deployment.md
  May change: none
  Red exceptions: none

  Root cause:
  The go-back text (docs/reference/deployment.md:173-175) reads the backup as if leaving the
  books out of it left deleted books out of the library. The restored database has their rows
  again, while deleting a book had already removed the uploaded file and the generated covers
  (internal/modules/library/delete.go, `deleteFiles`).

  Expected behavior:
  The text says that books deleted since the backup are listed again, that uploaded ones do
  not open until their files are restored from the owner's own backup of the books, and links
  to where backup.md explains restoring.

  Proposed correction:
  Replace only the words about deleted books in the first paragraph of "Go back with the
  backup of an update". No new restore procedure and no new dependency.

  Acceptance criteria:
  - The text no longer says that deleted books do not come back.
  - It does not say that every deleted book fails to open: only a manual entry keeps its file.
    An uploaded or scanned book loses the copy that the server stored, and a new scan does not
    put it back, because the book is listed. A generated cover can be missing.
  - The link to backup.md does not suggest that its Restore section brings back files alone:
    it also replaces the database, which would undo the go-back if that backup is from
    another day.
  - What the text says about books added since stays.

  Regression test:
  none — documentation text. Verify by comparing the text with `deleteFiles` and by following
  the link's anchor in backup.md.

- [x] FIX-002 — Choose the name of the upgrade program once

  Finding: R-017
  Severity: P3
  Risk: Low
  Complexity: Low
  Affected files: scripts/release-notes.sh, scripts/release-notes_test.sh, README.md,
  docs/reference/deployment.md, manual/content/en/manual/upgrades.md,
  manual/content/es/manual/upgrades.md, manual/content/pt/manual/upgrades.md
  May change: none
  Red exceptions: none

  Root cause:
  The upgrade commands write `museion-linux-amd64` in the download, `chmod` and run lines, and
  name arm64 only in a comment on the download line (scripts/release-notes.sh:21-24, the same
  block in deployment.md and the three manual chapters). README.md:43 names only amd64.

  Expected behavior:
  On arm64, an owner who makes the one change that the text asks for runs the arm64 program.

  Proposed correction:
  In the release notes, deployment.md and the three chapters, set
  `bin=museion-linux-amd64` once, without a comment in the block (the sentence above the block
  gives the arm64 value), and use `$bin` in the `curl`,
  `chmod` and run lines, keeping the `&&` chain. In the upgrade sentence of README.md, say to
  use `museion-linux-arm64` in every one of those lines on arm64. The install commands of
  README.md stay as they are. No new dependency.

  Acceptance criteria:
  - In each of the five blocks, changing only the value of `bin` is enough for arm64.
  - The three manual chapters have the same commands, and `make manual manual-check` passes.
  - The steps for installations that are not from the installer do not change.

  Regression test:
  scripts/release-notes_test.sh: in place of `./museion-linux-amd64 update`, the notes must
  have `bin=museion-linux-amd64`, `$url/$bin`, `chmod +x $bin` and `./$bin update`, and still
  name `museion-linux-arm64`. It fails on the current script. None for the other texts —
  documentation.
