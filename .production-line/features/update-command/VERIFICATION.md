# Verification — update-command

- Project: go-museion
- Feature: update-command
- Branch: feature/update-command-zsh (pull request LuisHBarros/go-museion#52, base feature/update-command at 00a4ce965b2a380519aceed170ca922c72f78bf0)
- Stage: 7, verification
- Reviewed commit: 0c9bdf6e14f7fdf56cfca4e3c8fa225ee7a2d941
- Previously verified commit: 1eafd2312ae23bd0b497cce42588912f05c22e3c (that report and the one before it are kept at the end)
- Verified commit: 3b205f1fe99a8314f9186e2a54c90044c0ee0218
- Executed: listed under "What ran at 3b205f1"
- Inspection only: listed under "Read, not run" and "Not checked"
- Checkout: this worktree detached at 3b205f1; all runs used throwaway clones and folders under `/tmp/s7c.xp56`

## Statuses

| Item | Before (00a4ce9) | At 3b205f1 |
| --- | --- | --- |
| V-02 (approved) | reproduced | RESOLVED |
| V-03 (approved) | reproduced | RESOLVED |
| V-04 (approved) | corrected already in 00a4ce9 | RESOLVED |
| V-05 (new) | present, older than this branch | open, decision PENDING |

The decisions were recorded by the owner in 00a4ce9. None was changed or added here. R-016, R-017, V-01 and R-018 keep the statuses of the report below; 3b205f1 changes no text of theirs apart from comments leaving the go-back blocks.

## What ran at 3b205f1

- `.production-line/check.sh` in a clone: exit 0. Total Go coverage 93.8%, 39 web unit tests passed, `manual-check` passed ("78 routes agree"). The log also has Biome warnings and infos.
- `go test ./internal/installer -run TestCommandsForOwnersHaveNoComments`: failed at f99a138 (test without the fix) for the comments in the README and go-back blocks, passed at 3b205f1. With a comment put into the README block, or into the upgrade block of `deployment.md` or of each manual language, it failed (five mutations).
- The go-back blocks of `deployment.md`, from 00a4ce9 and from 3b205f1, typed into `zsh -f -i` on a terminal against real Docker, for SQLite, PostgreSQL and MySQL, each in its own Compose project with the local image `go-museion:install-test`. The backup was made by hand, and a marker table told the backup from the newer data. Only the path after `cd` was replaced. Also SQLite at 3b205f1 in `bash --norc -i` and `sh -i`.
- The README install block from 00a4ce9 and 3b205f1 in `zsh -f -i`, `bash --norc -i` and `sh -i`, for amd64 and arm64, with the real `curl`, `file://` downloads and programs that only print their name.
- The five go-back blocks and the README block of 00a4ce9, with their comments removed, are line for line those of 3b205f1.
- The Restore blocks of `backup.md` (V-05), in zsh and bash, in isolated Compose projects.
- `git diff --check 00a4ce9 3b205f1`: clean.
- From GitHub and CI, not run here: `gh pr view 52` showed head 3b205f1, `OPEN`, `MERGEABLE` and `CLEAN`, every check successful and `loadtest` skipped. The Codex review is of 3b205f1 and lists no findings.

The containers, volumes and networks of these runs were removed. The `museion` project that was already running on this machine was not touched.

## Read, not run

- `production-line.md`, `prompts/7-verification.md`, the fix-verification skill, `scripts/artifacts.sh`, `PROJECT.md` (APPROVED), `REVIEW.md`, FIX-001 and FIX-002 in `TASKS.md`.
- The diff and messages of 00a4ce9, f99a138 and 3b205f1, the PR description, `compose.yaml`, `compose.rustfs.yaml`, `backup.md`.

## V-02 — The go-back commands fail in zsh

Status: RESOLVED

Evidence:
- At 00a4ce9, zsh: the stop block and the database block failed for all three databases and the newer data stayed (run).
- At 3b205f1, zsh: both blocks exit 0 for all three, only the backup's data is left, and `docker compose up -d --wait` succeeds (run). SQLite also in bash and sh.
- The words of the removed comments are now in the text above the blocks, including what `db` is for and why the journal files are removed (read).

Regression test: `internal/installer/commands_text_test.go` fails without the fix for the reported reason (run). It checks for comments in the named sections, not that the commands work.

Remaining risks: V-05. The backup was not made by a real `museion update`.

## V-03 — The install block of the README has a comment after `curl`

Status: RESOLVED

Evidence:
- At 00a4ce9, zsh printed `curl: (3)` and two `curl: (6)` errors for `#`, `or` and `museion-linux-arm64` (run).
- At 3b205f1, no error in the three shells, and the right program ran for amd64 and for arm64 with the name replaced in every line, as the new sentence says (run).

Regression test: the same test fails at f99a138 for this comment (run).

Remaining risks: there is no release yet, so no real download or checksum.

## V-04 — The proposed correction of FIX-002 quotes the line that caused R-018

Status: RESOLVED

Evidence:
- 00a4ce9 changed the text of FIX-002 to `bin=museion-linux-amd64` without a comment, with the arm64 value in the sentence above the block (read). This is what 1eafd23 delivers.

Regression test: none, a task text.

Remaining risks: none.

## New defects

None introduced by f99a138 or 3b205f1. One older defect was confirmed.

### V-05 — The Restore steps fail in zsh on a new machine

- Severity: P2
- Decision: DEFERRED
- File: `docs/reference/backup.md:62` and `:122` (from 51899d7; the file is the same on master)

**Scenario** — An owner whose zsh has comments off restores on a new machine, or after `docker compose down`, and pastes the block. `docker compose create server   # makes the volume on a new machine` passes `#` as a service name and creates nothing. `ps -aq` is then empty and nothing is unpacked. Line 122 does the same for RustFS, and its block goes on to `docker compose up -d`.

**Evidence** — Run in isolated projects, with a marker file in the backup:
- Line 62, zsh, new machine: `no such service: #`, then `volumes-from specification cannot be an empty string`, exit 125. After `docker compose up -d` the marker was absent.
- Line 122, zsh, new machine: the same two errors, then RustFS and the server started and the block ended with status 0. The volume did not have the marker.
- bash, new machine: both restored the marker.
- zsh, existing containers (line 62): `no such service: #`, and the marker was restored all the same.

**Impact** — The documented restore does not restore the files when it is needed most. The errors are printed and the archive is not changed, so the data is not lost. But the server can then run with an empty library, and with RustFS the last status reads as success. `backup.md:56` says to try the restore on another machine, which is this case.

**Possible correction** — Move both comments into the text and add `## Restore` and `## Backing up RustFS` to the new test.

Related, same cause, lower effect: in the Backup section the `grep` lines (`:31`, `:38`) end in a comment, so zsh reports each word as a missing file and exits 2, although the line that was looked for is printed (run for one). The `# PostgreSQL` and `# MySQL` lines only print "command not found" (seen in the go-back runs at 00a4ce9).

## Not checked

- A real `museion update` followed by going back, and going back with a changed `DB_NAME`, a `compose.override.yaml` or files under `outside/`.
- The PostgreSQL and MySQL dump-loading blocks of `backup.md`, and restoring a real library. The restore runs used a marker file.
- A real arm64 machine, a real release download, fish, and zsh with a user's own configuration.
- `make install-test`, `make smoke`, browser, dialect and S3 tests locally (CI only).
- Comments in the other blocks that the PR description names (`development.md`, `routes.md`, compose and proxy sections, other README steps).

Note, not a finding: f99a138 and 3b205f1 carry the trailer `update-command/FIX-002`, while `TASKS.md` has no task for V-02 or V-03; the owner's approval of these findings is in 00a4ce9.

## Recommendation

APPROVE — merge PR 52 into feature/update-command: V-02, V-03 and V-04 are resolved, and the two commits introduced no defect. V-05 is older than this branch and waits for a decision; because going back and restoring are what an owner does after a failure, it is worth correcting before a release. This is a recommendation only: nothing was approved, merged, committed or pushed.

---

## Earlier report, at 1eafd23 and before it (kept unchanged except for heading levels)

## Verification — update-command

- Project: go-museion
- Feature: update-command
- Branch: feature/update-command-fixes (pull request LuisHBarros/go-museion#51, base feature/update-command at e3ce04a34a2868fa43ba1fcacac1f1b341594ec0)
- Stage: 7, verification
- Reviewed commit: 0c9bdf6e14f7fdf56cfca4e3c8fa225ee7a2d941
- Previously verified commit: fe56630ca140f17d04a532cdd1c7d853a5c0cea7 (that report is kept at the end)
- Verified commit: 1eafd2312ae23bd0b497cce42588912f05c22e3c
- Executed: listed under "What ran at 1eafd23"
- Inspection only: listed under "Read, not run" and "Not checked"
- Checkout: this worktree stayed detached at fe56630; 1eafd23 was tested in throwaway clones under `/tmp/s7b.jsg5`

### Statuses

| Item | At fe56630 | At 1eafd23 |
| --- | --- | --- |
| R-016 | resolved, with the gap V-01 | resolved |
| R-017 | resolved in sh and bash; failed in zsh (R-018) | resolved |
| V-01 | reproduced | resolved |
| R-018 | reproduced | resolved for the upgrade commands; same cause remains in the go-back blocks (V-02) |

V-01 and R-018 are not findings of `REVIEW.md` on this revision. V-01 comes from the earlier verification; R-018 is named only in the description of PR 51 and was taken from there. Neither has a recorded decision, and none is given here.

### What ran at 1eafd23

- `.production-line/check.sh` in a clone: exit 0. Total Go coverage 93.7%, 39 web unit tests passed, `manual-check` passed. The log also has Biome warnings and infos.
- `scripts/release-notes_test.sh`: exit 0 at fe56630 (old test), exit 1 at fac1b75 (new test, old script) and at 263b6a4, both for "want commands without a comment", exit 0 at 1eafd23.
- Mutations of `release-notes.sh`: the test failed for the old `bin=` comment, another comment after `bin=` or `url=`, the amd64 name put back in the `curl` or `chmod` line, and a removed arm64 name. It passed when only the words "set `bin` to" were changed.
- The five upgrade blocks (deployment.md, manual en, pt, es, release notes) at fe56630 and 1eafd23, typed into `zsh -f -i`, `bash --norc -i` and `sh -i` on a terminal, for amd64 and arm64, with stand-ins for `curl` and `sha256sum`.
- The README install block at 1eafd23 in the same shells, and its `curl` line in zsh with the real `curl`, `file://` URLs and no network.
- The first two go-back blocks of deployment.md in the three shells, with a stand-in for `docker`, and in zsh again without their comments.
- A server built from 1eafd23 (SQLite, local storage, one scan folder) with a scanned, an uploaded and a manual book: copy data, delete the three, put the database file back, scan and upload again, restore the files.
- `git diff --check fe56630 1eafd23`: clean. `git diff fe56630 1eafd23` has no Go, web or compose file.
- From CI, not run here: `gh pr view 51` showed head 1eafd23, `MERGEABLE` and `CLEAN`, every check successful and `loadtest` skipped.

### Read, not run

- `production-line.md`, `prompts/7-verification.md`, the fix-verification skill, `scripts/artifacts.sh`, `PROJECT.md` (APPROVED), `REVIEW.md`, `TASKS.md`.
- The diff and messages of 263b6a4, fac1b75 and 1eafd23, the PR description, `deleteFiles`, the scanner's `addFile`, and `storage.md` and `ingest.md` on deleted books.

### V-01 — The go-back text and scanned books

Status: RESOLVED

Evidence:
- At fe56630, `deployment.md:176-178` named only uploaded books as an example (read).
- Run with the 1eafd23 server, whose code is the same as at fe56630: after the database was put back, the scanned and uploaded books were listed and answered 404 for file and cover. The scan answered `added 0, skipped 1`, the upload answered `duplicate`, and both still answered 404. The manual entry still served its file. Restoring the data folder made the scanned and uploaded books and their covers open again.
- At 1eafd23 the go-back paragraph of `deployment.md` names uploaded and scanned books, says that a new scan does not repair a scanned one, and keeps the warning about *Restore* and the sentence about books added since. These match the run and `internal/modules/ingest/scanner.go:233`.
- The corrected criterion of FIX-001 in `TASKS.md` is true: `deleteFiles` removes only keys under `books/` and `covers/`, a scan stores its own copy there, and a manual key cannot be under them. The delivered text meets all four criteria.

Regression test: none, as approved (documentation).

Remaining risks: none found. Only SQLite and local storage were run.

### The upgrade commands in zsh — R-018

Status: RESOLVED

Evidence:
- At fe56630 all five blocks failed in zsh for both architectures: `curl` was asked for `.../download/`, without a program name, because `bin=... # or ...` set `bin` only for the command `#` (run). bash and sh passed.
- At 1eafd23 all five blocks ran the right program in zsh, bash and sh, for amd64 and arm64 (30 of 30, run).
- The sentence above each block gives the arm64 value; the three manual chapters changed in the same way (read, and run for amd64 and arm64).
- The acceptance criteria of FIX-002 hold: changing only `bin` is enough, and `make manual manual-check` passed.

Regression test: `scripts/release-notes_test.sh` fails without the fix for the reported reason and passes with it (run). It covers the release notes only; the other four blocks have no test, as approved.

Remaining risks: V-02, V-03.

### New findings

V-02 and V-03 are older than the three new commits. V-04 is a task text that 1eafd23 left behind.

#### V-02 — The go-back commands fail in zsh

- Severity: P2
- Decision: APPROVED
- File: `docs/reference/deployment.md:194`, `:212`, `:215` (from c2d2a69, part of this feature, older than the fix commits)

**Scenario** — An owner whose zsh has comments off (the default without a framework that turns them on) goes back after an update and pastes the blocks. `cd /path/to/museion   # ...` fails, also with the real path, so the first block stops at `test -f "$backup/.env"` unless the shell is already in the folder. In the SQLite block, `db=/data/museion.db   # ...` runs `#` as a command; `set -e` ends the block with 127 before any `docker` command.

**Evidence** — Run: zsh gave exit 1 and 127, restored nothing and called no `docker`. bash and sh finished both blocks. In zsh without the comments, both blocks finished.

**Impact** — The documented way back does not work as pasted for the default database. It fails closed: no data is changed by these two blocks, but an owner who stopped the server by hand or in an earlier block is left without it until they find the cause. The lines `# SQLite`, `# PostgreSQL` and `# MySQL` only print "command not found".

**Possible correction** — Move the comments out of the blocks, and test it for these blocks too.

#### V-03 — The install block of the README has a comment after `curl`

- Severity: P3
- Decision: APPROVED
- File: `README.md:31` (older than this branch; PR 51 names it as an open risk)

**Scenario** — In zsh, `#`, `or` and `museion-linux-arm64` become more URLs for `curl`.

**Evidence** — Run with the real `curl`: both files were downloaded, then `curl: (3)` and two `curl: (6)` errors, exit 6. The next lines have no `&&`, and with the stand-ins the program ran in zsh for amd64, and for arm64 when the name was replaced in the lines.

**Impact** — Error messages on a new owner's first command; the installation still goes on. With network, `or` and `museion-linux-arm64` are looked up as host names.

#### V-04 — The proposed correction of FIX-002 still quotes the line that caused R-018

- Severity: P3
- Decision: APPROVED
- File: `.production-line/features/update-command/TASKS.md:187-189`

**Scenario** — Somebody runs or copies FIX-002 again and writes `bin=museion-linux-amd64   # or museion-linux-arm64`, as the task says.

**Evidence** — Read: the text differs from what 1eafd23 delivers. The release-notes test would refuse it there (run, mutation), but not in `deployment.md` or the manual.

**Possible correction** — The person updates the text. Related, for the person to confirm: 263b6a4 changed an acceptance criterion in `TASKS.md`, while stage 6 may change only the box of a task. The new criterion is correct, but nothing in the files says that a person approved it.

### Not checked

- A real `museion update` followed by going back, and the go-back blocks with real Docker. The PostgreSQL and MySQL go-back blocks were not run.
- PostgreSQL, MySQL, S3 and RustFS by hand; `make install-test`, `make smoke` and browser tests locally (CI only).
- A real arm64 machine, a real release download and checksum, fish, and zsh with a user's own configuration.
- The other shell blocks of the docs with comments, such as those of `backup.md` and the compose commands of `deployment.md`; they are outside this fix.
- The Codex review on PR 51 is of fe56630, not of 1eafd23.

### Recommendation

APPROVE — merge PR 51 into feature/update-command: R-016, R-017, V-01 and R-018 as reported are resolved, and the three new commits introduced no defect that has to be corrected. V-02 is older than these commits and waits for a decision; it is worth correcting before the feature is released. This is a recommendation only: nothing was approved, merged, committed or pushed.

---

### Earlier report, at fe56630 (kept unchanged except for heading levels)

#### Verification — update-command

- Project: go-museion
- Feature: update-command
- Branch: feature/update-command-fixes (pull request LuisHBarros/go-museion#51, base feature/update-command at e3ce04a34a2868fa43ba1fcacac1f1b341594ec0), checked out detached
- Stage: 7, verification
- Reviewed commit: 0c9bdf6e14f7fdf56cfca4e3c8fa225ee7a2d941
- Verified commit: fe56630ca140f17d04a532cdd1c7d853a5c0cea7
- Executed: listed under "What ran"
- Inspection only: listed under "Not checked"

##### What ran

All runs used throwaway clones and data under `/tmp/s7.4tBSWm`.

- `.production-line/check.sh` at fe56630: exit 0. Total Go coverage 93.7%, 39 web unit tests passed, `manual-check` passed. The log also has Biome warnings and infos, which did not fail the gate.
- A server built from fe56630, with SQLite, local storage and one scan folder. It held one scanned, one uploaded and one manual book. The data was copied, the three books were deleted, and only the database file was put back. Results are under R-016 and V-01. `git diff 0c9bdf6 fe56630` shows no change in Go, web or compose files.
- The command blocks of the five upgrade texts and the README install block, at 0c9bdf6 and fe56630, in `sh` and `bash`, with stand-ins for `curl` and `sha256sum`.
- `scripts/release-notes_test.sh`: exit 0 at 0c9bdf6, exit 1 at 6c547e2 (new test, old script), exit 0 at fe56630. Three changes that each put the amd64 name back in one line of the new script made it fail.
- `git diff --check e3ce04a fe56630`: clean.
- From CI, not run here: `gh pr view 51` showed head fe56630, every check successful and `loadtest` skipped.

##### What was read

- `production-line.md`, `prompts/7-verification.md`, the fix-verification skill, `scripts/artifacts.sh`, the verification template and example.
- `PROJECT.md` (APPROVED) and its agent instructions: `docs/reference/README.md`, "Changing the code" in `development.md`, and the pages for this area (`deployment.md` around the upgrade and go-back steps, `backup.md`, `storage.md`, `ingest.md`).
- `PLAN.md`, `TASKS.md`, `REVIEW.md`, the diff e3ce04a..fe56630 and its three commits.
- `internal/modules/library/delete.go`, the import path in `internal/modules/ingest/service.go` and `scanner.go`.

##### Not checked

- The go-back shell blocks with Docker, and a real `museion update` followed by going back. The reproduction replaced the SQLite file directly.
- PostgreSQL, MySQL, S3 and RustFS, by hand. The reproduction used only SQLite and local storage.
- A real arm64 machine, a real release download and checksum, and shells other than `sh` and `bash`.
- `make install-test`, `make smoke` and the browser tests, apart from the CI results above.
- A run of `release-notes.sh` for a published release.

##### R-016 — The go-back steps say that deleted books do not come back

Status: RESOLVED

Evidence:
- At 0c9bdf6, `docs/reference/deployment.md:175` says that books deleted since the backup "do not come back" (read).
- That is false (run at fe56630, same server code): after putting the database back, the deleted scanned, uploaded and manual books were all listed. The scanned and uploaded ones answered 404 for file and cover. The manual one still served its file.
- At fe56630, `deployment.md:176-178` says that such books are listed again, and that one whose files were deleted with it does not open until the files are restored. Copying `books/` and `covers/` back from the data copy made both open again, with covers (run).
- The link `backup.md#restore` matches the heading at `backup.md:50`. The text says not to run those commands as they are, because they replace all files and the database (read).
- The text about books added since is unchanged (diff).
- The acceptance criteria of FIX-001 are met as written. The reason given in the second one is wrong: see V-01.

Regression test:
- None, as approved: documentation text.

Remaining risks:
- V-01: an owner with scan folders may not see that scanned books are affected.

##### R-017 — The upgrade commands run only the amd64 program

Status: RESOLVED

Evidence:
- At 0c9bdf6, changing only the download line to arm64 failed at `chmod` with "No such file or directory" in `deployment.md`, the three manual chapters, the release notes and the README block (run).
- At fe56630, changing only the value of `bin` ran `./museion-linux-arm64 update` from `deployment.md`, the three chapters and the release notes (run). The three chapters have identical blocks.
- The README upgrade sentence now says to use the arm64 name in every line (read). Replacing it in every line of the install block ran the arm64 program (run). The install commands themselves are unchanged, as approved.
- The steps for installations that are not from the installer are unchanged (diff).

Regression test:
- `scripts/release-notes_test.sh` fails at 6c547e2 for the missing `bin=`, `$url/$bin` and `chmod +x $bin`, and passes at fe56630 (run). The other texts have none, as approved.

Remaining risks:
- none

##### New defects

No defect introduced by the fixes: no sentence that they added was found to be false. One gap is left in the wording of FIX-001 and in its criterion.

###### V-01 — The go-back text does not say that scanned books also stop opening

- Severity: P3
- Decision: APPROVED
- File: `docs/reference/deployment.md:176-178`; `.production-line/features/update-command/TASKS.md:154-155`

**Scenario** — An owner scans a library folder, updates, deletes a scanned book, and goes back. The book is listed but does not open. The original is still in the scan folder, but a new scan skips it, and uploading the same file answers `duplicate`.

**Evidence**
- A scan stores a copy of each new file under `books/` (`internal/modules/ingest/service.go:326`), and deleting the book deletes that copy (`internal/modules/library/delete.go:83-84`). Only a manual entry keeps its file (`docs/reference/storage.md:29`).
- Run: after going back, the scanned book answered 404. `POST /library/scan` answered `added 0, skipped 1`, the upload of the other deleted book answered `duplicate`, and both still answered 404. The scan checks the hash against the restored rows before it stores anything (`internal/modules/ingest/scanner.go:233`).

**What is wrong**
- The criterion of FIX-001 says that "only uploaded files are deleted, so a book from a library folder keeps its file". This is false. The original in the scan folder stays, but the copy that the server reads is deleted. The message of commit 9f8a160 says so correctly.
- The delivered sentence, "a book whose files were deleted with it, such as an uploaded one", is true, but names only uploads. An owner can conclude that scanned books are safe. `docs/reference/ingest.md:41` says that a deleted book comes back with the next scan, which can lead them to expect a scan to repair it. It does not, because after going back the book is not deleted.

**Possible correction** — Name scanned books beside uploaded ones, and say that a new scan does not put the file back. The criterion in `TASKS.md` needs the same correction, by the person. A changed `deployment.md` would need its anchor and wording checked again.

##### Recommendation

APPROVE — R-016 and R-017 are resolved and the fixes made no false statement or code change that has to be corrected. V-01 is a P3 gap in the wording that waits for the owner's decision; it is worth correcting before a release if scan folders are in use.
