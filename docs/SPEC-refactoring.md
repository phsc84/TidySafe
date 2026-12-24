# TidySafe — Specification: refactoring rounds

Status: living document; the current round is [PLAN-refactoring.md](PLAN-refactoring.md).
Applies to: structure, dead and old code, performance, security hardening, tests, tools, build and docs of both programs.
Not for: new features and changes to what TidySafe does for the user. They get a row in [CHANGES.md](CHANGES.md) and a task in [IMPLEMENTATION-PLAN.md](IMPLEMENTATION-PLAN.md).

Adapted from RestoreSafe's `SPEC-refactoring.md`. The method is the same; constraints, baseline and checklist are TidySafe's: a daemon that moves the user's only copy of a document, an audit journal, untrusted documents, and two programs on two systems.

## 1. Purpose and cadence

A round pays down technical debt on purpose instead of in passing: measure, review against a fixed checklist, write down what is worth changing, change it in a safe order, measure again. This file holds what stays the same from round to round, the plan holds the findings and their state.

The goal of the rounds is level 3 of [SPEC-quality.md](SPEC-quality.md) for 1.0. Its report ([quality/REPORT.md](quality/REPORT.md)) shows what is open; the rounds stop when the level is reached.

Start a round

- before 1.0, and then after each minor or major release;
- earlier if a signal says so: `check.ps1` got noticeably slower, a file passed the limit of 4.1, a page of the window needs more than a second, or a feature took much longer because of the code around it.

At most one round is open. A new round replaces the content of `PLAN-refactoring.md`; git keeps the earlier ones. Item IDs (`RF-n`) count on across rounds and are never reused.

## 2. Standing constraints

No item may break one of these. A plan may add constraints, never remove one.

1. **The invariants I1–I17 (SPEC §2) and their tests (§23.4) stay.** A round may make them stricter.
2. **Existing journals stay valid.** Record form, canonical encoding, event names and data keys (§15) do not change for records already written: every old journal verifies, and `reindex` builds the same index from it.
3. **The index may change, the journal may not.** A change of the schema is a migration, and a rebuilt index equals the live one (§16).
4. **Behavior stays**: decisions, folders, file names and texts. A change the user can see, or one the specification describes differently, gets its row in `CHANGES.md` first (`CLAUDE.md`).
5. **Fail closed.** A simplification never turns an error into "nothing there" or "go on".
6. **Import rules get stricter, never looser** (`internal/archtest`, §5.1). No new module without a row in §4.5.
7. **Both programs stay compatible:** a change to `wire` changes its example files, and the API number if an older partner would misread it.
8. **Green after every commit:** `check.ps1`; `mac-test.ps1` for everything that touches platform code, and with `-Tags integration,faultinject` for the executor, the journal, the index or recovery.
9. **Delete, don't keep.** Replaced code goes in the same commit.
10. **Measure before claiming.** A performance item records numbers before and after, on generated data only (I14).

## 3. A round, step by step

1. **Baseline** (section 5) on a clean checkout of `main`.
2. **Review** with the checklist (section 4). A finding needs evidence: a file and function, a tool's output or a number. "Could be nicer" without a cost is no finding. What section 6 decided against is not raised again unless the change named there has happened.
3. **Plan** in `PLAN-refactoring.md`: items (section 7), phases, questions for the user, what is left out.
4. **Decide:** the user answers the questions; the status becomes "Agreed".
5. **Work** phase by phase, one branch and pull request per item or small group (`rf-<n>-<slug>`). The commit that finishes an item marks it in the plan.
6. **Close:** measure again, carry open P3 items over, add to this file what the round taught.

**Order of the phases:** tools and tests that later items need · defects and security · performance · structure, with moves of many lines last, when no feature branch is open.

## 4. Checklist

### 4.1 Structure

- File size: production files over 500 lines. A split is a commit of moves only; the lines outside the import blocks are the same before and after.
- Functions over about 80 lines with more than one job; more than 6 parameters.
- The same steps in two places, above all the way from a document to its decision (filing, dry run, self-test, preview must agree by construction).
- State of the worker (`Daemon`, `runner`): who writes it, who resets it, does it survive an error or a panic?
- Event data: every record is written with a type of `internal/journal/event`; a type of a field never changes, because old journals stay as they are.
- The Mac decides, the PC draws (D36): no domain logic in `pcgui`, no texts of the window computed twice.
- Copies shared with RestoreSafe and DeskSafe (§18.4, §20.8): compare them; a fix in one is made in the others.

### 4.2 Dead and old code

- `deadcode` with and without `-test`, for windows/amd64 **and** darwin/arm64: only a function that both report is dead. The toolkit copied from RestoreSafe is exempt (section 6).
- Code for an upgrade that every installation has behind it.
- Fields that are written and never read; comments and texts about parts that are gone (web pages, Chrome, console, Notepad).

### 4.3 Safety of the documents

- Follow every `error` in `executor`, `journal`, `index`, `ingest` and the worker to its end: is it returned, does it halt, or does it vanish? Search for `, _ :=`, `Scan(…) != nil { continue }`, `QueryRow(…).Scan(…)` without a result, and rows without `rows.Err()`.
- Between `action_intent` and `action_result`: what happens after an error, a panic, a lost disk at each step (I7)? Each has a fault-injection test.
- "File not found" is not "deleted" while the volume may be missing (§12.7, C101, C120).
- After a move: which events follow it, and what does the user see if the daemon stops before them? The index is right after the move alone, or the next scan repairs it (C151).
- SQL: a condition with `NOT IN` finds nothing as soon as one value is NULL; the inner query excludes NULL.

### 4.4 Security

- Untrusted input: every parser of bytes from documents, the model, the API, the socket, the installer and files a user edits has bounds and a fuzz target (§23.3).
- Reading tools: sandbox, limits, environment (§9.1), and the versions of Poppler and Tesseract.
- What stays on disk: cached texts, page images, temporary files, logs. Is it deleted with its document, and is anything private in a log?
- API and tunnel: guard, token, limits (§18.3); no listener and no `os/exec` on the PC (I17).
- Installer: what runs as root, and who could change it before that; rights and ACLs.
- Secrets: passwords in `[]byte`, cleared after use; none in a log, an error or an argument.
- Supply chain: `govulncheck`, pinned tools, the modules of §4.5, and `modernc.org/libc` exactly as `modernc.org/sqlite` asks for in its own `go.mod`.

### 4.5 Performance

- Every list and every page at 500 and 2,500 documents. Growth faster than the number of documents is a finding, whatever the time is today.
- `EXPLAIN QUERY PLAN` for the queries on `events`: a query about one document uses an index on `file_id`.
- Reads of the whole journal, walks of the archive, and hashes of whole files: how often per day, and on which goroutine?
- What blocks the worker (the user waits for it), and what blocks the window's thread.
- Memory that grows with the archive.

### 4.6 Tests and tools

- Coverage per package from **both** systems: on Windows most tests of `executor`, `ingest`, `journal`, `fsx` and `pipeline` skip.
- The race detector ran on both systems.
- Slowest tests, flaky tests, tests that wait for real time.
- The checklist for the user (§23.9) has no item a test could cover.

### 4.7 Documentation

- §4.2 (layout, packages), §5.3 and §5.4 against the code; numbers of rows and versions in the headers.
- A section cited in a comment still says what the comment claims.
- `docs/` holds no finished proposal (see `CHANGES.md`).

## 5. Baseline

| Measure | How | Record |
|---|---|---|
| Quality | `scripts\quality.ps1` | the level, and what the report shows as open |
| Size | tracked files; Go lines of production and tests | also the files over 500 lines |
| Checks | `scripts\check.ps1` | result and time |
| Static analysis | `gofmt -l`, `go vet`, `staticcheck` for both systems | findings |
| Dead code | `deadcode ./...` and `deadcode -test ./...` for both systems | functions, without the copied toolkit |
| Vulnerabilities, modules | `govulncheck`; `go list -m -u all` | findings; outdated modules |
| Tests | `go test -cover` on the PC, `mac-test.ps1` on the Mac | coverage per package, slowest packages |
| Races | `go test -race` on both systems | findings |
| Fuzzing | `check.ps1 -Fuzz` | crashes |
| Speed | benchmarks with a generated index and journal | time per page and per journal read |

## 6. Decided against

Reopened only if the change named in the last column has happened.

| Item | Why not | Reopened if |
|---|---|---|
| Deleting unused functions of `pcgui/win32` and `pcgui/widget` | They are copies; if the files stay the same as RestoreSafe's, a fix can be taken over with a comparison | the toolkit is no longer shared |
| Splitting long functions that are one sequence of steps or one list (`config.validate`, `pipeline.RunChecks`, `executor.Move`) | It moves lines without making a step easier to find or test; for `Move` the order is the safety argument and should be read in one piece | one gets a second job |
| Several workers | One worker owns journal, index and moves (§5.2, I12); documents arrive a few at a time | — |
| A cgo build of SQLite | `CGO_ENABLED=0`, built on the PC (D28) | a measurement shows SQLite itself, not a query, as the limit |
| A Go program instead of `install.sh` | Reasons in §20.3.2 | the script needs logic that shell cannot test |
| A shared module for the code copied between RestoreSafe, DeskSafe and TidySafe | Decided in D25: copies with an origin note | — |

## 7. Items

```markdown
**RF-n (P1|P2|P3) Short title.** Evidence: what is wrong, with file and function, output or number.
Change: what to do. Spec: the section that changes first, if any.
Acceptance: how to see that it is done.
```

- **P1**: a defect that can harm documents, journal or privacy, or something the other work needs.
- **P2**: real cost: duplication, measurable slowness, missing tests on code that decides about documents.
- **P3**: cleanup worth doing while the code is open anyway.

A dropped item keeps its ID with "Dropped: reason".

## 8. What the rounds taught

- **Compare what the program writes, not only what the tests expect.** For a change to the journal, the tests of the pipeline run with the old and the new code, and every record is compared (round 1: 4,369 records). Records written by older versions must be readable: build the tests of older commits, let them write, and read the result.
- **Fault tests find neighbors.** The tests for RF-10 showed two more ways to lose sight of an unfinished move.
- **Stop between two events, too.** The crash points of round 1 lay inside the move; round 2 found the lost document between the move and the event after it. A journal that fails at one chosen event shows this without a crash build (`noReviewCreated` in the tests of the pipeline).
- **Let each step fail once, not each error.** One test that breaks the n-th step for every n reaches the code that a test per error forgets, and it checks what counts: every document is there once, and the work can go on (round 3, `testutil/faultdb`).
- **Run a new test against the old code.** Only a test that fails there shows that there was a defect.
- **An empty folder of an earlier package** stays in a checkout, because git does not track folders, and fails `TestPackagesOfSpec`. Delete it.
- **The Mac has no source.** A test that reads the repository belongs in `archtest`, which runs on the PC only.
- **A setting that goes needs a step in the installer,** because unknown keys refuse the start. Try it on a copy of the settings in force.

## 9. Closing a round

A round is done when every P1 and P2 item is done or dropped with a reason and the plan's "Done when" holds. Then: the baseline once more as the result; open P3 items under "Carried over"; new checklist points and decisions here; the status "Done" in the plan.
