# TidySafe — Refactoring plan, round 3 (towards level 2)

| | |
|---|---|
| Status | **Done 2026-12-24.** |
| Follows | [SPEC-refactoring.md](SPEC-refactoring.md) (method, constraints, checklist), with the measurement of [SPEC-quality.md](SPEC-quality.md) |
| Baseline | `main` at `ea183eb` (C1–C155), the result of round 2 (`git show ea183eb:docs/PLAN-refactoring.md`) |
| Scope | what the first quality report shows as open for level 2. Not touched: texts, the journal's format, the order of steps in a move |

## 1. Summary

The first measurement gave level 1. Level 2 asks that a person can understand each function, and that the tests reach the code. All long functions are split by what they do, and the critical packages have tests for their failures: every step of the index, the journal, the executor and the upload fails once. These tests found no document lost and no defect that harms one.

## 2. Baseline

| Measure | Start | Result |
|---|---|---|
| Functions with a complexity over 20, without a reason | 55 | 0 |
| Functions over 100 lines, without a reason | 17 | 0 |
| Files over 500 lines | 7, all with a reason | 5, all with a reason |
| Test coverage of the program | 75.8 % | 78.6 % |
| Critical packages with 90 % coverage by their own tests | 2 of 13 | 13 of 13 |
| `fsx/mutate` / `index` / `ingest` / `journal` / `executor` / `pipeline` | 69 / 75 / 79 / 80 / 84 / 86 % | 94 / 96 / 92 / 96 / 98 / 91 % |
| Deliberate bugs noticed | 64.6 % | 71.5 % |

No limit was raised and no exception added to reach this. The exceptions for `pipeline/daemon.go` and `pipeline/reconcile.go` are gone.

## 3. Items

**RF-58 (P2) Long functions are split by what they do.** Evidence: the 72 entries of the report; the worst were `eventText` (63), `trail.add` (53) and `trail.decided` (48).
Change: each part has the name of its job, for example the text of an event by its kind, the start of the daemon by what it opens, a comparison with the archive by finding, planning and recording. `pipeline/start.go`, `pipeline/syncplan.go`, `api/result.go`, `ingest/discard.go` and `pcgui/maintenance_form_windows.go` are new files, each one topic. The three functions of section 6 of the specification stay in one piece.
Acceptance: `quality guard` reports nothing; `mac-test.ps1` and the tests on the PC pass unchanged.
**Done.** `Panel.message` and `PageView.message` in `pcgui/widget` were split the same way as in RestoreSafe; DeskSafe has copies of that package.

**RF-59 (P2) The critical packages have tests for their failures.** Evidence: 11 of 13 critical packages under 90 %, nearly all of it code that runs only when something fails.
Change: a test makes each step fail once instead of one test per error. `internal/testutil/faultdb` is SQLite with a step that fails; the index, and 14 operations of the daemon, are tried with it. The executor's journal and folder syncs fail one by one, and in the upload each command or answer between agent and daemon is lost once. Afterwards every document is there exactly once, the daemon is halted, and after `resume` everything ends as if nothing had happened.
Acceptance: 90 % in all 13.
**Done.**

**RF-60 (P3) The log says which tool could not read a document.** Evidence: a document went to review as `extraction_failed`, and neither the log nor the journal told why.
Change: a warning with the tool and how it ended, without the name of the document. The tests show the daemon's warnings when they fail. `mac-test.ps1` finds the model server again, which runs as another user, and checks that it listens on 127.0.0.1 only.
**Done.**

## 4. Looked at without an item

- **The same document twice with a type that cannot be read** (e.g. two copies of a `.txt`): both files go to `review/`. If the index fails exactly before the second item is made, only one item is there. Its content is the same, so nothing is hidden; stays.
- **An answer that cannot be read** (`status`, opening a document) is an error for the one who asked and does not halt by itself. The next scan reads the index, too, and halts.

## 5. Done when

- Every item is done.
- `check.ps1`, `mac-test.ps1` and `mac-test.ps1 -Tags integration,faultinject` are green on the same commit, and the report says level 2.

## 6. Carried over

- For level 3: the deliberate bugs, the failures without a test in `docs/quality/evidence.json` (upload, bin, rules), and a full review without a serious defect.
- **Not explained:** in one measurement, `TestUndoAndCorrect` failed once right after the deliberate bugs had run, because a tool could not read its document. It passed 960 times under load and in the next measurement. If it happens again, the message names the tool (RF-60).
- From round 1: *Documents* sorted or filtered by result takes 0.9 s at 2,500 documents, because the state of every document is needed. Worth an item if the user notices it.

The next free ID is RF-61.
