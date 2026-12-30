# Specification: quality and maturity

| | |
|---|---|
| Status | Living |
| Goal | **Level 3**, decided by the user 2026-12-24: a condition for 1.0 of TidySafe and DeskSafe; RestoreSafe, already past 1.0, reaches it with its next rounds. Level 4 in the long run. |
| Current state | [quality/REPORT.md](quality/REPORT.md) |
| Same text in | RestoreSafe, TidySafe, DeskSafe and MountSafe; only this table, the links to SPEC-refactoring and section 7 differ. Where section 7 says something else, it counts. |

## 1. Purpose

Refactoring rounds ([SPEC-refactoring.md](SPEC-refactoring.md)) say how code is improved. This document says how good it has to be, how that is measured, and when to stop.

- **Quality of the code** is measured by tools, at any time.
- **Maturity of the program** shows only over time: in reviews that find nothing serious, and in real use.

There is no overall score, because a good average would hide a weak place. The result is a level, and a level counts only when **every** condition in it, and in the levels below, is met. What was not measured, or was measured on older code, counts as not met.

## 2. Levels

| Level | Name | In short |
|---|---|---|
| 0 | – | A tool reports something, or a test fails |
| 1 | Clean | The tools and tests find nothing, and they run before every merge |
| 2 | Maintainable | Functions and files are small enough to understand, and the tests reach the code |
| 3 | Proven | The tests notice deliberate bugs, each kind of failure has a test, and a full review found nothing serious |
| 4 | Mature | The same again in a second review, and in 90 days of real use |

## 3. Conditions

The numbers are the same for all projects. They are constants in the shared module [safekit](https://github.com/phsc84/safekit) (`internal/measure`), not settings. They may be corrected once, after the first complete measurement; after that they stay, so that reports can be compared.

| Level | Condition | Target |
|---|---|---|
| 1 | `gofmt`, `go vet`, `staticcheck`, `govulncheck`, `deadcode`, tests; for every system the program is built for | 0 findings |
| 1 | These checks run before every merge | yes |
| 2 | Functions with a cyclomatic complexity over 20 | 0 without a reason |
| 2 | Functions over 100 lines; files over 500 lines | 0 without a reason |
| 2 | Test coverage of the program | 75 % |
| 2 | Test coverage of each critical package | 90 % |
| 3 | Deliberate bugs noticed by the tests of the critical packages (section 5) | 80 % |
| 3 | Each operation that changes files has a test for a crash, a full disk, a missing drive and a cancel | all |
| 3 | Serious defects found in the last full review | 0 |
| 4 | Full reviews in a row without a serious defect | 2 |
| 4 | The manual checklist passed | yes |
| 4 | Days of real use without a serious defect | 90 |

What the words mean:

- **Complexity:** 1, and 1 more for each `if`, `for`, `case`, `&&` and `||`. It is about the number of ways through a function. A function in the value of a package variable counts too, under the name of the variable; of several there, the largest.
- **Critical package:** it can lose, overwrite or expose data of the user. The list is in `project.json`.
- **Coverage:** counts only the package's own tests. A profile from another system (`-profile`) must be from the same state of the code, or `check` stops. Code only the tests or tools use is left out of the total.
- **Dead code:** a function that is unreachable on every system its file is built for, tests included.
- **Serious defect:** data is lost or damaged, private data is exposed, or a result is wrong and nobody is told. Whether the defect was ever seen in practice does not matter.
- **Full review:** all critical packages are read with the checklist of SPEC-refactoring. A round about something else does not count.
- **Missing drive:** the drive or folder goes away while the operation runs, or between two of its steps.

**Reasons.** A long list or one sequence of steps can be clearer in one piece. Such a function or file may stay above a limit if `project.json` gives the reason. The exception holds up to the size it names; if the function grows, it is open again. Never split a function only to satisfy the number.

## 4. The tool

`quality` measures, rates and writes the report. It is a program of the shared module [safekit](https://github.com/phsc84/safekit), in the version of `go.mod`, and uses the Go standard library only.

| Command (`go tool quality ...`) | Does | When |
|---|---|---|
| `check` | runs the tools and tests, and writes `results.json` and `REPORT.md` | start and end of a refactoring round, before a release |
| `guard` | fails if a function or file went above a limit, or further above it, since the last `results.json`; takes seconds | before every merge |
| `prepare`, `run`, `merge` | mutation testing (section 5) | when a critical package changed, before a release |
| `report` | writes the report again | after a change of `evidence.json` |

| File in `docs/quality` | Holds | Written by |
|---|---|---|
| `project.json` | systems, tool versions, critical packages, exceptions with their reasons | hand |
| `evidence.json` | full reviews, start of real use, serious defects in use, manual checklist, the test for each failure | hand |
| `results.json` | the last measurement | the tool |
| `REPORT.md` | level, conditions, and what is open | the tool |

In `evidence.json`, a failure without a test is `""`. One that cannot happen is `"n/a: "` with the reason. The tool checks that each test it names exists, but not what the test proves; a review does that. A review without a number of serious defects, a wrong date, or an `n/a` without a reason is an error.

## 5. Deliberate bugs (mutation testing)

### 5.1 Method

Coverage says that a line ran, not that a test would notice if it were wrong. So the tool changes the program in small ways and runs the package's own tests on each change (a *mutant*). A test that fails has noticed it. If the test program does not even start, the package has no result.

The changes: a limit moved by one (`<` for `<=`), a condition turned around, `&&` for `||`, `++` for `--`, a call or an assignment left out, no error returned where there was one.

- All mutants of a package are compiled into one test program and switched on one at a time. No file of the project is changed.
- Up to 150 mutants per package are tried. Which ones depends only on the code of the package and its tests: the same state gives the same choice, and any change gives a new one. Otherwise tests written for the mutants of one choice would raise the number without saying anything about the others. A package counts by its number of mutants. A result of fewer (`-n`) counts as missing.
- Only the files built for the system the mutants run on are changed. Files for another system count only when the mutants run there.
- Each mutant runs only the tests that reach it. One that no test reaches counts as not noticed.
- Each test must pass alone without a mutant, before and after the run, also several at once. Otherwise the package has no result.
- A result belongs to one state of a package. If a Go file in it changes, tests and their `testdata` included, the result is out of date.

Some mutants change nothing that matters, so no test can notice them. That is why the target is 80 % and not 100 %.

### 5.2 Where mutants may run

**Never directly on a PC or Mac with real files.** A mutant of code that deletes, moves or overwrites files may do that to the wrong ones. `run` refuses to start except

- on a GitHub runner, a virtual machine that is thrown away afterwards; or
- on a Mac, in a sandbox in which the system forbids writing outside one folder. `run` tries to write to the home folder first and stops if that works.

Some tests cannot pass inside a sandbox. For them, `sandbox` in `project.json` names a source file that is compiled differently into the test programs with mutants, or a test to leave out, with the reason. The program itself does not change, and a mutant that only a left-out test would notice counts as not noticed.

## 6. Use

1. **Before every merge**, `guard` and the checks of level 1 run.
2. **A round** starts and ends with a complete measurement. Its items come from what the report shows as open for the next level, the critical packages first.
3. **Stop** when the goal is reached. After that, a round starts only when a condition is no longer met, or for a full review before a release.
4. **A serious defect** found in use goes into `evidence.json` with its date. The 90 days start again.
5. **A full review** goes into `evidence.json` with the number of serious defects it found, also when that is 0.

## 7. TidySafe

- **Checks before a merge:** the CI job `static`, which also runs `guard`; `scripts\check.ps1` runs the same on the PC.
- **Two systems:** on the PC, most tests of the daemon skip. A complete measurement therefore runs on the Mac too; the coverage of both is added up, and all mutants run on the Mac:

  ```powershell
  powershell -ExecutionPolicy Bypass -File scripts\quality.ps1              # everything
  powershell -ExecutionPolicy Bypass -File scripts\quality.ps1 -NoMutants   # coverage and checks only
  powershell -ExecutionPolicy Bypass -File scripts\quality.ps1 -Only internal/pipeline   # the mutants of one critical package
  ```

- **The sandbox on the Mac** (`scripts/mac/quality.sh`, `sandbox-exec`): a mutant can write only to `~/tidysafe-quality`, its own temporary folder and the short socket folders of the tests (`/tmp/tsi*`, `/tmp/tsp*`), reach only the Mac itself but neither the daemon nor the model server, and end only processes of the same sandbox. The archive cannot be changed from there. Nothing is installed.
- **The daemon in the sandbox:** it reads documents with tools that each run in a sandbox of their own, and macOS starts none inside another. The test programs with mutants therefore start these tools directly (`internal/extract/testdata/nosandbox.go.txt`); the outer sandbox holds them.
- **Toolkit:** the window toolkit is in safekit, which has its own tests and limits; the numbers here don't count it.
- **Manual checklist:** [GUIDE-test.md](GUIDE-test.md) (§23.9).
- **Exceptions** come from SPEC-refactoring section 6 and from RF-41 (files with one topic).
