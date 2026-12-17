# TidySafe — Specification: PC side: the `tidysafe-pc` app

Part of the TidySafe specification; version and changes: [SPEC.md](SPEC.md), [CHANGES.md](CHANGES.md). Overview, decisions, invariants and the document map: [SPEC.md](SPEC.md). Section and appendix numbers are global across all files.

v0.12 replaces the PowerShell scripts of the PC side (`tidysafe-start.ps1`, `tidysafe-notify.ps1`, `install-pc.ps1`, `setup-pc.ps1`), the scheduled task and the use of `ssh.exe` and the Windows ssh-agent **at run time** with one Go program, `tidysafe-pc.exe` (D29–D32, C62–C66, C68). The Mac side (§20.2, App. H, the hand-over through `~/tidysafe-install`) is unchanged. Section numbers are kept, so references from other files stay valid.

---

## 20. Remote access from the PC (SSH tunnel)

### 20.1 Model

```
 Windows PC, normal user                                                  Mac mini 10.10.10.10
 ┌──────────── tidysafe-pc.exe (one process per session, tray icon) ───────────┐
 │ supervisor ── embedded SSH client (key: DPAPI, host key pinned) ────────────┼─ SSH ─► sshd, user tidysafe-tunnel
 │ local port 127.0.0.1:8484 ── each connection → direct-tcpip, or offline page│          (forward only, I15)
 │ poller ── GET /api/summary (token: DPAPI) ── direct-tcpip ──────────────────┼────────► 127.0.0.1:8484 (UI)
 │ anchor check ── GET /anchor ── direct-tcpip                                 │
 │ tray icon (state) + balloons                                                │
 └─────────────────────────────────────────────────────────────────────────────┘
 Chrome/Edge app window, own profile ──► http://127.0.0.1:8484/since   (Basic auth; the browser may save the password)
```

The SSH key authenticates the tunnel, the UI password authenticates the user in the UI, and the API token authenticates the poller. The tunnel is required for all three. The app never stores the UI password and never adds credentials to the browser's requests (§20.6).

**The local port MUST equal the port of `ui.bind`** (default 8484): the request guard accepts only `Host: 127.0.0.1:<ui port>` (§18.3), and the browser sends the local port.

| Component | Job | Section |
|---|---|---|
| Supervisor | opens and keeps the SSH connection, classifies failures, drives the state | §20.4.3, §20.4.4 |
| Local port | bridges each browser connection into the tunnel, or serves the offline page | §20.4.5 |
| Poller | `GET /api/summary`; balloons | §20.7.4 |
| Anchor check | journal anchors | §20.5 |
| Tray | icon per state, menu | §20.7.2 |
| Window opener | Chrome / Edge / default browser, own profile | §20.7.1 |
| Setup | install, pairing, uninstall (same exe) | §20.3 |

### 20.2 Mac side

Unchanged (C59). The installer does all of this if the PC's key is there (`pc-tunnel.pub`, C59), after TidySafe has started again, so that a problem here does not stop it. It checks with `sshd -T` that the restrictions of App. H apply to the user, and otherwise removes the access again. It adds the user to `com.apple.access_ssh` if Remote Login is limited to selected users. The home folder of the user belongs to root.

1. Create `tidysafe-tunnel` (non-admin, shell `/usr/bin/false`, hidden; not in group `tidysafe`).
2. Enable *System Settings → General → Sharing → Remote Login*, restricted to `tidysafe-tunnel` and the admin user. The admin login is used to install and update TidySafe from the PC (`INSTALL-MAC.md` B1, B2), during development to run test binaries (D28, §23.6), and once per PC for the pairing (§20.3).
3. Install `/etc/ssh/sshd_config.d/tidysafe.conf` (App. H) and run `sudo sshd -t` to validate it. macOS includes `sshd_config.d/*` by default; verify that `/etc/ssh/sshd_config` contains the `Include` line.
4. Install `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644) with exactly one line per PC key, each starting with the restriction prefix from App. H. The installer adds the key from `~/tidysafe-install/pc-tunnel.pub`; a key already in the file is not added twice.
5. Create the API token if `ui.api` is not yet set up, or a new one if the PC asks for it (`~/tidysafe-install/pc-wants-token`, which the installer then deletes), and leave it in `~/tidysafe-install/api-token` (0600, admin) for the PC to fetch (§20.3 step 7). A new token replaces the old one (one token, §20.3 *Several PCs*).

The Mac has the fixed IP `10.10.10.10` (D16). Its host key is pinned on the PC by `scripts\setup-ssh.ps1` (fingerprint confirmed by the user); the app takes it from there (§20.3 step 3), so it is compared once per PC, not again.

### 20.3 PC side: setup and what it leaves

**Prerequisite:** the admin login `tidysafe-admin` of `scripts\setup-ssh.ps1` works (it exists anyway, because TidySafe is installed and updated from the PC, `INSTALL-MAC.md` A2, B1, B2). Nothing else: no extra Windows feature, module or service. The Windows OpenSSH client used by setup ships with Windows 10 1809+/11 and is needed by `setup-ssh.ps1` anyway.

**Run:** double-click `tidysafe-pc.exe` from any folder other than the install folder (normally `dist\`), or `tidysafe-pc.exe setup`. The same action **installs, repairs and updates** (I.3). Setup always opens its own console window (never the caller's, §20.4.1), asks only what it cannot decide itself (at most: the old passphrase during the migration, a changed Mac host key, and whether to run the Mac installer) and is idempotent: a second run on a working PC changes nothing and keeps hand edits in `config.json`. `--plan` prints the steps it would take, without doing them. It refuses to run elevated, because DPAPI and the per-user settings belong to the normal user.

Steps, each skipped when already done:

1. **Install or update the program:** a running instance is asked to quit (§20.4.1; after 10 s setup gives up with "close TidySafe in the tray and run setup again"), then setup copies itself to `%LOCALAPPDATA%\Programs\TidySafe\tidysafe-pc.exe`, replacing an older or newer copy.
2. **Configuration:** on the first run, `host` and `ssh_port` from `ssh.exe -G tidysafe-admin`, `ui_port` from the C59 `config.json` if present, else `8484` (App. I.1).
3. **Mac host key:** the `ssh-ed25519` entry for `host` (`[host]:port` if the port is not 22) in `%USERPROFILE%\.ssh\known_hosts`, parsed with `ssh.ParseKnownHosts`; hashed names (`|1|salt|hash`, as `knownhosts.HashHostname` writes them) are matched with each line's salt (HMAC-SHA1); a `@revoked` line for the host stops setup. It is stored in `config.json` in `authorized_keys` format. No such entry → stop: "run `scripts\setup-ssh.ps1` first". The tunnel never trusts an unknown key. An existing `host_key` that differs from `known_hosts` is replaced only after the user confirms (the user re-checked it with `setup-ssh.ps1`, §20.4.3 *Blocked*).
4. **Key:** if `key.dpapi` is missing: on a PC with the C59 scripts, import `%USERPROFILE%\.ssh\tidysafe_tunnel` (setup asks for its passphrase once; Enter skips the import); otherwise, or when skipped, generate a new ed25519 key pair. The private key is stored with DPAPI (§20.6), the public key in `pc-tunnel.pub` (comment `tidysafe-pc@<COMPUTERNAME>`). Importing keeps the line that is already in `authorized_keys`, so the Mac installer need not run again.
5. **Probe:** tunnel login through the embedded client. Then the hand-over (step 6) runs only if the key is not accepted or no token is stored; otherwise setup goes on with step 8.
6. **Hand-over to the Mac** (admin login, `scp.exe`/`ssh.exe`):
   - copy `pc-tunnel.pub` to `~/tidysafe-install/pc-tunnel.pub` (if the key was not accepted) and create `~/tidysafe-install/pc-wants-token` (if no token is stored);
   - ask "Run the installer on the Mac now? It asks for the Mac password. [Y/n]" and, on yes, run `ssh.exe -t tidysafe-admin "sudo bash ~/tidysafe-install/install.sh"` in the console (`INSTALL-MAC.md` B2). The installer adds the key and creates a token because of `pc-wants-token` (§20.2). On no, print that command and stop; the next run continues here.
7. **Token:** if `~/tidysafe-install/api-token` exists on the Mac, read it, check its form (`ts_` and at least 20 characters of `[A-Za-z0-9_-]`), store it with DPAPI in `token.dpapi` and delete it on the Mac. On a PC with the C59 scripts, the token in `%USERPROFILE%\tidysafe\token.xml` (`Export-Clixml`, DPAPI) is taken over instead and no hand-over is needed for it.
8. **Connection test** through the embedded client: tunnel, `GET /anchor`, `GET /api/summary` with the token. "Connection OK (seq N)" or the exact cause and its fix: Mac not reachable; host key differs; key not authorized (installer not run yet); token rejected (`--new-token`); UI port refused (daemon not running, or `ui_port` ≠ `ui.bind`). Setup stops on a failure; nothing after this step runs.
9. **Integration** (`HKCU` only): Run entry, protocol `tidysafe:`, shortcuts, a test balloon.
10. **Migration from the C59 scripts** (only if present; each part is skipped if not found):
    - remove the scheduled task "TidySafe notify", `TidySafe.lnk` in the Startup folder and on the desktop (replaced by step 9);
    - move `anchors.log`, `Chrome\` and `Edge\` from `%USERPROFILE%\tidysafe\` to the data folder (a profile in use → "close the TidySafe window", then retry); then delete the scripts, `config.json`, `token.xml`, `notify-state.json` and the folder if empty;
    - remove the `Host tidysafe` block from `%USERPROFILE%\.ssh\config`, but only if it is exactly the block that `setup-pc.ps1` wrote (otherwise print what to remove by hand);
    - after an import (step 4): `ssh-add.exe -d` for the old key (the Windows agent keeps keys in the registry), then delete `tidysafe_tunnel` and `tidysafe_tunnel.pub`. Without an import, the old key's line stays in `authorized_keys`; setup prints how to remove it (`INSTALL-MAC.md` Part E).
    - An `ssh.exe` forward of the C59 start script may still hold the UI port until the next logon; the app then shows *Error: port taken* and takes the port as soon as it is free (§20.4.3).
11. **Start** the installed app (`open`); it opens the window, where the user logs in once and lets the browser save the password in the window's own profile (§20.7.1).

Only steps 2, 6, 7 and the agent clean-up of step 10 run external programs, and only the Windows OpenSSH client (`%WINDIR%\System32\OpenSSH\ssh.exe`, `scp.exe`, `ssh-add.exe`) with a fixed argv, `-o BatchMode=yes` except the installer run; plus `schtasks.exe /Delete` for the old task. The running app uses neither OpenSSH nor the ssh-agent (D30).

**Options:**
- `--new-token`: delete `token.dpapi`, then steps 5–8; the installer creates a new token, which replaces the old one on the Mac.
- `--new-key`: generate a new key, then steps 5–8. The old line stays in `authorized_keys` until it is removed on the Mac (`INSTALL-MAC.md` Part E).
- `--plan`: see above.

**Several PCs:** each PC has its own key (one line each in `authorized_keys`). The Mac keeps **one** API token: setting up notifications on a second PC replaces it, and the first PC then shows *Error: token rejected*. Notifications are therefore for one PC; the window works on every paired PC.

**What is on the PC afterwards**

| Item | Where | Purpose |
|---|---|---|
| `tidysafe-pc.exe` | `%LOCALAPPDATA%\Programs\TidySafe\` | the app; also setup and uninstall |
| `config.json` | `%LOCALAPPDATA%\TidySafe\` | address, ports, pinned host key, settings (App. I.1); no secrets |
| `key.dpapi`, `pc-tunnel.pub` | same | tunnel key (private part with DPAPI) |
| `token.dpapi` | same | API token, DPAPI |
| `state.json` | same | poller state (App. I.2) |
| `anchors.log` | same | journal anchors (§20.5); never deleted by the app |
| `app.log` | same | log, 1 MiB × 2, no secrets, no document data |
| `Chrome\`, `Edge\` | same | own browser profiles of the app window (§20.7.1) |
| Run entry | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\TidySafe` | `"<exe>" run --logon` |
| Protocol `tidysafe:` | `HKCU\Software\Classes\tidysafe` | command `"<exe>" open`, **without `%1`**: whatever URL a web page or program passes, the only effect is *Open* (DeskSafe's launcher card) |
| Shortcuts "TidySafe" | Desktop, Start menu | `"<exe>" open` |

No service, no scheduled task, no script, no entry in *Settings → Apps*.

**Uninstall:** `tidysafe-pc.exe uninstall` stops the app and removes the Run entry, the protocol, the shortcuts and the program. A running program cannot delete its own file, so when started from the install folder it moves its file to `%TEMP%` and removes the folder. `--remove-data` also deletes key, token, configuration, state, `app.log` and the browser profiles (they hold the saved UI password; a profile in use → "close the TidySafe window"); `anchors.log` and the data folder holding it are always kept. On the Mac, remove the PC's line from `authorized_keys` (`INSTALL-MAC.md` Part E).

### 20.4 Lifecycle and tunnel

#### 20.4.1 Process

- One instance per Windows session (mutex `Local\TidySafePC`), with a hidden message window. `tidysafe-pc.exe open` and `quit` post a registered message to a running instance; `open` starts one (`run`) if none runs.
- GUI subsystem (`-H=windowsgui`): no console window. An error before the tray icon exists (the message window or the icon cannot be created) shows in a native message box titled "TidySafe" and ends the program, as DeskSafe's start errors do (its AR-6); every later error is a tray state (§20.4.4). `setup` and `uninstall` always allocate their own console (`AllocConsole`) and wait for Enter before it closes: a GUI program started from `cmd` does not make it wait, so attaching to the caller's console would mix both programs' input. The child `ssh.exe` of setup gets that console's `CONIN$`/`CONOUT$` handles, so `sudo` can read the password. `status`, `diag` and `version` only write: they attach to the caller's console (`AttachConsole(ATTACH_PARENT_PROCESS)`) or, if there is none, allocate one.
- **What a start without a command does** (I.3): not set up, or started from outside the install folder → `setup` (install, repair, update); otherwise → `open`.
- Closing the browser window does not stop the app. *Quit* in the tray menu stops it until the next logon or `open`.

#### 20.4.2 Start (`run`)

1. Read `config.json`; decrypt `key.dpapi` and `token.dpapi`. Failure (Windows password reset, copied profile) → state *Error: run setup again*, no network activity.
2. Tray icon (*Connecting*), local port, supervisor.
3. After the first connect: anchor check (§20.5), first poll (§20.7.4).
4. With `--logon` and `open_at_logon` (default on, G6): the *Open* action at once. If the network is not ready yet, the window shows the offline page and recovers by itself (§20.4.5).

#### 20.4.3 The tunnel

- **Client:** `golang.org/x/crypto/ssh`; user `tidysafe-tunnel`; public-key authentication only, with the DPAPI key; `HostKeyCallback` = the pinned key (`ssh.FixedHostKey`), `HostKeyAlgorithms` `ssh-ed25519`; connect timeout 10 s. **No session channel is ever opened**: the only channel is `direct-tcpip` to `127.0.0.1:<ui port>`, the one thing the tunnel user may do (I15).
- **Local port:** the app listens on `127.0.0.1:<ui port>` (never `localhost`) for its whole life. Each accepted connection: tunnel up → `direct-tcpip` and copy both ways; otherwise, or if the `direct-tcpip` open is refused (daemon down) → offline page (§20.4.5). At most 32 connections at once; further ones wait for a free slot. The bytes are copied, never parsed or logged. DeskSafe's random port comes from the Windows dynamic range (49152–65535), so it cannot take `8484`; a `ui_port` in that range could collide with it or with any other program, so `setup` refuses one (App. I.1).
- **Poller and anchor check** dial `direct-tcpip` themselves (not through the local port), so they work even if the port is taken; requests carry `Host: 127.0.0.1:<ui port>`. A new HTTP transport per SSH connection.
- **Keepalive:** global request `keepalive@openssh.com` (want-reply) every 30 s, reply within 10 s; any reply counts, including a failure reply (OpenSSH answers unknown requests that way; `SendRequest` then returns `false, nil`). 3 misses in a row → the connection is dead and closed. Any transport error ends it at once. TCP keepalive on. The Mac side ends dead sessions with `ClientAliveInterval` (App. H).
- **Reconnect:** at once, then after 1, 2, 4, 8, 16, 30, 60 s (cap 60 s, ±20 % jitter). Reset after a connection that lasted ≥ 30 s, on *Reconnect now*, on resume and on a network address change.
- **Sleep:** on resume (`WM_POWERBROADCAST`/`PBT_APMRESUMEAUTOMATIC`) the connection is rebuilt and a 2-minute grace period starts before *Offline* is shown.

| Cause | Detected by | Behavior |
|---|---|---|
| Mac off, asleep, unreachable | dial timeout, refused, no route | *Offline*; backoff |
| Host key differs | host key callback | *Blocked*, **no retry**; one balloon; only `setup` clears it after the key was checked with `setup-ssh.ps1` |
| Key not authorized | authentication failure | *Error*; retry every 5 min; one balloon |
| Daemon down | `direct-tcpip` refused, or 3 failed polls in a row | tunnel stays up; *Daemon down* |
| Token rejected | HTTP 401 | *Error*; one balloon until a poll succeeds |
| Local port taken | `listen` fails (another program, a C59 `ssh.exe` forward, or the app in another Windows session) | *Error* names the port; tunnel and poller keep working; retry every 30 s |

#### 20.4.4 States

| State | Icon | Meaning | Balloon |
|---|---|---|---|
| Connected | normal | tunnel up, last poll ok, no warning or critical item | – |
| Attention | amber dot | ≥ 1 `warning` item (§19.3) | once when an item appears |
| Critical | red dot | ≥ 1 `critical` item, or an anchor mismatch | when it appears, then every 60 min while active |
| Connecting | grey | starting, or reconnecting within 2 min | – |
| Offline | grey, cross | no tunnel for > 2 min | once after 10 min ("Mac not reachable since HH:MM"); "Connection restored" afterwards, only if the first was shown |
| Daemon down | red, cross | tunnel up, daemon does not answer | once after 10 min |
| Blocked / Error | red, ! | host key, key, token, unreadable data, port taken | once per cause; tooltip names the fix |

Priority: Blocked/Error, Offline/Daemon down, Critical, Attention, Connected. **A dead tunnel is always visible**: the icon changes within about 2 minutes and a balloon follows after 10 (this was silent with the C59 notifier).

#### 20.4.5 Offline page

While the tunnel is down or the daemon does not accept the connection, the local port answers every request with `503` and a static page: "TidySafe — connecting to the Mac…" (or "TidySafe is not running on the Mac"), the state, since when and the cause. The page is the same for every path and contains no request data. `GET`: with `<meta http-equiv="refresh" content="5">`, so the open window recovers by itself. Other methods: the page says "Not sent: the Mac was not reachable. Go back and send it again" and has no refresh, so a review decision is never resubmitted unseen (the form's `version` and CSRF token stay valid, §18.3). No scripts, styles or external resources (`Content-Security-Policy: default-src 'none'`), `Cache-Control: no-store`. Request headers and bodies are discarded, never logged.

#### 20.4.6 *Open*

Tray click, menu, shortcut, `open`, protocol, balloon click:

1. If the tunnel is up: anchor check (§20.5).
2. Open `http://127.0.0.1:<ui port>/since` in the app window (§20.7.1).
3. If the anchor check succeeded: poller `last_seq` = tail (what the user is about to see is not announced again, §20.7.4).

The app does not track the window: *Open* while a window is open opens another one (as before).

### 20.5 External anchor

- The app keeps `%LOCALAPPDATA%\TidySafe\anchors.log` (lines `<ISO time> <seq> <hash>`), outside any git repo.
- After the first connect of a run and at every *Open*, it reads the last line of `anchors.log` `(s, h)` and requests `GET /anchor` (the tail, `{"seq","hash","ts"}`) and, if `s ≤ tail`, `GET /anchor?seq=s`.
  - **Mismatch** if the hash for `s` ≠ `h` (record rewritten) or `tail < s` (truncation; `/anchor?seq=s` answers 404): message box "journal anchor mismatch at seq s — run `tidysafe verify-log` on the Mac", state *Critical*, `app.log`. Restoring the Mac from a backup causes this too (`INSTALL-MAC.md` Part D).
  - Then it appends the tail anchor, so each mismatch is reported once; *Critical* ends at the next check without a mismatch.
  - A network error, 429 (the daemon allows 10 anchor requests per minute) or 503 is **no** mismatch: the check is skipped and nothing is appended. An empty or missing `anchors.log` only gets the tail appended.
  - Line format, unchanged from C59 (`verify-log --anchors-file` reads it): `<RFC 3339 time> <seq> <hash>`; unreadable lines are skipped and logged.
- **Limitation:** a fully compromised daemon could answer consistently. For an independent check, copy `anchors.log` to the Mac and run `tidysafe verify-log --anchors-file anchors.log`, which reads the journal directly.

### 20.6 Security properties

- **I15 unchanged:** the tunnel user can only forward to `127.0.0.1:<ui port>`; no shell, TTY, agent or X11 forwarding, no password login; `authorized_keys` and the sshd config are root-owned. The app opens no session channel, so `ForceCommand` is never reached.
- **Key at rest (D30):** the ed25519 private key exists only as a DPAPI blob (`CryptProtectData`, user scope, `CRYPTPROTECT_UI_FORBIDDEN`, a fixed app-specific entropy constant that never changes, or existing blobs become unreadable); it is never written in clear text and held in memory only while the app runs. A copy of `key.dpapi` is useless on another PC or Windows account. Compared with C59 (passphrase key in the Windows agent) the independent passphrase is replaced by the Windows logon. A logged-in, compromised session could use the key either way (the agent signs for any process of the user); it still faces the UI password, the restricted forward and revocation.
- **Host key** pinned; a mismatch is a hard stop without retry.
- **UI password** never stored by the app. Any process of the PC session can reach the local port, as it could reach the C59 forward; the UI password is the second factor, so the app MUST NOT inject it.
- **Network peers of the app (I17):** the paired Mac's SSH port, and through the tunnel only `127.0.0.1:<ui port>`. No update check, no telemetry. The daemon still makes no outbound connections (I11).
- **Binary:** per user in `%LOCALAPPDATA%`, unsigned; a program running as the same user could replace it, as it could the scripts before.
- **Revocation:** remove the PC's line from `authorized_keys` on the Mac.

### 20.7 App window and notifications

#### 20.7.1 App window

- Browser rule (D24): `chrome.exe`, else `msedge.exe` (each via its *App Paths* key, `HKLM` then `HKCU`), started with `--app=<url> --window-size=1000,720 --user-data-dir=%LOCALAPPDATA%\TidySafe\Chrome` (or `…\Edge`) `--no-first-run --no-default-browser-check`; else the default browser with the URL only. The own profile is required: without it a running browser takes the window over and ignores the size, and the user's extensions would see the TidySafe pages. Same rule as DeskSafe (its AR-2); the code is a copy of DeskSafe's `internal/launch` (§20.8) without the window place (DeskSafe AR-7, §18.7). The browser is started and reaped, never waited for: a running browser may take the window over and the started process exits at once.
- The UI serves `/manifest.webmanifest`: `name` "TidySafe", `short_name` "TidySafe", `start_url` "/since", `display` "standalone", `scope` "/", icon `/static/icon.svg` (`sizes: "any"`, `purpose: "any"`), theme colors from the UI palette. Every page links it. Installing the page as an app is optional and not needed.
- The app window is the place to check what happened: `/since` (default), Dashboard, History and the per-file timeline (§18.5).

#### 20.7.2 Tray icon and menu

- Click: *Open*. Right click: **Open TidySafe** (default) · status line (disabled; e.g. "Connected · seq 1046", "Offline since 09:12 — retrying") · *Reconnect now* · *Open window at logon* ✓ · *Show notifications* ✓ · *Open log* (`app.log` in the default program for text files) · *About* (PC and Mac version, the Mac's from the last poll) · *Quit*.
- Tooltip: state and counts, e.g. "TidySafe — connected · 2 to review" (≤ 127 characters).
- Win32 through `golang.org/x/sys/windows` only (`Shell_NotifyIconW` version 4, popup menu, icon re-added on `TaskbarCreated`); no tray module (D8). Icons are embedded (App. I.4).

#### 20.7.3 `GET /api/summary`

Query `after` (optional, integer ≥ 0). Without `after`, the range is empty and only the tail and attention are returned (used to initialize the poller). Response:

```json
{
  "v": 1,
  "tail_seq": 1046,
  "after": 1012,
  "mode": "live",
  "halted": false,
  "version": "v0.12.0",
  "counts": { "filed_rule": 2, "filed_archive": 3, "filed_llm": 0, "filed_user": 1, "review": 1, "duplicate": 1,
              "ingested": 1, "rules_created": 0, "errors": 0 },
  "attention": [ { "kind": "review_open", "severity": "info", "count": 1, "since": "2026-12-04T13:31:08.000Z" } ]
}
```

- Counts cover notable events (§19.2) with `after < seq ≤ tail_seq`: `filed_*` = `action_result` ok with op `file`/`resolve` by method; `review` = `review_created` (not virtual); `duplicate` = `action_result` ok with op `to_duplicates`; `ingested` = `ingest_result` ok; `errors` = `error` events and failed results. `filed_archive` = like an earlier document of the sender. In `dry_run`, `filed_*` and `review` count the documents whose last decision in the range is `file` or `review`, each once.
- `attention` lists all active items (§19.3); `count` is always present (0 if not applicable).
- `version` is the daemon's version (`tidysafe version`), shown in the tray's *About* (§20.7.2).
- `after > tail_seq` → 400. Ranges longer than 100,000 events are capped (`"capped": true`).
- The response contains **no** file names, issuers, categories, paths, amounts or IBANs. It is safe to show on a lock screen.

#### 20.7.4 Poller and balloons

- `GET /api/summary?after=<last_seq>` every `poll_interval_seconds` (default 120, minimum 90, so that the extra polls after reconnects and *Open* stay below the default rate limit), and at once after each (re)connect and each *Open*. 30 requests per hour stay below `ui.api.rate_limit_per_hour` (default 60); HTTP 429 → pause 10 min, state unchanged.
- **First run** (no `state.json`): one call without `after`; store `last_seq = tail_seq` and the active kinds; show nothing.
- **Summary balloon:** non-zero counts → "TidySafe: 3 filed · 1 to review", body with the split by rule, archive, model and user; in `dry_run` "3 would be filed · 1 would need you" and "Dry run: nothing was moved". At most one per `notify_min_interval_seconds` (default 600); counts accumulate until shown.
- **Attention:** `critical` → when it appears and every 60 min while active; `warning` not active at the previous poll → once; `info` → none.
- Connection balloons: §20.4.4. HTTP 401: one balloon, then *Error*. Other errors: `app.log`, and they feed *Daemon down*.
- Balloons (`NIF_INFO`) carry counts and kinds only (title ≤ 63, text ≤ 255 characters), respect quiet hours (`NIIF_RESPECT_QUIET_TIME`) and appear in the Windows notification center under the app's name. A click is *Open*. *Show notifications* off: no balloons, states stay.
- The poller never moves the seen cursor (§19); only *Open* sets its `last_seq` (§20.4.6).

#### 20.7.5 Token

- The daemon still makes no outbound connections (I11); the PC pulls through the tunnel.
- The token grants only `GET /api/summary` (counts and attention kinds). A stolen token plus the key reveals that, nothing more.
- Stored with DPAPI; it crosses the network once, over the admin login, and is deleted on the Mac after the hand-over (§20.3 step 7). Never logged.

### 20.8 Shared with DeskSafe

`tidysafe-pc.exe` and DeskSafe are both Windows programs that open a browser app window for a page on `127.0.0.1`. The parts they have in common are built the same way, so a fix found in one applies to the other (D25). Code is copied with an origin note in the file header, not shared as a module; a change to the DeskSafe original is made to the copy too, and a fix found in the copy goes back to DeskSafe (DeskSafe's SPEC-webui AR-2 and decision 13 say the same).

| Part | Both programs | DeskSafe | TidySafe |
|---|---|---|---|
| Browser app window | Chrome, else Edge (App Paths, `HKLM` then `HKCU`), else the default browser (`ShellExecuteW`); `--app=<url> --user-data-dir=<data>\Chrome` (or `\Edge`) `--no-first-run --no-default-browser-check`; 1000 × 720 | AR-2, `internal/launch` | §20.7.1, copy in `pcapp/win` |
| Address | `http://127.0.0.1:<port>`, never `localhost`; listener on `127.0.0.1` only | SEC-1 | D2, §20.4.3 |
| Data folder | `%LOCALAPPDATA%\<Name>` (local, not roaming); JSON files written atomically (temp file in the same folder, then rename); the browser profiles beside them | AR-7, `settings.json` | App. I, `config.json`, `state.json` |
| Process | GUI subsystem (`-H=windowsgui`), no console; start errors in a native message box | AR-6 | §20.4.1 |
| Windows resources | `go-winres` from a `winres.json` with icon, manifest and version information; the `.syso` is committed, so a build needs no tool | `winres/`, README *Build* | App. I.4 |
| Manifest | `asInvoker`, Windows 10 minimum, per-monitor DPI awareness v2, Common Controls 6, long paths | `winres/winres.json` | App. I.4 |
| Windows APIs | `golang.org/x/sys/windows` (and `…/registry`) only; no cgo, no DLL beside the exe | section 7 | App. I.5, §4.5 |
| Build | `go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=…"`, version from `git describe --tags --always --dirty` | `build.ps1` | §4.4 |
| Platform | Windows 10/11, amd64 only (no arm64 build) | `build.ps1` | D7, App. I (TidySafe needs 1809+ for its OpenSSH client) |
| Go version, licence | Go 1.27, GPL-3.0 | | D25 |

Deliberately different (besides the UI differences of §18.7):

| Topic | DeskSafe | `tidysafe-pc` | Why |
|---|---|---|---|
| Instances | several, each with its own port | one per Windows session (§20.4.1) | the local port is fixed |
| Lifecycle | ends with its window | resident in the tray from logon | it watches the Mac while no window is open |
| Window place | remembered (AR-7) | always 1000 × 720 | the page comes from the Mac and cannot report its place to the app (§18.7) |
| Settings file | an implausible value means the default; never stops the start | unknown keys or values out of range → *Error* naming the key (App. I.1) | `config.json` holds the pinned host key; a silent default could hide a mistake |

---

# Appendices

## Appendix I — PC files

The program is built on the PC (D28): `scripts\build.ps1` writes `dist\tidysafe-pc.exe` (windows/amd64, `-H=windowsgui`) next to `dist\tidysafe` (darwin/arm64, §4.4). Requires Windows 11 (or Windows 10 1809+), amd64. The admin login of `scripts\setup-ssh.ps1` (OpenSSH client and agent) is needed for setup only.

### I.1 `config.json`

Written by `setup` on the first run; later runs add missing keys and update only `host_key` (§20.3 step 3), so hand edits stay. `show_notifications` and `open_at_logon` also change through the tray menu. The app reads the file at start; after a hand edit, *Quit* and start it again. Unknown keys or values out of range → *Error* naming the key. `config.json` and `state.json` are written atomically (temp file in the same folder, then rename), as DeskSafe's `settings.json` (§20.8).

| Key | Default | Meaning |
|---|---|---|
| `v` | `1` | schema version |
| `host`, `ssh_port` | from the admin host (`ssh -G tidysafe-admin`) | Mac address (D16) |
| `ui_port` | `8484` | MUST equal the port of `ui.bind`; 1024–49151, outside the Windows dynamic range (§20.4.3) |
| `host_key` | from `known_hosts` | pinned Mac host key |
| `admin_host` | `tidysafe-admin` | SSH host used by `setup` |
| `poll_interval_seconds` | `120` | 90–3600 |
| `notify_min_interval_seconds` | `600` | summary balloons |
| `offline_notify_after_seconds` | `600` | §20.4.4 |
| `show_notifications` | `true` | |
| `open_at_logon` | `true` | G6 |

`TIDYSAFE_PC_DATA` overrides `%LOCALAPPDATA%\TidySafe` for tests only; the mutex, the port, the Run entry and the protocol stay the same, so it is no way to run a second instance.

### I.2 `state.json`

`{"last_seq": 1046, "attention": ["review_open"], "last_summary_balloon": "<time>", "last_critical_balloon": {"<kind>": "<time>"}, "auth_warned": false}`. Rebuildable; without it the next poll is a first run.

### I.3 Commands

| Command | Effect |
|---|---|
| (none) | not set up, or started from outside the install folder → `setup`; otherwise `open` (§20.4.1). So double-clicking a new `dist\tidysafe-pc.exe` updates the installed app |
| `setup [--new-token] [--new-key] [--plan]` | §20.3 |
| `run [--logon]` | the resident app (Run entry) |
| `open`, `quit` | §20.4.1 |
| `status` | what is installed and whether it runs, the configuration with the host key's fingerprint, whether key and token can be read, the poller's `last_seq` and active kinds, and the last lines of `app.log` (the running app's states); no secrets |
| `diag` | the checks of the connection test (§20.3 step 8) with the exact cause, over its own SSH connection; works while the app runs |
| `test-notify` | one balloon |
| `uninstall [--remove-data]` | §20.3 |
| `version` | version, commit, Go version |

### I.4 Resources

Embedded icons per state (`connected`, `attention`, `critical`, `connecting`, `offline`, `daemondown`, `error`) and the application icon `app.ico`, as `.ico` files with PNG images in `deploy/pc/icons/` (package `icons`, `go:embed`). They are drawn by `go run deploy/pc/icons/gen.go` from the shapes of the UI icon (§20.7.1) with a state mark, so the repository holds no PNG file (§4.3); the generator runs by hand when the design changes. Application icon (`../icons/app.ico`), manifest and version information come from `deploy/pc/winres/winres.json`, in the same form as DeskSafe's `winres/winres.json` (§20.8): manifest `asInvoker`, `minimum-os` `win10`, `dpi-awareness` `per monitor v2`, `use-common-controls-v6`, `long-path-aware`; version information with `FileDescription` "TidySafe", `ProductName` "TidySafe" and `OriginalFilename` "tidysafe-pc.exe" (Windows shows `FileDescription` as the sender of balloons in the notification center). The resource file `cmd/tidysafe-pc/rsrc_windows_amd64.syso` is generated with the same command as in DeskSafe, `go run github.com/tc-hib/go-winres@latest make --in deploy/pc/winres/winres.json --out cmd/tidysafe-pc/rsrc --arch amd64`, only when `winres.json` or the icon changes (and its version at each release), and committed. `go-winres` is a build tool run by hand: it is not in `go.mod`, not in the binary and not a module of §4.5, and `scripts\build.ps1` does not need it.

### I.5 Windows APIs (verify on Windows 11)

DPAPI `CryptProtectData`/`CryptUnprotectData`; `Shell_NotifyIconW` (icon identified by window handle and `uID`, **not** by `NIF_GUID`, which binds the icon to the program path), `CreateWindowExW`, `TrackPopupMenu`, `RegisterWindowMessageW("TaskbarCreated")`; `WM_POWERBROADCAST`; `NotifyAddrChange`; `ShellExecuteW`; `IShellLinkW` (shortcuts, COM); `CreateMutexW`; `AttachConsole`/`AllocConsole`; `GetTokenInformation(TokenElevation)` (refuse elevated setup); registry `HKCU` only. Not through Windows: the host key comes from `known_hosts` with `ssh.ParseKnownHosts`, `knownhosts.Normalize` and an HMAC-SHA1 check of hashed names; the old key is read with `ssh.ParseRawPrivateKeyWithPassphrase`. All through `golang.org/x/sys/windows`, no cgo.

### I.6 `%USERPROFILE%\.ssh\config` (repo: `deploy/pc/ssh_config.example`)

Only the admin login remains; the C59 host `tidysafe` is removed by `setup` (§20.3 step 10).

```sshconfig
# Admin login: installs and updates TidySafe from the PC (INSTALL-MAC.md B1, B2), pairs the PC
# app once (SPEC 20.3) and, during development, runs test binaries (SPEC D28). Replace ADMIN.
Host tidysafe-admin
    HostName 10.10.10.10
    User ADMIN
    IdentityFile ~/.ssh/tidysafe_admin
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    ServerAliveInterval 30
```
