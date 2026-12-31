# TidySafe

A deliberately limited, fully local agent that files personal documents (invoices, bank statements,
insurance and tax documents): it classifies files from an inbox with rules first and a local LLM
second, renames and moves them, and records every step in a hash-chained audit journal.
All documents are listed in [docs/README.md](docs/README.md); the specification starts with [docs/SPEC-core.md](docs/SPEC-core.md).

## Status

In use on the target Mac in the mode `supervised`; release 1.0 waits for the last test. What is open and what is done: [docs/PLAN.md](docs/PLAN.md). How good the code is: [docs/quality/REPORT.md](docs/quality/REPORT.md).

## Installing on the Mac

[`docs/GUIDE-install.md`](docs/GUIDE-install.md) describes every step on the Mac: preparation, installation,
updates, backup and removal. Installing and updating are done by the PC app `tidysafe-pc.exe`, which carries
the Mac program (double-click it; then *Update the Mac…* and *Edit Mac settings…* in its tray menu).

## Development setup

Requires [Go](https://go.dev/dl/) 1.27 on the PC; `go.mod` names the exact version. Development happens on
the Windows PC; the Mac has no source checkout (SPEC D28).

```powershell
.\scripts\check.ps1 -InstallHook   # once after cloning: the privacy guard before each commit
.\scripts\check.ps1                # static checks and tests on the PC
.\scripts\mac-test.ps1             # builds the tests, copies them to the Mac and runs them there
.\scripts\build-dev.ps1            # builds sandbox\tidysafe and sandbox\tidysafe-pc.exe
```

Setting up the PC and the Mac for development, the builds and the tests:
[docs/GUIDE-development.md](docs/GUIDE-development.md). Branches, commits, pull requests, the rules of the
project and releases: [docs/CONTRIBUTING.md](docs/CONTRIBUTING.md). The CI jobs: [docs/GUIDE-ci.md](docs/GUIDE-ci.md).

## Privacy

This repository contains code only. Policy, rules, journals, documents, keys and evaluation sets
are ignored by `.gitignore` and rejected by `scripts/check-private.sh`. The rules repository on the
Mac is a separate local git repository without a remote.

## License

TidySafe is licensed under the GNU General Public License v3.0; see [LICENSE](LICENSE).
The look of the window starts from [DeskSafe](https://github.com/phsc84/DeskSafe) (GPL-3.0); its
controls come from RestoreSafe (GPL-3.0). All third-party code and its licences are listed in
[THIRD_PARTY_LICENSES](THIRD_PARTY_LICENSES); the ZIP of a release has it and the licence texts in `licenses`.
