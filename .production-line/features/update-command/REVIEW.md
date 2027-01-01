# Review — update-command

- Base: master, e2f376e1b98cd1d9ce9fcd5617d350d6d15036a3
- Merge base: e2f376e1b98cd1d9ce9fcd5617d350d6d15036a3
- Reviewed commit: 0c9bdf6e14f7fdf56cfca4e3c8fa225ee7a2d941
- Scope and limitations: the integrated result of pull requests 43, 45, 47, 48, 49 and 50 (tasks T01 to T06), with a code review and an architecture review. Changed gate path: `.github/workflows/ci.yml` (five update cases in the matrix; T05 allows it). Tests removed or skipped: none. Changed expectation: `TestPrinterDone` (`internal/installer/form_test.go`) now expects the new closing text instead of the manual upgrade steps (T06). Owner decisions that go beyond the plan were taken as requirements: `extends` or `include` of installer files is refused; files are staged in the planned `.museion-update` folder and only marked ones are cleaned; what an installation that does not run needs is started for the backup, and put back after a failure; `install` refuses during an unfinished update. IDs: R-008 and R-013 keep their earlier numbers. The per-task review of T05 used R-013 a second time, for a SIGPIPE defect that is fixed at this commit; R-013 here is the one from the review of T04. Earlier per-task reports are not in the repository.

## Acceptance criteria

| Criterion | Status | Evidence or gap |
| --- | --- | --- |
| AC-01 | MET | `update.go`, `update_switch.go`; CI cases `update-sqlite`, `update-postgres`, `update-mysql`, `update-existing-postgres`, `update-rustfs-folder` passed |
| AC-02 | MET | Only `MUSEION_VERSION` is set (`setEnv`, `files.go`); the override is never written; unit tests and the CI update cases |
| AC-03 | MET | `update.go` `updateFolder`, `form_questions.go` `confirmUpdate`; `TestUpdateChangesNothingUntilConfirmed` |
| AC-04 | MET | `update.go` `updateFolder`; `TestUpdateSameVersion` |
| AC-05 | MET | `update.go` `isUpdate`, `version.go`; `TestUpdateRefusesVersions` |
| AC-06 | MET | `update.go` `checkInstallation`, `install.go` `projectElsewhere`; `TestUpdateRefusesOtherFolders`, `TestUpdateRefusesProjectOfAnotherFolder` |
| AC-07 | MET | `update_download.go`; `update_download_test.go`. R-008 is a narrow case that stops before anything changes |
| AC-08 | MET | `update_backup.go`, `update_containers.go`; `update_backup_test.go`, `update_containers_test.go` |
| AC-09 | MET | `update_backup.go` `backUpFiles`, `createFile`; mode tests |
| AC-10 | MET | `update_switch.go` `startNew`, `notFinished`; `update_switch_test.go` |
| AC-11 | MET | `update_state.go`, `update_switch.go` `resumeUpdate`; `update_again_test.go`, `update_gone_test.go`, `hangup_test.go` |
| AC-12 | MET | `install.go` `checkNoUpdate`; `TestInstallPointsToUpdate`, `TestInstallPointsToAnUnfinishedUpdate` |
| AC-13 | MET | `update_docker_test.go`; the five cases passed in CI run 53016972771. As the plan says, both versions are the same image under two tags |
| AC-14 | MET | `deployment.md`, the three manual chapters, README, release notes. It has the errors R-016 and R-017 |

## Verification evidence

- Executed: `.production-line/check.sh` at the reviewed commit: exit 0. `go test ./internal/installer .`: passed. `go test -tags installtest -run XXX ./internal/installer`: compiles, runs no test. A temporary test in a throwaway copy of the commit, since removed: `imagesToGet` returned `zz:1.1.0` among the downloads for a built image that a second service reuses (R-008), and `readEnv` returned `"before"` with its quotes (issue 44).
- CI: GitHub Actions run 53016972771 on c2d2a697e41171acfa52747456ef61bc2a816bd1, whose tree is the same as that of the reviewed commit: success, with the five `install (update-*)` cases. No run for the merge commit itself was listed. `gh pr checks` showed no failed check on the six pull requests.
- Inspection only: everything with real Docker. `make install-test`, browser tests, PostgreSQL and MySQL dialect tests, S3 tests, Compose 2.17.0 and the go-back commands of `deployment.md` were not run in this review. PR 50 reports a trial of the go-back commands that is not in the repository.

## Findings

### R-008 — An owner's built image that a second service reuses is still pulled

- Severity: P3
- Confidence: Medium (the pull was chosen in a run of `imagesToGet`; that Docker then fails is predicted)
- File: internal/installer/update_download.go:119-124
- Requirement: AC-07; issue 46
- Decision: DEFERRED

**Problem** — Built images are skipped by service name (`next.built[name]`), not by image. A service without `build` that names the image of a built one goes to the downloads. Still true at this commit.
**Impact** — An owner with such an override cannot update while the new tag exists only after a build. The update stops at the download, and the server keeps running.
**Reproduction** — In the override, `proxy` has `image: zz:${MUSEION_VERSION}` and `build`, and `worker` has the same `image` without `build`. Run `museion update`: `docker pull zz:<new version>` is issued, which no registry can answer.
**Expected behavior** — An image that any service builds is not pulled.
**Regression test** — These two services in the download cases; the shared image is not among the downloads.

### R-013 — The plan does not describe the record that a backup can contain

- Severity: P3
- Confidence: High
- File: PLAN.md, "Proposed Design", steps 6 and 7; internal/installer/update_backup.go:104-109
- Requirement: Approved design; AC-11
- Decision: DEFERRED

**Problem** — When an earlier update did not finish, the new backup gets a copy of its `.museion-update.json`, and `readUpdates` follows these copies as a chain. The plan lists only the database, `.env` and the compose files in a backup, and one record in the installation folder. The behavior is correct and tested; the plan is not up to date.
**Impact** — Somebody who works from the plan can remove the copy, or copy a whole backup back into the installation. `deployment.md` already warns the owner of the server about the second.
**Reproduction** — Let an update fail after the switch, then run a newer program: the second backup folder has a hidden `.museion-update.json`.
**Expected behavior** — The plan names the copy and the chain. Only stage 1 changes an approved `PLAN.md`, so this is not a fix task.
**Regression test** — none — a correction of the text; the chain already has tests.

### R-016 — The go-back steps say that deleted books do not come back

- Severity: P3
- Confidence: High
- File: docs/reference/deployment.md:173-175
- Requirement: AC-14, AC-10 (how to go back)
- Decision: APPROVED

**Problem** — The text says that books "deleted since do not come back". The restored database has their rows again. For uploaded books the delete also removed the file (`internal/modules/library/delete.go:83`, `deleteFile`), so they are listed again but cannot be opened. PR 50 itself reports that a deleted book was in the library again after going back.
**Impact** — An owner who goes back gets entries that fail to open, and was told the opposite. They do not learn that the files must come from their own backup of the books.
**Reproduction** — Update, delete an uploaded book, go back with the steps. The book is in the library and its file is missing.
**Expected behavior** — The text says that such books are listed again, do not open until their files are restored, and where `backup.md` explains that.
**Regression test** — none — documentation text.

### R-017 — The upgrade commands run only the amd64 program

- Severity: P3
- Confidence: High
- File: README.md:42-43; docs/reference/deployment.md:145-148; scripts/release-notes.sh:21-24; manual/content/en/manual/upgrades.md:17-20 (also es and pt)
- Requirement: AC-14
- Decision: APPROVED

**Problem** — The README says to run `./museion-linux-amd64 update`. The other places mention arm64 only in a comment on the download line, while `chmod` and the run line still name amd64.
**Impact** — On arm64, an owner who changes only the download line, as the comment suggests, gets "no such file". Nothing changes. The install section of the README had the same form before this branch.
**Reproduction** — On arm64, replace `museion-linux-amd64` in the `curl` line and paste the rest.
**Expected behavior** — The name of the program is chosen once, or the text says to replace it in every line.
**Regression test** — `scripts/release-notes_test.sh` for the release notes; none for the other texts — documentation.

## Risks and optional improvements

- **Issue 44, older than this branch, so not a finding of it (P2 if rated):** `museion install` reads `COMPOSE_PROJECT_NAME` with `readEnv`, which keeps the quotes (`internal/installer/install.go:507-513`). With `COMPOSE_PROJECT_NAME="before"` and a project `before` of another folder, `checkOwnProject` looks for the wrong name, and `up -d` can recreate the containers of that other installation. Still true at this commit. `update` is not affected, because it asks Compose for the name, and `checkNoUpdate`, which runs next, already does the same. It stays open in issue 44.
- A kill in the short moment after `.env` has the new version and before the compose files are replaced, followed by `docker compose up -d` by hand, can give a healthy server with old compose files. `update` then treats it as finished, as the plan says, and never replaces them.
- `install` takes no lock on the folder. An `install` with the old program, run while an update is backing up, was not examined.
- `deployment.md` says to use the program from `latest`, which is never a pre-release. An unfinished update to a pre-release needs the program of that tag.
- No automatic test runs the go-back commands, and no CI job runs Compose 2.17.0.
- Architecture: no design finding. Looked for all eight kinds and found none that meets the evidence: abstractions, invalid states, dependencies, workarounds, conventions, boundaries and patterns to copy. Under easy-to-misuse APIs one suggestion: `docker.up`, `logs` and `configName` write `"compose"` themselves and ignore `docker.files`, so `staged.all.up(ctx)` would compile and start the installed files. No code calls it so.

## Recommendation

APPROVE — all acceptance criteria are supported by tests and CI, and no defect found here loses data or breaks the update. R-008, R-013, R-016 and R-017 are P3 and wait for a decision; R-016 is the one worth correcting before a release.
