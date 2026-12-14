# TidySafe — Specification: PC side: SSH tunnel, app window, notifier, installer

Part of the TidySafe specification v0.9 (2026-12-05). Overview, decisions, invariants and the document map: [SPEC.md](SPEC.md). Section and appendix numbers are global across all files.

---

## 20. Remote access from the PC (SSH tunnel)

### 20.1 Model

```
Windows ssh-agent (key with passphrase, added once) ─► ssh.exe -N tidysafe
   └─ LocalForward 127.0.0.1:8484 ─► 10.10.10.10:22 (user tidysafe-tunnel, forward-only) ─► 127.0.0.1:8484 (tidysafe UI)
App window (Chrome/Edge) ─► http://127.0.0.1:8484/since   (Basic auth; the browser may save the password)
Task "TidySafe notify" ─► http://127.0.0.1:8484/api/summary   (bearer token) ─► Windows toast
```

The SSH key authenticates the tunnel; the UI password authenticates the user in the UI, and the API token authenticates the notifier. The tunnel is required for both.

### 20.2 Mac side

The installer does all of this if the PC's key is there (`pc-tunnel.pub`, C59), after TidySafe has started again, so that a problem here does not stop it. It checks with `sshd -T` that the restrictions of App. H apply to the user, and otherwise removes the access again. It adds the user to `com.apple.access_ssh` if Remote Login is limited to selected users. The home folder of the user belongs to root.

1. Create `tidysafe-tunnel` (non-admin, shell `/usr/bin/false`, hidden; not in group `tidysafe`).
2. Enable *System Settings → General → Sharing → Remote Login*, restricted to `tidysafe-tunnel` and the admin user. The admin login is used during development to copy and run test binaries from the PC (D28, §23.6; host `tidysafe-admin` in App. I, key `tidysafe_admin` with a passphrase in the Windows agent; `scripts\setup-ssh.ps1` sets this up, §23.6).
3. Install `/etc/ssh/sshd_config.d/tidysafe.conf` (App. H) and run `sudo sshd -t` to validate it. macOS includes `sshd_config.d/*` by default; verify that `/etc/ssh/sshd_config` contains the `Include` line.
4. Install `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644) with exactly one line per PC key, each starting with the restriction prefix from App. H.
5. The Mac has the fixed IP `10.10.10.10` (D16). Record its host key fingerprint (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) for step 20.3(4). If the IP ever changes, update `HostName` in the PC's SSH config and re-pin the host key.

### 20.3 PC side (one-time)

**One script** (M4.3, C59): `scripts\setup-pc.ps1` does steps 1 to 7 and needs the admin login of `scripts\setup-ssh.ps1`. The first run creates the key, the SSH host and hands the public key to the Mac (`~/tidysafe-install/pc-tunnel.pub`). Then the Mac installer creates the tunnel user with it, switches on `ui.api` and leaves a token in `~/tidysafe-install/api-token` (0600, admin). The second run takes the token over into `token.xml`, deletes it on the Mac, and runs `install-pc.ps1`. The steps by hand:

1. **Key:** `ssh-keygen -t ed25519 -f $env:USERPROFILE\.ssh\tidysafe_tunnel -C "tidysafe-tunnel@pc"`, with a strong passphrase.
2. **Agent** (admin PowerShell, once):

   ```powershell
   Get-Service ssh-agent | Set-Service -StartupType Automatic
   Start-Service ssh-agent
   ```

   Then, as the normal user: `ssh-add $env:USERPROFILE\.ssh\tidysafe_tunnel` (enter the passphrase once). The Windows agent stores the key protected by the user's Windows account and keeps it across reboots. `ssh-add -l` lists it.
3. **SSH config:** copy `ssh_config.example` (App. I) to `$env:USERPROFILE\.ssh\config` (or merge it).
4. **First connection by hand:** `ssh -N tidysafe`. Compare the shown host key fingerprint with 20.2(5) and accept it. `StrictHostKeyChecking yes` protects later connections.
5. **Scripts:** copy `tidysafe-start.ps1`, `tidysafe-notify.ps1` and `install-pc.ps1` (App. I) to `%USERPROFILE%\tidysafe\`.
6. **API token:** on the Mac, run `sudo -u tidysafe tidysafe secrets set api-token` and keep the printed token at hand.
7. **Install** (normal PowerShell, no admin):

   ```powershell
   powershell -ExecutionPolicy Bypass -File "$env:USERPROFILE\tidysafe\install-pc.ps1"
   ```

   It asks for the token and creates everything in §20.7.2. A test toast confirms that notifications are allowed.
8. Double-click the **TidySafe** desktop shortcut, log in once and let the browser save the password. The window runs in its own browser profile (§20.4), so the password is saved there, not in the everyday profile. Optionally install the window as an app (Chrome: menu ⋮ → *Cast, save, and share* → *Install page as app*; Edge: … → *Apps* → *Install this site as an app*) and pin the **shortcut** (not Chrome's app icon) to the taskbar: only the shortcut restores the tunnel.

A `.ps1` file opened by double-click opens in Notepad (Windows default); always use the shortcut.

The Windows built-in OpenSSH (`C:\Windows\System32\OpenSSH\ssh.exe`) MUST be used. Other ssh builds (e.g. Git for Windows) do not use the Windows agent service.

### 20.4 Startup script behavior (App. I)

Run by the desktop shortcut, the Startup shortcut and the `tidysafe:` protocol.

1. If `127.0.0.1:<port>` already accepts connections (tunnel running), skip to step 3.
2. Check that the `ssh-agent` service is running; otherwise show a message box with the fix (`Set-Service ssh-agent -StartupType Automatic; Start-Service ssh-agent`, admin) and exit. Start `ssh.exe -N tidysafe` hidden and wait up to 10 s for the port. On failure, show "TidySafe: Mac not reachable (tunnel could not be opened)" and exit.
3. **Anchor check** (§20.5).
4. Open `http://127.0.0.1:<port>/since` in an app window per D24: `chrome.exe`, else `msedge.exe` (each found via its *App Paths* registry key), with `--app=<url> --window-size=1000,720 --user-data-dir=%USERPROFILE%\tidysafe\Chrome` (or `…\Edge`) `--no-first-run --no-default-browser-check`; else the default browser. The own profile is required: without it a running browser takes the window over and ignores the size. It also keeps the user's extensions away from the TidySafe pages. Same rule as DeskSafe (its AR-2).
5. Set the notifier's `last_seq` to the anchor tail: what the user is about to see is not announced again (§20.7.4).

The tunnel stays up while the PC runs. `ServerAliveInterval` ends a dead tunnel; the shortcut or the toast's *Open* restores it.

### 20.5 External anchor

- The script keeps `%USERPROFILE%\tidysafe\anchors.log` (lines `<ISO time> <seq> <hash>`), outside any git repo.
- At each start it reads the last stored anchor `(s, h)` and requests `GET /anchor?seq=s`.
  - **Warning box** ("journal anchor mismatch — run `tidysafe verify-log` on the Mac") if the returned hash ≠ `h` (record rewritten), or if the current tail `seq < s` (truncation).
  - Then it appends the current tail anchor.
- **Limitation:** a fully compromised daemon could answer consistently. For an independent check, copy `anchors.log` to the Mac and run `tidysafe verify-log --anchors-file anchors.log`, which reads the journal directly.

### 20.6 Security properties

- I15: the tunnel user can only reach `127.0.0.1:8484`. There is no shell, no TTY, no agent/X11 forwarding and no password login. `authorized_keys` and the sshd config are root-owned.
- The UI still requires its password. A stolen key file is useless without the passphrase. A logged-in, compromised PC session could use the agent, but it still faces the UI password and the restricted forward.
- The daemon itself makes no outbound connections (I11). sshd is a system service outside the daemon's egress rules.
- To revoke a PC, delete its line from `authorized_keys`.

### 20.7 Desktop app and notifications on the PC

#### 20.7.1 App window

- The UI serves `/manifest.webmanifest`: `name` "TidySafe", `short_name` "TidySafe", `start_url` "/since", `display` "standalone", `scope` "/", icon `/static/icon.svg` (`sizes: "any"`, `purpose: "any"`), theme colors from the UI palette. Every page links it.
- `http://127.0.0.1` is a secure context, so Chrome and Edge can install the page as an app without TLS. Installing is optional: `--app=` already gives a window without address bar or tabs.
- The app window is the place to check what happened: `/since` (default), Dashboard, History and the per-file timeline (§18.5).

#### 20.7.2 Installer (`install-pc.ps1`, App. I)

Runs once as the normal user (no admin). It creates:

| Item | Where | Purpose |
|---|---|---|
| `config.json` | `%USERPROFILE%\tidysafe\` | `port` (8484), `ssh_host` (`tidysafe`) |
| `token.xml` | same | API token as `SecureString` via `Export-Clixml` (DPAPI, current user only) |
| Desktop shortcut "TidySafe" | Desktop | runs `tidysafe-start.ps1` hidden (`conhost.exe --headless powershell.exe …`) |
| Startup shortcut "TidySafe" | `shell:startup` | same, at logon |
| Protocol `tidysafe:` | `HKCU\Software\Classes\tidysafe` | toast *Open* runs the start script (tunnel first, then the app window) |
| Task "TidySafe notify" | Task Scheduler (current user, interactive, limited) | runs `tidysafe-notify.ps1` every 15 min while logged on; `IgnoreNew`, 2-min time limit |

`-Uninstall` removes all of these and the app window's browser profiles `Chrome` and `Edge` in `%USERPROFILE%\tidysafe\` (they hold the saved UI password; close the TidySafe window first), and keeps `anchors.log`. All items survive reboots; a Windows password **reset** (not a normal change) makes the DPAPI data unreadable, then the installer and `ssh-add` are run again.

#### 20.7.3 `GET /api/summary`

Query `after` (optional, integer ≥ 0). Without `after`, the range is empty and only the tail and attention are returned (used to initialize the notifier). Response:

```json
{
  "v": 1,
  "tail_seq": 1046,
  "after": 1012,
  "mode": "live",
  "halted": false,
  "counts": { "filed_rule": 2, "filed_archive": 3, "filed_llm": 0, "filed_user": 1, "review": 1, "duplicate": 1,
              "ingested": 1, "rules_created": 0, "errors": 0 },
  "attention": [ { "kind": "review_open", "severity": "info", "count": 1, "since": "2026-12-04T13:31:08.000Z" } ]
}
```

- Counts cover notable events (§19.2) with `after < seq ≤ tail_seq`: `filed_*` = `action_result` ok with op `file`/`resolve` by method; `review` = `review_created` (not virtual); `duplicate` = `action_result` ok with op `to_duplicates`; `ingested` = `ingest_result` ok; `errors` = `error` events and failed results. `filed_archive` = like an earlier document of the sender. In `dry_run`, `filed_*` and `review` count the documents whose last decision in the range is `file` or `review`, each once.
- `attention` lists all active items (§19.3); `count` is always present (0 if not applicable).
- `after > tail_seq` → 400. Ranges longer than 100,000 events are capped (`"capped": true`).
- The response contains **no** file names, issuers, categories, paths, amounts or IBANs. It is safe to show on a lock-screen toast.

#### 20.7.4 Notifier (`tidysafe-notify.ps1`, App. I)

Each run:

1. If the tunnel port is closed, exit silently. The notifier never opens the tunnel.
2. Read `token.xml`. Without `notify-state.json`, call `/api/summary` without `after`, store `last_seq = tail_seq` and the active attention kinds, and show nothing else (first run).
3. Otherwise call `/api/summary?after=<last_seq>`:
   - non-zero counts → one summary toast ("TidySafe: 3 filed · 1 to review"; body with filed-by split; in `dry_run` "3 would be filed · 1 would need you" and "Dry run: nothing was moved");
   - each **critical** attention item → a toast with scenario `reminder` (stays on screen) on **every** run while active;
   - each **warning** item that was not active in the previous run → one toast;
   - info items → no toast (visible in the app).
4. Store `last_seq = tail_seq` and the active kinds.
5. HTTP 401 → one toast "token rejected" (until a successful call); other errors are written to `notify.log` (≤ 1 MiB) only.

Toasts use Windows PowerShell 5.1's WinRT API with PowerShell's AppUserModelID (sender shown as "Windows PowerShell"); `launch="tidysafe:open"` with `activationType="protocol"`. The notifier does **not** move the seen cursor; `tidysafe-start.ps1` sets its `last_seq` to the tail when it opens the app window (§20.4 step 5).

#### 20.7.5 Security properties

- The daemon still makes no outbound connections (I11); the PC pulls through the existing tunnel.
- The token grants only `GET /api/summary`, which reveals counts and attention kinds. A stolen token plus the SSH key and passphrase would reveal that, nothing more.
- The token is stored DPAPI-protected for the user's Windows account; the UI password is never stored by the scripts (only by the browser's password manager if the user chooses, in the app window's own profile, §20.4).


---

# Appendices

## Appendix I — PC files

All files go to `%USERPROFILE%\tidysafe\` except the SSH config. The scripts are ASCII-only with CRLF line endings, because Windows PowerShell 5.1 reads files without a BOM as ANSI. Requires Windows 11 (or Windows 10 1809+) with the built-in OpenSSH client and Windows PowerShell 5.1.

### `%USERPROFILE%\.ssh\config` (repo: `deploy/pc/ssh_config.example`)

```sshconfig
Host tidysafe
    HostName 10.10.10.10
    User tidysafe-tunnel
    IdentityFile ~/.ssh/tidysafe_tunnel
    IdentitiesOnly yes
    LocalForward 127.0.0.1:8484 127.0.0.1:8484
    ExitOnForwardFailure yes
    ServerAliveInterval 30
    ServerAliveCountMax 3
    StrictHostKeyChecking yes
    RequestTTY no

# Development only (SPEC D28): admin login used by scripts\mac-test.ps1 to copy and run test
# binaries. Replace ADMIN with the Mac admin user's short name. Separate key, with a passphrase,
# held by the Windows ssh-agent like the tunnel key.
Host tidysafe-admin
    HostName 10.10.10.10
    User ADMIN
    IdentityFile ~/.ssh/tidysafe_admin
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    ServerAliveInterval 30
```

### Scripts (repo: `deploy/pc`)

The files in the repository are the reference; they are not repeated here.

| File | Purpose |
|---|---|
| `tidysafe-start.ps1` | tunnel, anchor check, app window (§20.4, §20.5) |
| `tidysafe-notify.ps1` | notifier (§20.7.4) |
| `install-pc.ps1` | shortcuts, protocol, scheduled task; `-NewToken`, `-Uninstall` (§20.7.2) |
| `../../scripts/setup-pc.ps1` | everything above in two runs, with the Mac installer in between (§20.3) |
