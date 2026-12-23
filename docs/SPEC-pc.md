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
 │ tray icon (state) + toasts                                                  │
 └─────────────────────────────────────────────────────────────────────────────┘
 Chrome app window, own profile ──► http://127.0.0.1:8484/         (Basic auth; the browser may save the password)
```

The SSH key authenticates the tunnel, the UI password authenticates the user in the UI, and the API token authenticates the poller. The tunnel is required for all three. The app never stores the UI password and never adds credentials to the browser's requests (§20.6).

**The local port MUST equal the port of `ui.bind`** (default 8484): the request guard accepts only `Host: 127.0.0.1:<ui port>` (§18.3), and the browser sends the local port.

| Component | Job | Section |
|---|---|---|
| Supervisor | opens and keeps the SSH connection, classifies failures, drives the state | §20.4.3, §20.4.4 |
| Local port | bridges each browser connection into the tunnel, or serves the offline page | §20.4.5 |
| Poller | `GET /api/summary`; notifications | §20.7.4 |
| Anchor check | journal anchors | §20.5 |
| Tray | icon per state, menu | §20.7.2 |
| Window opener | Chrome only, own profile; an open window is brought to the front | §20.7.1, §20.4.6 |
| Setup | install, pairing, uninstall (same exe) | §20.3 |

### 20.2 Mac side

Unchanged (C59). The installer does all of this if the PC's key is there (`pc-tunnel.pub`, C59), after TidySafe has started again, so that a problem here does not stop it. It checks with `sshd -T` that the restrictions of App. H apply to the user, and otherwise removes the access again. It adds the user to `com.apple.access_ssh` if Remote Login is limited to selected users. The home folder of the user belongs to root.

1. Create `tidysafe-tunnel` (non-admin, shell `/sbin/nologin`, hidden; not in group `tidysafe`). Not `/usr/bin/false`: the PAM account check of macOS (`pam_opendirectory`) refuses every SSH login of a user with that shell, key-only port forwarding included (C74). The shell never runs: the PC opens no session, and `ForceCommand` and the key's `command=` stay `/usr/bin/false` (App. H). The installer sets the shell on every run, so an older install is repaired, and checks it.
2. Enable *System Settings → General → Sharing → Remote Login*, restricted to `tidysafe-tunnel` and the admin user. The admin login is used to install and update TidySafe from the PC (`INSTALL-MAC.md` B1, B2), during development to run test binaries (D28, §23.6), and once per PC for the pairing (§20.3).
3. Install `/etc/ssh/sshd_config.d/tidysafe.conf` (App. H) and run `sudo sshd -t` to validate it. macOS includes `sshd_config.d/*` by default; verify that `/etc/ssh/sshd_config` contains the `Include` line.
4. Install `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644) with exactly one line per PC key, each starting with the restriction prefix from App. H. The installer adds the key from `~/tidysafe-install/pc-tunnel.pub`; a key already in the file is not added twice. A line whose comment names the same PC (`tidysafe-pc@<COMPUTERNAME>`, §20.3 step 4) is replaced, not kept beside the new one: a new key (`--new-key`, or setup after `uninstall --remove-data`) leaves exactly one line per PC (C87).
5. Create the API token if `ui.api` is not yet set up, or a new one if the PC asks for it (`~/tidysafe-install/pc-wants-token`, which the installer then deletes), and leave it in `~/tidysafe-install/api-token` (0600, admin) for the PC to fetch (§20.3 step 7). A new token replaces the old one (one token, §20.3 *Several PCs*).

The Mac has the fixed IP `10.10.10.10` (D16). Its host key is pinned on the PC by `scripts\setup-ssh.ps1` (fingerprint confirmed by the user); the app takes it from there (§20.3 step 3), so it is compared once per PC. A later change (the Mac reinstalled or replaced) is confirmed in setup, which shows the new fingerprint (§20.3 step 3, C81).

### 20.3 PC side: setup and what it leaves

**Prerequisites** (C111, C112): Remote Login is on for the admin user on the Mac (`INSTALL-MAC.md` A2), and **Google Chrome** is installed (C85). Without Chrome (no *App Paths* key for `chrome.exe`, §20.7.1) setup stops before step 1: "TidySafe needs Google Chrome: install it from google.com/chrome, then run setup again". Edge is not enough: a new Edge profile signs in to the Windows Microsoft account by itself and turns on sync, which would copy the saved UI password to the cloud, and Edge has no documented start option against it. Nothing else: no extra Windows feature, module or service; not the Windows OpenSSH client either (C111, C112; development still uses it, D28).

**Run:** double-click `tidysafe-pc.exe` from any folder other than the install folder (normally `dist\`), or `tidysafe-pc.exe setup`. The same action **installs, repairs and updates** (I.3). Setup runs in the maintenance window (§20.3.1, C136; before, in a console). It is idempotent, and pages that have nothing to ask are not shown: a second run on a working PC changes nothing and is one page with the result. Hand edits in `config.json` are kept. `setup --plan` writes the steps it would take to the caller's console and changes nothing.

| Page | Content | Step |
|---|---|---|
| Start setup without administrator rights | the reason, if it was started elevated: DPAPI and the per-user settings belong to the normal user | – |
| Install / Update TidySafe on this PC | where program and settings go, the version; only if this program is not the installed one or nothing is set up | 1 |
| Your Mac | address and short name of the admin user, checked while typing | 2 |
| Is this your Mac? | the fingerprint in groups of four, the command for the Mac with *Copy*, *They differ* / *Both are the same*. Enter does nothing until the user has moved to a button (C82). A changed key shows both fingerprints and the warning of C81 | 3 |
| Mac password | §20.3.1 | 6 |
| Settings for TidySafe | only for a first installation: the editor with the example | 6 |
| Overview, progress, result | §20.3.1; the last steps are *Test the connection to the Mac* and *Set up Windows* | 6–10 |

*Cancel* leaves the PC as it was, except for what the pages before have saved: the program (page 1), the address and the host key (after *Both are the same*). A new key or token replaces the old one only when the Mac gets it. If setup closed the running app and does not get to its end, it starts the app again.

Steps, each skipped when already done:

1. **Install or update the program:** a running instance is asked to quit (§20.4.1; after 10 s setup gives up with "close TidySafe in the tray and run setup again"), then setup copies itself to `%LOCALAPPDATA%\Programs\TidySafe\tidysafe-pc.exe`, replacing an older or newer copy. An identical copy is left alone and the app keeps running.
2. **Configuration:** on the first run, setup asks for the Mac's address (`host`) and the admin's short name (`admin_user`), with `HostName`, `User` and `Port` of the `Host tidysafe-admin` block of `%USERPROFILE%\.ssh\config` as defaults if the file has one (read as a file; no program runs, §5.1); a configuration from before C112 without `admin_user` is asked for it once; `ssh_port` 22 and `ui_port` 8484 (App. I.1). (Before C112: `host` and `ssh_port` from `ssh.exe -G tidysafe-admin`.)
3. **Mac host key:** (C112) if `config.json` has no `host_key` yet: if `known_hosts` has an entry for `host` (a PC set up with `setup-ssh.ps1`), it is used as before; otherwise setup connects and shows the Mac's `ssh-ed25519` host key fingerprint (`SHA256:…`) on the page *Is this your Mac?*; only *Both are the same* pins it. Before C112 only this: the `ssh-ed25519` entry for `host` (`[host]:port` if the port is not 22) in `%USERPROFILE%\.ssh\known_hosts`, parsed with `ssh.ParseKnownHosts`; hashed names (`|1|salt|hash`, as `knownhosts.HashHostname` writes them) are matched with each line's salt (HMAC-SHA1); a `@revoked` line for the host stops setup. It is stored in `config.json` in `authorized_keys` format. No such entry → stop: "run `scripts\setup-ssh.ps1` first". The tunnel never trusts an unknown key. **Changed key** (C81): if the Mac presents a key other than the pinned `host_key` (setup reads it from the SSH handshake, without logging in), setup explains that the Mac's identity has changed, which is expected after the Mac was reinstalled or replaced and otherwise a warning sign, and shows both SHA-256 fingerprints and the command that shows the fingerprint on the Mac (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`, run at the Mac itself). Only after *Both are the same* does setup store the new key in `config.json` and replace the host's line in `known_hosts`; otherwise it stops and the app stays *Blocked*. `setup-ssh.ps1` is needed only for the first setup of a PC.
4. **Key:** if `key.dpapi` is missing, generate a new ed25519 key pair. The private key is stored with DPAPI (§20.6), the public key in `pc-tunnel.pub` (comment `tidysafe-pc@<COMPUTERNAME>`).
5. **Probe:** tunnel login through the embedded client. Then the hand-over (step 6) runs only if the key is not accepted or no token is stored; otherwise setup goes on with step 8.
6. **Hand-over to the Mac** (a maintenance run, §20.3.1; before C111 with `scp.exe`/`ssh.exe`):
   - copy `pc-tunnel.pub` to `~/tidysafe-install/pc-tunnel.pub` (if the key was not accepted) and create `~/tidysafe-install/pc-wants-token` (if no token is stored);
   - copy the kit (§20.3.1); if no settings are in force there, the page *Settings for TidySafe* shows `~/tidysafe-install/policy.yaml` (from the example) before the first installation (INSTALL-MAC A8), checked with the program of the kit; then the installer runs as in §20.3.1 (`INSTALL-MAC.md` B2). Setup also offers this when key and token are fine but the versions differ, unless the Mac has the newer one: then the result only says so (C134). There, *Cancel* leaves the Mac as it is and setup goes on. The installer adds the key and creates a token because of `pc-wants-token` (§20.2). After a cancelled or failed run, the next one continues here.
7. **Token:** if `~/tidysafe-install/api-token` exists on the Mac, read it, check its form (`ts_` and at least 20 characters of `[A-Za-z0-9_-]`), store it with DPAPI in `token.dpapi` and delete it on the Mac.
8. **Connection test** through the embedded client: tunnel, `GET /anchor`, `GET /api/summary` with the token. "Connection OK (seq N)" or the exact cause and its fix: Mac not reachable; host key differs; key not authorized (installer not run yet); token rejected (setup then fetches a new one, as with `--new-token`); UI port refused (daemon not running, or `ui_port` ≠ `ui.bind`). Setup stops on a failure; nothing after this step runs.
9. **Integration** (`HKCU` only): Run entry, protocols `tidysafe:`, `tidysafe-edit-rules:` and `tidysafe-edit-settings:`, shortcuts (the Start menu one with the app ID and the toast activator ID, §20.7.4), a test notification.
10. **Start** the installed app: *Open TidySafe* on the result page opens the window, *Close* only starts the app in the tray. A running app is asked to quit before that if its key, token, address or program changed. In the window the user logs in once and lets the browser save the password in the window's own profile (§20.7.1).

Steps 6 and 7 log in as the admin user (§20.3.1); step 2 reads OpenSSH's config file only if there is one. Setup, the maintenance runs and the running app use no ssh-agent (D30, C111).

**Options:**
- `--new-token`: delete `token.dpapi`, then steps 5–8; the installer creates a new token, which replaces the old one on the Mac.
- `--new-key`: generate a new key, then steps 5–8. The installer replaces the PC's old line in `authorized_keys` (same comment, §20.2 step 4).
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
| `Chrome\` | same | own browser profile of the app window (§20.7.1); `uninstall --remove-data` also removes an `Edge\` profile left by an earlier version |
| Run entry | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\TidySafe` | `"<exe>" run --logon` |
| Protocol `tidysafe:` | `HKCU\Software\Classes\tidysafe` | command `"<exe>" open`, **without `%1`**: whatever URL a web page or program passes, the only effect is *Open* (DeskSafe's launcher card) |
| Protocols `tidysafe-edit-rules:`, `tidysafe-edit-settings:` | `HKCU\Software\Classes\<name>` | `"<exe>" edit-rules`, `"<exe>" edit-settings`, also **without `%1`** (C132): the buttons on *Rules* and *Settings*. A foreign page can at most open the window, which does nothing without the Mac password |
| Shortcuts "TidySafe" | Desktop, Start menu | `"<exe>" open`; the Start menu one also carries the app ID `TidySafe.PC` and the toast activator ID that toasts need (§20.7.4) |

No service, no scheduled task, no script, no entry in *Settings → Apps*.

**Uninstall:** `tidysafe-pc.exe uninstall` opens the maintenance window with one page: what goes, a check box *Also delete the settings and keys of this PC* (`--remove-data` ticks it) and *Uninstall*; then the result, with the one thing left to do on the Mac. It stops the app, clears TidySafe's notifications from the notification center and removes the Run entry, the protocols, the shortcuts and the program. A running program cannot delete its own file, so when started from the install folder it moves its file to `%TEMP%` and removes the folder. With the check mark it also deletes key, token, configuration, state, `app.log` and the browser profiles (they hold the saved UI password; a profile in use → "close the TidySafe window"); `anchors.log` and the data folder holding it are always kept. On the Mac, remove the PC's line from `authorized_keys` (`INSTALL-MAC.md` Part E).

#### 20.3.1 Maintenance runs: the Mac from the PC (C111–C113)

A **maintenance run** is a run of `tidysafe-pc.exe` in a process of its own that logs in to the Mac as the admin user: the hand-over of setup (step 6), **Update the Mac…** (`tidysafe-pc.exe mac-update`), **Edit rules…** (`tidysafe-pc.exe edit-rules`) and **Edit settings…** (`tidysafe-pc.exe edit-settings`). The tray items start it as a new process; the resident app itself never logs in as the admin user.

They all run in the **maintenance window** (D35, C136), as does uninstall. There is no console and no Notepad.

- **One at a time** (mutex `Local\TidySafePCMaintenance`). A second start brings the open window to the front. If it was asked for something else, the window says "Finish this first".
- **Layout:** title, one sentence, content, buttons at the bottom right; exactly one primary button. At least 760 × 560, resizable, sharp at every scaling, high contrast supported.
- **Keyboard:** everything without a mouse. Enter = primary button, Esc = *Cancel*. On the overview Enter does nothing until the user has moved to the button, so a stray Enter can never start an installation (C82).
- **Words:** no commands, paths or section numbers in the main text; they are allowed in *Details*. Text from the Mac is shown as text only.
- Network and disk work never runs on the window's thread.
- **Sign in:** Mac, user and a password field. A wrong password is said in the same place; after three the run ends. "The Mac is not reachable" and "The Mac's identity has changed" are pages of their own with what to do. The field is read once into bytes and overwritten; the bytes are cleared as soon as the installer has them.
- **Overview:** the versions, *What changes* (only what differs from the Mac as it is), *Already set up, only checked (n)*, *Names from your settings*, warnings. Nothing to change → the button is *Repair*. An app older than the Mac → a warning, and the button *Install older version* is not the primary one.
- **Progress:** the steps of §20.3.2 between *Copy TidySafe to the Mac* and *Test the connection*, each with a sign and, for screen readers, a word (open, running, done, warning, failed, not needed). A running step shows its time after 10 s. *Details* shows the raw output with *Copy*; it is not saved, because it can hold account names. Windows does not go to sleep, and logging off is announced as blocked. *Stop…* and the close button ask first, then send Ctrl+C.
- **Question in between** if macOS blocks the external disk (B3): the steps at the Mac's screen, *Stop* or *Check again*.
- **Result:** *TidySafe is up to date*; *TidySafe runs, with n notes*; *Nothing was changed* with the reason; *The installation is not complete* with whether TidySafe runs now (asked with `tidysafe status`, not guessed); *The connection to the Mac was lost*. The last three offer *Try again*, and every result *Copy details*.
- **A fresh installer for every run:** the whole kit is copied before each run, except `policy.yaml` and `rules.yaml`.

Common to all maintenance runs:

- **Login:** the embedded SSH client to `host:ssh_port` as `admin_user` (`config.json`), the pinned `host_key` only (a mismatch stops, as for the tunnel, C81). The password is asked for once, without echo. The password is kept in memory for this run only, never written and never logged; three wrong answers end the run.
- **Commands:** only fixed commands, each in its own session channel: write a file below `~/tidysafe-install` (`/bin/cat > <fixed name>` with the bytes on stdin; names from the kit or `pc-tunnel.pub`, `pc-wants-token`, `policy.yaml`), read `/usr/local/bin/tidysafe version`, `/usr/local/bin/tidysafe status`, read and remove `~/tidysafe-install/api-token`, read `/usr/local/etc/tidysafe/policy.yaml` and `~/tidysafe-install/policy.yaml`, `/usr/local/bin/tidysafe rules get`, `rules check --json`, `rules put`, `policy get`, `policy check` and `policy put` (JSON on stdin), for a first installation `~/tidysafe-install/bin/tidysafe policy check`, and run the installer: `/usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash ~/tidysafe-install/install.sh --settings in-force|new --app NONCE` with a PTY, the password written when the prompt `[tidysafe-sudo]` arrives, which the window does not show (sudo discards what arrives before it asks; without a prompt within 30 s the run ends), and the remote echo off. Only answers to `ask` are sent (§20.3.2); *Stop* sends Ctrl+C.
- **Kit:** `build.ps1` builds the Mac program first and embeds it with the kit files (`internal/pcsetup/kit/`, generated, not tracked); the PC program and the Mac program have the same version. Copying writes every kit file; `policy.yaml` and `rules.yaml` are written from the examples only if they are missing on the Mac (as `mac-kit.ps1` did).
- **Update the Mac…:** reads the Mac's version, says what a `yes` would do (C134): there is an update, with the dates of both versions; the Mac is up to date (installing again repairs it); this app is older than TidySafe on the Mac (warning); or TidySafe is not installed on the Mac yet. It copies the kit and runs the installer (`--settings in-force --app NONCE`), which waits for *Install* in the overview. The same item repairs an installation of the same version. `--settings` answers only the question about `policy.yaml`: `rules.yaml` is always the one in force, which *Edit rules…* changes (C132), never the copy in `~/tidysafe-install`.
- **Editor** (*Edit rules…*, *Edit settings…*, the first settings of setup): a plain text field in Consolas without line wrap, for at most 512 KiB, with undo in several steps; line and column are shown. Tab inserts two spaces, because YAML forbids tabs, and indents several selected lines; Ctrl+Tab leaves the field; the field *Find* (Ctrl+F, Enter or F3 for the next place, with Shift for the one before); Ctrl+S saves. **Unchanged text comes back byte for byte**; otherwise the kind of line ends and the last line end are those of the original. *Check* and *Save* list the problems; a click or Enter on *Line n* goes to that line. Closing with changes asks *Discard changes* / *Keep editing*. **Changed on the Mac meanwhile** (`conflict`): the text stays, and *Load again…* replaces it after a question; if the Mac already has exactly this text (the connection was lost after the save), it counts as saved. **Connection lost:** the text stays, and the next *Check* or *Save* asks for the password again; the connection is kept alive while the editor is open. **Nothing is written to the PC's disk**, because the settings hold IBANs.
- **Edit settings…:** `policy get`, editor, then `policy check` and `policy put` (§17.2). Most settings count at once, without the installer. A change between `supervised` and `live` is asked first, with what the new mode does. Settings that need the installer (§7.4) are listed; after *Go on* the password is asked again (the editor may have been open for hours), the text is copied to `~/tidysafe-install/policy.yaml`, and the installer runs with `--settings new`, overview and progress. *Cancel* or a failed run leads back to the editor.
- **Edit rules…** (C132): `rules get`, editor with the next free rule ID above the text, `rules check --json` for *Check*, `rules put` for *Save*; the daemon checks, saves and records them (§14.5). No installer and no `sudo`: the admin user may use the control socket. If the daemon refuses for another reason (halted, stopped), the reason is shown and the text stays.

#### 20.3.2 The installer's lines for the PC app (C136)

`install.sh --app NONCE` reports to a program instead of a person; without the option it prints and asks as before, so it can be run by hand. `NONCE` is 32 random hex digits, new for every run; `--app` needs `--settings`.

Lines for the app begin with `@NONCE`, then fields separated by a tab. All other output is raw and only for *Details*: text from other programs, file names or documents cannot imitate such a line, because it does not know the nonce. Control characters in fields become spaces.

| Line | Fields | Meaning |
|---|---|---|
| `hello` | `1` | version of the protocol; another one → "Update the app" and stop |
| `plan` | `new` \| `same` \| `warn` \| `name`, text | a line of the overview; `new` is only what is missing or different on the Mac, `name` a name of an account or client number |
| `ask` | `confirm` \| `disk-access` \| `web-password` (until C137 step 9) | the script waits for one line |
| `step` | ID | the step begins, the one before is done |
| `ok`, `warn` | text | belongs to the current step |
| `info` | text | short text beside the running step, e.g. "3.1 GB downloaded" |
| `stop` | `no` \| `yes` (had it begun to change something?), reason | the run ends; the first `stop` counts |
| `done` | mode, signed `yes` \| `no` | everything is installed |

Answers are one line: `yes` to go on, or `stop`. An unknown `ask` is answered with `stop`. A run that ends without `done` or `stop` counts as stopped on the way if a `step` was seen, whatever its exit code is; exit code 0 without `done` is not a success. An error the script did not expect also ends with `stop` (traps `ERR` and, for errors inside functions, `EXIT`).

Steps, in this order: `prepare` Prepare the Mac · `program` Install TidySafe · `access` Give access to your documents · `verify` Check the access · `protect` Firewall and access for this PC · `model` Start the language model · `start` Start TidySafe · `pc` Connect this PC (only with `pc-tunnel.pub`). The app adds *Copy TidySafe to the Mac* before them and *Test the connection* after them.

The app's parser (`pcsetup/protocol.go`) has no I/O. It takes lines up to 4 KiB (a longer one is cut and never an event), keeps the last 4 MiB for *Details*, and removes control characters, ANSI sequences and characters that change the writing direction. Unknown lines are ignored.

### 20.4 Lifecycle and tunnel

#### 20.4.1 Process

- One instance per Windows session (mutex `Local\TidySafePC`), with a hidden message window. `tidysafe-pc.exe open` and `quit` post a registered message to a running instance; `open` starts one (`run`) if none runs.
- GUI subsystem (`-H=windowsgui`): no console window. An error before the tray icon exists (the message window or the icon cannot be created) shows in a native message box titled "TidySafe" and ends the program, as DeskSafe's start errors do (its AR-6); every later error is a tray state (§20.4.4). Setup, uninstall and the maintenance runs have a window (§20.3.1) and no console (C136). `status`, `diag`, `version` and `setup --plan` only write: they attach to the caller's console (`AttachConsole(ATTACH_PARENT_PROCESS)`) or, if there is none, allocate one.
- **What a start without a command does** (I.3): not set up, or started from outside the install folder → `setup` (install, repair, update); otherwise → `open`.
- Closing the browser window does not stop the app. *Quit* in the tray menu stops it until the next logon or `open`.

#### 20.4.2 Start (`run`)

1. Read `config.json`; decrypt `key.dpapi` and `token.dpapi`. Failure (Windows password reset, copied profile) → state *Error: run setup again*, no network activity.
2. Tray icon (*Connecting*), local port, supervisor.
3. After the first connect: anchor check (§20.5), first poll (§20.7.4).
4. With `--logon` and `open_at_logon` (default on, G6): the *Open* action at once. If the network is not ready yet, the window shows the offline page and recovers by itself (§20.4.5).

#### 20.4.3 The tunnel

- **Client:** `golang.org/x/crypto/ssh`; user `tidysafe-tunnel`; public-key authentication only, with the DPAPI key; `HostKeyCallback` = the pinned key (`ssh.FixedHostKey`), `HostKeyAlgorithms` `ssh-ed25519`; key exchange `mlkem768x25519-sha256`, else `curve25519-sha256`; ciphers AES-GCM and ChaCha20-Poly1305 only (also for the admin login, C121); connect timeout 10 s. **No session channel is ever opened**: the only channel is `direct-tcpip` to `127.0.0.1:<ui port>`, the one thing the tunnel user may do (I15).
- **Local port:** the app listens on `127.0.0.1:<ui port>` (never `localhost`) for its whole life. Each accepted connection: tunnel up → `direct-tcpip` and copy both ways; otherwise, or if the `direct-tcpip` open is refused (daemon down) → offline page (§20.4.5). At most 32 connections at once; further ones wait for a free slot. The bytes are copied, never parsed or logged. DeskSafe's random port comes from the Windows dynamic range (49152–65535), so it cannot take `8484`; a `ui_port` in that range could collide with it or with any other program, so `setup` refuses one (App. I.1).
- **Poller and anchor check** dial `direct-tcpip` themselves (not through the local port), so they work even if the port is taken; requests carry `Host: 127.0.0.1:<ui port>`. A new HTTP transport per SSH connection.
- **Keepalive:** global request `keepalive@openssh.com` (want-reply) every 30 s, reply within 10 s; any reply counts, including a failure reply (OpenSSH answers unknown requests that way; `SendRequest` then returns `false, nil`). 3 misses in a row → the connection is dead and closed. Any transport error ends it at once. TCP keepalive on. The Mac side ends dead sessions with `ClientAliveInterval` (App. H).
- **Reconnect:** at once, then after 1, 2, 4, 8, 16, 30, 60 s (cap 60 s, ±20 % jitter). Reset after a connection that lasted ≥ 30 s, on *Reconnect now*, on resume and on a network address change.
- **Sleep:** on resume (`WM_POWERBROADCAST`/`PBT_APMRESUMEAUTOMATIC`) the connection is rebuilt and a 2-minute grace period starts before *Offline* is shown.

| Cause | Detected by | Behavior |
|---|---|---|
| Mac off, asleep, unreachable | dial timeout, refused, no route | *Offline*; backoff |
| Host key differs | host key callback | *Blocked*, **no retry**; one notification: "The Mac's identity has changed. If the Mac was reinstalled or replaced, run setup. Otherwise do not connect: someone may be between this PC and the Mac." Only `setup` clears it, after the user confirmed the new key (§20.3 step 3, C81) |
| Key not authorized | authentication failure | *Error*; retry every 5 min; one notification |
| Daemon down | `direct-tcpip` refused, or 3 failed polls in a row | tunnel stays up; *Daemon down*; while it lasts, the poller asks every 15 s instead of every `poll_interval_seconds`, so the state ends within 15 s after the daemon is back (after a Mac restart it took up to 2 minutes, C80) |
| Token rejected | HTTP 401 | *Error*; one notification until a poll succeeds |
| Local port taken | `listen` fails (another program, or the app in another Windows session) | *Error* names the port; tunnel and poller keep working; retry every 30 s |

#### 20.4.4 States

| State | Icon | Meaning | Notification (tag, §20.7.4) |
|---|---|---|---|
| Connected | normal | tunnel up, last poll ok, no warning or critical item | – |
| Attention | amber dot | ≥ 1 `warning` item (§19.3) | once when an item appears (`attention`) |
| Critical | red dot | ≥ 1 `critical` item, or an anchor mismatch | when it appears, then every 60 min while active (`attention`) |
| Connecting | grey | starting, or reconnecting within 2 min | – |
| Offline | grey, cross | no tunnel for > 2 min | once after 10 min ("Mac not reachable since HH:MM"); "Connection restored" afterwards, only if the first was shown; both `connection` |
| Daemon down | red, cross | tunnel up, daemon does not answer | once after 10 min (`connection`) |
| Blocked / Error | red, ! | host key, key, token, unreadable data, port taken | once per cause (`error`); tooltip names the fix |

Priority: Blocked/Error, Offline/Daemon down, Critical, Attention, Connected. **A dead tunnel is always visible**: the icon changes within about 2 minutes and a notification follows after 10 (this was silent with the C59 notifier).

#### 20.4.5 Offline page

While the tunnel is down or the daemon does not accept the connection (no answer within 5 s through a working tunnel counts as not accepted, C99), the local port answers every request with `503` and a static page. Its title and heading follow the state (C83): "Connecting to the Mac…" (*Connecting*), "The Mac is not reachable" (*Offline*), "TidySafe is not running on the Mac" (*Daemon down*), "Blocked: the Mac's identity has changed" (*Blocked*) or "TidySafe needs attention on this PC" (*Error*); the browser title is "<heading> – TidySafe". Below: since when, the cause and what to do, in plain words (the tooltip's fix). It has the look of the web UI (§18.7: the same color tokens, Segoe UI Variable, card and spacing) through one embedded style block, allowed by its hash (`style-src 'sha256-…'`), so it stays without any other style, script or resource. The page is the same for every path and contains no request data. `GET`: with `<meta http-equiv="refresh" content="5">`, so the open window recovers by itself. Other methods: the page says "Not sent: the Mac was not reachable. Go back and send it again" and has no refresh, so a review decision is never resubmitted unseen (the form's `version` and CSRF token stay valid, §18.3). No scripts or external resources (`Content-Security-Policy: default-src 'none'; style-src 'sha256-…'`), `Cache-Control: no-store`. Request headers and bodies are discarded, never logged.

#### 20.4.6 *Open*

Tray click, menu, shortcut, `open`, protocol, notification click:

1. If the tunnel is up: anchor check (§20.5).
2. **An open TidySafe window is brought to the front** (C89): a visible top-level window of a `chrome.exe` process whose title ends with "– TidySafe" (every UI page and the offline page are titled "<page> – TidySafe", §18.5, §20.4.5; normal Chrome windows end with "– Google Chrome"), or that is still loading its page: Chrome then titles it after the URL, "127.0.0.1_/…" (C99). It is restored if minimized and gets the focus; the page in it stays as it is. Only if there is none: open `http://127.0.0.1:<ui port>/` (the Dashboard; `/since` before C103) in a new app window (§20.7.1). For 10 s after such a start, *Open* waits for that window instead of starting Chrome again (C99). **Not while the app does not hold its local port** (*Local port taken*, §20.4.3): then the address would reach the other program, which would see the TidySafe pages' cookies (browsers do not keep cookies apart by port) or show its own page in the TidySafe window. Instead a message box: "Port <ui port> on this PC is used by another program<: name, if Windows reports the owning process>. TidySafe cannot open its window until that program ends or `ui_port` is changed (App. I.1)." (C84)
3. If the anchor check succeeded: poller `last_seq` = tail (what the user is about to see is not announced again, §20.7.4).

The window gets TidySafe's app ID `TidySafe.PC` with the relaunch command (`"<exe>" open`), name ("TidySafe") and icon (the exe's icon), set through `SHGetPropertyStoreForWindow` when it appears after *Open* (the app looks for it for up to 2 minutes, because the title comes after the first login) and each time *Open* brings it to the front (C90). Chrome builds an app window's icon from a small favicon and enlarges it, which looks blurry; with these properties the taskbar shows TidySafe's own icon and groups the window with the Start menu shortcut. The app keeps no handle of the window; it looks for it at each *Open*, so a window opened earlier, or by the previous run of the app, is found too. A second window can still be opened from inside Chrome; *Open* then brings one of them to the front.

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

- Browser rule (D24): **Chrome only** (`chrome.exe` via its *App Paths* key, `HKLM` then `HKCU`), started with `--app=<url> --window-size=1000,900 --user-data-dir=%LOCALAPPDATA%\TidySafe\Chrome --no-first-run --no-default-browser-check`. On a screen with less room the window is as high as the work area (without the taskbar), in the units Chrome uses (C131). The own profile is required: without it a running browser takes the window over and ignores the size, and the user's extensions would see the TidySafe pages. The code is a copy of DeskSafe's `internal/launch` (§20.8) without the window place (DeskSafe AR-7, §18.7). Both tools use Chrome only (C85, DeskSafe AR-2): an Edge profile of its own signs in to the Windows Microsoft account by itself and syncs, which would copy the saved UI password to the cloud, and the default browser is often Edge with the user's own synced profile. **Without Chrome** (removed after setup): *Open* starts no browser; a message box says "TidySafe needs Google Chrome: install it from google.com/chrome", and `app.log` notes it. The browser is started and reaped, never waited for: a running browser may take the window over and the started process exits at once. The lookup is replaceable in tests, so both branches (Chrome found, Chrome missing) have a test (§23.5, C86).
- The UI serves `/manifest.webmanifest`: `name` "TidySafe", `short_name` "TidySafe", `start_url` "/" (C103; was "/since"), `display` "standalone", `scope` "/", icon `/static/icon.svg` (`sizes: "any"`, `purpose: "any"`), theme colors from the UI palette. Every page links it. Installing the page as an app is optional and not needed.
- The app window is the place to check what happened: the Dashboard (default), *Documents*, the *Log* and the per-file timeline (§18.5, C103).

#### 20.7.2 Tray icon and menu

- Click: *Open*. Right click: **Open TidySafe** (default) · status line (disabled; e.g. "Connected · seq 1046", "Offline since 09:12 — retrying") · *Reconnect now* · *Open window at logon* ✓ · *Show notifications* ✓ · *Edit rules…* · *Edit settings…* · *Update the Mac…* (maintenance runs, §20.3.1, C111, C113) · *Open log* (`app.log` in the default program for text files) · *About* (PC and Mac version as dates, C134, the Mac's from the last poll) · *Quit*.
- Tooltip: state and counts, e.g. "TidySafe — connected · 2 to review" (≤ 127 characters). An icon update Windows refuses (`Shell_NotifyIconW` may, while Explorer is busy) is tried again every second for up to 30 s, and the icon is added again if it is gone; refusal and recovery are logged (C98).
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

#### 20.7.4 Poller and notifications

- `GET /api/summary?after=<last_seq>` every `poll_interval_seconds` (default 120, minimum 90, so that the extra polls after reconnects and *Open* stay below the default rate limit), and at once after each (re)connect and each *Open*. 30 requests per hour stay below `ui.api.rate_limit_per_hour` (default 60); HTTP 429 → pause 10 min, state unchanged.
- **First run** (no `state.json`): one call without `after`; store `last_seq = tail_seq` and the active kinds; show nothing.
- **Summary notification** (tag `summary`): non-zero counts → "TidySafe: 3 filed · 1 to review", body with the split by rule, archive, model and user; in `dry_run` "3 would be filed · 1 would need you" and "Dry run: nothing was moved". At most one per `notify_min_interval_seconds` (default 600); counts accumulate until shown.
- **Attention** (tag `attention`): `critical` → when it appears and every 60 min while active; `warning` not active at the previous poll → once; `info` → none.
- Connection notifications: §20.4.4 (tags `connection` and `error`). HTTP 401: one notification, then *Error*. Other errors: `app.log`, and they feed *Daemon down*.
- Notifications carry counts and kinds only (title ≤ 63, text ≤ 255 characters). *Show notifications* off: none, states stay. Do not disturb (focus assist) holds them back, because Windows applies it to every notification. Each one is logged in `app.log` with Windows' answer (*shown as toast*, *shown as balloon*, or a warning with the error), because a dropped notification leaves no other trace (C78).
- **Toasts** (C79), so that notifications stay in the Windows notification center until the user clears them; tray balloons only show briefly. Requirements for an app without an installer package (App. I.5): the Start menu shortcut carries the app ID (`System.AppUserModel.ID` = `TidySafe.PC`) and the toast activator ID (`System.AppUserModel.ToastActivatorCLSID` = `{45CBEFBA-EA7D-4198-983E-F7B0D0399D42}`, fixed; Windows needs it to keep the toast in the notification center, and no COM activator is registered for it), both written by setup (§20.3 step 9). The app sends each notification through `ToastNotificationManager.CreateToastNotifier("TidySafe.PC")`, built from a fixed `ToastGeneric` template: title and text (XML-escaped), `launch="tidysafe:open"` with `activationType="protocol"`, so that a click, also hours later from the notification center, is *Open* through the registered protocol (§20.3) and needs no running app; `tag` = the kind (`test` for the test notification of setup and `test-notify`) and `group` = `TidySafe`, so that a newer notification of the same kind replaces the older one (for example "Connection restored" replaces "Mac not reachable"). The notification center shows the shortcut's icon (`app.ico`, up to 256 px) and its name "TidySafe". No image file, no sound setting, no buttons.
- **Fallback:** Windows accepts a toast without an error also when it will not show it (no Start menu shortcut with the app ID), so the app does not wait for an error: before each notification it checks that the Start menu shortcut exists and carries the app ID and the toast activator ID (read through `IPropertyStore`). If not, or if a WinRT call fails, the app shows the same notification as a tray balloon and logs why; it tries toasts again for the next notification. If the notifier reports that the user or a policy turned TidySafe's notifications off (`ToastNotifier.Setting` other than `Enabled`; before the app ID's first toast Windows has no entry for it and the query fails, which does not stop the toast), the app sends no balloon either and logs it once: that is the user's choice, like *Show notifications* off. The balloon (`NIF_INFO`) shows the *Connected* icon at the large-icon size (`NIIF_USER | NIIF_LARGE_ICON` with the 128 px image, at least `SM_CXICON`, C76, C77); a click is *Open*. Windows drops a balloon without an error if the large icon is smaller than `SM_CXICON`, and also if `NIIF_USER` is combined with `NIIF_RESPECT_QUIET_TIME`, so that flag is not set (C76).
- The poller never moves the seen cursor (§19); only *Open* sets its `last_seq` (§20.4.6).

#### 20.7.5 Token

- The daemon still makes no outbound connections (I11); the PC pulls through the tunnel.
- The token grants only `GET /api/summary` (counts and attention kinds). A stolen token plus the key reveals that, nothing more.
- Stored with DPAPI; it crosses the network once, over the admin login, and is deleted on the Mac after the hand-over (§20.3 step 7). Never logged.

### 20.8 Shared with DeskSafe

`tidysafe-pc.exe` and DeskSafe are both Windows programs that open a browser app window for a page on `127.0.0.1`. The parts they have in common are built the same way, so a fix found in one applies to the other (D25). Code is copied with an origin note in the file header, not shared as a module; a change to the DeskSafe original is made to the copy too, and a fix found in the copy goes back to DeskSafe (DeskSafe's SPEC-webui AR-2 and decision 13 say the same).

| Part | Both programs | DeskSafe | TidySafe |
|---|---|---|---|
| Browser app window | Chrome via App Paths (`HKLM` then `HKCU`); `--app=<url> --user-data-dir=<data>\Chrome --no-first-run --no-default-browser-check`; default size TidySafe 1000 × 900 (C131), DeskSafe 1000 × 720; without Chrome a message (DeskSafe: at start, TidySafe: at setup and *Open*) | AR-2, `internal/launch` | §20.7.1, copy in `pcapp/win` |
| Address | `http://127.0.0.1:<port>`, never `localhost`; listener on `127.0.0.1` only | SEC-1 | D2, §20.4.3 |
| Data folder | `%LOCALAPPDATA%\<Name>` (local, not roaming); JSON files written atomically (temp file in the same folder, then rename); the browser profiles beside them | AR-7, `settings.json` | App. I, `config.json`, `state.json` |
| Process | GUI subsystem (`-H=windowsgui`), no console; start errors in a native message box | AR-6 | §20.4.1 |
| Windows resources | `go-winres` from a `winres.json` with icon, manifest and version information; the `.syso` is committed, so a build needs no tool | `winres/`, README *Build* | App. I.4 |
| Manifest | `asInvoker`, Windows 10 minimum, per-monitor DPI awareness v2, Common Controls 6, long paths | `winres/winres.json` | App. I.4 |
| Windows APIs | `golang.org/x/sys/windows` (and `…/registry`) only; no cgo, no DLL beside the exe | section 7 | App. I.5, §4.5 |
| Build | `go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=…"`, version with the time of the commit (§4.4, C134) | `build.ps1` | §4.4 |
| Platform | Windows 10/11, amd64 only (no arm64 build) | `build.ps1` | D7, App. I (TidySafe needs 1809+ for its OpenSSH client) |
| Go version, licence | Go 1.27, GPL-3.0 | | D25 |

Deliberately different (besides the UI differences of §18.7):

| Topic | DeskSafe | `tidysafe-pc` | Why |
|---|---|---|---|
| Instances | several, each with its own port | one per Windows session (§20.4.1) | the local port is fixed |
| Lifecycle | ends with its window | resident in the tray from logon | it watches the Mac while no window is open |
| Window place | remembered (AR-7) | always 1000 × 900 | the page comes from the Mac and cannot report its place to the app (§18.7) |
| Settings file | an implausible value means the default; never stops the start | unknown keys or values out of range → *Error* naming the key (App. I.1) | `config.json` holds the pinned host key; a silent default could hide a mistake |
| Open window | each start opens a window | *Open* brings an open TidySafe window to the front (§20.4.6) | one resident app opens it from many places: tray, shortcut, notifications (C89) |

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
| `admin_host` | `tidysafe-admin` | the `Host` block of `~/.ssh/config` whose values setup offers as defaults (before C112: the SSH host of setup) |
| `admin_user` | asked by setup | the admin's short name on the Mac, for the maintenance runs (§20.3.1, C111, C112) |
| `poll_interval_seconds` | `120` | 90–3600 |
| `notify_min_interval_seconds` | `600` | summary notifications |
| `offline_notify_after_seconds` | `600` | §20.4.4 |
| `show_notifications` | `true` | |
| `open_at_logon` | `true` | G6 |
| `archive_folder` | none | the folder of the archive on this PC that the user has agreed to open folders below (SPEC-gui §18.7); written by *Open folder* |

`TIDYSAFE_PC_DATA` overrides `%LOCALAPPDATA%\TidySafe` for tests only; the mutex, the port, the Run entry and the protocol stay the same, so it is no way to run a second instance.

### I.2 `state.json`

`{"last_seq": 1046, "attention": ["review_open"], "last_summary_balloon": "<time>", "last_critical_balloon": {"<kind>": "<time>"}, "auth_warned": false, "window": {"x": 100, "y": 80, "width": 1000, "height": 900, "maximized": false}, "columns": {"documents": [130, 180]}}`. `window` and `columns` are the place of the window and the column widths of its tables (SPEC-gui §18.4, §18.5; numbers only). Rebuildable; without it the next poll is a first run and the window opens at its usual size.

### I.3 Commands

| Command | Effect |
|---|---|
| (none) | not set up, or started from outside the install folder → `setup`; otherwise `open` (§20.4.1). So double-clicking a new `dist\tidysafe-pc.exe` updates the installed app |
| `setup [--new-token] [--new-key] [--plan]` | §20.3 |
| `mac-update` | *Update the Mac…*: a maintenance run in the maintenance window (§20.3.1) |
| `edit-rules`, `edit-settings` | *Edit rules…*, *Edit settings…*: maintenance runs with the editor (§20.3.1) |
| `run [--logon]` | the resident app (Run entry) |
| `open`, `quit` | §20.4.1 |
| `open --native` | the new window, for trying until it replaces the web pages (M6 6.9) |
| `status` | what is installed and whether it runs, the configuration with the host key's fingerprint, whether key and token can be read, the poller's `last_seq` and active kinds, and the last lines of `app.log` (the running app's states); no secrets |
| `diag` | the checks of the connection test (§20.3 step 8) with the exact cause, over its own SSH connection; works while the app runs |
| `test-notify` | one test notification as a toast; `test-notify --balloon` as a tray balloon (the fallback, §20.7.4) |
| `uninstall [--remove-data]` | §20.3 |
| `version` | version, commit, Go version |

### I.4 Resources

Embedded icons per state (`connected`, `attention`, `critical`, `connecting`, `offline`, `daemondown`, `error`) and the application icon `app.ico`, as `.ico` files with PNG images in `deploy/pc/icons/` (package `icons`, `go:embed`): the state icons at 16 to 128 px (96 and 128 for the balloon icon, §20.7.4), `app.ico` at 16 to 256 px. They are drawn by `go run deploy/pc/icons/gen.go` from the shapes of the UI icon (§20.7.1) with a state mark, so the repository holds no PNG file (§4.3); the generator runs by hand when the design changes. Application icon (`../icons/app.ico`), manifest and version information come from `deploy/pc/winres/winres.json`, in the same form as DeskSafe's `winres/winres.json` (§20.8): manifest `asInvoker`, `minimum-os` `win10`, `dpi-awareness` `per monitor v2`, `use-common-controls-v6`, `long-path-aware`; version information with `FileDescription` "TidySafe", `ProductName` "TidySafe" and `OriginalFilename` "tidysafe-pc.exe" (Windows shows `FileDescription` as the sender of fallback balloons; toasts show the Start menu shortcut's name and icon, §20.7.4). The resource file `cmd/tidysafe-pc/rsrc_windows_amd64.syso` is generated with the same command as in DeskSafe, `go run github.com/tc-hib/go-winres@latest make --in deploy/pc/winres/winres.json --out cmd/tidysafe-pc/rsrc --arch amd64`, only when `winres.json` or the icon changes (and its version at each release), and committed. `go-winres` is a build tool run by hand: it is not in `go.mod`, not in the binary and not a module of §4.5, and `scripts\build.ps1` does not need it.

### I.5 Windows APIs (verify on Windows 11)

DPAPI `CryptProtectData`/`CryptUnprotectData`; `Shell_NotifyIconW` (icon identified by window handle and `uID`, **not** by `NIF_GUID`, which binds the icon to the program path), `CreateWindowExW`, `TrackPopupMenu`, `RegisterWindowMessageW("TaskbarCreated")`; `WM_POWERBROADCAST`; `NotifyAddrChange`; `ShellExecuteW`; `IShellLinkW` (shortcuts, COM) and its `IPropertyStore` (`PKEY_AppUserModel_ID`, `PKEY_AppUserModel_ToastActivatorCLSID`, C79); WinRT through `combase.dll` (the thread initialized with `CoInitializeEx` as multithreaded, which is what `RoInitialize` does; `RoGetActivationFactory`, `RoActivateInstance`, `WindowsCreateString`/`WindowsDeleteString`) for `Windows.UI.Notifications.ToastNotificationManager` (`CreateToastNotifierWithId`, `IToastNotifier.Setting`, `History.ClearWithId` on uninstall), `ToastNotification` (`Tag`, `Group`) and `Windows.Data.Xml.Dom.XmlDocument` (`LoadXml`), called through their vtables like the COM interfaces; `CreateMutexW`; `AttachConsole`/`AllocConsole` (`status`, `diag`); `RICHEDIT50W` from `Msftedit.dll` (editor and details), `SetThreadExecutionState`, `ShutdownBlockReasonCreate` (progress, C136); `GetExtendedTcpTable` (the program holding the UI port, C84); `SHGetPropertyStoreForWindow` (the window's app ID and relaunch properties, C90); `EnumWindows`, `IsWindowVisible`, `GetWindowTextW`, `GetWindowThreadProcessId`, `QueryFullProcessImageNameW`, `IsIconic`/`ShowWindow(SW_RESTORE)`, `SetForegroundWindow` (*Open* finds and fronts the open window, C89), and `AllowSetForegroundWindow` in the short-lived process that hands *Open* to the running app, so that the app may give the window the focus; `GetTokenInformation(TokenElevation)` (refuse elevated setup); registry `HKCU` only. Not through Windows: the host key comes from `known_hosts` with `ssh.ParseKnownHosts`, `knownhosts.Normalize` and an HMAC-SHA1 check of hashed names. All through `golang.org/x/sys/windows`, no cgo.

### I.6 `%USERPROFILE%\.ssh\config` (repo: `deploy/pc/ssh_config.example`)

Only the admin login is needed; the app makes its own tunnel connection (§20.4).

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
