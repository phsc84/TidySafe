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
| CLI: `version`, `verify-log`, `llm-check` | done |
| Dev tooling: PC quality gate (`scripts/check.ps1`), build on the PC and test on the Mac (`scripts/mac-test.ps1`) | done; Mac run pending (`docs/SMOKE-TEST-MAC.md`) |
| UI request guard (`internal/ui/secure.go`) and styles (`internal/ui/static/app.css`, from DeskSafe) | guard done, tested; pages next |
| PC scripts (`deploy/pc`): start (tunnel + app window), notifier (toasts), installer | written, test on Windows |
| Config loader, startup checks, index, executor, pipeline, UI pages, archive match and reconciliation, ingest agent | next: see `docs/IMPLEMENTATION-PLAN.md` |

## Getting started

Development happens on the Windows PC; the Mac has no source checkout (SPEC D28).

1. Clone, open the folder in VS Code and install the recommended extensions.
2. `powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -InstallHook` (pre-commit privacy guard).
3. One-time Mac setup and `scripts\setup-ssh.ps1 -AdminUser <name>` (SSH access from the PC), then the first test on the Mac: [`docs/SMOKE-TEST-MAC.md`](docs/SMOKE-TEST-MAC.md).
4. Continue with `docs/IMPLEMENTATION-PLAN.md` (M0). Working rules for the coding agent: `CLAUDE.md`.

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
`ollama pull <model>`, see SPEC §23.8), then from the PC:

```powershell
scripts\mac-test.ps1 -Model <model>
```

## Privacy

This repository contains code only. Policy, rules, journals, documents, keys and evaluation sets
are ignored by `.gitignore` and rejected by `scripts/check-private.sh`. The rules repository on the
Mac is a separate local git repository without a remote.

## License

TidySafe is licensed under the GNU General Public License v3.0; see [LICENSE](LICENSE).
The UI styles start from [DeskSafe](https://github.com/phsc84/DeskSafe) (GPL-3.0); the
request guard follows DeskSafe's security rules.
