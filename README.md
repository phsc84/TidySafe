# TidySafe

A deliberately limited, fully local agent that files personal documents (invoices, bank statements,
insurance and tax documents): it classifies files from an inbox with rules first and a local LLM
second, renames and moves them, and records every step in a hash-chained audit journal.
All documents are listed in [docs/README.md](docs/README.md); the specification starts with [docs/SPEC-core.md](docs/SPEC-core.md).

## Status

In use on the target Mac in the mode `supervised`; release 1.0 waits for the last test. What is open and what is done: [docs/PLAN.md](docs/PLAN.md). How good the code is: [docs/quality/REPORT.md](docs/quality/REPORT.md).

## Getting started

Development happens on the Windows PC; the Mac has no source checkout (SPEC D28).

1. Clone, open the folder in VS Code and install the recommended extensions.
2. `powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -InstallHook` (pre-commit privacy guard).
3. PC tools: Go 1.27+ and Git for Windows. `check.ps1` installs the others in fixed versions.
4. The Mac: [`docs/GUIDE-install.md`](docs/GUIDE-install.md) A1–A4 (Remote Login, Homebrew, Ollama), and for development the SSH key with `scripts\setup-ssh.ps1 -AdminUser NAME` (mac-test.ps1 and mac-kit.ps1 use it; users do not need it, C111). Then `scripts\check.ps1` must end with `CHECK OK` and `scripts\mac-test.ps1` with `RESULT: OK` (SPEC §23.6; a skipped test on the Mac counts as a failure).
5. The rules of the project: [docs/CONTRIBUTING.md](docs/CONTRIBUTING.md). What comes next: [docs/PLAN.md](docs/PLAN.md).

## Installing on the Mac

[`docs/GUIDE-install.md`](docs/GUIDE-install.md) describes every step on the Mac: preparation, installation,
updates, backup and removal. Installing and updating are done by the PC app `tidysafe-pc.exe`, which carries
the Mac program (double-click it; then *Update the Mac…* and *Edit settings…* in its tray menu).

## Build and check

Requires Go 1.27 on the PC; `go.mod` names the exact version, and an older Go downloads it by itself. The target is an Apple-silicon Mac: binaries and test binaries are
cross-compiled on the PC and run on the Mac over SSH.

```powershell
scripts\check.ps1 [-Fuzz]                  # privacy guard, gofmt, vet, staticcheck, govulncheck, tests
scripts\mac-test.ps1 [-Model gemma4:12b]   # build for darwin/arm64, copy to the Mac, run tests and CLI checks there
scripts\mac-test.ps1 -BuildOnly            # only build bin\tidysafe-test (binary + test binaries)
```

(Run the scripts with `powershell -ExecutionPolicy Bypass -File …`.) The `Makefile` holds the same
checks for an optional checkout on a Mac.

## Try the LLM on the Mac

Install Ollama on the Mac (`brew install ollama && brew services start ollama`, then
`ollama pull <model>`, see SPEC §23.8). Once TidySafe is installed, its installer runs Ollama as a user
of its own (SPEC App. K) and this step is not needed. Then from the PC:

```powershell
scripts\mac-test.ps1 -Model <model>
```

## Privacy

This repository contains code only. Policy, rules, journals, documents, keys and evaluation sets
are ignored by `.gitignore` and rejected by `scripts/check-private.sh`. The rules repository on the
Mac is a separate local git repository without a remote.

## License

TidySafe is licensed under the GNU General Public License v3.0; see [LICENSE](LICENSE).
The look of the window starts from [DeskSafe](https://github.com/phsc84/DeskSafe) (GPL-3.0); its
controls come from RestoreSafe (GPL-3.0). All third-party code and its licences are listed in
[THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); the ZIP of a release has it and the licence texts in `licenses`.
