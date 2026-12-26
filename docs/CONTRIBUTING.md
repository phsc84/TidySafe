# Contributing to TidySafe

TidySafe is a deliberately limited, fully local document-filing agent (Go): a macOS daemon with an API,
and on the PC a Go app, `tidysafe-pc`, with the native window, the tray icon and the SSH tunnel. The Mac
decides, the PC draws (D36). Read this file before changing anything. How to set up a machine
and build is in [GUIDE-development.md](GUIDE-development.md).

## Where things are written

- **Specification first.** `SPEC-core.md` (overview, decisions D1–D36, invariants I1–I17) and the other
  `SPEC-*.md` by area; [README.md](README.md) lists them. Section numbers (§) are global across the files.
- Implement what the spec says. If the code needs something the spec does not cover, or
  the spec looks wrong, **stop and propose a spec change** (an item in [PLAN.md](PLAN.md)) before coding.
- The work is in [PLAN.md](PLAN.md): changes (`C-n`) and refactoring (`RF-n`), as [SPEC-docs.md](SPEC-docs.md) describes.
- A refactoring round follows [SPEC-refactoring.md](SPEC-refactoring.md). Quality and maturity are measured as in
  [SPEC-quality.md](SPEC-quality.md) (level 3 is the goal for 1.0); the state is in [quality/REPORT.md](quality/REPORT.md).

## 1. Branches

Until 1.0, `main` holds the work. Each item of the plan, or a small group of them, gets a branch from `main`, comes back with a pull request, and is then deleted. RestoreSafe works the same way, with `dev` instead of `main` as the target, because its `main` holds the latest release. TidySafe and DeskSafe change to that once both have reached 1.0; until then their `dev` is not used.

GitHub enforces for `main` what [.github/rulesets/release-branch.json](../.github/rulesets/release-branch.json) says, for the owner too: no direct push, no force push, and a merge only when every CI job of the newest commit is green. To change a rule, edit the file, commit it and run `scripts\apply-rulesets.ps1`; the names of the checks there are the names of the jobs in `ci.yml`. The three programs have the same dot folders, `.github` and `.vscode`, and a change to a shared file is made in all three.

## 2. Commits

- **One purpose per commit.** A commit that renames something does not also fix a bug.
- **Every commit builds and passes the tests** (`go build ./...`, `go test ./...`).
- **The message says what and why.** The first line is a short summary, at most about 72 characters, and names the item. After a blank line, the body explains why the change was needed and what a reviewer would not see in the diff.
- **Replaced code goes in the same commit.** No commented-out code, no "old" copies.
- **Commits written with an AI assistant** end with its `Co-Authored-By:` line.

## 3. Pull requests

1. Create the branch from the newest `main` (`git fetch`, `git switch -c <branch> origin/main --no-track`) and push it: `git push -u origin <branch>`.
2. Open the pull request: `gh pr create --base main`. While the work goes on, open it as a **draft** (`--draft`), so that it can't be merged by mistake.
3. The description says what it changes and which items it covers. The plan marks the items as done in the same pull request.
4. Merge it once every check is green: `gh pr merge --merge --delete-branch`. Only merge commits are allowed: squashing would fold the small commits into one, and rebasing would rewrite them.

A dependency update from Dependabot is merged the same way. How to update everything at once is in section 7.

## 4. CI (GitHub Actions)

GitHub runs five jobs on every push to a branch (D17), with the runner that RestoreSafe, TidySafe and DeskSafe share ([safekit](https://github.com/phsc84/safekit); settings in `scripts/ci/ci.json`): `static`, `test`, `race`, `fuzz` and `gui`. What each job checks, and how to fix a failure, is in [GUIDE-ci.md](GUIDE-ci.md). GitHub has no Mac: before pushing, run the checks on the PC and, for platform code, on the Mac. The scripts run with `powershell -ExecutionPolicy Bypass -File …`:

```powershell
scripts\check.ps1 [-Fuzz]               # static, test and race of the CI runner, privacy guard included
scripts\mac-test.ps1                    # builds the tests, copies them to the Mac and runs them there
scripts\mac-test.ps1 -Tags integration,faultinject   # integration and fault-injection tests on the Mac
scripts\mac-test.ps1 -Race              # the same tests with the race detector
go tool ci gui                          # builds and starts the PC app; quit your own TidySafe first
scripts\quality.ps1 [-NoMutants|-Only PKG] # measures the level of SPEC-quality on PC and Mac
```

The daemon runs on macOS only (D7); the PC app (`cmd/tidysafe-pc`) runs on Windows and its tests run
in `check.ps1`. On the PC the daemon code compiles and the portable tests run;
file-locking and filesystem tests skip themselves there. They run on the Mac via
`mac-test.ps1`, where no test may skip. A task touching platform code is done only when
`mac-test.ps1` is green. Test code must not depend on files in the package directory (the test
binaries run on the Mac without the source); generate fixtures in `t.TempDir()` or embed them.

### Definition of done for every task

- Code matches the spec section it implements; spec updated first if behavior changed.
- Tests for the new behavior, including the failure paths and the relevant invariant tests.
- `scripts\check.ps1` passes (gofmt, vet, staticcheck, govulncheck, tests, privacy guard), and
  `scripts\mac-test.ps1` passes when the task touches platform code.
- The plan marks the item as done, in the same pull request.

## 5. CHANGELOG.md

`CHANGELOG.md` comes with the first release (1.0). It is written for users: from then on, a change they notice adds an entry under the unreleased version in the same commit, short and in their words. A dependency that is built into the program also gets one, under **Dependencies**, and so does a new Go version. Internal changes (refactoring, tests, CI) get none. At a release, the unreleased section gets its version number and date.

## 6. Rules of the code

### Non-negotiable rules

1. **Invariants (SPEC §2) are never weakened.** Every change that touches moving files, the
   journal, the LLM, the API, the window or the network must keep I1–I17 and their tests (§23.4) green.
2. **No private data in this public repo (I14).** Never add real documents, policies, rules,
   journals, IBANs, e-mail addresses or keys, not even in tests. Fixtures are generated at test
   time with fictitious values (bank code `99999`, allowlisted in `scripts/privacy-allowlist.txt`).
   `make hooks` installs the pre-commit guard; never bypass it.
3. **Dependencies:** only the modules in SPEC §4.5. Adding one means updating that table first.
   No cgo in the release build (`CGO_ENABLED=0`).
4. **Single mover:** only `executor`, `rulesrepo`, `journal` and `ingest` may import
   `internal/fsx/mutate` (§5.1, enforced by `internal/archtest`). Only `extract` and `rulesrepo`
   may use `os/exec` (nothing on the PC side, §5.1). No package except `llm` (and `pcapp` in the PC
   binary) makes HTTP requests; nothing imports `net/smtp`. The PC packages (`pcapp`, `pcsetup`, `pcgui`,
   `cmd/tidysafe-pc`) never import daemon packages and open no port (I17). Both programs share only the
   pure packages `wire`, `version` and `clock`; a change to the API changes `wire` and its example files
   in `internal/wire/testdata` (§18.3).
5. **Log before act:** every move is preceded by a fsynced `action_intent` (I7). A journal or
   index failure halts the daemon.
6. **127.0.0.1 only**, never `localhost`, for the API bind and Host checks (D2, §18.3).
7. **Journal records are JCS-canonical with integers only** (no floats, §15.2). Use
   `journal.Canonicalize`/`EncodeJCS`; never hand-format journal JSON.
8. **Document text is untrusted** (I4, I5): it never reaches paths (except via the sanitizer,
   §11), commands or configuration.

### Conventions

- Go 1.27, module `github.com/phsc84/tidysafe`, packages under `internal/` as in SPEC §4.2.
- English everywhere (code, comments, logs, UI). Comments cite the spec section they implement.
- Errors: wrap with `%w`, sentinel errors for conditions callers branch on.
- Time comes from `internal/clock` (tests use `clock.Fake`), never `time.Now()` in logic.
- Tests: table tests, `t.TempDir()` roots, generated fixtures; fuzz targets per §23.3.
- PowerShell scripts (`scripts\*.ps1`) stay **ASCII-only** (Windows PowerShell 5.1 reads BOM-less
  files as ANSI) and target Windows PowerShell 5.1 (`powershell.exe`), not pwsh 7.
- Look: the theme and the controls are in [safekit](https://github.com/phsc84/safekit), shared with
  RestoreSafe and DeskSafe (§18.4). A change there is a pull request and a new version of safekit, which
  all three programs then use.
- PC app: the parts shared with DeskSafe (data folder, resources, build) follow
  §20.8; a change to one copy is made to the other.
- RestoreSafe, DeskSafe and TidySafe are built with the same scripts: `build-common.ps1`, `build-dev.ps1`
  and `build-release.ps1`. A change is made in all three; what differs is in `build-app.ps1`.

## 7. Releases

A release ships with every dependency up to date: the Go version, the modules, the tools, and the GitHub actions. Look for updates (`go list -m -u all`) at the start of the work on a release and again right before it; one that is left out needs a reason in the plan. An update is a branch and a pull request like any other change:

```powershell
go mod edit -go=1.27.6    # the exact version; CI reads it from go.mod
go get -u ./...           # the modules of the program
go get -u tool            # the tools in go.mod and what they use
go mod tidy
```

TidySafe's exceptions: `modernc.org/libc` must keep exactly the version that `modernc.org/sqlite` asks for (`internal/archtest` checks it), and the versions of staticcheck, govulncheck and deadcode are in `docs/quality/project.json`.

The steps of a release, with version 1.0.0 as the example:

1. With a pull request into `main`: give the unreleased section of CHANGELOG.md its version and date, set the version in `winres/winres.json`, check `THIRD_PARTY_LICENSES`, and write the release notes for users into `release-notes/1.0.0.md`. Before merging, `scripts\check.ps1` and `scripts\mac-test.ps1` pass, the latter also with `-Tags integration,faultinject` and with `-Race`.
2. On `main`, with a clean working tree, run `.\scripts\build-release.ps1` ([GUIDE-development.md](GUIDE-development.md) section 3). Install it first yourself: double-click `sandbox\tidysafe-pc.exe`, update the Mac, and check that both show the version.
3. Tag that commit; the script prints the command: `git tag -a v1.0.0 main -m "Release version 1.0.0"`, `git push origin v1.0.0`.
4. Create the GitHub release as a **draft**: `gh release create v1.0.0 --draft --title "TidySafe 1.0.0" --notes-file release-notes\1.0.0.md dist\TidySafe-1.0.0.zip dist\SHA256SUMS.txt`. Check the links in the draft. Download the ZIP into an empty folder, compare its checksum, and start the program.
5. Publish: `gh release edit v1.0.0 --draft=false`.
6. With a pull request, replace [PLAN.md](PLAN.md) with the plan of the next release ([SPEC-docs.md](SPEC-docs.md) section 3).
