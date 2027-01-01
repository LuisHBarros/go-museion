# Engineering Learnings

## L-001 — Commands that owners paste had comments, which zsh does not treat as comments

- Category: Documentation
- Status: ENFORCED
- Occurrences: 1
- Severity: Medium
- Prevention: test
- Mechanism: TestCommandsForOwnersHaveNoComments (internal/installer/commands_text_test.go)
- First observed: 2026-12-31
- Last observed: 2026-12-31
- Enforcement commit: d178d3d

### Evidence

- update-command/R-018

### Same root cause, with verification IDs

`Occurrences` and `scripts/artifacts.sh` count only `R-` IDs, so these three are not in the
number above. With them there are four observations.

- update-command/V-02: the go-back blocks of `deployment.md` (Decision: APPROVED, RESOLVED at 3b205f1).
- update-command/V-03: the install block of `README.md`, older than the branch (Decision: APPROVED, RESOLVED at 3b205f1).
- update-command/V-05: the restore steps of `backup.md`, older than the branch. Confirmed by a
  run in VERIFICATION.md, and followed in issue 53. Fixed at d178d3d, with this learning.

R-018 has no recorded decision and is not in REVIEW.md. It counts because the verification
reproduced it and then saw it resolved for the upgrade commands.

### Root cause

Shell blocks for owners carried their explanations and alternatives as trailing or whole-line
comments, a habit that works in bash and sh scripts. An interactive zsh has comments off by
default, so the words become arguments or commands, and `name=value # why` leaves the name
empty.

Why no check caught it: `check.sh` did not look at the commands in Markdown. PR 50 reports a
run of the go-back commands on real Docker, and the verification at fe56630 ran the upgrade
blocks in sh and bash only; that PR 50 did not use an interactive zsh is inferred from V-02.
The review did not run the go-back commands. The test added for V-02 and V-03 names its
sections by hand, so `backup.md` and any new block are outside it.

### Action

`TestCommandsForOwnersHaveNoComments` takes every shell block of the pages that owners paste
from (`README.md`, `deployment.md`, `backup.md`, the whole manual in en, es and pt) in place of
a list of sections. It fails if one of the three pages, or the manual in one language, has no
shell block. Its only exception is the
`make manual manual-serve` block of `README.md`, which is for developers. The check of
`scripts/release-notes_test.sh` stays for the release notes. The rule is in `development.md`,
"Changing the code".

The 12 comments that the test found moved into the text: 8 in `backup.md`, 3 in `deployment.md`
and 1 in `README.md`. `scripts/smoke.sh` chose the blocks of a database in `backup.md` by such
a comment, and now does it by the line "For PostgreSQL:" or "For MySQL:" above the block.

### Verification

- The test failed on the 12 comments of the old pages. It also failed with a comment put back in
  each of the three pages, with a new `bash` block with a comment in the manual in en, es and
  pt, and when `README.md` had no shell block. Without them it passes.
- The commands that `scripts/smoke.sh` takes from `backup.md` are the same as before for each
  database, and it passed on SQLite, PostgreSQL and MySQL.
- Typed into an interactive zsh with comments off, after the volumes were removed: the old
  restore blocks of the `data` volume and of RustFS ended with "no such service: #" and without
  the file of the backup. The new ones brought it back.

### Effectiveness

- Recurrences after enforcement: 0
- False positives: 0
- Remaining limitations: a test for comments does not show that the commands work. It does not
  see a block without a shell language, or a page outside its list. It would refuse a `#` after a
  space in quotes too, which no page has

## L-002 — Text about what going back restores was not tried with each kind of book

- Category: Documentation
- Status: APPROVED
- Occurrences: 1
- Severity: Low
- Prevention: instruction
- Mechanism: docs/reference/development.md, "Changing the code"
- First observed: 2026-12-31
- Last observed: 2026-12-31
- Enforcement commit: 33170a4

### Evidence

- update-command/R-016

### Same root cause, with verification IDs

- update-command/V-01: the correction of R-016 named only uploaded books, and FIX-001 said that
  a book from a library folder keeps its file (Decision: APPROVED, RESOLVED at 1eafd23). Not in
  `Occurrences`, for the reason given under L-001.

### Root cause

The statements about what a restore brings back were inferred from what the backup holds, or
from one kind of book, and not from what deleting does to the file of each kind: uploaded,
scanned and manual.

Why no check caught it: no test or gate reads such a statement. PR 50 reports that a deleted
book was listed again in its trial, and its text still said that such books do not come back.
The review found R-016, and its wording and the fix task then repeated the gap for scanned
books until the verification ran all three kinds.

### Action

`development.md`, "Changing the code", says that a sentence about what survives a delete, a
restore or going back is tried with an uploaded, a scanned and a manual book, and that both the
list and the file are looked at.

### Verification

- Only read: the instruction describes the run that showed V-01 (VERIFICATION.md, "What ran" at
  fe56630). Nothing checks an instruction, so the status stays APPROVED and not ENFORCED.

### Effectiveness

- Recurrences after enforcement: 0
- False positives: 0
- Remaining limitations: a written instruction, which nothing enforces

## Without a learning

<!-- Confirmed findings that need no rule, so that the next run does not judge them again. -->

- update-command/R-017: one P3 text defect, fixed; the release notes test guards the single choice of the program name there, and a rule for the other four blocks is not worth it for one case
- update-command/V-04: a task text left behind by one fix, without effect on the product, corrected by the owner
