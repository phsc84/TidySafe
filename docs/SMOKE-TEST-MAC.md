# TidySafe — first test deployment on the Mac (smoke test)

Goal: check that what exists today (journal, LLM layer, CLI `version`, `verify-log`, `llm-check`)
builds and passes its tests on the target Mac, and that a local model server answers.
There is no daemon yet (M0 onward, `docs/IMPLEMENTATION-PLAN.md`), so this test installs
**nothing system-wide**: no users, no LaunchDaemon, no pf, no sshd changes. Everything stays in
the checkout and in Homebrew/Go.

## 1. Prerequisites (admin user)

```sh
xcode-select --install                 # git, make, clang (once)
brew install go gh                      # Go must report 1.27 or later
go version
go install honnef.co/go/tools/cmd/staticcheck@latest
go install golang.org/x/vuln/cmd/govulncheck@latest
export PATH="$PATH:$(go env GOPATH)/bin"   # add to ~/.zprofile to keep it
```

## 2. Clone and check

```sh
gh repo clone phsc84/TidySafe ~/src/tidysafe && cd ~/src/tidysafe
make hooks        # pre-commit privacy guard
make check        # privacy guard, vet, staticcheck, govulncheck, go test -race
```

Expected: `privacy-guard: OK`, no vet/staticcheck findings, `No vulnerabilities found.`, all
packages `ok`.

On Windows the file-based journal tests (lock, fsync, month rollover, torn tail, tamper,
anchors) skip themselves; **the Mac is the first place they really run.** Confirm that none skip:

```sh
go test -v ./internal/journal | grep -c -- '--- SKIP'    # expected: 0
```

Short fuzz run of the JCS encoder (SPEC §23.3):

```sh
go test -run '^$' -fuzz FuzzJCSRoundTrip -fuzztime 60s ./internal/journal
```

## 3. Build and run the CLI

```sh
make build                             # bin/tidysafe, darwin/arm64, CGO_ENABLED=0
bin/tidysafe version                   # tidysafe <git describe> (commit <sha>, go1.27.x)
mkdir -p /tmp/tidysafe-audit
bin/tidysafe verify-log --audit-dir /tmp/tidysafe-audit
# expected: OK: 0 records in 0 files (seq 0…0), 0 anchors checked
```

## 4. Local model server

Ollama (default provider, SPEC §10.2). It must listen on loopback only:

```sh
brew install ollama && brew services start ollama
lsof -nP -iTCP:11434 -sTCP:LISTEN      # must show 127.0.0.1:11434, not *:11434
ollama pull gemma4:12b                 # SPEC §23.8 shortlist; qwen3.5:9b is the challenger
bin/tidysafe llm-check --model gemma4:12b
```

With a capable model the built-in synthetic invoice should give: `category: rechnung`,
`issuer: Musterwerk Energie AG`, `date: 2026-11-03`, `amount: 123.45 CHF`, `attempts: 1` (small models may differ; that is what §23.8 measures).
Note the `digest` and the `duration`; first runs are slower while the model loads.

Optional checks:

```sh
ollama pull qwen3.5:9b && bin/tidysafe llm-check --model qwen3.5:9b
# your own text, e.g. copied from a PDF (keep it OUTSIDE the checkout: never commit real documents)
bin/tidysafe llm-check --model gemma4:12b --file ~/tidysafe-private/sample1.txt
# LM Studio or another OpenAI-compatible server
bin/tidysafe llm-check --provider openai_compat --endpoint http://127.0.0.1:1234 --model <id>
# loopback guard (I11): must be refused with "not loopback"
bin/tidysafe llm-check --endpoint http://10.10.10.10:11434 --model gemma4:12b; echo "exit $?"
```

## 5. Result

The smoke test passes when steps 2–4 give the expected results. Note anything unexpected
(failing or skipped tests, model output, timings) for the M0 work. Then continue with M0 in
`docs/IMPLEMENTATION-PLAN.md`; the full installation (App. J.1) comes with M2–M5.

Not testable yet: PC scripts (`deploy/pc`) need the tunnel and `/api/summary` (M4); the deploy
templates (launchd, pf, sshd) need the daemon.
