# TidySafe — first test deployment, driven from the PC

Goal: check that what exists today (journal, LLM layer, CLI `version`, `verify-log`,
`llm-check`) passes its tests **on the target Mac** and that the local model server answers.
Everything is built and started on the PC; the Mac gets **no source checkout and no Go toolchain**
(SPEC D28). The test copies binaries to `~/tidysafe-test` of the admin user and installs nothing
system-wide: no users, no LaunchDaemon, no pf, no sshd changes (those come with M2–M5, App. J.1).

```
PC: scripts\check.ps1      gofmt, vet, staticcheck, govulncheck, unit tests, fuzz   (Windows)
PC: scripts\mac-test.ps1   cross-compile → scp → ssh: run test binaries + CLI checks (on the Mac)
```

## 1. One-time setup

### 1.1 PC tools

Go 1.27+, Git for Windows, then in the repo:

```powershell
go install honnef.co/go/tools/cmd/staticcheck@latest
go install golang.org/x/vuln/cmd/govulncheck@latest
powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -InstallHook   # pre-commit privacy guard
```

### 1.2 Mac (at the Mac or via Screen Sharing)

1. *System Settings → General → Sharing → Remote Login*: on, *Allow access for*: the admin user
   (later also `tidysafe-tunnel`, §20.2).
2. Note the host key fingerprint: `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`.
3. Ollama (needs Homebrew, https://brew.sh):

   ```sh
   brew install ollama && brew services start ollama
   ollama pull gemma4:12b      # SPEC §23.8 shortlist; qwen3.5:9b is the challenger
   ```

   Ollama listens on `127.0.0.1:11434` by default; do not set `OLLAMA_HOST` to another address.

### 1.3 PC: SSH key for the admin user (SPEC §20.2, App. I)

Admin PowerShell, once:

```powershell
Get-Service ssh-agent | Set-Service -StartupType Automatic
Start-Service ssh-agent
```

Normal PowerShell (replace `ADMIN` with the Mac admin user's short name):

```powershell
New-Item -ItemType Directory -Force $env:USERPROFILE\.ssh | Out-Null
ssh-keygen -t ed25519 -f $env:USERPROFILE\.ssh\tidysafe_admin -C "tidysafe-admin@pc"   # strong passphrase
ssh-add $env:USERPROFILE\.ssh\tidysafe_admin                                           # passphrase once
Copy-Item deploy\pc\ssh_config.example $env:USERPROFILE\.ssh\config                     # or merge it
notepad $env:USERPROFILE\.ssh\config                                                    # set User ADMIN

# First connection by password: compare the fingerprint with 1.2(2) before you type "yes".
scp -o StrictHostKeyChecking=ask $env:USERPROFILE\.ssh\tidysafe_admin.pub ADMIN@10.10.10.10:tidysafe_admin.pub
ssh ADMIN@10.10.10.10 "mkdir -p ~/.ssh && chmod 700 ~/.ssh && cat ~/tidysafe_admin.pub >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && rm ~/tidysafe_admin.pub"

ssh tidysafe-admin "sw_vers -productVersion; uname -m"    # must answer without any prompt
```

## 2. Run the test (every time)

```powershell
powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -Fuzz
powershell -ExecutionPolicy Bypass -File scripts\mac-test.ps1 -Model gemma4:12b
```

`check.ps1` must end with `CHECK OK`. Without a C compiler on the PC it notes that the race
detector did not run; that is expected for now.

`mac-test.ps1` prints a report from the Mac and must end with `RESULT: OK`:

```
== Mac: macOS <version>, arm64, user ADMIN
== Test binaries
  ok    journal: 13 passed, 0 failed, 0 skipped      ← lock, fsync, torn tail, anchors: first real run
  ok    llm: … passed, 0 failed, 0 skipped
  ok    ui: … passed, 0 failed, 0 skipped
== CLI
  ok    tidysafe <version> (commit <sha>, go1.27.x)
  ok    verify-log (empty journal): OK: 0 records in 0 files …
  ok    llm-check refuses a non-loopback endpoint (I11)
== Model server
  ok    Ollama listens on 127.0.0.1:11434
  ok    llm-check --model gemma4:12b
        model: gemma4:12b via ollama (digest …)
        category: rechnung
        issuer: Musterwerk Energie AG
        date: 2026-11-03
        …
RESULT: OK
```

Any skipped test on the Mac counts as a failure: the platform tests exist to run there.
The model output depends on the model; small models may differ (that is what §23.8 measures).
Note the digest and the duration; the first run is slower while the model loads.
Logs stay on the Mac in `~/tidysafe-test/logs`; read them with `ssh tidysafe-admin cat tidysafe-test/logs/journal.log`.

Other options: `-Model qwen3.5:9b` for the challenger, `-BuildOnly` to build and stage without
connecting, `-MacHost` for another SSH host alias.

## 3. Result

The first test deployment passes when both scripts are green. Note anything unexpected (failing
or skipped tests, model output, timings) for M0 (`docs/IMPLEMENTATION-PLAN.md`).

Not testable yet: the PC scripts in `deploy/pc` need the tunnel and `/api/summary` (M4); the
deploy templates (launchd, pf, sshd) need the daemon.
