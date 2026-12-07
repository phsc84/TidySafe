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

## 1. One-time setup (all from the PC)

Once per PC (Windows account); TidySafe has a single user, so nobody else needs it. Use the
built-in Windows `ssh` (PowerShell or Windows Terminal), not PuTTY: the scripts use the Windows
ssh-agent, and PuTTY would need its own key format and agent (Pageant).

### 1.1 PC tools

Go 1.27+, Git for Windows, then in the repo:

```powershell
go install honnef.co/go/tools/cmd/staticcheck@latest
go install golang.org/x/vuln/cmd/govulncheck@latest
powershell -ExecutionPolicy Bypass -File scripts\check.ps1 -InstallHook   # pre-commit privacy guard
```

### 1.2 SSH access to the Mac (one command)

Prerequisite: *Remote Login* is on and allows the admin user (macOS default for administrators).
Replace `ADMIN` with the Mac admin user's short name:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\setup-ssh.ps1 -AdminUser ADMIN
```

The script is safe to re-run; each step is skipped when already done. It asks for:

1. a UAC confirmation, only if the Windows ssh-agent service is not yet automatic and running;
2. a new passphrase for the key `~/.ssh/tidysafe_admin` (twice), then once for `ssh-add`; the
   Windows agent keeps the key across reboots, so you never type it again;
3. `yes` when you accept the Mac's host key fingerprint it shows (see below);
4. the Mac password of `ADMIN`, once, to install the public key.

It ends with a login test that must pass without a prompt, and adds the host `tidysafe-admin`
(App. I) to `~/.ssh/config` if it is not there yet.

**Fingerprint.** A real check compares the shown value with the output of
`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` **at the Mac's screen**; checking it over
SSH proves nothing, because it uses the connection being checked. If you skip that, you trust the
first connection. On the home network with the fixed IP (D16) the risk is small, and the key is
pinned from then on, so a later change is detected.

### 1.3 Ollama on the Mac (over SSH)

```powershell
ssh -t tidysafe-admin
```

Then on the Mac (`-t` gives an interactive session, so password prompts work). Run the lines
**one at a time**: the installer's prompts (password, RETURN) would otherwise read the pasted
lines that follow as their input.

```sh
brew --version || /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
grep -q 'brew shellenv' ~/.zprofile 2>/dev/null || echo 'eval "$(/opt/homebrew/bin/brew shellenv zsh)"' >> ~/.zprofile
eval "$(/opt/homebrew/bin/brew shellenv zsh)"
brew install ollama
brew services start ollama
ollama pull gemma4:12b
exit
```

The model is from the SPEC §23.8 shortlist (`qwen3.5:9b` is the challenger). Do not add `#` comments to these lines: interactive zsh passes them on as arguments. The Homebrew installer asks for the Mac password (sudo), may install the Xcode Command Line Tools first, and does not put `brew` on the PATH by itself (the two lines after it do). `brew services start` over SSH
works while the admin user is logged in at the Mac (D20); if it fails, start Ollama once at the
Mac or via Screen Sharing. Ollama listens on `127.0.0.1:11434` by default; do not set
`OLLAMA_HOST` to another address (`mac-test.ps1` checks this).

### When you need the Mac's screen

Only if Remote Login does not allow the admin user (*System Settings → General → Sharing →
Remote Login → Allow access for*), for the strict fingerprint check, or if Ollama does not start
over SSH.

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
