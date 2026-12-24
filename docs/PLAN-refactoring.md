# TidySafe — Refactoring plan, round 2 (before 1.0)

| | |
|---|---|
| Status | **Done 2026-12-24.** Carried over from round 1: the counts of `eval --archive` (section 6) |
| Follows | [SPEC-refactoring.md](SPEC-refactoring.md) (method, constraints, checklist) |
| Baseline | `main` at `8a47297` (C1–C150), the result of round 1 (`git show 843b4ec:docs/PLAN-refactoring.md`) |
| Scope | asked for by the user the day after round 1, so no second pass over everything: the worker, the executor, the recovery, the ingest agent, the journal and the PC's connection were read again for what happens between two steps |

## 1. Summary

Structure, speed and dependencies are as round 1 left them, and nothing new was found there. Reading the way of a document again, with the question "what if it stops exactly here, or cannot read this?", showed six places where TidySafe went on although it did not know. The worst (RF-52) left a document in the review folder that nobody would ever have seen. All are fixed (C151), each with a test that fails with the code before.

## 2. Baseline

| Measure | Start | Result |
|---|---|---|
| Tracked files; Go lines | 542; 52,747 production, 28,001 tests | 542; 52,859 production, 28,186 tests |
| Production files over 500 lines | 7, the largest 654 | 7, the largest 654 |
| `gofmt`, `go vet`, `staticcheck`, `govulncheck`, `deadcode` (both systems) | nothing reported | nothing reported |
| Direct reads of the index in the worker, outside `pipeline/query.go` | 31 | 0, checked by `archtest`; only what the worker shares with the API gets the database itself |
| Tests on the Mac: `executor`, `pipeline` | 17, 130 | 20, 133 |

## 3. Items

**RF-52 (P1) A document in review without an item.** Evidence: `execute`, `escalate` and `Undo` move first and journal `review_created` afterwards. If the daemon stops in between, the index has the file in `review/`, but no item, and nothing looked for that: the window does not show it, and no attention item counts it.
Change: each scan creates the missing item (`addMissingItems`). Spec: §14.1.
Acceptance: a test that stops after `to_review` and after `undo`.
**Done** (C151).

**RF-53 (P1) The recovery fails closed for every file.** Evidence: `Executor.Recover` took any error of `Lstat` or of the hash for "not there". A moved document in a folder that could not be read for a moment was recorded as `recovered_missing` for good, and a purge whose source could not be read as carried out. `recovered_ok` was recorded without syncing the folders, even if the failed sync was the reason for the recovery. After a power failure the journal could name a place where the file is not.
Change: only "no such file" is "not there"; sync before the result. Spec: §12.5.
Acceptance: tests with an unreadable folder and a failing sync: no result, and the right one afterwards.
**Done** (C151).

**RF-54 (P2) A halt survives a missing `halt.json`.** Evidence: `Daemon.halt` only logs if the file cannot be written, which is likely when the disk is the reason. After the restart by launchd the daemon went on, although the journal ends with `halted` (I9).
Change: the start compares with the journal. Spec: §12.6.
Acceptance: a test without the file.
**Done** (C151).

**RF-55 (P2) No mass closing of review items.** Evidence: `closeVanished` closes an item if its file is not found. If only the review folder is missing or renamed, that is every item, and every file is then `gone`. The comparison with the archive has had such a check since M2.6.
Change: check volume and folder first. Spec: §14.1.
Acceptance: a test with the folder renamed and brought back.
**Done** (C151).

**RF-56 (P2) Purge and target folder.** Evidence: a purge whose folder could not be synced was recorded as `failed` although the file was gone. `freeName` took a folder that cannot be listed for empty; the document was moved into it, and the sync after that failed and halted the daemon.
Change: as in §12.3 step 8; refuse such a folder before the intent. Spec: §12.3, §12.8.
Acceptance: a test each.
**Done** (C151).

**RF-57 (P2) One way to read the index.** Evidence: C148 says that an index that cannot be read halts the daemon, but 31 reads in the worker went past `pipeline/query.go`. Most returned the error without a halt; the check of a new rule against the archive dropped it and would have shown "no changes".
Change: all go through `rows`, `row`, `find` or `one`; `archtest` has the rule `worker-read`.
Acceptance: the rule is active without exceptions.
**Done.**

## 4. Looked at without an item

- **Stopped between `resolve` and `review_resolved`:** the document is in the archive where the user wanted it, and its item is closed as `vanished` at the next scan. What the user had corrected is not learned. Nothing is lost, so this stays.
- **Ingest agent:** an inbox that cannot be read during its reconciliation leads to a second copy, which the duplicate flow takes. The original stays until the copy is recorded.
- **Journal, tunnel, API client, saving on the PC:** no finding.
- **Functions over 100 lines:** each is one sequence or one list (section 6 of the specification of the rounds).

## 5. Done when

- Every item is done.
- `check.ps1`, `mac-test.ps1`, `mac-test.ps1 -Race` and `mac-test.ps1 -Tags integration,faultinject` are green on the same commit.

## 6. Carried over

- From round 1: compare the counts of `eval --archive` after the update of the Mac. The counts of the version before both rounds are on the Mac (`~/tidysafe-eval/before.json`).
- From round 1: *Documents* sorted or filtered by result takes 0.9 s at 2,500 documents, because the state of every document is needed. Worth an item if the user notices it.

The next free ID is RF-58.
