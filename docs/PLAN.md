# Plan: TidySafe 1.0

| | |
|---|---|
| Status | 2026-12-24: everything for 1.0 is built; refactoring round 4 in progress; the user's test is open |
| Goal | Release 1.0, at level 3 of [SPEC-quality.md](SPEC-quality.md) |
| Rules | [SPEC-docs.md](SPEC-docs.md): one plan, and what goes into it |
| Earlier plans | `git show 1092efa:docs/IMPLEMENTATION-PLAN.md`; refactoring rounds 1 to 3: `git show <commit>:docs/PLAN-refactoring.md` with `843b4ec`, `ea183eb` and `1092efa`; tasks of the milestones: `git show badc773:docs/IMPLEMENTATION-PLAN.md` |

## 1. Open

| ID | What | Who | State |
|---|---|---|---|
| T | The user tests everything since M5b once: the checklist in [GUIDE-test.md](GUIDE-test.md) (M5b, M5c, M6, C138–C152), with removing TidySafe last. *Update the Mac…* is done, and the counts of `eval --archive` are the same as before the refactoring (2026-12-24) | user | open |
| 5.6 | Release 1.0, after the test; then at least 2 weeks in `supervised` (§23.7) | developer, with the user's OK | open |
| 5.7 | `mode: live`, set by the user when the criteria of §23.7 are met | user | open |
| 5c.6 | Smaller findings of the review: doctor checks that the archive volume is encrypted (§21.1); the PC app warns if no anchor check succeeded for 24 h; counts for the next notification are lost when the PC app is closed | developer | open: each needs a spec change first |
| RF-61 | The tests notice 80 % of the deliberate bugs (3.3) | developer | open |
| RF-64 | Second full review of the critical packages (3.3) | developer | open, after RF-61 |

Before a task is done (§23.6, D28): `scripts\check.ps1`; if it touches the daemon, also `scripts\mac-test.ps1`, before a release with `-Race` and with `-Tags integration,faultinject`.

Next free IDs: C163, RF-65.

## 2. Changes

The changes C1 to C157 are in [CHANGES.md](CHANGES.md). C158 to C162 are what the full review RF-63 found; all are done (2026-12-24), each with a test that fails on the old code.

**C158 (serious) A document is called a duplicate only if the other one is there.** Evidence: whoever deleted a document from the archive and scanned it again before the next reconciliation (up to an hour) got the new one put into `duplicates/`, as a copy of a file that no longer existed; nothing said so.
Change: `pipeline` looks whether the other file is at its place with the same content. If not, the document waits for the reconciliation, which starts at once (reason `archive_changed`), and then goes the usual way. SPEC-pipeline §10.6.
Acceptance: `TestDuplicateOnlyIfTheOtherIsThere`, `TestDuplicateOfDeletedDuplicate`.

**C159 (serious) A clock set back over the end of a month does not break the journal.** Evidence: the next record went into the file of the older month, which is read first; at the next start the chain was broken, and TidySafe stayed halted.
Change: records never go into an older file than the one before; `verify-log` accepts them there. SPEC-pipeline §15.3, §15.4.
Acceptance: `TestClockSetBackOverAMonth`, `TestVerifyWrongMonth`.

**C160 (serious) A clock that is ahead does not empty the bin.** Evidence: a Mac that starts with a clock a month or more ahead removed documents from the bin for good before the 30 days the window promises.
Change: a document is removed only if it is still due an hour after the worker first saw that. A clock that stays wrong for longer is not noticed. SPEC-pipeline §12.8.
Acceptance: `TestPurgeWaitsForTheClock`.

**C161 (low) A proposal the user corrected teaches nothing.** Evidence: a crash between the move of a resolved document and the record with the user's values left the values of the proposal at an archived document, which is a reference for later ones.
Change: the move clears them; the record right after it sets the user's. SPEC-pipeline §16.3.
Acceptance: `TestResolveWithoutItsValuesTeachesNothing`.

**C162 (low) Nothing is written into a closed journal.** Evidence: an append after `Close` opened the file again, although another process may hold the lock by then.
Change: `Close` ends all writing. SPEC-pipeline §15.3.
Acceptance: `TestNoAppendAfterClose`.

## 3. Refactoring: round 4, towards level 3

| | |
|---|---|
| Status | In progress since 2026-12-24 |
| Follows | [SPEC-refactoring.md](SPEC-refactoring.md) (method, constraints, checklist), with the measurement of [SPEC-quality.md](SPEC-quality.md) |
| Baseline | `main` at `1092efa` (C1–C156), the result of round 3 |
| Scope | what the quality report shows as open for level 3. Not touched: texts, the journal's format, the order of steps in a move |

### 3.1 Purpose

Level 3 asks for proof: tests that notice when the code is wrong, a test for each failure that can hit an operation, and a full review that finds no serious defect.

### 3.2 Baseline

| Measure | Start | Result |
|---|---|---|
| Deliberate bugs the tests of the critical packages notice | 71.5 % | |
| Failures without a test | 6 | 0 |
| Serious defects in the last full review | 2 (both fixed) | 3 (RF-63, all fixed) |
| Level | 2 | |

### 3.3 Items

**RF-61 (P2) The tests notice when the code is wrong.** Evidence: 71.5 % of the deliberate bugs; the lowest are `pipeline` (63 %), `ingest` (70 %) and `grounding` (79 %).
Change: tests that check the result of each decision, first where the report shows bugs that no test reaches.
Acceptance: at least 80 % over all critical packages.

**RF-62 (P2) Each failure has a test.** Done 2026-12-24: a disk that is full after so many bytes is made with a limit of the kernel (`internal/testutil/fulldisk`), so the real code writes, fails or crashes in the middle of a file. None of the new tests found a defect. Evidence: the report names six: full disk and missing drive during an upload, a missing drive while the bin is emptied, and a crash, a full disk and a missing drive while rules and settings are saved.
Change: a test for each, against the real operation.
Acceptance: no open cell in the table "Failure tests" of the report.

**RF-63 (P1) Full review of the critical packages.** Done 2026-12-24: all 13 packages read; three serious defects (C158, C159, C160) and two smaller ones (C161, C162), all fixed. Evidence: the last one found two serious defects.
Change: all 13 packages read with the checklist of SPEC-refactoring section 4; each finding becomes an item with a test that fails on the old code.
Acceptance: the review is entered in `quality/evidence.json` with its count.

**RF-64 (P1) Second full review.** Evidence: RF-63 found three serious defects, so level 3 needs another review that finds none (SPEC-quality).
Change: all 13 packages read again with the checklist, and with the two questions that found most of RF-63: what if the clock is wrong, and what if the user has changed the archive since the index was written?
Acceptance: as for RF-63, with no serious defect; otherwise another one follows.

### 3.4 Carried over

- **Not explained:** in one measurement, `TestUndoAndCorrect` failed once right after the deliberate bugs had run, because a tool could not read its document. It passed 960 times under load and in the next measurement. If it happens again, the message names the tool (RF-60).
- *Documents* sorted or filtered by result takes 0.9 s at 2,500 documents, because the state of every document is needed (round 1). Worth an item if the user notices it.

## 4. Done

| Milestone | What | Finished |
|---|---|---|
| M0 | Foundations: configuration, secrets, file primitives, journal, index, control socket, startup checks, `doctor` | 2026-12-08 |
| M1 | Scan, extraction with OCR, rules, dates, decisions, names, executor with crash recovery, dry run | 2026-12-11 |
| M2 | Filing, learning from the archive, review, ingest through iCloud, installer for the Mac | 2026-12-14 |
| M3 | Language model, grounding, rules from review | 2026-12-14 |
| M4 | Attention, seen cursor, anchors, summary, `eval`, choice of the model. QR-bill dropped (C95) | 2026-12-19 |
| M4b | PC app: tunnel, tray, notifications, setup and uninstall | 2026-12-19 |
| M5, 5.1–5.5 | Hardening: packet filter, egress check, own certificate, go-live checks on the target, backups | 2026-12-20 |
| M5b | Usability: Dashboard first, Documents, Log, settings and updates from the PC (C103–C113) | coded 2026-12-20 |
| M5c, except 5c.6 | Review of 2026-12-22: C115–C134, among them the model server as its own user and the sandbox for the reading tools | coded 2026-12-22 |
| M6 | Native interface instead of web pages (C136, C137); removing TidySafe completely (C146) | coded 2026-12-24 |
| Refactoring | Rounds 1 to 3: safety of unfinished moves, privacy, speed, structure, tests of the failures; level 2 (C147–C151, C156) | 2026-12-24 |
