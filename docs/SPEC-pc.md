# TidySafe — Specification: PC side: the `tidysafe-pc` app

Part of the TidySafe specification; overview, decisions and invariants: [SPEC-core.md](SPEC-core.md); which file holds which section: [README.md](README.md). Section and appendix numbers are global across all files.

v0.12 replaces the PowerShell scripts of the PC side (`tidysafe-start.ps1`, `tidysafe-notify.ps1`, `install-pc.ps1`, `setup-pc.ps1`), the scheduled task and the use of `ssh.exe` and the Windows ssh-agent **at run time** with one Go program, `tidysafe-pc.exe` (D29–D32, C62–C66, C68). The Mac side (§20.2, App. H, the hand-over through `~/tidysafe-install`) is unchanged. Section numbers are kept, so references from other files stay valid.

---

## 20. Remote access from the PC (SSH tunnel)

### 20.1 Model

```
 Windows PC, normal user                                                  Mac mini 10.10.10.10
 ┌──────────── tidysafe-pc.exe (one process per session, tray icon) ───────────┐
 │ supervisor ── embedded SSH client (key: DPAPI, host key pinned) ────────────┼─ SSH ─► sshd, user tidysafe-tunnel
 │ window (pcgui) ── /v1/… (token: DPAPI) ── direct-tcpip ─────────────────────┼────────► 127.0.0.1:8484 (API)
 │ poller ── GET /v1/summary ── direct-tcpip                                   │
 │ anchor check ── GET /v1/anchor ── direct-tcpip                              │
 │ tray icon (state) + toasts                                                  │
 └─────────────────────────────────────────────────────────────────────────────┘
```

The SSH key authenticates the tunnel, and the token of this PC authenticates every request (§6.5, §18.3.1). The Mac knows both only after the installer has run there with the Mac password. **The app opens no port** (I17): window, poller and anchor check dial through the tunnel themselves.

| Component | Job | Section |
|---|---|---|
| Supervisor | opens and keeps the SSH connection, classifies failures, drives the state | §20.4.3, §20.4.4 |
| Client | the requests of the window, through the live connection of the supervisor | §18.3, §20.4.3 |
| Poller | `GET /v1/summary`; notifications | §20.7.4 |
| Anchor check | journal anchors | §20.5 |
| Tray | icon per state, menu | §20.7.2 |
| Window | the user interface; an open window is brought to the front | §18.4, §20.4.6 |
| Setup | install, pairing, uninstall (same exe) | §20.3 |

### 20.2 Mac side

Unchanged (C59). The installer does all of this if the PC's key is there (`pc-tunnel.pub`, C59), after TidySafe has started again, so that a problem here does not stop it. It checks with `sshd -T` that the restrictions of App. H apply to the user, and otherwise removes the access again. It adds the user to `com.apple.access_ssh` if Remote Login is limited to selected users. The home folder of the user belongs to root.

1. Create `tidysafe-tunnel` (non-admin, shell `/sbin/nologin`, hidden; not in group `tidysafe`). Not `/usr/bin/false`: the PAM account check of macOS (`pam_opendirectory`) refuses every SSH login of a user with that shell, key-only port forwarding included (C74). The shell never runs: the PC opens no session, and `ForceCommand` and the key's `command=` stay `/usr/bin/false` (App. H). The installer sets the shell on every run, so an older install is repaired, and checks it.
2. Enable *System Settings → General → Sharing → Remote Login*, restricted to `tidysafe-tunnel` and the admin user. The admin login is used to install and update TidySafe from the PC (`GUIDE-install.md` B1, B2), during development to run test binaries (D28, §23.6), and once per PC for the pairing (§20.3).
3. Install `/etc/ssh/sshd_config.d/tidysafe.conf` (App. H) and run `sudo sshd -t` to validate it. macOS includes `sshd_config.d/*` by default; verify that `/etc/ssh/sshd_config` contains the `Include` line.
4. Install `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644) with exactly one line per PC key, each starting with the restriction prefix from App. H. The installer adds the key from `~/tidysafe-install/pc-tunnel.pub`; a key already in the file is not added twice. A line whose comment names the same PC (`tidysafe-pc@<COMPUTERNAME>`, §20.3 step 4) is replaced, not kept beside the new one: a new key (`--new-key`, or setup after an uninstall) leaves exactly one line per PC (C87).
5. Create a token for the PC if it asks for one: `~/tidysafe-install/pc-wants-token` holds the name of the PC (if it is empty, the name in the comment of `pc-tunnel.pub` counts; other characters than `[A-Za-z0-9_-]` become `-`, at most 32). The installer runs `tidysafe secrets set pc-token NAME` (§6.5), leaves the token in `~/tidysafe-install/api-token` (0600, admin) for the PC to fetch (§20.3 step 7) and deletes `pc-wants-token`. A new token replaces only the one with the same name.

The Mac has the fixed IP `10.10.10.10` (D16). Its host key is pinned on the PC by `scripts\setup-ssh.ps1` (fingerprint confirmed by the user); the app takes it from there (§20.3 step 3), so it is compared once per PC. A later change (the Mac reinstalled or replaced) is confirmed in setup, which shows the new fingerprint (§20.3 step 3, C81).

### 20.3 PC side: setup and what it leaves

**Prerequisites** (C111, C112): Remote Login is on for the admin user on the Mac (`GUIDE-install.md` A2). Nothing else: no browser (C137), no extra Windows feature, module or service; not the Windows OpenSSH client either (C111, C112; development still uses it, D28).

**Run:** double-click `tidysafe-pc.exe` from any folder other than the install folder (normally `sandbox\` for a build of your own), or `tidysafe-pc.exe setup`. The same action **installs, repairs and updates** (I.3). Setup runs in the maintenance window (§20.3.1, C136; before, in a console). It is idempotent, and pages that have nothing to ask are not shown: a second run on a working PC changes nothing and is one page with the result. All steps are in **one list** (C140): *This PC* (Copy the program) · *Connection* (Find the Mac, Check the connection, Sign in to the Mac) · *The Mac* (Copy TidySafe to the Mac and the steps of §20.3.2) · *Finish* (Test the connection, Set up Windows). Hand edits in `config.json` are kept. `setup --plan` writes the steps it would take to the caller's console and changes nothing.

| Page | Content | Step |
|---|---|---|
| Start setup without administrator rights | the reason, if it was started elevated: DPAPI and the per-user settings belong to the normal user | – |
| Install / Update TidySafe on this PC | where program and settings go, the version; *Update* shows the current version, read from the properties of the installed program without starting it, and the new one (C152); only if this program is not the installed one or nothing is set up | 1 |
| Your Mac | address and short name of the admin user, checked while typing | 2 |
| Is this your Mac? | the fingerprint in groups of four, the command for the Mac with *Copy*, *They differ* / *Both are the same*. Enter does nothing until the user has moved to a button (C82). A changed key shows both fingerprints and the warning of C81 | 3 |
| Mac password | §20.3.1 | 6 |
| Settings for TidySafe | only for a first installation: the editor with the example (no form: left out on purpose in C136, possible later) | 6 |
| Overview, result | §20.3.1 | 6–10 |
| Progress | the list of steps, before, between and after these pages (C140) | 1–9 |

*Cancel* leaves the PC as it was, except for what the pages before have saved: the program (page 1), the address and the host key (after *Both are the same*). A new key or token replaces the old one only when the Mac gets it. If setup closed the running app and does not get to its end, it starts the app again.

Steps, each skipped when already done:

1. **Install or update the program:** a running instance is asked to quit (§20.4.1; after 10 s setup gives up with "close TidySafe in the tray and run setup again"), then the program is copied to `C:\Program Files\TidySafe\tidysafe-pc.exe`, replacing an older or newer copy. An identical copy is left alone and the app keeps running. **Only this copy runs with administrator rights** (C138): setup starts itself as `install-program` (verb `runas`), Windows asks the user, and that process copies its own file and ends. It takes no path: the source is the running program, the folder comes from Windows (`FOLDERID_ProgramFiles`), not from the environment. *No* to Windows changes nothing: setup says so and offers *Try again*, and a closed app starts again.
2. **Configuration:** on the first run, setup asks for the Mac's address (`host`) and the admin's short name (`admin_user`), with `HostName`, `User` and `Port` of the `Host tidysafe-admin` block of `%USERPROFILE%\.ssh\config` as defaults if the file has one (read as a file; no program runs, §5.1); a configuration from before C112 without `admin_user` is asked for it once; `ssh_port` 22 and `ui_port` 8484 (App. I.1). (Before C112: `host` and `ssh_port` from `ssh.exe -G tidysafe-admin`.)
3. **Mac host key:** (C112) if `config.json` has no `host_key` yet: if `known_hosts` has an entry for `host` (a PC set up with `setup-ssh.ps1`), it is used as before; otherwise setup connects and shows the Mac's `ssh-ed25519` host key fingerprint (`SHA256:…`) on the page *Is this your Mac?*; only *Both are the same* pins it. Before C112 only this: the `ssh-ed25519` entry for `host` (`[host]:port` if the port is not 22) in `%USERPROFILE%\.ssh\known_hosts`, parsed with `ssh.ParseKnownHosts`; hashed names (`|1|salt|hash`, as `knownhosts.HashHostname` writes them) are matched with each line's salt (HMAC-SHA1); a `@revoked` line for the host stops setup. It is stored in `config.json` in `authorized_keys` format. No such entry → stop: "run `scripts\setup-ssh.ps1` first". The tunnel never trusts an unknown key. **Changed key** (C81): if the Mac presents a key other than the pinned `host_key` (setup reads it from the SSH handshake, without logging in), setup explains that the Mac's identity has changed, which is expected after the Mac was reinstalled or replaced and otherwise a warning sign, and shows both SHA-256 fingerprints and the command that shows the fingerprint on the Mac (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`, run at the Mac itself). Only after *Both are the same* does setup store the new key in `config.json` and replace the host's line in `known_hosts`; otherwise it stops and the app stays *Blocked*. `setup-ssh.ps1` is needed only for the first setup of a PC.
4. **Key:** if `key.dpapi` is missing, generate a new ed25519 key pair. The private key is stored with DPAPI (§20.6), the public key in `pc-tunnel.pub` (comment `tidysafe-pc@<COMPUTERNAME>`).
5. **Probe:** tunnel login through the embedded client. Then the hand-over (step 6) runs only if the key is not accepted or no token is stored; otherwise setup goes on with step 8.
6. **Hand-over to the Mac** (a maintenance run, §20.3.1; before C111 with `scp.exe`/`ssh.exe`):
   - copy `pc-tunnel.pub` to `~/tidysafe-install/pc-tunnel.pub` (if the key was not accepted) and create `~/tidysafe-install/pc-wants-token` (if no token is stored);
   - copy the kit (§20.3.1); if no settings are in force there, the page *Settings for TidySafe* shows `~/tidysafe-install/policy.yaml` (from the example) before the first installation (GUIDE-install A8), checked with the program of the kit; then the installer runs as in §20.3.1 (`GUIDE-install.md` B2). Setup also offers this when key and token are fine but the versions differ, unless the Mac has the newer one: then the result only says so (C134). There, *Cancel* leaves the Mac as it is and setup goes on. The installer adds the key and creates a token because of `pc-wants-token` (§20.2). After a cancelled or failed run, the next one continues here.
7. **Token:** the token is of this PC only. If `~/tidysafe-install/api-token` exists on the Mac, read it, check its form (`ts_` and at least 20 characters of `[A-Za-z0-9_-]`), store it with DPAPI in `token.dpapi` and delete it on the Mac. *Update the Mac…* and *Edit Mac settings…* with the installer do the same when the token of this PC does not work before the run (also after an update from before C137, when all PCs had one token): they write `pc-wants-token`, fetch the token at the end, and the running app takes it over by itself (§20.4.3).
8. **Connection test** through the embedded client: tunnel, `GET /v1/anchor`, `GET /v1/summary` with the token. "Connection OK (seq N)" or the exact cause and its fix: Mac not reachable; host key differs; key not authorized (installer not run yet); token rejected or the Mac from before C137 (setup then fetches a new one, as with `--new-token`); API port refused (daemon not running, or `ui_port` ≠ `ui.bind`). Setup stops on a failure; nothing after this step runs.
9. **Integration** (`HKCU` only): Run entry, protocol `tidysafe:`, shortcuts (the Start menu one with the app ID and the toast activator ID, §20.7.4), a test notification. After the shortcuts, setup tells Windows to read the icons of the program and the shortcuts again (`SHChangeNotify`, C198); otherwise the desktop can keep the icon of the version before.
10. **Start** the installed app: *Open TidySafe* on the result page opens the window, *Close* only starts the app in the tray. A running app is asked to quit before that if its key, token, address or program changed.

Steps 6 and 7 log in as the admin user (§20.3.1); step 2 reads OpenSSH's config file only if there is one. Setup, the maintenance runs and the running app use no ssh-agent (D30, C111).

**Options:**
- `--new-token`: delete `token.dpapi`, then steps 5–8; the installer creates a new token, which replaces the old one of this PC on the Mac.
- `--new-key`: generate a new key, then steps 5–8. The installer replaces the PC's old line in `authorized_keys` (same comment, §20.2 step 4).
- `--plan`: see above.

**Several PCs:** each PC has its own key (one line each in `authorized_keys`) and its own token (one entry each in `secrets.yaml`). Every paired PC has window and notifications. One PC is shut out alone with `uninstall.sh --scope pc --pc NAME` (§20.3.3, `GUIDE-install.md` Part E).

**What is on the PC afterwards**

| Item | Where | Purpose |
|---|---|---|
| `tidysafe-pc.exe` | `C:\Program Files\TidySafe\` | the app; also setup and uninstall |
| `config.json` | `%LOCALAPPDATA%\TidySafe\` | address, ports, pinned host key, settings (App. I.1); no secrets |
| `key.dpapi`, `pc-tunnel.pub` | same | tunnel key (private part with DPAPI) |
| `token.dpapi` | same | token of this PC, DPAPI |
| `state.json` | same | poller state (App. I.2) |
| `anchors.log` | same | journal anchors (§20.5); deleted only with the app (§20.3.3) |
| `app.log` | same | log, 1 MiB × 2, no secrets, no document data |
| Run entry | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\TidySafe` | `"<exe>" run --logon` |
| Protocol `tidysafe:` | `HKCU\Software\Classes\tidysafe` | command `"<exe>" open --note`, **without `%1`**: whatever URL a web page or program passes, the only effect is *Open*, as after a click on a notification (§20.4.6) |
| Shortcuts "TidySafe" | Desktop, Start menu | `"<exe>" open`; the Start menu one also carries the app ID `TidySafe.PC` and the toast activator ID that toasts need (§20.7.4) |
| Installed apps | `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\TidySafe` | the entry in *Settings → Apps*; its *Uninstall* runs `"<exe>" uninstall` (§20.3.3, C146) |

No service, no scheduled task, no script.

**Uninstall:** §20.3.3.

#### 20.3.1 Maintenance runs: the Mac from the PC (C111–C113)

A **maintenance run** is a run of `tidysafe-pc.exe` in a process of its own that logs in to the Mac as the admin user: the hand-over of setup (step 6), **Update the Mac…** (`tidysafe-pc.exe mac-update`), **Edit rules…** (`tidysafe-pc.exe edit-rules`) and **Edit Mac settings…** (`tidysafe-pc.exe edit-settings`). The tray items start it as a new process; the resident app itself never logs in as the admin user.

They all run in the **maintenance window** (D35, C136), as does uninstall. There is no console and no Notepad.

- **One at a time** (mutex `Local\TidySafePCMaintenance`). A second start brings the open window to the front. If it was asked for something else, the window says "Finish this first".
- **Layout:** title, one sentence, content, buttons at the bottom right; exactly one primary button. At least 760 × 560, resizable, sharp at every scaling, high contrast supported.
- **Keyboard:** everything without a mouse. Enter = primary button, Esc = *Cancel*. This includes *Install* on the overview, but an Enter that is still held down from the page before does not count (C262). Before an older version is installed or TidySafe is removed, Enter does nothing until the user has moved to a button (C82).
- **Words:** no commands, paths or section numbers in the main text; they are allowed in *Details*. Text from the Mac is shown as text only.
- Network and disk work never runs on the window's thread.
- **Sign in:** Mac, user and a password field. A wrong password is said in the same place; after three the run ends. "The Mac is not reachable" and "The Mac's identity has changed" are pages of their own with what to do. The field is read once into bytes and overwritten; the bytes are cleared as soon as the installer has them.
- **Overview:** the versions, *What changes* (only what differs from the Mac as it is), *Already set up, only checked (n)*, *Names from your settings*, warnings. Nothing to change → the button is *Repair*. An app older than the Mac → a warning, and the button *Install older version* is not the primary one.
- **Progress:** one list of steps for the whole run (C140), with headings: *Sign in to the Mac*, *Copy TidySafe to the Mac*, the steps of §20.3.2, *Test the connection*; setup has more before and after them (§20.3). A question has a page of its own; afterwards the list is there again with everything that happened. *Try again* starts a new list. The running step scrolls into view. An editor that only signs in shows that alone. *Details* and *Stop…* are there from the start of the installer on. Each step has a sign and, for screen readers, a word (open, running, done, warning, failed, not needed). A running step shows its time after 10 s. *Details* shows the raw output with *Copy*; it is not saved, because it can hold account names. Windows does not go to sleep, and logging off is announced as blocked. *Stop…* and the close button ask first, then send Ctrl+C.
- **Question in between** if macOS blocks the external disk (B3): the steps at the Mac's screen, *Stop* or *Check again*.
- **Result:** *TidySafe is up to date*; *TidySafe runs, with n notes*; *Nothing was changed* with the reason; *The installation is not complete* with whether TidySafe runs now (asked with `tidysafe status`, not guessed); *The connection to the Mac was lost*. The last three offer *Try again*, and every result *Copy details*. After a run with steps the result stands below its list, which stays as it was, with the step that failed (C140): the title of the run stays at the top, and the window is scrolled to the title of the result (C142). Each line that says what works now has a check mark; the test notification is named there only if Windows took it.
- **A fresh installer for every run:** the whole kit is copied before each run, except `policy.yaml` and `rules.yaml`.

Common to all maintenance runs:

- **Login:** the embedded SSH client to `host:ssh_port` as `admin_user` (`config.json`), the pinned `host_key` only (a mismatch stops, as for the tunnel, C81). The password is asked for once, without echo. The password is kept in memory for this run only, never written and never logged; three wrong answers end the run.
- **Commands:** only fixed commands, each in its own session channel: write a file below `~/tidysafe-install` (`/bin/cat > <fixed name>` with the bytes on stdin; names from the kit or `pc-tunnel.pub`, `pc-wants-token`, `policy.yaml`, `anchors.log`), read `/usr/local/bin/tidysafe version`, `/usr/local/bin/tidysafe status`, read and remove `~/tidysafe-install/api-token`, read `/usr/local/etc/tidysafe/policy.yaml` and `~/tidysafe-install/policy.yaml`, `/usr/local/bin/tidysafe rules get`, `rules check --json`, `rules put`, `policy get`, `policy check` and `policy put` (JSON on stdin), for a first installation `~/tidysafe-install/bin/tidysafe policy check`, and run the uninstaller (§20.3.3), and run the installer: `/usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash ~/tidysafe-install/install.sh --settings in-force|new --app NONCE` with a PTY, the password written when the prompt `[tidysafe-sudo]` arrives, which the window does not show (sudo discards what arrives before it asks; without a prompt within 30 s the run ends), and the remote echo off. Only answers to `ask` are sent (§20.3.2); *Stop* sends Ctrl+C.
- **Kit:** `scripts\build-app.ps1` builds the Mac program first and embeds it with the kit files (`internal/pcsetup/kit/`, generated, not tracked); the PC program and the Mac program have the same version. Copying writes every kit file; `policy.yaml` and `rules.yaml` are written from the examples only if they are missing on the Mac (as `mac-kit.ps1` did).
- **Update the Mac…:** reads the Mac's version, says what a `yes` would do (C134): there is an update, with the dates of both versions; the Mac is up to date (installing again repairs it); this app is older than TidySafe on the Mac (warning); or TidySafe is not installed on the Mac yet. It copies the kit and runs the installer (`--settings in-force --app NONCE`), which waits for *Install* in the overview. The same item repairs an installation of the same version. `--settings` answers only the question about `policy.yaml`: `rules.yaml` is always the one in force, which *Edit rules…* changes (C132), never the copy in `~/tidysafe-install`.
- **Editor** (*Edit rules…*, *Edit Mac settings…*, the first settings of setup; `TextEditor` of safekit): a plain text field in Consolas without line wrap, for at most 512 KiB, with undo in several steps, line numbers, and colors for keys, texts in quotes, numbers and constants, and comments (C188; none in high contrast); line and column are shown. Tab inserts two spaces, because YAML forbids tabs, and indents several selected lines; Ctrl+Tab leaves the field; the field *Find* (Ctrl+F) highlights all places until it is empty again and shows how many there are and which one is selected ("5 found", "2 of 5", "Not found"); Enter, F3 and the arrow down go to the next place, with Shift or the arrow up to the one before; the X and Esc clear it (C189); the mouse wheel scrolls without an animation; Ctrl+S saves. **Unchanged text comes back byte for byte**; otherwise the kind of line ends and the last line end are those of the original. Messages and problems have a room of fixed height, so nothing moves; a longer list scrolls (C189). *Check* and *Save* list the problems; a click or Enter on *Line n* goes to that line. **What has changed is shown** (C189): *Unsaved changes* under the text, and a mark beside each changed line, wide and amber until it is saved, then narrow and green. *Save* keeps the editor open and says *Saved*; only an installation, which has a result page of its own, closes it. *Close*, Esc and the close button with unsaved changes ask *Save* / *Don't save* / *Cancel*; the editor stays open if the text cannot be saved, or was saved with a warning. In setup the buttons are *Cancel* and *Next*, and *Cancel* asks *Discard changes* / *Keep editing*. **Changed on the Mac meanwhile** (`conflict`): the text stays, and *Load again…* replaces it after a question; if the Mac already has exactly this text (the connection was lost after the save), it counts as saved. **Connection lost:** the text stays, and the next *Check* or *Save* asks for the password again; the connection is kept alive while the editor is open. **Nothing is written to the PC's disk**, because the settings hold IBANs.
- **Edit Mac settings…:** `policy get`, editor, then `policy check` and `policy put` (§17.2). Most settings count at once, without the installer. A change between `supervised` and `live` is asked first, with what the new mode does. Settings that need the installer (§7.4) are listed; after *Go on* the password is asked again (the editor may have been open for hours), the text is copied to `~/tidysafe-install/policy.yaml`, and the installer runs with `--settings new`, overview and progress. *Cancel* or a failed run leads back to the editor.
- **Edit rules…** (C132): `rules get`, editor with the next free rule ID above the text, `rules check --json` for *Check*, `rules put` for *Save*; the daemon checks, saves and records them (§14.5). No installer and no `sudo`: the admin user may use the control socket. If the daemon refuses for another reason (halted, stopped), the reason is shown and the text stays.

#### 20.3.2 The installer's lines for the PC app (C136)

`install.sh --app NONCE` reports to a program instead of a person; without the option it prints and asks as before, so it can be run by hand. `NONCE` is 32 random hex digits, new for every run; `--app` needs `--settings`.

Lines for the app begin with `@NONCE`, then fields separated by a tab. All other output is raw and only for *Details*: text from other programs, file names or documents cannot imitate such a line, because it does not know the nonce. Control characters in fields become spaces.

| Line | Fields | Meaning |
|---|---|---|
| `hello` | `1` | version of the protocol; another one → "Update the app" and stop |
| `plan` | `new` \| `same` \| `warn` \| `name`, text | a line of the overview; `new` is only what is missing or different on the Mac, `name` a name of an account or client number |
| `ask` | `confirm` \| `disk-access` | the script waits for one line |
| `step` | ID | the step begins, the one before is done |
| `ok`, `warn` | text | belongs to the current step |
| `info` | text | short text beside the running step, e.g. "3.1 GB downloaded" |
| `kept` | text | something stays on purpose (`uninstall.sh`, §20.3.3) |
| `todo` | text | something the user can do (`uninstall.sh`, §20.3.3) |
| `stop` | `no` \| `yes` (had it begun to change something?), reason | the run ends; the first `stop` counts |
| `done` | mode, signed `yes` \| `no` | everything is installed |

Answers are one line: `yes` to go on, or `stop`. An unknown `ask` is answered with `stop`. A run that ends without `done` or `stop` counts as stopped on the way if a `step` was seen, whatever its exit code is; exit code 0 without `done` is not a success. An error the script did not expect also ends with `stop` (traps `ERR` and, for errors inside functions, `EXIT`).

Steps, in this order: `prepare` Prepare the Mac · `program` Install TidySafe · `access` Give access to your documents · `verify` Check the access · `protect` Firewall and access for this PC · `model` Start the language model · `start` Start TidySafe · `pc` Connect this PC (only with `pc-tunnel.pub`). The app adds its own steps before and after them (§20.3.1).

The app's parser (`pcsetup/protocol.go`) has no I/O. It takes lines up to 4 KiB (a longer one is cut and never an event), keeps the last 4 MiB for *Details*, and removes control characters, ANSI sequences and characters that change the writing direction. Unknown lines are ignored.

**Why a shell script.** Nearly everything it does is a call of a macOS tool (`dscl`, `chmod +a`, `pfctl`, `launchctl`, `codesign`), which a Go program would call as well. The one fragile part, reading `policy.yaml`, is done by `tidysafe policy value` (§17.2). A Go installer could replace the script behind the same lines, without a change to the window. The script runs with the Mac's own bash 3.2, so its functions are tested there, too (`deploy/mac/install_test.go`).

**What remains.** The kit is copied again before every run, but a program that already runs as the admin user on the Mac could change it in the moment before `sudo`. Such a program could also wait for the user's next `sudo`, so this is not prevented.

#### 20.3.3 Remove TidySafe (C146)

**Where:** Windows *Settings → Apps → Installed apps → TidySafe → Uninstall*, *Settings → Remove TidySafe…* in the window (§18.6.6), or `tidysafe-pc.exe uninstall`. Not in the tray menu: it is done once and removes everything. It runs in the maintenance window and refuses to run as administrator, like setup.

1. **What:** *Only this PC* or *The Mac and this PC*. A PC that does not know its Mac has only the first.
2. **How:** for this PC a box *Also take away this PC's access on the Mac* (ticked; asks for the Mac password). For both the boxes *Save the history first* and *Also remove Ollama, Poppler and Tesseract* (not ticked), and a warning that the journal is deleted.
3. **The Mac first**, because the PC has the address and the login for it. `uninstall.sh` and, for both, the `tidysafe` program of the kit are copied; with *Save the history first* also `anchors.log`. The script runs as the installer does (§20.3.1, §20.3.2): `uninstall.sh --scope all --pc NAME --history yes|no --tools yes|no --app NONCE`, or `--scope pc --pc NAME --app NONCE`, which has no overview.
4. **Then this PC.** If the Mac was not cleaned up completely, this PC stays as it is and *Try again* continues. If the Mac cannot be reached or refuses the password, the user can remove this PC alone; the last page then has the command for the Mac.
5. **Last page:** what was removed, *What stays*, *What you can do yourself* (numbered, only what applies), and *Save as text…*, because the app is gone afterwards.

**On the Mac, everything** (steps `stop` Stop TidySafe · `documents` Keep your documents · `archive` Take back the access to the archive · `llm` Remove the language model · `system` Remove the program and its users · `files` Delete settings, keys and history · `check` Check that nothing is left):

- **No document is deleted** (I2). Before anything is deleted, what is in inbox, review, duplicates and trash is renamed into a new folder *TidySafe – not filed* beside the archive, on the same volume. If that or saving the history fails, the run ends there. If the archive's disk is away while unfiled documents are there, the run does not begin. Folders are removed only when they are empty. The upload folder in iCloud Drive goes only if it has no file.
- **Saved history:** `~/TidySafe history YYYY-MM-DD` of the admin user with `journal/`, `rules.yaml`, `policy.yaml` and `anchors.log`; the copy of the journal is compared before the original goes.
- **Removed:** the four launchd entries, the program, the pf rules, the SSH configuration, the certificate, the users and groups `tidysafe`, `tidysafe-llm` and `tidysafe-tunnel`, every access entry of the group `tidysafe` on the archive's disk, marker and probe folder, `/Users/tidysafe`, `/Users/tidysafe-tunnel`, `/usr/local/etc/tidysafe`, `/usr/local/var/tidysafe*`, the agent's log, `~/tidysafe-test` and, last, `~/tidysafe-install`. Entries that still belong to `tidysafe` get the admin user as owner. `rm -rf` is used only with fixed paths, never with one from the settings.
- **Stays, and is said:** Full Disk Access (macOS lets no program change it; the page is opened at the Mac's screen), Remote Login, no sleep, the Homebrew programs without the box, backups, TidySafe on other PCs. File ownership on the disk stays on without a word: it does no harm.
- **Second run:** the settings in force are copied to `~/tidysafe-install` first, and that folder goes only when nothing is left, so a run that stopped can be continued.
- The archive's files get a new change time (C69); the overview says so.

**On the Mac, one PC** (step `revoke`): its token, its line in `authorized_keys`, and what it left in `~/tidysafe-install` (`pc-tunnel.pub`, `pc-wants-token`, `api-token`), with which the installer would let it in again.

**On the PC:** the program goes first, in a process with administrator rights (`remove-program`, C138); without the permission nothing is removed. A running program cannot be deleted, so its file is moved to the TEMP folder of Windows, which deletes it at its next start. Then: notifications, Run entry, protocol, shortcuts, Windows' settings for the notifications (`HKCU\Software\Microsoft\Windows\CurrentVersion\Notifications\Settings\TidySafe.PC`) and for the tray icon (`HKCU\Control Panel\NotifyIconSettings`, the keys whose `ExecutablePath` ends with `\tidysafe-pc.exe`), and all files of the table above. The data folder goes if nothing else is in it. The entry in the installed apps goes last, only when nothing is left.

### 20.4 Lifecycle and tunnel

#### 20.4.1 Process

- One instance per Windows session (mutex `Local\TidySafePC`), with a hidden message window. `tidysafe-pc.exe open` and `quit` post a registered message to a running instance; `open` starts one (`run`) if none runs.
- GUI subsystem (`-H=windowsgui`): no console window. An error before the tray icon exists (the message window or the icon cannot be created) shows in a native message box titled "TidySafe" and ends the program, as DeskSafe's start errors do (its AR-6); every later error is a tray state (§20.4.4). Setup, uninstall and the maintenance runs have a window (§20.3.1) and no console (C136). `status`, `diag`, `version` and `setup --plan` only write: they attach to the caller's console (`AttachConsole(ATTACH_PARENT_PROCESS)`) or, if there is none, allocate one.
- **What a start without a command does** (I.3): not set up, or started from outside the install folder → `setup` (install, repair, update); otherwise → `open`.
- Closing the window does not stop the app. *Quit* in the tray menu stops it until the next logon or `open`.

#### 20.4.2 Start (`run`)

1. Read `config.json`; decrypt `key.dpapi` and `token.dpapi`. Failure (Windows password reset, copied profile) → state *Error: run setup again*, no network activity.
2. Tray icon (*Connecting*), supervisor.
3. After the first connect: anchor check (§20.5), first poll (§20.7.4).
4. With `--logon` and `open_at_logon` (default on, G6): the window opens at once and shows *Connecting* until the Mac answers (§18.4).

#### 20.4.3 The tunnel

- **Client:** `golang.org/x/crypto/ssh`; user `tidysafe-tunnel`; public-key authentication only, with the DPAPI key; `HostKeyCallback` = the pinned key (`ssh.FixedHostKey`), `HostKeyAlgorithms` `ssh-ed25519`; key exchange `mlkem768x25519-sha256`, else `curve25519-sha256`; ciphers AES-GCM and ChaCha20-Poly1305 only (also for the admin login, C121); connect timeout 10 s. **No session channel is ever opened**: the only channel is `direct-tcpip` to `127.0.0.1:<ui port>`, the one thing the tunnel user may do (I15).
- **Channels:** the window uses the live connection of the supervisor, never one of its own. At most 6 channels at once: 4 for the window, 1 for poller and anchor check, 1 in reserve. Requests carry `Host: 127.0.0.1:<ui port>` and the token. A new HTTP transport per SSH connection.
- **New token:** after a rejected token, or while the Mac is older than the app, the app reads `token.dpapi` again every few seconds. A token that a maintenance run has fetched is used at once, without a new start.
- **Keepalive:** global request `keepalive@openssh.com` (want-reply) every 30 s, reply within 10 s; any reply counts, including a failure reply (OpenSSH answers unknown requests that way; `SendRequest` then returns `false, nil`). 3 misses in a row → the connection is dead and closed. Any transport error ends it at once. TCP keepalive on. The Mac side ends dead sessions with `ClientAliveInterval` (App. H).
- **Reconnect:** at once, then after 1, 2, 4, 8, 16, 30, 60 s (cap 60 s, ±20 % jitter). Reset after a connection that lasted ≥ 30 s, on *Reconnect now*, on resume and on a network address change.
- **Sleep:** on resume (`WM_POWERBROADCAST`/`PBT_APMRESUMEAUTOMATIC`) the connection is rebuilt and a 2-minute grace period starts before *Offline* is shown.

| Cause | Detected by | Behavior |
|---|---|---|
| Mac off, asleep, unreachable | dial timeout, refused, no route | *Offline*; backoff |
| Host key differs | host key callback | *Blocked*, **no retry**; one notification: "The Mac's identity has changed. If the Mac was reinstalled or replaced, run setup. Otherwise do not connect: someone may be between this PC and the Mac." Only `setup` clears it, after the user confirmed the new key (§20.3 step 3, C81) |
| Key not authorized | authentication failure | *Error*; retry every 5 min; one notification |
| Daemon down | `direct-tcpip` refused, or 3 failed polls in a row | tunnel stays up; *Daemon down*; while it lasts, the poller asks every 15 s if `poll_interval_seconds` is longer, so the state ends within 15 s after the daemon is back (after a Mac restart it took up to 2 minutes, C80) |
| Token rejected | HTTP 401 | *Error*; one notification after the second refusal in a row, then none until a poll succeeds (while the installer runs, the Mac can know the new token before the PC) |
| Mac older than the app | HTTP 404; a lower API number | *Mac older than the app*; the poller asks every 15 s |
| Mac newer than the app | a higher API number | *Mac newer than the app*; the poller asks every 15 s |

#### 20.4.4 States

| State | Icon | Meaning | Notification (tag, §20.7.4) |
|---|---|---|---|
| Connected | green dot | tunnel up, last poll ok, no warning or critical item | – |
| Attention | amber dot | ≥ 1 `warning` item (§19.3) | once when an item appears (`attention`) |
| Critical | red, cross | ≥ 1 `critical` item, or an anchor mismatch | when it appears, then every 60 min while active (`attention`) |
| Connecting | amber dot | starting, or reconnecting within 2 min | – |
| Offline | red, cross | no tunnel for > 2 min | once after 10 min ("Mac not reachable since HH:MM"); "Connection restored" afterwards, only if the first was shown; both `connection` |
| Daemon down | red, cross | tunnel up, daemon does not answer | once after 10 min (`connection`) |
| Mac older / newer than the app | amber dot | the API numbers differ (§18.3.2); the window shows what to do, notifications go on | – |
| Blocked / Error | red, cross | host key, key, token, unreadable data | once per cause (`error`); tooltip names the fix |

The icon is the program icon with one of three marks (C199): green for all fine, amber for wait or have a look, red for does not work or needs you now. The tooltip, the menu and the window name the exact state.

Priority: Blocked/Error, Offline/Daemon down, Critical, Attention, Connected. **A dead tunnel is always visible**: the icon changes within about 2 minutes and a notification follows after 10 (this was silent with the C59 notifier).

#### 20.4.5 The window without a connection

The window stays as it is, with a bar on top that says what is wrong and what to do (§18.4). What the user has typed stays; buttons that need the Mac wait until it is back.

#### 20.4.6 *Open*

Tray click, menu, shortcut, `open`, protocol, notification click:

1. **The window comes to the front**, restored if it was minimized, on the page it shows. If there is none, a new one opens on the Dashboard. This never waits for the network.
2. A click on a notification (`open --note`, balloon) does the same; if the last notification was about a document that waits, the window goes to the Dashboard.
3. Beside it, if the tunnel is up: anchor check (§20.5) and a poll. If the anchor check succeeded: poller `last_seq` = tail (what the user is about to see is not announced again, §20.7.4).

*Edit PC settings…* in the tray menu (C241) brings the window to the front on *Settings → PC*, or opens it there. It does not leave a dialog or an action that runs. Step 3 is left out: the user does not see there what is new, so it is still announced.

### 20.5 External anchor

- The app keeps `%LOCALAPPDATA%\TidySafe\anchors.log` (lines `<ISO time> <seq> <hash>`), outside any git repo.
- After the first connect of a run and at every *Open*, it reads the last line of `anchors.log` `(s, h)` and requests `GET /v1/anchor` (the tail, `{"seq","hash","ts"}`) and, if `s ≤ tail`, `GET /v1/anchor?seq=s`.
  - **Mismatch** if the hash for `s` ≠ `h` (record rewritten) or `tail < s` (truncation; `/anchor?seq=s` answers 404): message box "journal anchor mismatch at seq s — run `tidysafe verify-log` on the Mac", state *Critical*, `app.log`. Restoring the Mac from a backup causes this too (`GUIDE-install.md` Part D).
  - Then it appends the tail anchor, so each mismatch is reported once; *Critical* ends at the next check without a mismatch.
  - A network error, 429 (the daemon allows 10 anchor requests per minute) or 503 is **no** mismatch: the check is skipped and nothing is appended. An empty or missing `anchors.log` only gets the tail appended.
  - Line format, unchanged from C59 (`verify-log --anchors-file` reads it): `<RFC 3339 time> <seq> <hash>`; unreadable lines are skipped and logged.
- The daemon reads an older record from the journal, not from the index: the file of its month up to the record, checked line by line (canonical form, hash, chain). The hash of a record covers every record before it, so comparing it is enough here; `verify-log` and `doctor` read the whole journal (C147).
- **Limitation:** a fully compromised daemon could answer consistently. For an independent check, copy `anchors.log` to the Mac and run `tidysafe verify-log --anchors-file anchors.log`, which reads the journal directly.

### 20.6 Security properties

- **I15 unchanged:** the tunnel user can only forward to `127.0.0.1:<ui port>`; no shell, TTY, agent or X11 forwarding, no password login; `authorized_keys` and the sshd config are root-owned. The resident app opens no session channel, so `ForceCommand` is never reached.
- **Key at rest (D30):** the ed25519 private key exists only as a DPAPI blob (`CryptProtectData`, user scope, `CRYPTPROTECT_UI_FORBIDDEN`, a fixed app-specific entropy constant that never changes, or existing blobs become unreadable); it is never written in clear text and held in memory only while the app runs. A copy of `key.dpapi` is useless on another PC or Windows account. Compared with C59 (passphrase key in the Windows agent) the independent passphrase is replaced by the Windows logon. A logged-in, compromised session could use the key either way (the agent signs for any process of the user); it still faces the restricted forward and revocation.
- **Host key** pinned; a mismatch is a hard stop without retry.
- **Token instead of a password** (C137): the password protected the port the app opened on the PC, which every program could reach. That port is gone. What remains is the tunnel, which needs the key of this PC. A program running as the same Windows user could read a saved password as well as a token, so a password adds nothing. The token has 256 random bits, is stored with DPAPI and is different on every PC, so one PC can be shut out alone, and the journal names the PC (`pc:<name>`). What needs more than the token keeps the Mac password: settings, rules, installation, and so also switching to `live`.
- **Network peers of the app (I17):** the paired Mac's SSH port, and through the tunnel only `127.0.0.1:<ui port>`. No update check, no telemetry. The daemon still makes no outbound connections (I11).
- **Binary:** in `C:\Program Files\TidySafe` (C138), unsigned; a program running as the same user cannot replace it without administrator rights. It could still change the user's Run entry and shortcuts or read what DPAPI protects for the user.
- **Revocation:** remove the PC's line from `authorized_keys` and its token (`tidysafe secrets remove pc-token NAME`) on the Mac. Both count at once for new connections and requests.

### 20.7 App window and notifications

#### 20.7.1 App window

The window is specified in SPEC-gui §18.4: its size and place, the bars, the pages. It is a window of `tidysafe-pc.exe` itself, with the program's icon, and it is the place to check what happened: the Dashboard (default), *Documents*, the *Log* and the timeline of each document (§18.6, C103).

#### 20.7.2 Tray icon and menu

- Click: *Open*. Right click: **Open TidySafe** (default) · status line (disabled; e.g. "Connected · seq 1046", "Offline since 09:12 — retrying") · *Reconnect now* · *Open window at logon* ✓ · *Show notifications* ✓ · *Edit rules…* · *Edit Mac settings…* · *Edit PC settings…* (the window on *Settings → PC*, §20.4.6, C241) · *Update the Mac…* (the other three are maintenance runs, §20.3.1, C111, C113) · *Open log* (`app.log` in the default program for text files) · *About* (PC and Mac version as dates, C134, the Mac's from the last poll) · *Quit*.
- Tooltip: state and counts, e.g. "TidySafe — connected · 2 to review" (≤ 127 characters). An icon update Windows refuses (`Shell_NotifyIconW` may, while Explorer is busy) is tried again every second for up to 30 s, and the icon is added again if it is gone; refusal and recovery are logged (C98).
- Win32 through `golang.org/x/sys/windows` only (`Shell_NotifyIconW` version 4, popup menu, icon re-added on `TaskbarCreated`); no tray module (D8). Icons are embedded (App. I.4).

#### 20.7.3 `GET /v1/summary`

Query `after` (optional, integer ≥ 0). Without `after`, the range is empty and only the tail and attention are returned (used to initialize the poller). Response:

```json
{
  "api": 1,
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

- `GET /v1/summary?after=<last_seq>` every `poll_interval_seconds` (default 10, minimum 5; C227), and at once after each (re)connect and each *Open*.
- **First run** (no `state.json`): one call without `after`; store `last_seq = tail_seq` and the active kinds; show nothing.
- **Summary notification** (tag `summary`): non-zero counts → "TidySafe: 3 filed · 1 to review", body with the split by rule, archive, model and user; in `dry_run` "3 would be filed · 1 would need you" and "Dry run: nothing was moved". At most one per `notify_min_interval_seconds` (default 600); counts accumulate until shown. An upload without a result shows nothing yet, and the first results wait up to 2 minutes while other uploads are still being read, so that one notification names them all (C225).
- While the Mac refuses the token, the poller asks every 2 minutes only. The same failure is logged once, and `state.json` is written only if it changes.
- **Attention** (tag `attention`): `critical` → when it appears and every 60 min while active; `warning` not active at the previous poll → once; `info` → none.
- Connection notifications: §20.4.4 (tags `connection` and `error`). HTTP 401: §20.4.3. Other errors: `app.log`, and they feed *Daemon down*.
- Notifications carry counts and kinds only (title ≤ 63, text ≤ 255 characters). *Show notifications* off: none, states stay. Do not disturb (focus assist) holds them back, because Windows applies it to every notification. Each one is logged in `app.log` with Windows' answer (*shown as toast*, *shown as balloon*, or a warning with the error), because a dropped notification leaves no other trace (C78).
- **Toasts** (C79), so that notifications stay in the Windows notification center until the user clears them; tray balloons only show briefly. Requirements for an app without an installer package (App. I.5): the Start menu shortcut carries the app ID (`System.AppUserModel.ID` = `TidySafe.PC`) and the toast activator ID (`System.AppUserModel.ToastActivatorCLSID` = `{45CBEFBA-EA7D-4198-983E-F7B0D0399D42}`, fixed; Windows needs it to keep the toast in the notification center, and no COM activator is registered for it), both written by setup (§20.3 step 9). The app sends each notification through `ToastNotificationManager.CreateToastNotifier("TidySafe.PC")`, built from a fixed `ToastGeneric` template: title and text (XML-escaped), `launch="tidysafe:open"` with `activationType="protocol"`, so that a click, also hours later from the notification center, is *Open* through the registered protocol (§20.3) and needs no running app; `tag` = the kind (`test` for the test notification of setup and `test-notify`) and `group` = `TidySafe`, so that a newer notification of the same kind replaces the older one (for example "Connection restored" replaces "Mac not reachable"). The notification center shows the shortcut's icon (the application icon, up to 256 px) and its name "TidySafe". No image file, no sound setting, no buttons.
- **Fallback:** Windows accepts a toast without an error also when it will not show it (no Start menu shortcut with the app ID), so the app does not wait for an error: before each notification it checks that the Start menu shortcut exists and carries the app ID and the toast activator ID (read through `IPropertyStore`). If not, or if a WinRT call fails, the app shows the same notification as a tray balloon and logs why; it tries toasts again for the next notification. If the notifier reports that the user or a policy turned TidySafe's notifications off (`ToastNotifier.Setting` other than `Enabled`; before the app ID's first toast Windows has no entry for it and the query fails, which does not stop the toast), the app sends no balloon either and logs it once: that is the user's choice, like *Show notifications* off. The balloon (`NIF_INFO`) shows the *Connected* icon at the large-icon size (`NIIF_USER | NIIF_LARGE_ICON` with the 128 px image, at least `SM_CXICON`, C76, C77); a click is *Open*. Windows drops a balloon without an error if the large icon is smaller than `SM_CXICON`, and also if `NIIF_USER` is combined with `NIIF_RESPECT_QUIET_TIME`, so that flag is not set (C76).
- The poller never moves the seen cursor (§19); only *Open* sets its `last_seq` (§20.4.6).

#### 20.7.5 Token

- The daemon still makes no outbound connections (I11); the PC pulls through the tunnel.
- The token grants the whole API (§18.3): reading, filing, undo and rules. Someone needs the key of the PC too. It does not grant what needs the Mac password (§20.6).
- Stored with DPAPI; it crosses the network once, over the admin login, and is deleted on the Mac after the hand-over (§20.3 step 7). Never logged.

### 20.8 Shared with DeskSafe

`tidysafe-pc.exe` and DeskSafe are both Windows programs with one window. The parts they have in common are built the same way, so a fix found in one applies to the other (D25). The window toolkit is shared in the module safekit (RF-70). Other code is copied with an origin note in the file header; a change to the DeskSafe original is made to the copy too, and a fix found in the copy goes back to DeskSafe (DeskSafe's SPEC-gui, section 7 and decision 14, says the same). The controls of the window began in RestoreSafe (§18.4).

| Part | Both programs | DeskSafe | TidySafe |
|---|---|---|---|
| Look | the reduced look: colors, cards, spacing, Segoe UI Variable | `widget` of safekit | §18.4, `widget` of safekit |
| Data folder | `%LOCALAPPDATA%\<Name>` (local, not roaming); JSON files written atomically (temp file in the same folder, then rename) | AR-7, `settings.json` | App. I, `config.json`, `state.json` |
| Process | GUI subsystem (`-H=windowsgui`), no console; start errors in a native message box | AR-6 | §20.4.1 |
| Windows resources | the tool `winres` of safekit makes icon, manifest and version information from `winres/winres.json` at each build | `winres/`, README *Version and releases* | App. I.4 |
| Manifest | `asInvoker`, Windows 10 minimum, per-monitor DPI awareness v2, Common Controls 6, long paths | safekit `docs/SPEC-winres.md` | App. I.4 |
| Windows APIs | `golang.org/x/sys/windows` (and `…/registry`) only; no cgo, no DLL beside the exe | section 7 | App. I.5, §4.5 |
| Build | `go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=…"`, version with the time of the commit (§4.4, C134, C192), the same scripts | `scripts/build-*.ps1` | §4.4 |
| Platform | Windows 10/11, amd64 only (no arm64 build) | `scripts/build-app.ps1` | D7, App. I (TidySafe needs 1809+ for its OpenSSH client) |
| Go version, licence | Go 1.27, GPL-3.0 | | D25 |
| Licences of others | the list `THIRD_PARTY_LICENSES`; the ZIP has `licenses` with the texts of the Go modules as built | `go tool licences` (safekit) | the same (both programs), §4.5 |

Deliberately different:

| Topic | DeskSafe | `tidysafe-pc` | Why |
|---|---|---|---|
| Window | native window since 2026-12-24, no port; its pages are part of the program | native window, no port (D36); its pages get their data from the Mac | both without a browser engine; only the source of the data differs |
| Instances | several | one per Windows session (§20.4.1) | one tunnel, one tray icon |
| Lifecycle | ends with its window | resident in the tray from logon | it watches the Mac while no window is open |
| Settings file | an implausible value means the default; never stops the start | unknown keys or values out of range → *Error* naming the key (App. I.1) | `config.json` holds the pinned host key; a silent default could hide a mistake |
| Open window | each start opens a window | *Open* brings an open TidySafe window to the front (§20.4.6) | one resident app opens it from many places: tray, shortcut, notifications (C89) |

---

# Appendices

## Appendix I — PC files

The program is built on the PC (D28): `scripts\build-dev.ps1` writes `sandbox\tidysafe-pc.exe` (windows/amd64, `-H=windowsgui`) next to `sandbox\tidysafe` (darwin/arm64, §4.4). Requires Windows 11 (or Windows 10 1809+), amd64. The admin login of `scripts\setup-ssh.ps1` (OpenSSH client and agent) is needed for setup only.

### I.1 `config.json`

Written by `setup` on the first run; later runs add missing keys and update only `host_key` (§20.3 step 3), so hand edits stay. The window changes it in *Settings → PC* (SPEC-gui §18.6.6, C232); `show_notifications` and `open_at_logon` also change through the tray menu. Such a change counts at once. The app reads the file at start; after a hand edit, *Quit* and start it again. Unknown keys or values out of range → *Error* naming the key. `config.json` and `state.json` are written atomically (temp file in the same folder, then rename), as DeskSafe's `settings.json` (§20.8).

| Key | Default | Meaning |
|---|---|---|
| `v` | `1` | schema version |
| `host`, `ssh_port` | from the admin host (`ssh -G tidysafe-admin`) | Mac address (D16) |
| `ui_port` | `8484` | the port of `ui.bind` on the Mac; 1024–49151. Nothing listens on the PC |
| `host_key` | from `known_hosts` | pinned Mac host key |
| `admin_host` | `tidysafe-admin` | the `Host` block of `~/.ssh/config` whose values setup offers as defaults (before C112: the SSH host of setup) |
| `admin_user` | asked by setup | the admin's short name on the Mac, for the maintenance runs (§20.3.1, C111, C112) |
| `poll_interval_seconds` | `10` | 5–3600; `120`, the default before C227 that setup wrote into every file, counts as `10` |
| `notify_min_interval_seconds` | `600` | summary notifications |
| `offline_notify_after_seconds` | `600` | §20.4.4 |
| `show_notifications` | `true` | |
| `open_at_logon` | `true` | G6 |
| `archive_folder` | none | the archive folder on a server (`\\server\…`) that the user has agreed to open folders below (SPEC-gui §18.7); written by *Open folder* |
| `move_back_folder` | none = the Downloads folder of Windows | full path of the folder for documents moved back (SPEC-gui §18.7, C231); written by *Settings → PC* |

`TIDYSAFE_PC_DATA` overrides `%LOCALAPPDATA%\TidySafe` for tests only; the mutex, the Run entry and the protocol stay the same, so it is no way to run a second instance.

### I.2 `state.json`

`{"last_seq": 1046, "attention": ["review_open"], "last_summary_balloon": "<time>", "last_critical_balloon": {"<kind>": "<time>"}, "auth_warned": false, "window": {"x": 100, "y": 80, "width": 1000, "height": 900, "maximized": false}, "columns": {"documents": [130, 180]}}`. `window` and `columns` are the place of the window and the column widths of its tables (SPEC-gui §18.4, §18.5; numbers only). Rebuildable; without it the next poll is a first run and the window opens at its usual size.

### I.3 Commands

| Command | Effect |
|---|---|
| (none) | not set up, or started from outside the install folder → `setup`; otherwise `open` (§20.4.1). So double-clicking a new `tidysafe-pc.exe` updates the installed app |
| `setup [--new-token] [--new-key] [--plan]` | §20.3 |
| `mac-update` | *Update the Mac…*: a maintenance run in the maintenance window (§20.3.1) |
| `edit-rules`, `edit-settings` | *Edit rules…*, *Edit Mac settings…*: maintenance runs with the editor (§20.3.1) |
| `run [--logon]` | the resident app (Run entry) |
| `open`, `quit` | §20.4.1 |
| `open --note` | *Open* after a click on a notification (§20.4.6); the command of the protocol `tidysafe:` |
| `status` | what is installed and whether it runs, the configuration with the host key's fingerprint, whether key and token can be read, the poller's `last_seq` and active kinds, and the last lines of `app.log` (the running app's states); no secrets |
| `diag` | the checks of the connection test (§20.3 step 8) with the exact cause, over its own SSH connection; works while the app runs |
| `test-notify` | one test notification as a toast; `test-notify --balloon` as a tray balloon (the fallback, §20.7.4) |
| `uninstall` | *Remove TidySafe…*: §20.3.3 |
| `install-program`, `remove-program` | the steps of setup and uninstall with administrator rights (§20.3 step 1, C138), started by them only; no window, the exit code is the Windows error |
| `version` | version, commit, Go version |

### I.4 Resources

Embedded tray icons (`connected`, `attention`, `error`; §20.4.4 says which state has which, C199) and `program`, without a mark, for the balloon, as `.ico` files with PNG images in `deploy/pc/icons/` (package `icons`, `go:embed`), at 16 to 128 px (96 and 128 for the balloon, §20.7.4). They are drawn by `go run deploy/pc/icons/gen.go`: the program icon, from its largest picture, with a green or amber dot or a white cross on red; the generator runs by hand when the design changes. The application icon is `assets/icon/TidySafe_light.ico`, 16 to 256 px, a folder with a check mark in the style of the icons of RestoreSafe and DeskSafe; its drawing (SVG) and three pictures of it are beside it, the only PNG files in the repository (§4.3). Application icon, manifest and version information come from `winres/winres.json`, in the same form as in DeskSafe and RestoreSafe (§20.8, C192). The tool `winres` of safekit makes them; its `docs/SPEC-winres.md` says what the manifest holds. The version information has `FileDescription` "TidySafe", `ProductName` "TidySafe" and `OriginalFilename` "tidysafe-pc.exe" (Windows shows `FileDescription` as the sender of fallback balloons; toasts show the Start menu shortcut's name and icon, §20.7.4). The build scripts write the resource file `cmd/tidysafe-pc/rsrc_windows_amd64.syso` anew each time; Git ignores it, and a plain `go build` has no icon and no manifest.

### I.5 Windows APIs (verify on Windows 11)

DPAPI `CryptProtectData`/`CryptUnprotectData`; `Shell_NotifyIconW` (icon identified by window handle and `uID`, **not** by `NIF_GUID`, which binds the icon to the program path), `CreateWindowExW`, `TrackPopupMenu`, `RegisterWindowMessageW("TaskbarCreated")`; `WM_POWERBROADCAST`; `NotifyAddrChange`; `ShellExecuteW`; `IShellLinkW` (shortcuts, COM) and its `IPropertyStore` (`PKEY_AppUserModel_ID`, `PKEY_AppUserModel_ToastActivatorCLSID`, C79); `SHChangeNotify` (new icons after an update, C198); WinRT through `combase.dll` (the thread initialized with `CoInitializeEx` as multithreaded, which is what `RoInitialize` does; `RoGetActivationFactory`, `RoActivateInstance`, `WindowsCreateString`/`WindowsDeleteString`) for `Windows.UI.Notifications.ToastNotificationManager` (`CreateToastNotifierWithId`, `IToastNotifier.Setting`, `History.ClearWithId` on uninstall), `ToastNotification` (`Tag`, `Group`) and `Windows.Data.Xml.Dom.XmlDocument` (`LoadXml`), called through their vtables like the COM interfaces; `CreateMutexW`; `AttachConsole`/`AllocConsole` (`status`, `diag`); `RICHEDIT50W` from `Msftedit.dll` (editor and details), `SetThreadExecutionState`, `ShutdownBlockReasonCreate` (progress, C136); `IsIconic`/`ShowWindow(SW_RESTORE)`, `SetForegroundWindow` (*Open* fronts the window), and `AllowSetForegroundWindow` in the short-lived process that hands *Open* to the running app, so that the app may give the window the focus; `GetTokenInformation(TokenElevation)` (refuse elevated setup); registry `HKCU` only. Not through Windows: the host key comes from `known_hosts` with `ssh.ParseKnownHosts`, `knownhosts.Normalize` and an HMAC-SHA1 check of hashed names. All through `golang.org/x/sys/windows`, no cgo.

### I.6 `%USERPROFILE%\.ssh\config` (repo: `deploy/pc/ssh_config.example`)

Only the admin login is needed; the app makes its own tunnel connection (§20.4).

```sshconfig
# Admin login: installs and updates TidySafe from the PC (GUIDE-install.md B1, B2), pairs the PC
# app once (SPEC 20.3) and, during development, runs test binaries (SPEC D28). Replace ADMIN.
Host tidysafe-admin
    HostName 10.10.10.10
    User ADMIN
    IdentityFile ~/.ssh/tidysafe_admin
    IdentitiesOnly yes
    StrictHostKeyChecking yes
    ServerAliveInterval 30
```
