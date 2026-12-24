# TidySafe — Refactoring plan, round 1 (before 1.0)

| | |
|---|---|
| Status | **Done 2026-12-24.** One check follows after the update of the Mac: the counts of `eval --archive` (section 12) |
| Follows | [SPEC-refactoring.md](SPEC-refactoring.md) (method, constraints, checklist) |
| Baseline | `main` at `7f622e1` (C1–C145) |
| Scope | both programs, scripts and docs; focus on code quality, security and performance. No change to decisions, folder and file names |

## 1. Summary

The base is good: static analysis reports nothing, no known vulnerability is called, the import rules hold, and there is not one TODO. Four findings should be fixed before 1.0:

1. **Errors at the edge of a move do not stop the daemon** (RF-10, RF-11, RF-12). Crash recovery can skip an unfinished move without a word, an error after the rename leaves it unfinished, and a panic on one document stops the daemon again and again.
2. **SQLite runs with a `libc` version its authors advise against** (RF-1), since an automatic update.
3. ***Documents* gets slow with the square of the number of documents** (RF-20): 0.4 s at 500, 8 s at 2,500. The fix is small.
4. **The race detector has never run** (RF-2), although the Mac tests can be built with it on the PC.

## 2. Baseline (measured 2026-12-23)

| Measure | Start | Result |
|---|---|---|
| Tracked files | 497 | 541 |
| Go lines | 51,124 production, 26,429 tests | 52,747 production, 28,002 tests |
| Production files over 500 lines | 18; largest: `pcgui/maintenance_windows.go` 1,186, `pipeline/run.go` 926, `pcgui/native_windows.go` 922, `index/project.go` 871, `pcsetup/setup.go` 804 | 7, the largest 654 (RF-41 says why) |
| `gofmt`, `go vet`, `staticcheck` (both systems) | nothing reported | nothing reported |
| `govulncheck` (both systems) | nothing reported | nothing reported |
| `deadcode -test`, on both systems | 2 functions, and 23 of the copied toolkit | only the copied toolkit; `check.ps1` fails for others |
| Tests on the PC | pass; coverage 54.2 % in total | pass; `check.ps1` takes 195 s |
| Coverage of the packages that move files, PC only | `executor` 8.0 %, `pipeline` 6.2 %, `fsx/mutate` 1.8 %, `ingest` 0.4 %, `journal` 16.0 %: their tests skip on Windows. On the Mac: not measured (RF-3) | On the Mac: `executor` 85 %, `pipeline` 85 %, `fsx` 84 %, `ingest` 79 %, `journal` 77 %, `index` 74 %, `fsx/mutate` 69 %; `mac-test.ps1` fails below a floor |
| Slowest packages (all checks at once) | `pcgui` 121 s, `deploy/mac` 91 s, `index` 45 s, `pcsetup` 43 s | `pcgui` 106 s, `deploy/mac` 70 s, `pcsetup` 28 s, `index` 26 s |
| Race detector | never run | daemon, tunnel and setup on the Mac: no race |
| Fuzz targets, benchmarks | 10 (not run for this plan), 0 | 17 (the new ones 60 s each without a finding), 3 |
| *Documents* (`/v1/documents`) | 500 documents: 384 ms; 2,500: 8,190 ms | 500: 35 ms; 2,500: 160 ms |
| Dashboard, Log, Bin at 2,500 documents | 2 ms, 4 ms, 0.5 ms | 130 ms, 33 ms, 30 ms with the generator of RF-5, where nothing has been seen; the old code takes the same with this data |
| `/v1/summary` over all events, at 2,500 documents | 92 ms | 114 ms (old code with this data: 117 ms) |
| Hash of one old journal record | 20,000 records (10.5 MiB): 0.56 s; 80,000 (42 MiB): 2.2 s | 20,000 records in four months: 0.24 s, before 2.6 s with the same data |

Speed was measured on the PC with generated data (8 events per document; best of 5 for pages, one run for the journal). The numbers of the Mac differ; the growth does not. `mac-test.ps1` was not run for this plan.

## 3. Foundations: dependencies, tests, tools

**RF-1 (P1) `libc` as SQLite asks for it.** Evidence: `modernc.org/sqlite` v1.64.0 requires in its documentation (`doc.go`, "Fragile modernc.org/libc dependency") "the exact same version" of `modernc.org/libc` as its own `go.mod`, which is v1.80.1. `go.mod` has v1.83.2 since the Dependabot commit `261cc95`; the open PR #82 raises it further. The index depends on it. No fault has been seen.
Change: back to v1.80.1; Dependabot ignores `modernc.org/libc`; `archtest` compares the version with the one in the `go.mod` of `modernc.org/sqlite`, so both move together. Close PR #82. Spec: §4.5.
Acceptance: the new test fails with v1.83.2 and passes with v1.80.1; `check.ps1` and `mac-test.ps1` are green.
**Done.**

**RF-2 (P1) The race detector runs.** Evidence: `check.ps1` uses it only with a C compiler, which this PC does not have, and there is no CI (D17). §23.6 says the Mac binaries are built without it because it needs cgo. That is not so for macOS: `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -race -c ./internal/pipeline` built on the PC on 2026-12-23 (running it on the Mac is not tried yet). The worker, API, health loop and tunnel all run at the same time.
Change: `mac-test.ps1 -Race`. It covers the daemon and, because their tests are portable, `pcapp` and `pcsetup`. The window's code needs a C compiler on the PC (question 3). Spec: §23.6.
Acceptance: a run with `-Race` passes, and its findings are fixed or items of their own.
**Done.** One finding in the program: `control.Server.Close` could miss a connection accepted at that moment, so a command could still run after it; fixed. Two in the fake Mac of the window's tests. None in the worker, the API or the tunnel.

**RF-3 (P2) Coverage from the Mac.** Evidence: section 2; nobody knows how well the code that moves documents is covered.
Change: `mac-test.ps1` builds with `-cover` (this builds on the PC, too), fetches the profiles and prints a number per package. Then a floor per package for `executor`, `journal`, `index`, `ingest` and `fsx/mutate`.
Acceptance: numbers in section 2; a package below its floor fails the run.
**Done:** `executor` 85 %, `pipeline` 85 %, `fsx` 84 %, `ingest` 79 %, `journal` 77 %, `index` 74 %, `mutate` 69 %; floors in `scripts/mac/coverage-floors.txt`.

**RF-4 (P2) Missing fuzz targets.** Evidence: §23.3 lists `llm.DecodeOutput`, but there is no such target. These parsers of foreign bytes have none either: `journal.parseLine`, `control.decodeRequest`, `api.readBody` with its request types, the answers in `pcapp.Client`, `config` and `secrets`.
Change: one target each, with the bounds as properties. Spec: §23.3.
Acceptance: each runs 60 s without a crash.
**Done**: `FuzzDecodeOutput`, `FuzzParseLine`, `FuzzDecodeRequest`, `FuzzReadBody`, `FuzzDecodeAnswer`, `FuzzPolicy`, `FuzzLoad`. Found at once: the answer of the model and a request on the control socket were accepted with a closing bracket too many; fixed.

**RF-5 (P2) Benchmarks.** Evidence: none exists; RF-20 was found only by a trial written for this plan.
Change: a generator for an index and a journal (500 and 2,500 documents) in `internal/testutil`; benchmarks for the pages of the API, reading the journal, `index.Apply`, the comparison with the archive and the search for precedents. One ordinary test fails if a page takes more than about 8 times as long for 5 times the documents.
Acceptance: numbers in section 2; the test fails with the code before RF-20.
**Done:** `internal/testutil/corpus` makes the archive; `TestPagesScale` compares 200 and 1,000 documents. The comparison with the archive is measured with RF-22.

**RF-6 (P2) A faster and reproducible `check.ps1`.** Evidence: its steps run one after the other, though most do not depend on each other. `TestReplayEqualsLive` alone takes 25 s. `Find-Tool` takes whatever `staticcheck` and `govulncheck` are installed, and suggests `@latest`. `deadcode` is not part of it.
Change: independent steps at the same time, with separate output; fixed versions of the three tools in one place, checked at the start; `deadcode` with a list of permitted names. The test uses fewer events per seed, unless its coverage of the projection drops.
Acceptance: the same checks as before plus `deadcode`; time before and after in section 2; a wrong tool version is reported.
**Done**, with one difference: the script installs the fixed versions itself. The replay test keeps its 10,000 events and builds both databases at the same time (25 s → 13 s). The window's tests (about 2 minutes) decide the total; running them in several processes brought nothing, because they share the desktop.

## 4. Safety of the documents

**RF-10 (P1) Crash recovery fails closed.** Evidence: `Daemon.recover` (`pipeline/run.go`) looks for moves without a result. If the query fails, it logs and returns. A row that cannot be read is skipped (`Scan(…) != nil { continue }`), `rows.Err()` is not checked, an error of `PendingIntents` is dropped without a log line, and so is every error of `Recover` other than `ErrRecoveryHalt`. The daemon then scans as if nothing were open, against I7.
Change: each of these halts the daemon. Spec: §12.5, §12.6 (which halt reason).
Acceptance: a fault-injection test per case: halted, nothing moved.
**Done** (C148), with two more findings: one `action_result` without `intent_seq` would have hidden every unfinished move (`NOT IN` with NULL), and without the archive's disk each of them was written off as missing.

**RF-11 (P1) An error after the rename.** Evidence: if syncing a folder fails after the rename, `Executor.Move` (step 8) returns an error without an `action_result`. `fileError` counts it as an ordinary error of that document and the daemon goes on; only the next start looks at the open intent. Until then the index has the document in the inbox, and the comparison with the archive (§12.7) may take TidySafe's own move for one of the user's. A failing disk is the likely cause, and then the next document follows. No test covers the case; found by reading.
Change: first the failing test (`SyncDir` replaceable in the executor). Then: after a rename, every way out writes a result or halts. Spec: §12.3 step 8.
Acceptance: the tests for "source folder", "target folder" and "disk gone" end halted; after a restart the recovery puts it right.
**Done** (C148): the executor knows its unfinished intent; `resume` runs the recovery, too.

**RF-12 (P1) One document cannot stop the daemon for good.** Evidence: `runJob` catches a panic, but the scan by timer (`Daemon.tick`) does not: the process ends, launchd starts it again after 30 s, and the same document is next. Nothing is halted and nothing is reported. In `run_once` it is caught, but if it came from `sameAsBefore` (dry run), `d.run.trial` stays set: from then on `runEvent` journals nothing, while the executor goes on. The specification does not mention panics on the Mac.
Change: a panic while a document is read or decided counts as an error of that document (§12.6: later blocked, with an attention item). A panic from the intent on halts. The trial flag goes with RF-40, until then it is reset by `defer`. The log has the place, never the text of a document. Spec: §12.6.
Acceptance: tests with a reader that panics, by timer and by `run_once`: the next document is processed, the journal is complete.
**Done** (C148). A panic outside of a document halts instead of ending the process.

**RF-13 (P2) "Cannot read" is not "nothing there".** Evidence: about 15 single-value queries drop their error. Examples: `handleStable` ignores the error of `fileStatus` and treats a known document as new; `blockedInInbox` says "not blocked"; the counts in `attentionTick` become 0, which **ends** active attention items; the counts of the API show "0 waiting". `closeVanished` and `purgeTick` skip rows they cannot read.
Change: one helper for single values that returns the error; the worker stops the step, the API answers 503. `staticcheck` does not see this, so `archtest` gets a rule against a dropped `Scan`.
Acceptance: the rule is active without exceptions; a test with a broken index: no item ends, no document is decided.
**Done** (C148), stricter than planned: a failed read halts like a failed write, instead of only ending the step. All reads that take part in a decision go through three functions (`pipeline/query.go`).

## 5. Performance

**RF-20 (P2) *Documents* in time proportional to its rows.** Evidence: section 2. `loadDocState` (`api/docs.go`) asks for the last notable event of a document; SQLite takes `idx_events_notable` and reads the events of all other documents until it finds one: 5.2 ms per document at 20,000 events, 0.09 ms with a fitting index. At this growth the app's limit of 20 s is reached at about 4,000 documents (calculated). In addition, `findDocuments` reads the state of every document, although a page shows 50.
Change: keep SQLite from using that index (`+notable = 1`), or add an index on `(file_id, notable, seq)` with a migration; measure both and take the first if it is enough. Read the state only for the rows of the page, unless filter or order needs it. `findDocuments` (146 lines) becomes filter, query and order.
Acceptance: 2,500 documents in under 500 ms on the PC; the test of RF-5; a test with `EXPLAIN QUERY PLAN` for all queries about one document.
**Done** without a migration: 8.2 s → 0.16 s at 2,500 documents, 0.8 s if the list is filtered or sorted by result, which needs the state of every document.

**RF-21 (P2) Reading the journal in part.** Evidence: `AnchorAt` with a number, asked by every PC after connecting and at every *Open*, reads and hashes the journal from its first month; `journal.HashAt` reads whole months to find one record. Time grows for good, because the journal is never shortened. `journal.Open` reads the last month twice.
Change: `Replay` and `HashAt` begin at the month that contains the record, found by the first line of each file, and read line by line. The complete check stays with `verify-log` and `doctor`. Spec: §20.5 (what the answer proves).
Acceptance: the hash of a record of the current month takes the same time with 1 and with 24 months; the tests with a changed or cut journal still fail as before.
**Done** (C147): 2.6 s → 0.24 s for the last record of 20,000 in four months. `doctor` read the journal twice, now once; a replay applies 500 records per transaction. The replay itself still checks the whole chain, as §15.4 wants. `journal.Open` stays: its second read costs little, because only the last line is parsed.

**RF-22 (P3) The comparison with the archive, measured first.** Evidence: every 15 minutes `syncMoves` loads all archived files from the index, and `notImported` loads them a second time even if nothing has changed. Cost not measured.
Change: measure with RF-5 at 3,000 and 30,000 files; load once if it matters, else drop the item.
Acceptance: numbers in the plan.
**Done.** On the Mac, one load takes 7 ms with 3,000 files and 82 ms with 30,000. The second one is replaced by a query for the few files without a method (0.3 ms and 4 ms). Nobody will notice it at one pass in 15 minutes; it stays because the code is simpler.

## 6. Security

**RF-30 (P2) Nothing stays of a document that is gone.** Evidence: text (`cache/text`) and page images (`cache/preview`) are deleted only when a document is removed from the bin for good (`dropCache`, one caller). If the user deletes a document in the archive, its complete text stays on the Mac. Known since the review of 2026-12-22 (task 5c.6), which this item takes over for this point.
Change: also at `archive_removed`, after a period in which a file moved outside TidySafe can come back; a check at the start removes what has no document. Spec: §6.3, §12.7.
Acceptance: tests for deleted, moved and returned documents; nothing private is left in the cache after the period.
**Done** (C149), also for documents that vanish from review or are taken out of the inbox.

**RF-31 (P3) Only modules in use are permitted.** Evidence: §4.5 and `archtest.AllowedModules` permit `gopkg.in/yaml.v3` and `github.com/makiuchi-d/gozxing`; nothing imports them.
Change: remove both. A QR reader would then need its row again, as intended.
Acceptance: `archtest` fails if a permitted module is not in `go.mod`.
**Done.**

**Looked at without a finding:** guard, token, delays and limits of the API; body and answer limits; masking of CSV cells; opening of documents (no links, checked hash); environment, limits and sandbox of the reading tools; environment of `git`; host key and algorithms of the SSH client; nonce and limits of the installer's protocol. A program that already runs as the Mac's admin user stays outside what TidySafe can prevent (§20.3.2).

## 7. Structure and old code

**RF-40 (P2) One way from a document to its decision.** Evidence: `handleStable` and `sameAsBefore` (`pipeline/run.go`) both build the facts, call `classify`, `Decide` and `nameTaken`, and choose the review for a taken name; the self-test has its own version (`evalarchive.go`). What must not be journaled is suppressed by the flag `d.run.trial`, which `askLLM` switches back and forth.
Change: `classify` returns its result with the events it wants to record; the caller journals them or not. One function for the steps, three callers, no flag.
Acceptance: `trial` is gone; the acceptance tests and `eval --archive` give the same decisions as before.
**Done:** a `study` holds what is known about a document and what the methods say to it; only `handleStable` journals it.

**RF-41 (P2) Files under 500 lines.** Evidence: 18 files (section 2). Order by use: `pipeline/run.go` (scan, decision, recovery, moves), `pcgui/maintenance_windows.go` (window, pages, progress), `pcgui/native_windows.go` (window, keys and focus, drawing), `index/project.go` (by group of events), `pcsetup/setup.go`. Of the others, only those with more than one topic; `wire.go` is one list of types and may stay.
Change: moves only, one commit per file.
Acceptance: the same lines before and after; the remaining files are named here with a reason.
**Done:** 12 files split, compared line by line. Seven stay between 500 and 660 lines, because each has one topic and a cut would separate what is read together: `wire.go` (one list of types), `pcapp/win/tray_windows.go` and `system_windows.go` (one part of Windows each), `pcgui/build_windows.go`, `pcgui/session.go`, `pipeline/daemon.go`, `pipeline/reconcile.go`.

**RF-42 (P2) Names of journal fields in one place.** Evidence: `pipeline` and `executor` build their data with about 80 `map[string]any` literals; `index/project.go` and `api` read the same names again, partly in about 35 SQL expressions. A typing error shows only as an empty value.
Change: one type per event in `internal/journal/event`, used for writing and reading; the SQL names are checked against these types by a test. In steps: `action_intent` and `action_result` first, then `decision` and `classification`, then the rest. Old records stay readable (constraint 2).
Acceptance: a journal written before and after is the same byte for byte for the same input; no literal is left in the converted events.
**Done:** all 38 events, in one step. The tests of the pipeline wrote 4,369 records with the old and the new code; they are the same, except for sequence numbers in a test whose documents finish in varying order.

**RF-43 (P3) State of the worker in groups.** Evidence: `runner` has 23 fields for scan, model, precedents, dry run, trash and archive.
Change: a type of its own, with its methods, for the model's answers and waiting times, and one for precedents and text profiles. No new packages.
Acceptance: `runner` holds no field that only one of them uses.
**Done:** `modelState` (`llm.go`) and `archiveTexts` (`precedent.go`).

**RF-44 (P3) Unused functions.** Evidence: `control.Commands` and `RangeCounts.Filed` are called by nobody; `Server.Handler`, `pcsetup.sameKey`, `version.Short` and `version.Commit` only by tests.
Change: delete the first two; move the others into the tests or delete them with their tests.
Acceptance: `deadcode` reports only names on the list of RF-6.
**Done:** all deleted but `sameKey`, which moved into its test. `check.ps1` now fails for a new one.

**RF-45 (P3) Traces of the web pages.** Evidence: deletion of the Chrome and Edge profiles, the old protocols and the old program folder (`pcapp/files.go`); `ui_password_bcrypt`, `api_token_bcrypt`, `ui.username`, `ui.api`, which are accepted and do nothing.
Change: remove them once every PC and the Mac have been updated (question 2). A setting that is no longer known would then refuse the start, so the installer removes it first. Spec: §6.5, §7.1, §20.3.
Acceptance: an update from the installed version works, tried with a copy of its settings.
**Done** (C150). The settings in force on the Mac still had `ui.username` and `ui.api`; the installer's function takes out these two lines and nothing else, and the new program accepts the result. The old entries in `secrets.yaml` need no step: the first token of a PC has deleted them.

**RF-46 (P3) Copies that can be compared.** Evidence: a change to the toolkit or the shared parts "is made to the other" (`CLAUDE.md`), but nothing reminds of it. Most files of `win32` differ from RestoreSafe only by origin note and import path; `widget/sidebar.go` and `widget/header.go` have really diverged.
Change: `scripts\compare-copies.ps1` shows the differences, if the other repositories lie beside this one; intended ones are listed with a reason. Not part of `check.ps1`.
Acceptance: the list is complete; fixes missing here are taken over.
**Done:** 15 files differ, each with its number of lines and the reason in the script, so a later change shows. RestoreSafe has not changed its toolkit since the copy, so nothing was missing here. The other way round, one fix is of use to RestoreSafe: a tip is destroyed together with its panel (`widget/panel.go`).

## 8. Documentation

**RF-50 (P2) The specification describes the code that exists.** Evidence: §4.2 names `internal/cli`, `review`, `attention`, `eval` and `testutil/fakellm`, which do not exist; the "normative" interfaces in §5.4 differ from the code (`Move`, `MoveRequest`, `Recover`); the header of `SPEC.md` still says v0.12 and C1–C73, §0 C1–C69; the comment at `newSheet` (`pcgui/session.go`) speaks of pages still to come.
Change: correct them; §5.3 and §5.4 name the types and their file instead of repeating the code; `archtest` compares the packages of §4.2 with the folders.
Acceptance: the test passes.
**Done**, with the comments that spoke of coming milestones. The test found one more missing package (`clock`).

**RF-51 (P3) A short work plan.** Evidence: `IMPLEMENTATION-PLAN.md` is 40 KB, nearly all of it finished milestones.
Change: after 1.0, one line per finished milestone; open tasks stay; git has the rest.
Acceptance: no open task is lost.
**Done** already before 1.0, because the user wanted all phases now. Open: the user's test, 5.6, 5.7 and what is left of 5c.6 (the installer is copied before every run since C136).

## 9. Decisions of the user (2026-12-24)

| # | Question | Decision |
|---|---|---|
| 1 | When does the round run? | All four phases now, before the user's test (§23.9) and 1.0. |
| 2 | Are there installations other than the user's PC and Mac? | No. RF-45 can go as soon as both run a version from C138 on. |
| 3 | A C compiler on the PC for the race detector? | No. The Mac run (RF-2) covers daemon, tunnel and setup; only the window's own code is left out. |
| 4 | How long may the text of a deleted document stay (RF-30)? | 30 days, as in the bin. |

## 10. Phases

| Phase | Items | Why then |
|---|---|---|
| 1 Foundations | RF-1, RF-2, RF-3, RF-5, RF-6 | the next phases are checked with them |
| 2 Documents and privacy | RF-10, RF-11, RF-12, RF-13, RF-30, RF-4 | defects first; small changes with tests |
| 3 Speed | RF-20, RF-21, RF-50 | visible to the user; RF-50 while the specification is open |
| 4 Structure | RF-40, RF-42, RF-43, RF-41, then RF-22, RF-31, RF-44, RF-45, RF-46, RF-51 | large moves when no feature branch is open; RF-41 after RF-40, so that nothing moves twice |
| *then the user's test, release 1.0* | | |

If RF-20 is wanted at once, it can go first: it depends on nothing.

## 11. Not part of this round

- New functions, including the rest of task 5c.6 (check of the disk's encryption, warning after 24 hours without an anchor check, counts after closing the app).
- What [SPEC-refactoring.md](SPEC-refactoring.md) section 6 decided against.
- Changes to the model, the prompt or the thresholds; they are measured with `eval` (§23.7).

## 12. Done when

- Every P1 and P2 item is done or dropped with a reason.
- `check.ps1`, `mac-test.ps1`, `mac-test.ps1 -Race` and `mac-test.ps1 -Tags integration,faultinject` are green on the same commit.
- The column *Result* in section 2 is filled in, and no value is worse without a reason.
- `eval --archive` on the Mac gives the same counts as before the round. *Open:* the self-test runs in the daemon, so it needs the new version there; the counts of the version before the round are kept on the Mac (`~/tidysafe-eval/before.json`).

## 13. Carried over

- The comparison of the `eval --archive` counts, after the update of the Mac.
- *Documents* sorted or filtered by result: 0.9 s at 2,500 documents, because the state of every document is needed. Worth an item if the user notices it.

The next free ID is RF-52.
