# TidySafe

A deliberately limited, fully local agent that files personal documents (invoices, bank statements,
insurance and tax documents): it classifies files from an inbox with rules first and a local LLM
second, renames and moves them, and records every step in a hash-chained audit journal.
The specification is in [`docs/SPEC.md`](docs/SPEC.md) (overview and document map) and the `docs/SPEC-*.md` files by area.

## Status

| Area | State |
|---|---|
| Audit journal (`internal/journal`): JCS encoding, hash chain, fsync, lock, torn-tail repair, `verify-log` with anchors | done, tested |
| LLM layer (`internal/llm`): provider interface, `ollama` and `openai_compat` backends, classifier, strict output validation | done, tested |
| Config (`internal/config`): strict `policy.yaml` loader, all constraints of §7.1, fingerprint (§8.5) | done, tested |
| Secrets (`internal/secrets`): `secrets.yaml` with one token per PC (SHA-256), `sender.key` | done, tested on the Mac |
| Filesystem (`internal/fsx`, `fsx/mutate`): identity, root confinement, no-replace rename, mkdir, volume and marker checks, S5 probe | done, tested on the Mac |
| Index (`internal/index`): SQLite projection of the journal, catch-up, `reindex`, tail check | done, tested (replay == live on 10k events) |
| Control socket (`internal/control`): NDJSON, peer UID check, client | done, tested on the Mac |
| Daemon (`internal/pipeline`): worker, halted state, kill switch, reload, health, startup checks S1–S13 | done for M0 (no scanning yet), tested on the Mac |
| CLI: `daemon`, `doctor`, `status`, `stop`, `resume`, `reindex`, `verify-log`, `secrets`, `llm-check`, `run`, `retry`, `undo`, `index-archive`, `ingest`, `version`; `eval` | done |
| Architecture rules (`internal/archtest`) | done, tested |
| Test fixtures (`internal/testutil/docgen`): text and scanned PDFs, PNG/JPEG/TIFF/HEIC, adversarial corpus | done, tested on the Mac |
| Dev tooling: PC quality gate (`scripts/check.ps1`), build on the PC and test on the Mac (`scripts/mac-test.ps1`, `scripts/setup-ssh.ps1`) | done, in use |
| API (`internal/api`, `internal/wire`): token per PC, request guard, the data of every page, live result while typing (C137) | done, tested on the Mac |
| Native window (`internal/pcgui`): Dashboard, waiting documents, documents, rules, settings, log; maintenance window with editor, setup and uninstall (C136, C137) | done, tested on the PC with example data |
| Bin: delete a waiting document or move it back to Downloads, restore it for 30 days, empty the bin; its original leaves iCloud (C143, C144) | done, tested on the Mac; the original in the Mac's Trash still to be checked on the target |
| Remove TidySafe from the PC, or from the Mac and the PC, without deleting a document (C146) | done, tested with stand-ins; not yet run on a real Mac |
| PC app `tidysafe-pc` (`cmd/tidysafe-pc`, `internal/pcapp`, `pcsetup`): tray app with its own SSH tunnel, notifications, setup and uninstall; `scripts\build.ps1` | done, checklist passed on your PC (4b.8); findings of 4b.9 done |
| **M0 foundations** | **done (2026-12-08)** |
| **M1 scan, extraction, rules, dry run** (scan, tool runner, extraction incl. OCR and HEIC, rules, dates, decisions, naming, executor, run loop) | **done (2026-12-11)**, acceptance on the Mac |
| Executor live, review actions, archive match, `index-archive`, archive reconciliation (M2.1–2.6) | done, tested on the Mac |
| Ingest agent (`internal/ingest`): iCloud upload folder to inbox, reconciliation after a crash | done, tested on the Mac with a local folder; real iCloud in M2.11 |
| **M2 filing, archive learning, review UI, ingest** | **done (2026-12-14)**, installed on the target in `dry_run` |
| **M3 language model, rules from review** | **done (2026-12-14)** |
| M4 since, summary, eval, model selection (`gemma4:12b`), doctor S14/S15 | done; QR-bill dropped for v1 (C95) |
| **M4b PC app** | **done (2026-12-19)**: checklist passed, findings fixed (4b.9) |
| M5 hardening and go-live | in progress: pf, egress check S16, own certificate, shorter "once per Mac" done (C93–C97); go-live checks (5.4, C100, C101) passed on the target; then M5b, then release 1.0 and `supervised` (5.6) |
| M5b UI usability | coded (C103–C113, PRs #64–#70): Dashboard as the start page, Documents, Log, rules editor (replaced by C132), Settings with the mode steps; the PC app installs and updates the Mac and edits its settings (no shell commands for users); waits for the user's test |
| M5c review of 2026-12-22 | coded (C115–C134): fixes for learned folders, unknown senders, model pin, recovery and dates; tables with adjustable columns, one look; C123–C127: model server as its own user, reading tools in a sandbox, precedents from the archive, measured confidence, self-test on the archive; rules and settings edited the same way (C132); waits for the user's test |
| M6 native interface | coded (C136, C137): windows instead of web pages, console and Notepad; a token per PC instead of the password; no port on the PC; waits for the user's test together with M5b and M5c |

## Getting started

Development happens on the Windows PC; the Mac has no source checkout (SPEC D28).

1. Clone, open the folder in VS Code and install the recommended extensions.
2. `powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -InstallHook` (pre-commit privacy guard).
3. PC tools: Go 1.27+, Git for Windows, `go install honnef.co/go/tools/cmd/staticcheck@latest` and `go install golang.org/x/vuln/cmd/govulncheck@latest`.
4. The Mac: [`docs/INSTALL-MAC.md`](docs/INSTALL-MAC.md) A1–A4 (Remote Login, Homebrew, Ollama), and for development the SSH key with `scripts\setup-ssh.ps1 -AdminUser NAME` (mac-test.ps1 and mac-kit.ps1 use it; users do not need it, C111). Then `scripts\check.ps1` must end with `CHECK OK` and `scripts\mac-test.ps1` with `RESULT: OK` (SPEC §23.6; a skipped test on the Mac counts as a failure).
5. Continue with `docs/IMPLEMENTATION-PLAN.md`. Working rules for the coding agent: `CLAUDE.md`.

## Installing on the Mac

[`docs/INSTALL-MAC.md`](docs/INSTALL-MAC.md) describes every step on the Mac: preparation, installation,
updates, backup and removal. Installing and updating are done by the PC app `tidysafe-pc.exe`, which carries
the Mac program (double-click it; then *Update the Mac…* and *Edit settings…* in its tray menu).

## Build and check

Requires Go 1.27 on the PC. The target is an Apple-silicon Mac: binaries and test binaries are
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
controls come from RestoreSafe (GPL-3.0).
