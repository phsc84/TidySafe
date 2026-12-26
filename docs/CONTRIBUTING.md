# Contributing to TidySafe

TidySafe is a deliberately limited, fully local document-filing agent (Go): a macOS daemon with an API,
and on the PC a Go app, `tidysafe-pc`, with the native window, the tray icon and the SSH tunnel. The Mac
decides, the PC draws (D36). Read this file before changing anything.

## Sources of truth

- **Specification first.** `SPEC-core.md` (overview, decisions D1–D36, invariants I1–I17) and the other
  `SPEC-*.md` by area; [README.md](README.md) lists them. Section numbers (§) are global across the files.
- Implement what the spec says. If the code needs something the spec does not cover, or
  the spec looks wrong, **stop and propose a spec change** (an item in [PLAN.md](PLAN.md)) before coding.
- The work is in [PLAN.md](PLAN.md): changes (`C-n`) and refactoring (`RF-n`), as [SPEC-docs.md](SPEC-docs.md) describes.
- A refactoring round follows [SPEC-refactoring.md](SPEC-refactoring.md). Quality and maturity are measured as in
  [SPEC-quality.md](SPEC-quality.md) (level 3 is the goal for 1.0); the state is in [quality/REPORT.md](quality/REPORT.md).

## Branches and pull requests

Until 1.0, `main` holds the work. Each item or small group gets a branch and a pull request; it is merged with a
merge commit once the checks below are green. The jobs `static`, `test`, `race`, `fuzz` and `gui` of the shared CI runner run on GitHub for every push to a branch (D17); `check.ps1` runs the same on the PC, except `gui` (`go tool ci gui`, after quitting TidySafe). RestoreSafe works the same way, with `dev` instead of `main` as the target, because its `main` holds the latest release. TidySafe and DeskSafe change to that once both have reached 1.0.

GitHub enforces for `main` what [.github/rulesets/release-branch.json](../.github/rulesets/release-branch.json) says, for the owner too: no direct push, no force push, and a merge only when every CI job of the newest commit is green. To change a rule, edit the file, commit it and run `scripts\apply-rulesets.ps1`; the names of the checks there are the names of the jobs in `ci.yml`. The three programs have the same dot folders, `.github` and `.vscode`, and a change to a shared file is made in all three.

## Non-negotiable rules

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

## Conventions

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

## Commands

Development happens on the Windows PC; the Mac has **no source checkout** (D28). Run the
scripts with `powershell -ExecutionPolicy Bypass -File …`:

```powershell
scripts\check.ps1 -InstallHook          # once after cloning: pre-commit privacy guard
scripts\setup-ssh.ps1 -AdminUser NAME   # once per PC: SSH key, agent, config, host key, login test
scripts\check.ps1 [-Fuzz]               # privacy guard, gofmt, vet, staticcheck, govulncheck, deadcode (windows, darwin), go test
scripts\mac-test.ps1 [-Model NAME]      # cross-compile binary + test binaries, scp to the Mac, run them there
scripts\mac-test.ps1 -Tags integration,faultinject   # integration and fault-injection tests on the Mac
scripts\mac-test.ps1 -Race              # the same tests with the race detector
scripts\quality.ps1 [-NoMutants|-Only PKG] # measures the level of docs/SPEC-quality.md on PC and Mac, writes docs/quality/REPORT.md
scripts\build-dev.ps1                   # sandbox\tidysafe (Mac) and sandbox\tidysafe-pc.exe (PC app)
scripts\build-release.ps1               # builds main: ZIP, checksum and release notes in dist\
scripts\mac-kit.ps1                     # sandbox\tidysafe + installer to ~/tidysafe-install on the Mac (docs/GUIDE-install.md); installs nothing
scripts\mac-test.ps1 -BuildOnly         # build and stage bin\tidysafe-test without connecting
```

RestoreSafe, DeskSafe and TidySafe are built with the same scripts: `build-common.ps1`, `build-dev.ps1`
and `build-release.ps1`. A change is made in all three; what differs is in `build-app.ps1`.

The daemon runs on macOS only (D7); the PC app (`cmd/tidysafe-pc`) runs on Windows and its tests run
in `check.ps1`. On the PC the daemon code compiles and the portable tests run;
file-locking and filesystem tests skip themselves there. They run on the Mac via
`mac-test.ps1`, where no test may skip. A task touching platform code is done only when
`mac-test.ps1` is green. Test code must not depend on files in the package directory (the test
binaries run on the Mac without the source); generate fixtures in `t.TempDir()` or embed them.
The `Makefile` holds the same checks for an optional checkout on a Mac.

## Definition of done for every task

- Code matches the spec section it implements; spec updated first if behavior changed.
- Tests for the new behavior, including the failure paths and the relevant invariant tests.
- `scripts\check.ps1` passes (gofmt, vet, staticcheck, govulncheck, tests, privacy guard), and
  `scripts\mac-test.ps1` passes when the task touches platform code.
- The plan marks the item as done, in the same pull request.
