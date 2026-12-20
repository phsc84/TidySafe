# TidySafe on the Mac — complete guide

Everything that has to be done **on the Mac**, from an empty Mac to a running TidySafe, and
everything later: updates, changes, backup, moving to another Mac, removal. If a step is not
here, it is not needed.

- **Part A** is done once per Mac. **Part B** installs; the same command updates later.
- Commands in blocks marked **PC** are typed in PowerShell on the PC. Blocks marked **Mac** are
  typed in a session on the Mac: `ssh -t tidysafe-admin`.
- **Screen** means: at the Mac's own screen (or with Screen Sharing); macOS does not allow it
  from outside.

**Values used below.** Replace them with yours:

| Value | Example |
|---|---|
| Mac admin user | `ADMIN` |
| Mac address, host name in the PC's SSH configuration | `10.10.10.10`, `tidysafe-admin` |
| Disk with the archive | `/Volumes/Data` |
| Archive folder | `/Volumes/Data/Archive` |
| TidySafe's own folder (inbox, review, duplicates), on the same disk | `/Volumes/Data/tidysafe` |

**Overview**

| Step | What | Where | Password |
|---|---|---|---|
| A1 | macOS settings: updates, FileVault, stay logged in | Screen | yes |
| A2 | Remote Login and access from the PC | Screen, PC | yes |
| A3 | Homebrew (one command) | Mac | yes |
| A4 | Ollama and the language model: by the installer | – | – |
| A5 | Disk: APFS, a backup first | Mac | – |
| A6 | Archive reachable from the PC | Screen | – |
| A7 | iCloud Drive on | Screen | – |
| A8 | Settings: `policy.yaml`, `rules.yaml` | Mac | – |
| A9 | Certificate for the signature: by the installer | – | – |
| B1–B3 | Build, install, allow the disk | PC, Screen | yes |
| B4 | Check | PC | – |
| B5 | With the first stable release: switch to filing with your approval | PC | yes |
| B6 | The PC: TidySafe app (tray, window, notifications) | PC | yes |
| B7 | Go-live checks, before B5 | PC | yes |

---

## Part A — once per Mac

Most of what a Mac needs, the installer (B2) sets up by itself and lists before it asks for `yes`:
the reading tools, Ollama and the language model, the disk's file ownership, the iCloud folder, the
energy settings and the signature (C96). What is left here is what macOS allows only at its screen,
the access from the PC, Homebrew and your settings.

### A1 macOS settings (Screen)

Requirements: a Mac with Apple silicon, an admin user, a current macOS.

1. **System Settings → General → Software Update:** install what is offered.
2. **Privacy & Security → FileVault:** on. Keep the recovery key somewhere else than on this Mac.
3. **The admin user stays logged in** (the screen may be locked). iCloud only syncs, and an
   external disk is only connected, while the user is logged in. **After every restart, log in
   once at the Mac**; TidySafe then continues by itself.

On a Mac mini the installer also switches off sleep and lets the Mac start again after a power
failure (`pmset`).

### A2 Remote Login and access from the PC

1. **Screen:** *System Settings → General → Sharing → Remote Login* on. Open its ⓘ:
   - *Allow full disk access for remote users*: **on**. Without it, the installation from the PC
     cannot reach the iCloud folder and the external disk.
   - *Allow access for*: *Only these users*, and add the admin user.
2. **Fixed address:** give the Mac a fixed IP address in the router (or under *Network → Details →
   TCP/IP*).
3. **PC,** in the folder of the repository:
   ```powershell
   powershell -ExecutionPolicy Bypass -File scripts\setup-ssh.ps1 -AdminUser ADMIN
   ```
   Use the built-in Windows `ssh`, not PuTTY. The script is safe to re-run; each step is skipped
   when already done. It asks for:
   - a UAC confirmation, only if the Windows ssh-agent service is not yet automatic and running;
   - a new passphrase for the key `~/.ssh/tidysafe_admin` (twice), then once for `ssh-add`; the
     agent keeps the key across reboots;
   - `yes` for the Mac's host key fingerprint. A real check compares it with
     `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` **at the Mac's screen** (over SSH it proves
     nothing). The key is pinned from then on, and the PC app takes it from there (SPEC §20.3);
   - the Mac password of `ADMIN`, once, to install the public key.

   It adds the host `tidysafe-admin` to `~/.ssh/config` and ends with a login test that must pass
   without a prompt.

### A3 Homebrew

**Mac** (asks for the password and may take a while; it also installs Apple's Command Line Tools,
which contain `git`):
```sh
/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
```
Skip it if `/opt/homebrew/bin/brew --version` already answers. The installer then installs the
reading tools (`poppler`, `tesseract`, `tesseract-lang`) and Ollama with Homebrew.

### A4 Ollama and the language model

Done by the installer: it installs Ollama, starts it and downloads the model named under
`classification.llm.model` in `policy.yaml` (about 8 GB, once). If it says that Ollama does not
start, run `brew services start ollama` once in Terminal at the Mac's screen, then B2 again.
Never set `OLLAMA_HOST` to another address than `127.0.0.1`.

### A5 The disk

1. The archive, and with it TidySafe's own folder, must be on **one APFS volume**. Check the format:

   **Mac**
   ```sh
   diskutil info /Volumes/Data | grep -E "Personality|Owners"
   ```
2. **External disks** ignore file ownership by default. TidySafe needs it, because it runs as its
   own user with few rights, so the installer switches it on (`diskutil enableOwnership`). The
   setting belongs to this Mac, not to the disk: after moving the disk to another Mac, the installer
   switches it on there. Undo: `sudo diskutil disableOwnership /Volumes/Data`.
3. Files created before that have **no real owner**; macOS then treats every user as their owner.
   The installer (B2) enters the admin user as the owner of everything on an external disk. Names,
   dates and contents stay as they are. Make a backup first (*Time Machine → Back Up Now*); the
   next backup can be larger than usual. A new owner gives each file a new change time: backup
   programs that compare it (RestoreSafe's differential backup) save every file again, so start a
   new full backup there afterwards. Later runs of the installer change only files that are not
   right yet, and documents TidySafe files already belong to you.

### A6 Archive reachable from the PC (Screen)

*System Settings → General → Sharing → File Sharing* on. The admin user can then open every volume
from the PC without a share of its own, e.g. `\\10.10.10.10\Data`; connect it there as a network
drive. TidySafe itself does not need this step; it is for working in the archive from the PC.

### A7 iCloud upload folder (Screen)

1. *System Settings → [your name] → iCloud → iCloud Drive*: on.
2. The installer creates the folder **`tidysafe-upload`** in iCloud Drive. After the first
   installation, once: Finder → *iCloud Drive* → right-click the folder → **Keep Downloaded**.
   *Optimize Mac Storage* may stay on.
3. Before the mode `live`: enable *Advanced Data Protection* for the Apple account (SPEC D21).

### A8 Settings

All private settings are in two files in `~/tidysafe-install` on the Mac. They never go into the
repository. This step is for the first installation; later changes: part C. **Copy them from the
backup if you have one** (part D). Otherwise `scripts\mac-kit.ps1` (B1) copies the two examples there
as a start, and you edit them:
```powershell
ssh -t tidysafe-admin "LANG=en_US.UTF-8 vim ~/tidysafe-install/policy.yaml"
```
Keep the `LANG=…` part: without it, an editor over SSH can destroy umlauts. (`nano` on the Mac is
`pico` and does destroy them.)

| In `policy.yaml` | Enter |
|---|---|
| `paths.inbox`, `review`, `duplicates` | the three folders in TidySafe's own folder, on the disk of the archive |
| `paths.archive_root` | the archive folder |
| `paths.archive_folders` | the folders TidySafe may read and use, **one per line**: `    - "Name"` |
| `accounts` | your own IBANs without spaces → a short name (letters, digits, `-`) |
| `payments` | the payment methods as they stand in your invoice names → `bank` or `card` |
| `clients` | your client numbers at banks, as printed → a short name |
| `categories.<name>.dir` | a folder that begins with one of `archive_folders`; `separate_by` where every account or client has its own folder |
| `name_templates` | how files are named |
| `archive_sync.old_folders` | names of folders for old documents, e.g. `["_old"]` |
| `categories.<name>.tax_year` | `true` where the folder year is the year a document is about, not that of its date (tax documents) |
| `ui.archive_shown_as` | the archive as you see it on the PC, e.g. `'M:\Archive'` |
| `ui.api.enabled` | `false`; the installer switches it on with the PC's setup (B6) |

The installer fills in what the Mac knows, as long as the file still holds the example values:
`paths.archive_root_id` (a new ID, or that of the archive's marker), `control.allowed_uids` (your
user number) and `ADMIN` in `ingest.source`. Leave `runtime.mode: dry_run`, `paths.state_dir`,
`paths.rules_repo` and `secrets.file` as they are. Every key is described in SPEC-mac.md §7.1. Check
both files; this changes nothing:
```powershell
ssh tidysafe-admin "cd tidysafe-install && bin/tidysafe rules check --policy policy.yaml rules.yaml"
```

### A9 Certificate for the signature

Done by the installer (C96). macOS ties the permission for the external disk (B3) to the program's
signature. The installer makes a certificate for this Mac once, keeps it in a keychain of its own
that only root can open (`/usr/local/var/tidysafe-signing`), and signs every version with it: for
macOS every version is then the same program, and the permission stays after an update. Nothing has
to be done in Keychain Access, and no keychain password is asked for. The folder is in the Time
Machine backup.

**Replace the certificate** (only if it is lost or damaged): `ssh -t tidysafe-admin "sudo rm -rf
/usr/local/var/tidysafe-signing"`, then B2, then B3 once more, because a new certificate is a new
signature for macOS. The uninstaller (Part E) removes it.

---

## Part B — install and update

The same three commands, the first time and for every update.

### B1 Build and copy

**PC,** in the folder of the repository:
```powershell
git pull
powershell -ExecutionPolicy Bypass -File scripts\mac-kit.ps1
```
It builds the program and copies it with the installer to `~/tidysafe-install` on the Mac. It never
touches `policy.yaml` and `rules.yaml` there. The first time, continue with A8.

### B2 Install

**PC**
```powershell
ssh -t tidysafe-admin "sudo bash ~/tidysafe-install/install.sh"
```

| It asks for | When |
|---|---|
| Mac password (`Password:`) | always, for `sudo` |
| `yes` | always, after showing what it will do |
| which settings or rules to use: Enter = the ones in force, `here` = the ones in `~/tidysafe-install` | only if they differ |
| password for TidySafe's web page, twice | only the first time; at least 12 characters |
| Enter after allowing the disk (B3) | the first time, and once more when the certificate is new |

What it does, in this order: fills in what the Mac knows into new settings (A8); checks the
settings, the disk and the folders; installs what is missing with Homebrew, starts Ollama and
downloads the language model (A3, A4); switches on the disk's file ownership (A5), creates the
iCloud folder (A7) and sets the energy settings of a Mac mini (A1); makes its certificate and signs
the program (A9);
creates the hidden user and group `tidysafe`; stops a running version; installs program, settings,
folders and rules; enters you as the owner of the files; gives TidySafe access to the archive
folders, **read only** in the mode `dry_run`, with writing in the other modes (B5); checks as the
user `tidysafe` that it has exactly this access and cannot open any other folder; loads the firewall
rules (TidySafe may only talk to the language model and answer its web page, App. G of the spec);
runs the startup checks; starts TidySafe and the upload agent.

It must end with `Installed. TidySafe runs in …. Signed: yes.` If it ends with `STOPPED`, the
reason stands above. No document was changed, and it can be run again.

### B3 Allow the external disk (Screen)

Only for an archive on an external disk, and only when the installer waits with `TidySafe cannot
start yet … operation not permitted`:

1. **System Settings → Privacy & Security → Full Disk Access.** If you are logged in at the Mac,
   the installer has opened this page there.
2. If `tidysafe` is in the list: switch it on; if it is on already, off and on again. Then go
   on with step 4.
3. If it is not in the list: **+**, confirm with the password or Touch ID, press **Cmd+Shift+G**,
   enter `/usr/local/bin/tidysafe`, Enter, **Open**. The switch must be on.
4. Back in the window of the installer: **Enter**.
5. If the installer shows the text again after step 2: select `tidysafe`, remove it with **−** (an
   entry from an older signature can look right and do nothing), then steps 3 and 4.

TidySafe still runs as its own user: file rights apply in spite of the name of this permission.

If macOS asks whether `tidysafe` may access files in iCloud Drive or on a removable volume: **Allow**.

### B4 Check

1. **PC**
   ```powershell
   ssh tidysafe-admin "/usr/local/bin/tidysafe status"
   ```
   `state: running`, `uploads: ingest agent running`, `attention: none`.
2. **Web page.** Leave this window open:
   ```powershell
   ssh -N -L 8484:127.0.0.1:8484 tidysafe-admin
   ```
   Open <http://127.0.0.1:8484> (not `localhost`), user `admin`, the password of B2.
3. **Upload:** put a PDF into `tidysafe-upload` in iCloud Drive. After a few minutes it is in
   `_ingested/<year-month>`, and the web page shows it under *History* or *Review*.
4. After the first start, TidySafe reads the whole archive in small steps. Some thousand documents
   take about an hour. `journal: seq …` in the status grows until it is done.

### B5 Switch to `supervised`: filing, with your approval

**When:** with the first stable release. Until then TidySafe stays in `dry_run`, and this step is
left out. `dry_run` is the default, and an update never changes the mode.

| `runtime.mode` | What happens | Access to the archive |
|---|---|---|
| `dry_run` | nothing is moved or renamed; TidySafe shows what it would do | read only |
| `supervised` | every document waits in *Review* with its proposed folder and name; it is renamed and filed only after you approve it | write |
| `live` | clear documents are filed at once, the others wait in *Review* | write |

**Before the switch**

- The proposals under *Review* and *Recent documents* have been right for some time. What is wrong is
  easier to correct now, in the settings or the rules, than in filed documents.
- B4 shows `attention: none`.
- The last Time Machine backup is recent and contains the archive (part D).

**The switch**

1. **PC:** change the line `mode: dry_run` to `mode: supervised` and save:
   ```powershell
   ssh -t tidysafe-admin "LANG=en_US.UTF-8 vim /usr/local/etc/tidysafe/policy.yaml"
   ```
   Within a minute the dashboard and the page *Config* say that the change was refused, because TidySafe has no
   write access to the archive. That is expected; the next step gives it.
2. **PC:** run the installer:
   ```powershell
   ssh -t tidysafe-admin "sudo bash ~/tidysafe-install/install.sh"
   ```
   - Which settings to use: **Enter**, the ones in force.
   - The summary must say `write access` and `mode supervised`. Then type `yes`.
   - It ends with `Installed. TidySafe runs in supervised.`
3. **Check:** the web page shows **SUPERVISED** at the bottom left, and the refusal is gone.

**The first documents**

4. The documents from the inbox are now under *Review*. Until you decide, they lie in `review` in
   TidySafe's own folder, with a short code in front of their name. Nothing is in the archive yet.
5. Open **one**, check *Full path*, add what is marked, and press **Approve & file**. The next document
   opens by itself.
6. Look at the filed document in the archive, from the PC: right folder, right name, and you can
   rename it there. Only then go on with the others. In the list, several complete documents can be
   approved at once.

A filed document can still be changed: *Correct* on its page puts it back into *Review*. *Leave
unfiled* keeps a document out of the archive.

**Back to `dry_run`:** first decide the documents in *Review*; in `dry_run` they cannot be filed. Then
the steps 1 and 2 with `mode: dry_run`. It applies as soon as the file is saved, and the installer
takes the write access away again. To stop all filing at once, use the kill switch instead (part C).

**Later to `live`:** the steps 1 and 2 with `mode: live`, after some weeks in `supervised` without
corrections, and after A7, 4.

### B6 The PC: the TidySafe app

After this, the tray icon keeps the connection to the Mac, shows its state and notifies you; the
window opens with one click. It works in every mode. It needs **Google Chrome** on the PC (setup
stops without it). For each PC:

1. **PC:** build it (or take it from a release):
   ```powershell
   powershell -ExecutionPolicy Bypass -File scripts\build.ps1
   ```
2. **PC:** double-click `dist\tidysafe-pc.exe`. It installs itself for your Windows user, creates its
   key, hands it to the Mac and asks *Run the installer on the Mac now?* Type **yes**, then the Mac
   password, and **yes** again when the installer asks. The installer creates the hidden user
   `tidysafe-tunnel` (it can open the web page through SSH and nothing else; the installer checks
   that) and a token for notifications, which the app fetches. No passphrase: the key is protected by
   your Windows login.
3. The app tests the connection, shows a test notification (it stays in the notification center)
   and opens the window. Log in once (user `admin`, the password of B2) and let the browser save the
   password. It is saved for this window only.

**Update:** build again and double-click `dist\tidysafe-pc.exe`. It replaces the installed app and
restarts it; everything else stays.

The window opens with *Since your last visit*. *Mark as seen* there, and next time only what is new is
listed. Notifications contain numbers only, never names. The tray icon is grey while the Mac cannot
be reached, amber when something needs you, red when TidySafe stopped itself.

| If | Then |
|---|---|
| no test notification | Windows *Settings → System → Notifications*: on, also for *TidySafe* |
| grey icon (*Mac not reachable*) | it reconnects by itself. Mac on and user logged in? `tidysafe-pc.exe diag` (in `%LOCALAPPDATA%\Programs\TidySafe`) names the cause |
| *the key is not accepted* | on the Mac *System Settings → General → Sharing → Remote Login* ⓘ: `TidySafe tunnel` must be in the list; then run `tidysafe-pc.exe` again |
| *the Mac's identity has changed* | the app stops on purpose. If the Mac was reinstalled or replaced, run `tidysafe-pc.exe setup`: it shows the old and the new fingerprint and the command that shows the fingerprint at the Mac; type **yes** only if they match. Otherwise do not connect |
| *journal anchor mismatch* | the history on the Mac was changed or replaced, e.g. by restoring a backup. Check: part C, *Check the journal* |
| *token rejected* | `tidysafe-pc.exe setup --new-token` (only one PC gets notifications: setting up another PC replaces the token) |
| remove it from this PC | `tidysafe-pc.exe uninstall` (`--remove-data` also removes key, token and the saved password) |

### B7 Go-live checks

Once before switching to `supervised` (B5), and after a new Mac or macOS version. They interrupt
TidySafe for about 10 minutes and put everything back; no document or setting is changed (SPEC §23.7).

**PC**
```powershell
ssh -t tidysafe-admin "sudo bash ~/tidysafe-install/golive-check.sh"
```

It kills TidySafe once (launchd must restart it), sets and removes the kill switch, makes it start
*halted* and checks that only `tidysafe resume` ends that, unmounts the archive's disk for about two
minutes, checks the firewall and the tunnel, and runs doctor as both users. The PC app shows *Daemon
down* in between; that is expected. It ends with `Result: N passed, 0 failed`.

If the disk cannot be unmounted (`SKIP`), the output names what still uses it. Close Finder windows
on it. If it is `smbd` (file sharing), Windows keeps folders on the share open even without a mapped
drive: switch **File Sharing** off (System Settings → General → Sharing) for the run, then on again.

---

## Part C — later

**Change settings or rules.** Edit the files in force. The pages *Config* and *Rules* show their path
and this command ready to copy:

| File | Command (**PC**) |
|---|---|
| Settings | `ssh -t tidysafe-admin "LANG=en_US.UTF-8 vim /usr/local/etc/tidysafe/policy.yaml"` |
| Rules (asks for the Mac password) | `ssh -t tidysafe-admin "cd / && sudo -H -u tidysafe env LANG=en_US.UTF-8 vim /Users/tidysafe/rules/rules.yaml"` |

A saved change applies by itself within about a minute. If something in it is wrong, the page says so
and the old version stays in force. Only changes to `mode` (B5), `paths`, `control`, `secrets` and
`ui.bind` need B2 afterwards. The installer then finds that its own copy in `~/tidysafe-install` is older and asks
which one to use: **Enter** takes the one in force.

| Task | Command (**PC**) |
|---|---|
| State | `ssh tidysafe-admin "/usr/local/bin/tidysafe status"` |
| Stop all filing at once (kill switch) | `ssh tidysafe-admin "/usr/local/bin/tidysafe stop"` |
| Continue | `ssh tidysafe-admin "/usr/local/bin/tidysafe resume"` |
| Startup checks | `ssh -t tidysafe-admin "cd /; sudo -u tidysafe /usr/local/bin/tidysafe doctor"` |
| New password for the web page | `ssh -t tidysafe-admin "cd /; sudo -u tidysafe /usr/local/bin/tidysafe secrets set ui-password"` |
| Check the journal | `ssh -t tidysafe-admin "cd /; sudo -u tidysafe /usr/local/bin/tidysafe verify-log"` |
| Read the keys again after changing `accounts` or `clients` (after B2) | `ssh tidysafe-admin "/usr/local/bin/tidysafe index-archive --rekey"` |
| Update the reading tools | `ssh -t tidysafe-admin "/opt/homebrew/bin/brew upgrade"` |

**Rules without an editor.** Most special cases need no editor: open the document under *Review* and choose
*Create a rule*. The page shows what the rule would do before it is created. TidySafe adds it to the end of
`rules.yaml` and records it in the local git repository in `/Users/tidysafe/rules`.

**The language model** is asked only about documents that neither a rule nor the archive decides. It
proposes, you decide. Leave `auto_file` off. To work without the model: `classification.llm.enabled: false`.
Unknown senders then come to *Review* without a proposal.

**If something does not work**

| What you see | Reason and what to do |
|---|---|
| `the daemon is not reachable` | Is the user logged in at the Mac, and the disk connected? Then B2. |
| `operation not permitted` in the installer | B3 |
| `Signed: no` | B2 again; if it stays, replace the certificate (A9). TidySafe works without it, but B3 is then needed after each update. |
| *The firewall is not active* (S16) | B2 loads it again. If it comes back after each restart: `ssh -t tidysafe-admin "sudo launchctl print system/local.tidysafe.pf"` shows why. |
| `ingest agent not running` | Log in at the Mac's screen. If it stays: B2. |
| `cannot read the upload folder` | A7; and A2, *full disk access for remote users*, for the installation |
| `… not downloaded` stays above 0 | *Keep Downloaded* (A7, 3); else turn *Optimize Mac Storage* off |
| `the disk ignores ownership` | A5, 2 (also after moving the disk to another Mac) |
| `folder missing` after renaming an archive folder | adjust `archive_folders` and the categories in `policy.yaml`, then B2 |
| `mode … needs write access to the archive` | B5, 2: run the installer |
| Documents stay *Postponed* with `llm_unavailable` | Ollama does not answer (A4): `ssh tidysafe-admin "/opt/homebrew/bin/brew services restart ollama"`. They go on by themselves. |
| *A new rule is in force, but git did not record it* | `ssh -t tidysafe-admin "cd /; sudo -u tidysafe git -C /Users/tidysafe/rules status"` says why. The rule works anyway. |
| `HALTED` | the reason stands behind it; after fixing it: `tidysafe resume` |
| Details | `ssh -t tidysafe-admin "sudo tail -20 /Users/tidysafe/state/log/tidysafe.log"`, upload agent: `~/Library/Logs/tidysafe-ingest.err` |

**After a macOS update or restart:** log in at the Mac. Then B4, 1.

---

## Part D — backup and another Mac

Time Machine covers everything below if none of these folders is excluded:

| What | Where | Without it |
|---|---|---|
| Settings and rules | `/usr/local/etc/tidysafe/policy.yaml`, `/Users/tidysafe/rules/rules.yaml` | enter them again |
| Journal and secrets | `/Users/tidysafe/state` (`audit/`, `sender.key`, `secrets.yaml`) | the history is lost; TidySafe learns again from the archive |
| Documents on their way | TidySafe's own folder on the disk | lost documents |
| The archive | the archive folder | – |
| Certificate | `/usr/local/var/tidysafe-signing` | the installer makes a new one; then B3 once |

Time Machine's target must be another disk than the archive disk. **Second copy of the documents
with RestoreSafe (PC):** add the archive drive (A6, e.g. `T:\`) as a source in RestoreSafe and back it
up to a disk or NAS other than the Mac, as often as you file new documents. It holds the documents
and their folders; journal, rules and settings are covered by Time Machine only (SPEC §22.3).

Check: `tmutil isexcluded /Users/tidysafe /usr/local/etc/tidysafe /Volumes/Data` must say `[Included]`
everywhere. Other volumes are often excluded by default.

**Another Mac, or this one after erasing it:** A1 to A7; instead of A8 copy `policy.yaml` and
`rules.yaml` from the backup into `~/tidysafe-install`; B1 to B4. To keep the history, restore `/Users/tidysafe/state`
before B2; the installer sets its owner's folders, and this sets the files in them after B2 has
created the user: `sudo chown -R tidysafe:tidysafe /Users/tidysafe`, then B2 again.

## Part E — remove TidySafe

**PC**
```powershell
ssh -t tidysafe-admin "sudo bash ~/tidysafe-install/uninstall.sh"
```
On each PC first: `tidysafe-pc.exe uninstall --remove-data`.

It stops TidySafe and removes the program, its three start entries, its firewall rules, its certificate, its rights
on the archive and its two hidden entries there. pf itself stays on until the next restart, with
Apple's rules only. Documents stay where they are. **Look into TidySafe's own folder first:**
documents in `inbox` and `review` are not in the archive yet.

What is left, and how to remove it by hand when nothing in it is needed any more:

| Left | Remove |
|---|---|
| journal, settings, own folder | `sudo rm -r /Users/tidysafe /usr/local/etc/tidysafe /usr/local/var/tidysafe` and TidySafe's own folder in Finder |
| users and groups | `for n in tidysafe tidysafe-tunnel; do sudo dscl . -delete /Users/$n; sudo dscl . -delete /Groups/$n; done; sudo rm -r /Users/tidysafe-tunnel` |
| permission | *Privacy & Security → Full Disk Access*: `tidysafe`, **−** |
| tools | `brew services stop ollama; brew uninstall ollama poppler tesseract tesseract-lang` |
| settings with your IBANs | `rm -r ~/tidysafe-install` |

## What is on the Mac afterwards

| Path | What | Owner |
|---|---|---|
| `/usr/local/bin/tidysafe` | the program | root |
| `/usr/local/etc/tidysafe/` | settings in force; `STOP` = kill switch | admin, readable for `tidysafe` |
| `/usr/local/var/tidysafe/` | socket between the program's parts | `tidysafe` |
| `/Users/tidysafe/` | journal, index, text cache, web password, rules | `tidysafe` |
| `/Library/LaunchDaemons/local.tidysafe.daemon.plist` | starts TidySafe with the Mac | root |
| `~/Library/LaunchAgents/local.tidysafe.ingest.plist` | starts the upload agent with your login | admin |
| `~/Library/LaunchAgents/sh.brew.ollama.plist` | starts Ollama (Homebrew) | admin |
| `~/tidysafe-install/` | installer, program, your settings | admin |
| `~/tidysafe-test/` | test programs from development; may be deleted | admin |
| TidySafe's own folder | `inbox`, `review`, `duplicates` | `tidysafe` |
| archive folder | `.tidysafe-root` and `.tidysafe-probe/`, both hidden: **do not delete** | |

Not part of this guide yet, because it comes with a later milestone: the firewall rules (M5).
