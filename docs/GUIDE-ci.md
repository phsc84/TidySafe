# Guide: CI of TidySafe

| | |
|---|---|
| Status | Living |
| Covers | The CI jobs of TidySafe: what each checks, and what is TidySafe's own. The branch and pull request rules around it are in [CONTRIBUTING.md](CONTRIBUTING.md) |
| General part | [GUIDE-ci.md of safekit](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md), with the same sections: how to read a result, run a job on the PC, and fix a failure. RestoreSafe, TidySafe and DeskSafe share it, because they share the CI runner |

## 1. Overview

GitHub runs these jobs on every push to a branch ([.github/workflows/ci.yml](../.github/workflows/ci.yml)). A pull request into `main` can be merged only when all of them are green ([.github/rulesets/release-branch.json](../.github/rulesets/release-branch.json)).

| Job | Checks | On the PC | Section |
|---|---|---|---|
| `static` | the privacy guard, formatting, `go vet`, the build, staticcheck, known vulnerabilities, dead code, the list of third-party code, size of functions and files, for Windows and macOS | `go tool ci static` | 3 |
| `test` | `go test`, every benchmark once | `go tool ci test` | 4 |
| `race` | `go test -race` | `go tool ci race` | 5 |
| `fuzz` | every fuzz target for 30 seconds | `go tool ci fuzz` | 6 |
| `gui` | builds the program for the Mac and `tidysafe-pc.exe`, starts that one and quits it | `go tool ci gui` | 7 |

Before a push: `scripts\check.ps1`, which runs `static`, `test` and `race`, with `-Fuzz` also `fuzz`. Logs are in `sandbox\ci\<job>\`. On GitHub, the artifacts are `coverage` and `fuzz-failures`.

**GitHub has no Mac of ours.** Green jobs don't replace `scripts\mac-test.ps1`: the tests of the daemon's file system, locks and sandbox run only there ([SPEC-test.md](SPEC-test.md) §23.6).

## 2. Fixing a failure: the routine

Find the failing step, reproduce it on the PC, fix the cause and not the check: the [general guide](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md), section 2.

## 3. static: format, vet, build, analysis

- **Privacy guard** ([scripts/check-private.sh](../scripts/check-private.sh)): a file looks like private data. Take it out; if it is already in a commit, tell the owner before you push, because the repository is public. Fictitious values that tests need are in `scripts/privacy-allowlist.txt`.
- **Two systems:** every step runs for `windows/amd64` and `darwin/arm64`. The failing step names the system; a finding for macOS can be reproduced on the PC.
- **The tools** are pinned in the `tool` block of `go.mod`. One package alone: `go tool staticcheck ./internal/<package>`; more about a vulnerability: `go tool govulncheck -show verbose ./...`.
- **staticcheck:** the checks that are turned off, and why, are in [staticcheck.conf](../staticcheck.conf).
- **deadcode** reports a function that no code reaches on any system its file is built for.
- **licences:** a new Go module in the program also gets its line in [THIRD_PARTY_LICENSES](../THIRD_PARTY_LICENSES), and one that is gone loses it. The programs of a release are in `scripts/licences.json`.
- **size:** the limits are in [SPEC-quality.md](SPEC-quality.md) section 3, the exceptions with their reasons in `docs/quality/project.json`.
- **"open internal\pcsetup\kit\…: cannot find the file":** a build ran at the same time in the same folder; it puts files there and takes them away again. Run the check alone.

## 4. test: tests and coverage

- **Coverage floors** are not checked here but on the Mac (`scripts/mac/coverage-floors.txt`, `mac-test.ps1`), because many tests skip themselves on Windows.
- **Benchmarks** are in `api`, `index` and `journal`; CI runs each once.

Test data is made at test time with fictitious values.

## 5. race: race detector

On GitHub the job covers the PC app with its window. The race detector for the daemon runs on the Mac: `scripts\mac-test.ps1 -Race`. Without a gcc, the job is skipped on the PC.

## 6. fuzz: fuzzing

What fuzzing does, and the steps when a target fails: the [general guide](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md), section 6.

The targets are listed in [SPEC-test.md](SPEC-test.md) §23.3: everything that reads bytes from a document, the language model, the network, the socket, the journal or a settings file. One target alone:

```powershell
go test -run '^$' -fuzz '^FuzzSanitize$' -fuzztime 5m ./internal/naming
```

## 7. gui: start check

The job builds as `build-dev.ps1` does and runs [scripts/check-start.ps1](../scripts/check-start.ps1): `tidysafe-pc.exe` opens its window without settings and without a Mac, answers, stays in the tray when the window is closed, and ends with `quit`. It uses a data folder of its own (`TIDYSAFE_PC_DATA`) and installs nothing (C195).

**On the PC,** quit TidySafe first (tray icon, *Quit*). Only one can run at a time, so the check refuses to start while yours is open.

**Finding the cause.** The message names what failed, and above it the log of the program (`app.log`) is printed.

- **"not the window of TidySafe":** the program showed an error message instead of its window.
- **"TidySafe ended with its window":** closing the window must leave the tray icon.
- **"still running 10 s after quit":** something keeps the program from ending; the last lines of `app.log` say how far it got.

## 8. Maintenance

**TidySafe's own settings** are in `scripts/ci/ci.json`. Everything else, also a new job, a new name or a new version of the runner: the [general guide](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md), section 8.
