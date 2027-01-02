# TidySafe on the Mac — complete guide

Everything that has to be done **on the Mac**, from an empty Mac to a running TidySafe, and
everything later: updates, changes, backup, moving to another Mac, removal. If a step is not
here, it is not needed.

- **Part A** is done once per Mac. **Part B** installs, with the TidySafe app on the PC; the same app
  updates later. You type no commands for it: the app asks for the Mac password and shows the
  installer's questions in its own window.
- **Screen** means: at the Mac's own screen (or with Screen Sharing); macOS does not allow it
  from outside. Two things are typed in *Terminal* there: Homebrew (A3) and the fingerprint (A2).
- A few rare tasks in part C and E are commands for **PowerShell on the PC**. They use the `ssh`
  that comes with Windows and ask for the Mac password.

**Values used below.** Replace them with yours:

| Value | Example |
|---|---|
| Mac admin user (short name, Terminal: `whoami`) | `ADMIN` |
| Mac address | `10.10.10.10` |
| Disk with the archive | `/Volumes/Data` |
| Archive folder | `/Volumes/Data/Archive` |
| TidySafe's own folder (inbox, review, duplicates), on the same disk | `/Volumes/Data/tidysafe` |

**Overview**

| Step | What | Where | Password |
|---|---|---|---|
| A1 | macOS settings: updates, FileVault, stay logged in | Screen | yes |
| A2 | Remote Login, fixed address, the Mac's fingerprint | Screen | yes |
| A3 | Homebrew (one command) | Screen | yes |
| A4 | Ollama and the language model: by the installer | – | – |
| A5 | Disk: APFS, a backup first | – | – |
| A6 | Archive reachable from the PC | Screen | – |
| A7 | iCloud Drive on | Screen | – |
| A8 | Settings: in the app's editor, when it asks | PC | – |
| A9 | Certificate for the signature: by the installer | – | – |
| B1 | The TidySafe app installs itself and TidySafe on the Mac | PC | yes |
| B2 | What the installer asks and does | PC | yes |
| B3 | Allow the disk | Screen | yes |
| B4 | Check | PC | – |
| B5 | With the first stable release: switch to filing with your approval | PC | yes |
| B6 | The app: tray, window, notifications, update | PC | – |
| B7 | Go-live checks, before B5 | PC | yes |

---

## Part A — once per Mac

Most of what a Mac needs, the installer (B2) sets up by itself and lists before you press *Install*:
the reading tools, Ollama and the language model, the disk's file ownership, the iCloud folder, the
energy settings and the signature (C96). What is left here is what macOS allows only at its screen,
Homebrew and your settings.

### A1 macOS settings (Screen)

Requirements: a Mac with Apple silicon, an admin user, a current macOS.

1. **System Settings → General → Software Update:** install what is offered.
2. **Privacy & Security → FileVault:** on. Keep the recovery key somewhere else than on this Mac.
3. **The admin user stays logged in** (the screen may be locked). iCloud only syncs, and an
   external disk is only connected, while the user is logged in. **After every restart, log in
   once at the Mac**; TidySafe then continues by itself.

On a Mac mini the installer also switches off sleep and lets the Mac start again after a power
failure (`pmset`).

### A2 Remote Login, fixed address and the Mac's fingerprint (Screen)

1. *System Settings → General → Sharing → Remote Login* on. Open its ⓘ:
   - *Allow full disk access for remote users*: **on**. Without it, the installation from the PC
     cannot reach the iCloud folder and the external disk.
   - *Allow access for*: *Only these users*, and add the admin user.
2. **Fixed address:** give the Mac a fixed IP address in the router (or under *Network → Details →
   TCP/IP*).
3. **The fingerprint:** open *Terminal* and type
   ```sh
   ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
   ```
   Write down the part that starts with `SHA256:`, or leave the window open. The app on the PC shows
   the fingerprint of the Mac it reaches (B1); only if both are the same is it really this Mac.

### A3 Homebrew (Screen)

In *Terminal* (it asks for the password and may take a while; it also installs Apple's Command Line
Tools, which contain `git`):
```sh
/bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
```
Skip it if `/opt/homebrew/bin/brew --version` already answers. The installer then installs the
reading tools (`poppler`, `tesseract`, `tesseract-lang`) and Ollama with Homebrew.

### A4 Ollama and the language model

Done by the installer: it installs Ollama and gets the model named under
`classification.llm.model` in `policy.yaml` (about 8 GB, once; a copy you already have is used). It
runs Ollama as a hidden user of its own, `tidysafe-llm`, which can open no document and has no
network. Your own Ollama is switched off for that: only one can use the port. Do not start it with
`brew services start ollama`, and do not install the Ollama app beside it. After `brew upgrade
ollama`, *Update the Mac…* starts the new version.

### A5 The disk

1. The archive, and with it TidySafe's own folder, must be on **one APFS volume** (*Disk Utility*
   shows the format). The installer checks it and stops if not.
2. **External disks** ignore file ownership by default. TidySafe needs it, because it runs as its
   own user with few rights, so the installer switches it on (`diskutil enableOwnership`). The
   setting belongs to this Mac, not to the disk: after moving the disk to another Mac, the installer
   switches it on there. Undo: `sudo diskutil disableOwnership /Volumes/Data`.
3. Files created before that have **no real owner**; macOS then treats every user as their owner.
   The installer (B2) enters the admin user as the owner of everything on an external disk,
   including its top folder, so that you can still create folders there from the PC. Names,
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

All private settings are in two files on the Mac, `policy.yaml` (settings) and `rules.yaml` (rules).
They never go into the repository. **If you have them from a backup** (part D), copy them into the
folder `tidysafe-install` in the admin user's home folder (Finder, at the Mac) before B1.

Otherwise the app copies the examples there in B1 and shows `policy.yaml` on the page *Settings for
TidySafe* before the first installation. Enter your values and press *Next*. Mistakes are listed with
their line; a click goes there. The table follows the sections of the file:

| In `policy.yaml` | Enter |
|---|---|
| `accounts` | your own IBANs without spaces → a short name (letters, digits, `-`) |
| `clients` | your client numbers at banks, as printed → a short name |
| `contracts` | the number of each contract, card or insured person, as printed → a short name. Only needed where one sender has several of them, e.g. two phone contracts |
| `payments` | the payment methods as they stand in your invoice names → `bank` or `card` |
| `categories.<name>.dir` | a folder that begins with one of `archive_folders`; `separate_by` where every account or client has its own folder |
| `categories.<name>.tax_year` | `true` where the folder year is the year a document is about, not that of its date (tax documents) |
| `name_templates` | how files are named |
| `archive_sync.old_folders` | names of folders for old documents, e.g. `["_old"]` |
| `ui.archive_shown_as` | the archive as you see it on the PC, e.g. `'M:\Archive'` |
| `paths.inbox`, `review`, `duplicates` | the three folders in TidySafe's own folder, on the disk of the archive |
| `paths.archive_root` | the archive folder |
| `paths.archive_folders` | the folders TidySafe may read and use, **one per line**: `    - "Name"` |

The installer fills in what the Mac knows, as long as the file still holds the example values:
`paths.archive_root_id` (a new ID, or that of the archive's marker), `control.allowed_uids` (your
user number) and `ADMIN` in `ingest.source`. Leave `runtime.mode: dry_run`, `paths.state_dir`,
`paths.rules_repo` and `secrets.file` as they are. Every key is described in SPEC-mac.md §7.1. The
installer checks the file before it changes anything; if something is wrong, it stops and says what.
Later changes: *Edit Mac settings…* (part C). The rules are changed the same way with *Edit rules…*, or
made from a document (*Create a rule*).

### A9 Certificate for the signature

Done by the installer (C96). macOS ties the permission for the external disk (B3) to the program's
signature. The installer makes a certificate for this Mac once, keeps it in a keychain of its own
that only root can open (`/usr/local/var/tidysafe-signing`), and signs every version with it: for
macOS every version is then the same program, and the permission stays after an update. Nothing has
to be done in Keychain Access, and no keychain password is asked for. The folder is in the Time
Machine backup.

**Replace the certificate** (only if it is lost or damaged): in Terminal at the Mac `sudo rm -rf
/usr/local/var/tidysafe-signing`, then *Update the Mac…* in the app's tray menu, then B3 once more, because a new certificate is a new
signature for macOS. The uninstaller (Part E) removes it.

---

---

## Part B — install and update

The TidySafe app for the PC, `tidysafe-pc.exe`, carries the Mac program of the same version and its
installer. It installs both, the first time and for every update. It needs nothing else on the PC.

### B1 The app installs itself and TidySafe on the Mac

1. **Get `tidysafe-pc.exe`:** from a release, or build it in the folder of the repository with
   `powershell -ExecutionPolicy Bypass -File scripts\build-dev.ps1` (it is then in `sandbox\`).
2. **Double-click it.** Windows asks once whether it may copy the program to `C:\Program Files\TidySafe`: choose *Yes*. Then it asks, page by page, in its own
   window:

| Page | Answer |
|---|---|
| *Install TidySafe on this PC* | *Install* |
| *Your Mac* | its fixed IP address (A2) and the short name of your admin user there, `ADMIN` |
| *Is this your Mac?* (the fingerprint) | *Both are the same* only if it is the one of A2, 3. Otherwise *They differ*: it is not your Mac |
| the Mac password | the password of `ADMIN`. It is used for this run only and never stored |
| *Settings for TidySafe* | only the first time: A8, then *Next* |
| the overview of what the installer will do | *Install* (B2) |

Then it creates its key for the connection (protected by your Windows login, no passphrase), copies
TidySafe to the Mac (`~/tidysafe-install`) and runs the installer there. The installer creates the
hidden user `tidysafe-tunnel` (it can reach TidySafe through SSH and nothing else; the installer
checks that) and an access for this PC, which the app fetches. Then the app tests the connection and
shows a test notification (it stays in the notification center). *Open TidySafe* on the last page
opens the window. There is no password for it: the app uses the access of this PC, which Windows
protects with your login. Every further PC gets its own the same way.

If the app stops, the page says why; *Try again* or double-click it again when it is fixed. Every step that
is done already is skipped.

### B2 What the installer asks and does

| It asks for | When |
|---|---|
| *Install* | always, after an overview that names only what will change |
| *Check again* after allowing the disk (B3) | the first time, and once more when the certificate is new |

The Mac password for `sudo` comes from the app; you typed it there once. Which settings to use the
app answers itself: the ones in force (after *Edit Mac settings…*: the new ones). The rules are always
the ones in force. The window shows each step with its state; *Details* has the full output of the
installer, for looking up or copying.

What it does, in this order: fills in what the Mac knows into new settings (A8); checks the
settings, the disk and the folders; installs what is missing with Homebrew and
downloads the language model (A3, A4); switches on the disk's file ownership (A5), creates the
iCloud folder (A7) and sets the energy settings of a Mac mini (A1); makes its certificate and signs
the program (A9);
creates the hidden users `tidysafe` and `tidysafe-llm`; stops a running version; installs program, settings,
folders and rules; enters you as the owner of the files; gives TidySafe access to the archive
folders, **read only** in the mode `dry_run`, with writing in the other modes (B5); checks as the
user `tidysafe` that it has exactly this access and cannot open any other folder; loads the firewall
rules (TidySafe may only talk to the language model and answer the app, App. G of the spec);
starts the language model as `tidysafe-llm`, asks it one question and checks that it can open nothing
of yours (App. K); runs the startup checks; starts TidySafe and the upload agent.

It must end with *TidySafe is ready* or *TidySafe is up to date*. Otherwise the page says why and
whether TidySafe runs now. No document was changed, and it can be run again: *Try again*, or later
*Update the Mac…* in the app's tray menu.

### B3 Allow the external disk (Screen)

Only for an archive on an external disk, and only when the window says that macOS blocks the disk:

1. **System Settings → Privacy & Security → Full Disk Access.** If you are logged in at the Mac,
   the installer has opened this page there.
2. If `tidysafe` is in the list: switch it on; if it is on already, off and on again. Then go
   on with step 4.
3. If it is not in the list: **+**, confirm with the password or Touch ID, press **Cmd+Shift+G**,
   enter `/usr/local/bin/tidysafe`, Enter, **Open**. The switch must be on.
4. Back in the app's window on the PC: *Check again*.
5. If the page comes again after step 2: select `tidysafe`, remove it with **−** (an
   entry from an older signature can look right and do nothing), then steps 3 and 4.

TidySafe still runs as its own user: file rights apply in spite of the name of this permission.

If macOS asks whether `tidysafe` may access files in iCloud Drive or on a removable volume: **Allow**.

### B4 Check

1. **The window** (click the tray icon; it opens on the PC, no browser is needed): the *Dashboard* shows *Needs your attention* only if
   something is wrong. *Log* shows *Health now* (language model, archive, disk, journal) and the
   last check of the inbox.
2. **Upload:** put a PDF into `tidysafe-upload` in iCloud Drive. After a few minutes it is in
   `_ingested/<year-month>`, and the window shows it on the *Dashboard* under *New since your last
   visit*, and under *Documents*.
3. After the first start, TidySafe reads the whole archive in small steps. Some thousand documents
   take about an hour. *Log → Health now → Journal* grows until it is done.

### B5 Switch to `supervised`: filing, with your approval

**When:** with the first stable release. Until then TidySafe stays in `dry_run`, and this step is
left out. `dry_run` is the default, and an update never changes the mode.

| `runtime.mode` | What happens | Access to the archive |
|---|---|---|
| `dry_run` | nothing is moved or renamed; TidySafe shows what it would do | read only |
| `supervised` | every document waits under *Waiting for you* with its proposed folder and name; it is renamed and filed only after you approve it | write |
| `live` | clear documents are filed at once, the others wait for you | write |

**Before the switch**

- The proposals under *Waiting for you* and *Documents* have been right for some time. What is wrong
  is easier to correct now, in the settings or the rules, than in filed documents.
- The *Dashboard* shows nothing under *Needs your attention*.
- The go-live checks (B7) passed.
- The last Time Machine backup is recent and contains the archive (part D).

**The switch** (the page *Settings* lists the same steps)

1. **Edit Mac settings…** on the page *Settings* or in the tray menu, then the Mac password.
2. In the editor change `mode: dry_run` to `mode: supervised`, then *Save*. The next page says that
   the installer is needed: *Go on*, and the Mac password again.
3. The overview must name the write access and the mode `supervised`. *Install*. At the end the page says
   *The new settings are in force*.
4. **Check:** the window shows **SUPERVISED** at the bottom left.

**The first documents**

5. The documents from the inbox are now under *Waiting for you*. Until you decide, they lie in
   `review` in TidySafe's own folder, with a short code in front of their name. Nothing is in the
   archive yet.
6. Open **one**, check *Full path* and *File name*, add what is marked, and press **File now**.
   The next document opens by itself.
7. Look at the filed document in the archive, from the PC (*Copy* beside its folder, then paste it
   into Explorer): right folder, right name, and you can rename it there. Only then go on with the
   others. On the *Dashboard*, several complete documents can be approved at once.

A filed document can still be changed: *Correct* on its page puts it back under *Waiting for you*.
*Leave unfiled* keeps a document out of the archive.

**Back to `dry_run`:** first decide the documents under *Waiting for you*; in `dry_run` they cannot
be filed. Then the steps 1 to 3 with `mode: dry_run`; the installer takes the write access away
again. To stop all filing at once, use the kill switch instead (part C).

**Later to `live`:** *Edit Mac settings…* with `mode: live`, after some weeks in `supervised` without
corrections, and after A7, 3.

### B6 The app: tray, window, notifications, update

The tray icon keeps the connection to the Mac, shows its state and notifies you; the window opens
with one click. It works in every mode.

The window opens with the *Dashboard*: what needs you, what waits for you, and the documents since
your last visit. *Mark as seen* there, and next time only what is new is listed. Notifications
contain numbers only, never names. The tray icon has a green dot when all is
fine, an amber dot while it connects or when something needs you, and a red cross when something does not work,
for example when the Mac cannot be reached or TidySafe stopped itself. Point at the icon to see what it is.

**Tray menu:** *Edit rules…*, *Edit Mac settings…* and *Edit PC settings…* (part C), *Update the Mac…* (copies TidySafe of this app's version to
the Mac and runs the installer; also repairs an installation), *Open log*, *About*.

**Update:** double-click the new `tidysafe-pc.exe`. It replaces the installed app and offers to
update the Mac when its version differs (Mac password, *Install*); everything else stays. If the Mac is
older than the app, the window says so and offers the update too.

| If | Then |
|---|---|
| no test notification | Windows *Settings → System → Notifications*: on, also for *TidySafe* |
| red cross, *offline* (*Mac not reachable*) | it reconnects by itself. Mac on and user logged in? `tidysafe-pc.exe diag` (in `C:\Program Files\TidySafe`) names the cause |
| *the key is not accepted* | on the Mac *System Settings → General → Sharing → Remote Login* ⓘ: `TidySafe tunnel` must be in the list; then double-click `tidysafe-pc.exe` again |
| *the Mac's identity has changed* | the app stops on purpose. If the Mac was reinstalled or replaced, run `tidysafe-pc.exe setup`: it shows the old and the new fingerprint; compare with A2, 3 and press *Both are the same* only if they match. Otherwise do not connect |
| *the Mac refused the password* | the password of `ADMIN` on the Mac; after three tries the run ends, start it again |
| *journal anchor mismatch* | the history on the Mac was changed or replaced, e.g. by restoring a backup. Check: part C, *Check the journal* |
| *the Mac does not know this PC any more* | double-click `tidysafe-pc.exe` or run *Update the Mac…*: this PC gets a new access |
| remove it | part E |

### B7 Go-live checks

Once before switching to `supervised` (B5), and after a new Mac or macOS version. They interrupt
TidySafe for about 10 minutes and put everything back; no document or setting is changed (SPEC §23.7).

**PowerShell on the PC** (asks for the Mac password, twice):
```powershell
ssh -t ADMIN@10.10.10.10 "sudo bash ~/tidysafe-install/golive-check.sh"
```

It kills TidySafe once (launchd must restart it), sets and removes the kill switch, makes it start
*halted* and checks that only `tidysafe resume` ends that, unmounts the archive's disk for about two
minutes, checks the firewall, the language model's user and the tunnel, and runs doctor as both users. The app shows *Daemon
down* in between; that is expected. It ends with `Result: N passed, 0 failed`.

If the disk cannot be unmounted (`SKIP`), the output names what still uses it. Close Finder windows
on it. If it is `smbd` (file sharing), Windows keeps folders on the share open even without a mapped
drive: switch **File Sharing** off (System Settings → General → Sharing) for the run, then on again.

---

## Part C — later

**Change settings of this PC** (folder for documents moved back, notifications, how often the Mac is
asked): in the window, *Settings → PC*, or *Edit PC settings…* in the tray menu. They count at once, without a password, and only on this PC.

**Change settings of the Mac:** in the window, *Settings →* **Edit Mac settings…** (also in the tray menu): the Mac
password, then the editor with the settings in force. *Check* lists mistakes with their line; *Save*
puts the settings in force at once. Only a few need the installer, for example the folders or the
language model; the app says so and goes on after you agree. As long as something is wrong, nothing is
saved and the old settings stay in force.

**Change rules:** in the window, *Rules →* **Edit rules…** (also in the tray menu): the Mac password,
then the editor with the rules in force. TidySafe checks them; mistakes are listed with their line.
After *Save* they are in force at once, and the change is recorded in the local git repository in
`/Users/tidysafe/rules`. Most special cases need no editing at all: open the document under *Waiting
for you* and choose *Create a rule*; the page shows what the rule would do before it is created.

**Rare tasks** (**PowerShell on the PC**; each asks for the Mac password):

| Task | Command |
|---|---|
| State | `ssh ADMIN@10.10.10.10 "/usr/local/bin/tidysafe status"` |
| Stop all filing at once (kill switch) | `ssh ADMIN@10.10.10.10 "/usr/local/bin/tidysafe stop"` |
| Continue | `ssh ADMIN@10.10.10.10 "/usr/local/bin/tidysafe resume"` |
| Startup checks | `ssh -t ADMIN@10.10.10.10 "cd /; sudo -u tidysafe /usr/local/bin/tidysafe doctor"` |
| Which PCs have access | `ssh -t ADMIN@10.10.10.10 "cd /; sudo -u tidysafe /usr/local/bin/tidysafe secrets list"` |
| Shut out one PC | `ssh -t ADMIN@10.10.10.10 "sudo bash ~/tidysafe-install/uninstall.sh --scope pc --pc NAME"` |
| Check the journal | `ssh -t ADMIN@10.10.10.10 "cd /; sudo -u tidysafe /usr/local/bin/tidysafe verify-log"` |
| Update the reading tools | `ssh -t ADMIN@10.10.10.10 "/opt/homebrew/bin/brew upgrade"` |

**The language model** is asked only about documents that neither a rule nor the archive decides. It
proposes, you decide. Leave `auto_file` off. To work without the model: `classification.llm.enabled: false`.
Unknown senders then wait for you without a proposal.

**If something does not work**

| What you see | Reason and what to do |
|---|---|
| `the daemon is not reachable` | Is the user logged in at the Mac, and the disk connected? Then *Update the Mac…* in the tray. |
| `operation not permitted` in the installer | B3 |
| `Signed: no` | *Update the Mac…* again; if it stays, replace the certificate (A9). TidySafe works without it, but B3 is then needed after each update. |
| *The firewall is not active* (S16) | *Update the Mac…* loads it again. If it comes back after each restart: `ssh -t ADMIN@10.10.10.10 "sudo launchctl print system/local.tidysafe.pf"` shows why. |
| `ingest agent not running` | Log in at the Mac's screen. If it stays: *Update the Mac…*. |
| `cannot read the upload folder` | A7; and A2, *full disk access for remote users*, for the installation |
| *Files or folders in the upload folder are not taken over* | TidySafe takes PDFs and images (`file_types`) directly from the upload folder, not from folders in it. The log names them; move them away, or put the documents themselves into the upload folder. |
| *The upload agent cannot take over uploads* | `tidysafe doctor` on the Mac, S15, says why; often A7 |
| `… not downloaded` stays above 0 | *Keep Downloaded* (A7, 3); else turn *Optimize Mac Storage* off |
| `the disk ignores ownership` | A5, 2 (also after moving the disk to another Mac) |
| `folder missing` after renaming an archive folder | adjust `archive_folders` and the categories with *Edit Mac settings…* |
| `mode … needs write access to the archive` | B5: *Edit Mac settings…* runs the installer, which gives it |
| Documents stay *Postponed* with `llm_unavailable` | The language model does not answer (A4): *Update the Mac…* starts it again and says what is wrong. The documents go on by themselves. |
| *The language model does not run as its own user* (S17) | *Update the Mac…*. If it says that another program uses port 11434: quit the Ollama app and remove it from the login items, then again. |
| *A new rule is in force, but git did not record it* | `ssh -t ADMIN@10.10.10.10 "cd /; sudo -u tidysafe git -C /Users/tidysafe/rules status"` says why. The rule works anyway. |
| `HALTED` | the reason stands behind it; after fixing it: `tidysafe resume` |
| Details | `ssh -t ADMIN@10.10.10.10 "sudo tail -20 /Users/tidysafe/state/log/tidysafe.log"`, upload agent: `~/Library/Logs/tidysafe-ingest.err` |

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
before B1; the installer sets its owner's folders, and this, in Terminal at the Mac, sets the files in them
after B1 has created the user: `sudo chown -R tidysafe:tidysafe /Users/tidysafe`, then *Update the Mac…*
in the app's tray menu.

## Part E — remove TidySafe

**On the PC:** Windows *Settings → Apps → Installed apps → TidySafe → Uninstall*, or in the TidySafe
window *Settings → PC → Remove TidySafe…*. Then choose:

- **Only this PC:** the app goes, with its settings and keys, and the Mac does not let this PC in any
  more. TidySafe on the Mac goes on filing.
- **The Mac and this PC:** everything goes. The app asks for the Mac password and shows what it will
  remove before it begins.

**Your documents are never deleted.** What is not filed yet (inbox, review, duplicates, bin) is moved to
the folder *TidySafe – not filed* beside the archive. The journal is deleted: it is the only record of what
TidySafe filed, and when. *Save the history first* keeps a copy in your home folder on the Mac.

The last page lists what you can do yourself, and *Save as text…* keeps it:

| What stays | How to remove it |
|---|---|
| Full Disk Access | at the Mac's screen: *System Settings → Privacy & Security → Full Disk Access*: `tidysafe`, **−** |
| Ollama, Poppler, Tesseract (without the check mark) | Terminal on the Mac: `brew uninstall ollama tesseract-lang tesseract poppler` |
| the upload folder in iCloud Drive, if files are in it | delete it in the Finder |
| Remote Login | *System Settings → General → Sharing* |
| the Mac does not sleep | *System Settings → Energy* |
| TidySafe on other PCs | uninstall it there too |
| backups made until now | they still hold the settings with your IBANs, and the journal |

**Without the app** (**PowerShell on the PC**, asks for the Mac password, twice). Everything on the Mac;
`--history yes` saves the history, `--tools yes` also removes the Homebrew programs:
```powershell
ssh -t ADMIN@10.10.10.10 "sudo bash ~/tidysafe-install/uninstall.sh --history yes"
```
Only the access of one PC, for example of one that was lost (the first command shows the names):
```powershell
ssh -t ADMIN@10.10.10.10 "cd /; sudo -u tidysafe /usr/local/bin/tidysafe secrets list"
ssh -t ADMIN@10.10.10.10 "sudo bash ~/tidysafe-install/uninstall.sh --scope pc --pc NAME"
```

## What is on the Mac afterwards

| Path | What | Owner |
|---|---|---|
| `/usr/local/bin/tidysafe` | the program | root |
| `/usr/local/etc/tidysafe/` | settings in force; `STOP` = kill switch | admin, readable for `tidysafe` |
| `/usr/local/var/tidysafe/` | socket between the program's parts | `tidysafe` |
| `/Users/tidysafe/` | journal, index, text cache, access of the PCs, rules | `tidysafe` |
| `/Library/LaunchDaemons/local.tidysafe.daemon.plist` | starts TidySafe with the Mac | root |
| `~/Library/LaunchAgents/local.tidysafe.ingest.plist` | starts the upload agent with your login | admin |
| `~/Library/LaunchAgents/sh.brew.ollama.plist` | starts Ollama (Homebrew); ends with `.tidysafe` while TidySafe is installed, which switches it off | admin |
| `/Library/LaunchDaemons/local.tidysafe.llm.plist` | starts the language model with the Mac | root |
| `/usr/local/var/tidysafe-llm/` | the language model (8 GB), its log | root, `tidysafe-llm` |
| `~/tidysafe-install/` | installer, program, your settings | admin |
| `~/tidysafe-test/` | test programs from development; may be deleted | admin |
| TidySafe's own folder | `inbox`, `review`, `duplicates` | `tidysafe` |
| archive folder | `.tidysafe-root` and `.tidysafe-probe/`, both hidden: **do not delete** | |
