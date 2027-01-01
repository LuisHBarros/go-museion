# Engineering Learnings

## L-001 — Commands that owners paste had comments, which zsh does not treat as comments

- Category: Documentation
- Status: APPROVED
- Occurrences: 1
- Severity: Medium
- Prevention: test
- Mechanism: TestCommandsForOwnersHaveNoComments (internal/installer/commands_text_test.go)
- First observed: 2026-12-31
- Last observed: 2026-12-31
- Enforcement commit: none

### Evidence

- update-command/R-018

### Same root cause, with verification IDs

`Occurrences` and `scripts/artifacts.sh` count only `R-` IDs, so these three are not in the
number above. With them there are four observations.

- update-command/V-02: the go-back blocks of `deployment.md` (Decision: APPROVED, RESOLVED at 3b205f1).
- update-command/V-03: the install block of `README.md`, older than the branch (Decision: APPROVED, RESOLVED at 3b205f1).
- update-command/V-05: the restore steps of `backup.md`, older than the branch. Confirmed by a
  run in VERIFICATION.md. Its Decision is PENDING and this learning does not decide it.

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

Make `TestCommandsForOwnersHaveNoComments` take every shell block of the pages that owners
paste from (`README.md` without the development steps, `deployment.md`, `backup.md`, the
manual in en, es and pt), with named exceptions, in place of a list of sections. Keep the
check of `scripts/release-notes_test.sh` for the release notes.

Before this can pass, comments in existing blocks have to move into the text. Found by a text
search, not by a run of the new test: `backup.md:29,31,35,38,62,72,81,122`,
`deployment.md:40,53,123` and `README.md:53`. Lines 62 and 122 of `backup.md` are V-05, which
waits for the owner.

### Verification

- None yet for the proposed extension. The present test was run in the verification: it failed
  on the old blocks and with comments put back (VERIFICATION.md, "What ran at 3b205f1").

### Effectiveness

- Recurrences after enforcement: 0
- False positives: 0
- Remaining limitations: not enforced; a test for comments does not show that the commands work

## L-002 — Text about what going back restores was not tried with each kind of book

- Category: Documentation
- Status: APPROVED
- Occurrences: 1
- Severity: Low
- Prevention: instruction
- Mechanism: docs/reference/development.md, "Changing the code"
- First observed: 2026-12-31
- Last observed: 2026-12-31
- Enforcement commit: none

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

Add to "Changing the code": a sentence about what survives a delete, a restore or going back is
checked by doing it with an uploaded, a scanned and a manual book, and by looking at both the
list and the file.

### Verification

- None yet. The run that showed V-01 is the one that the instruction describes
  (VERIFICATION.md, "What ran" at fe56630).

### Effectiveness

- Recurrences after enforcement: 0
- False positives: 0
- Remaining limitations: a written instruction, which nothing enforces

## Without a learning

<!-- Confirmed findings that need no rule, so that the next run does not judge them again. -->

- update-command/R-017: one P3 text defect, fixed; the release notes test guards the single choice of the program name there, and a rule for the other four blocks is not worth it for one case
- update-command/V-04: a task text left behind by one fix, without effect on the product, corrected by the owner
