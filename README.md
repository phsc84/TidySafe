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
| UI request guard (`internal/ui/secure.go`) and styles (`internal/ui/static/app.css`, from DeskSafe) | guard done, tested; pages next |
| PC scripts (`deploy/pc`): start (tunnel + app window), notifier (toasts), installer | written, test on Windows |
| Config loader, startup checks, index, executor, pipeline, UI pages, archive match and reconciliation, ingest agent | next: see `docs/IMPLEMENTATION-PLAN.md` |

## Getting started

1. Unzip, open the folder in VS Code and install the recommended extensions.
2. `git init -b main && make hooks` (installs the pre-commit privacy guard).
3. `go test ./...` (on Windows the Mac-only tests skip themselves).
4. First commit, then publish: `gh repo create phsc84/TidySafe --public --source . --push`.
5. First test on the Mac: [`docs/SMOKE-TEST-MAC.md`](docs/SMOKE-TEST-MAC.md).
6. Continue with `docs/IMPLEMENTATION-PLAN.md` (M0). Working rules for the coding agent: `CLAUDE.md`.

## Build and check

Requires Go 1.27. The target is an Apple-silicon Mac; the full checks run there.

```sh
make hooks      # once: pre-commit privacy guard
make test       # unit tests
make check      # privacy guard, vet, staticcheck, govulncheck, race tests
make build      # bin/tidysafe (darwin/arm64)
```

## Try the LLM on the Mac

```sh
brew install ollama && brew services start ollama
ollama pull <model>                       # see SPEC §23.8 for candidates
go run ./cmd/tidysafe llm-check --model <model>
go run ./cmd/tidysafe llm-check --provider openai_compat --endpoint http://127.0.0.1:1234 --model <id>   # LM Studio etc.
```

## Privacy

This repository contains code only. Policy, rules, journals, documents, keys and evaluation sets
are ignored by `.gitignore` and rejected by `scripts/check-private.sh`. The rules repository on the
Mac is a separate local git repository without a remote.

## License

TidySafe is licensed under the GNU General Public License v3.0; see [LICENSE](LICENSE).
The UI styles start from [DeskSafe](https://github.com/phsc84/DeskSafe) (GPL-3.0); the
request guard follows DeskSafe's security rules.
