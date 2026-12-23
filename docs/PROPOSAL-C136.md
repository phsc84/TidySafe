# TidySafe — Spec proposal C136: a window for setup, the installer, rules and settings

Based on commit `3c271bd` (C134). Belongs together with **PROPOSAL-C137** (native user interface), which replaces C135.
Status: **implemented (M6)**; the specification counts. For the repository: `docs/PROPOSAL-C136.md`. If the number C136 or D35 is already
used, take the next free one.

*Changed on 2026-12-23 for C137:* no password for web pages, a token per PC, no WebView2, common order of work.

| Today | With C136 |
|---|---|
| console with the raw output of `install.sh`, about 17 sections | a window with 8 steps, check marks and one line of text each; the raw output under *Details* |
| a list of everything the installer handles, then type `yes` | an overview of **what really changes**, then a button |
| rules and settings in Notepad, then Enter in the console | an editor in the same window with *Check*, *Save* and a list of problems |
| every change of the settings runs the whole installer | only a few settings need it (section 5.3) |
| first setup in a console | the same window, page by page |
| copies of rules and settings on the PC while editing | none: the text is only in the window |

Unchanged: what the installer does on the Mac, the admin login with the Mac password per run, the pinned host key, and the
rule that the resident app never logs in as admin.

---

## 1. Decisions

New row in `SPEC.md` §1.4:

> | D35 | **Everything the user does on the Mac from the PC happens in one native window**, the *maintenance window* (§20.3.1): setup, *Update the Mac…*, *Edit rules…*, *Edit settings…*, uninstall. It is a native window in a process of its own. `install.sh` stays the installer on the Mac and reports to the window line by line (§20.3.2). No console and no Notepad. | Confirmed by the user (C136): the console is hard to read. A process of its own, so that the resident app with the tunnel key never holds the Mac password |

**Why the installer itself stays a shell script for now.** Nearly all of it calls macOS tools (`dscl`, `chmod +a`, `pfctl`,
`launchctl`, `codesign`), which Go would call as well. What was hard to read is its output, and that no longer reaches the
user. The one part that is fragile, reading YAML with `sed` and `awk`, moves to Go now (section 5.4). A Go installer can
come later behind the same protocol, without a change to the window.

**D30, I17:** replace "*Update the Mac*, *Edit settings*" with "*Update the Mac*, *Edit rules*, *Edit settings*"; the
password is typed "in the maintenance window".

**§5.1:**

- `os/exec` is not used on the PC side any more. Notepad was the last program (the browser goes with C137).
- New package `internal/pcgui` (build tag `windows`): the windows of the app, the maintenance window first and the interface with C137. The maintenance window imports only the standard library, `x/sys/windows`, `version`, `pcsetup` and the embedded icons.
- `pcsetup` stays free of Windows code and of the window: it talks to the interface `UI` (section 6).
- `internal/pcgui/win32` and `internal/pcgui/widget` are copied from RestoreSafe (commit `c1e81bf`) with an origin note, only the files that are needed. Both depend on nothing but `x/sys/windows`.

---

## 2. The window (new text for §20.3.1)

> A **maintenance run** is a run of `tidysafe-pc.exe` with the maintenance window, in a process of its own. The resident app starts it (tray, buttons on *Rules* and *Settings*) and never logs in as the admin user itself.

### 2.1 Common rules

- **One at a time** (mutex `Local\TidySafePCMaintenance`). A second start brings the open window to the front. If it was asked for something else, the window says "Finish this first".
- **Layout:** title, one sentence, content, buttons at the bottom right; exactly one primary button. Look, sizes and fonts as RestoreSafe's dialogs, as the interface (§18.4). At least 760 × 560, resizable, sharp at every scaling, high contrast supported.
- **Keyboard:** everything without a mouse. Enter = primary button, Esc = *Cancel*. **Not on the overview:** there Enter does nothing until the user has moved to the button, so a stray Enter can never start an installation (as the typed `yes` did, C82).
- **Words:** no commands, paths or section numbers in the main text. They are allowed in *Details*.
- **Network and disk** work never runs on the window's thread.

### 2.2 Mac password

```
┌ TidySafe ────────────────────────────────────────────────┐
│ Sign in to the Mac                                       │
│ To install the update, TidySafe needs your Mac password. │
│                                                          │
│   Mac        10.10.10.10                                 │
│   User       ADMIN                                       │
│   Password   [••••••••••••••        ]                    │
│                                                          │
│   It is used for this run only and never saved.          │
│                                    [ Cancel ] [ Sign in ]│
└──────────────────────────────────────────────────────────┘
```

- A wrong password is said in the same place; after three the run ends. "Mac not reachable" and "The Mac's identity has changed" are pages of their own, with what to do.
- The field is read once into a byte slice, and the field is overwritten (RestoreSafe's `ReadSecret`). The slice is cleared as soon as it is not needed. The SSH library needs a string, which Go cannot clear; that is as today.
- **How long it is kept:** setup and *Update the Mac…*: until the installer has it. *Edit rules…* and *Edit settings…*: only for the login. If the changed settings need the installer, the password is asked for again, because an editor may stay open for hours.

### 2.3 Overview before the installation

```
┌ TidySafe ────────────────────────────────────────────────┐
│ Update TidySafe on the Mac                               │
│ On the Mac: 21 Dec 2026, 18:40   This app: 22 Dec, 21:01 │
│                                                          │
│ What changes                                             │
│   • TidySafe is replaced by the version of 22 December   │
│   • Mode: dry run → supervised. Nothing is filed         │
│     without your approval                                │
│   • TidySafe gets write access to 7 folders in Archive   │
│                                                          │
│ ▸ Already set up, only checked (11)                      │
│ ▸ Names from your settings (accounts, clients)           │
│                                                          │
│ TidySafe is stopped for a few minutes meanwhile.         │
│ Your documents are not changed.                          │
│                                    [ Cancel ] [ Install ]│
└──────────────────────────────────────────────────────────┘
```

- "What changes" lists only what differs from the Mac as it is. Nothing to change → "Everything is set up. Installing again repairs it." and the button is *Repair*.
- An app older than the Mac (C134): a warning on top, and the button is *Install older version*, not primary.

### 2.4 Progress

```
┌ TidySafe ────────────────────────────────────────────────┐
│ Installing on the Mac                                    │
│                                                          │
│   ✓ Copy TidySafe to the Mac                             │
│   ✓ Prepare the Mac                                      │
│   ✓ Install TidySafe                                     │
│   ✓ Give access to your documents    7 folders           │
│   ✓ Check the access                                     │
│   ✓ Firewall and access for this PC                      │
│   ● Start the language model         loading, 0:48       │
│   ○ Start TidySafe                                       │
│   ○ Connect this PC                                      │
│   ○ Test the connection                                  │
│                                                          │
│ ▸ Details                                      [ Stop… ] │
└──────────────────────────────────────────────────────────┘
```

- Icon **and** word differ per state (done, running, warning, failed, open), so nothing depends on color; screen readers get the word.
- A running step shows its elapsed time after 10 s. The model's download shows how many GB have arrived; no estimated end.
- **Details** shows the raw output of the Mac, with *Copy*. It is not saved on the PC, because it can hold account names.
- Windows does not go to sleep during the run (`SetThreadExecutionState`), and logging off is announced as blocked (`ShutdownBlockReasonCreate`).
- **Stop…** and the close button ask first: "TidySafe on the Mac may stay stopped until you install again. Your documents are not affected." *Stop* sends Ctrl+C, as today.

### 2.5 Question in between: access to the disk

Only if macOS blocks the external disk (B3):

```
│ The Mac has to allow access to the disk                  │
│ Please do this at the Mac's screen. The right page of    │
│ System Settings is open there if you are logged in.      │
│                                                          │
│   1. Find tidysafe in the list and switch it on.         │
│      Already on? Switch it off and on again.             │
│   2. Not in the list? Press +, then Cmd+Shift+G, enter   │
│      /usr/local/bin/tidysafe   [ Copy ]                  │
│      and choose Open.                                    │
│   3. Still not working? Remove tidysafe with −, then 2.  │
│                                  [ Stop ] [ Check again ]│
```

### 2.6 Result

| Result | Title | Text and buttons |
|---|---|---|
| Done | TidySafe is up to date | mode in words, warnings if any; *Close* (setup: *Open TidySafe*) |
| Done with warnings | TidySafe runs, with 1 note | each warning with what to do |
| Refused before anything changed | Nothing was changed | the reason; *Back* or *Try again* |
| Stopped on the way | The installation is not complete | the reason; **whether TidySafe runs now** (asked with `tidysafe status`, not guessed); "No document was changed. Installing again continues."; *Try again*, *Copy details* |
| Connection lost | The connection to the Mac was lost | as above; *Try again* asks for the password |

---

## 3. Editor for rules and settings

```
┌ Settings — TidySafe ─────────────────────────────────────┐
│ Settings                                    [ Find… ]    │
│ ┌──────────────────────────────────────────────────────┐ │
│ │version: 3                                            │ │
│ │runtime:                                              │ │
│ │  mode: supervized                                    │ │
│ │  scan_interval: 60s                                  │ │
│ └──────────────────────────────────────────────────────┘ │
│ 1 problem                                                │
│   Line 3   runtime.mode: supervized is not a mode.       │
│            Possible: dry_run, supervised, live           │
│ Line 3, column 9          [ Cancel ] [ Check ] [ Save ]  │
└──────────────────────────────────────────────────────────┘
```

- **Text field:** RichEdit in plain-text mode (undo in several steps, no formatting when pasting), Consolas, no line wrap, up to 512 KiB. Tab inserts two spaces, because YAML forbids tabs; `Ctrl+Tab` leaves the field. `Ctrl+F` finds, `Ctrl+S` saves.
- **Unchanged text stays unchanged, byte for byte:** the field uses its own line ends inside; on reading, the line ends and a missing or present last line end are those of the original. No BOM.
- **Problems:** a click or Enter on a problem goes to its line. The text is never lost; *Save* is possible again at once.
- **Rules:** the line above the text names the next free rule ID.
- **Closing with changes** asks: *Discard changes* or *Keep editing*.
- **Changed on the Mac meanwhile** (`conflict`): "The settings were changed on the Mac while you were editing." The text stays; *Load again* (after a question) replaces it.
- **Connection lost:** the text stays in the window; the next *Check* or *Save* asks for the password again. The connection is kept alive (every 30 s) while the editor is open.
- **Nothing is written to the PC's disk:** the settings hold IBANs. `edit\` and `rules-not-saved.yaml` are gone.

**Save settings**, depending on what changed (section 5.3):

| Changed | What happens |
|---|---|
| nothing | "Nothing changed" |
| only settings the daemon takes over by itself | saved and in force at once; no installer, no second password |
| mode `supervised` ↔ `live` | as above, after a question that says what the new mode does |
| anything that needs the installer | list of these settings, then password, overview (2.3), progress |

---

## 4. Setup and uninstall in the window

Setup keeps its steps and their order (§20.3). Pages that have nothing to ask are not shown, so a second run on a working PC is one page with the result.

| Page | Content | Step of §20.3 |
|---|---|---|
| Welcome | what will be installed where; *Install* / *Update* | 1 |
| Your Mac | address and short name of the admin user, checked while typing | 2 |
| Is this your Mac? | the fingerprint in groups, the command to type at the Mac with *Copy*, and the choice *Both are the same* / *They differ*. Neither is preselected and Enter does nothing. A **changed** key shows both fingerprints and the warning of C81 | 3 |
| Mac password | section 2.2 | 6 |
| Settings | only for a first installation: the editor with the example and one sentence on each part to fill in (INSTALL-MAC A8) | 6 |
| Overview, progress, result | sections 2.3 to 2.6; the last steps are *Test the connection* and *Set up Windows* (logon entry, links, shortcuts, test notification) | 4–10 |

- **Cancel** before the installation leaves the PC as it was, except for what earlier pages say they have saved (address and fingerprint).
- `setup --plan` writes its text to the caller's console, like `status` and `diag`, and opens no window.
- Elevated start: one page with the reason.
- **Uninstall:** one page with the check box *Also delete the settings and keys of this PC* (`--remove-data` ticks it) and *Uninstall*; then the result, with the one thing left to do on the Mac.

A form for the settings of a first installation is **not** part of C136; it would be a good later step.

---

## 5. Mac side

### 5.1 `install.sh --app NONCE` (new §20.3.2)

The installer gets an option for the window. Without it, it prints and asks as today, so it can still be used by hand if the PC is not available.

Command: `/usr/bin/sudo -k -S -p '[tidysafe-sudo]' /bin/bash ~/tidysafe-install/install.sh --settings in-force|new --app NONCE`, with a PTY and the echo off, as today (C114). `NONCE` is 32 random hex digits, new for every run.

**Lines for the window** begin with `@NONCE`, then fields separated by a tab. All other output is raw and goes to *Details* only. Text from other programs, file names or documents cannot imitate such a line, because it does not know the nonce. Control characters in fields become spaces.

| Line | Fields | Meaning |
|---|---|---|
| `hello` | `1` | version of the protocol; another one → "Update the app" and stop |
| `plan` | `new` \| `same` \| `warn` \| `name`, text | a line of the overview (2.3) |
| `ask` | `confirm` \| `disk-access` | the script waits for one line |
| `step` | ID | the step begins, the one before is done |
| `ok`, `warn` | text | belongs to the current step |
| `info` | text | short text beside the running step, e.g. "3.1 GB downloaded" |
| `stop` | `no` \| `yes` (had it begun to change something?), reason | the run ends |
| `done` | mode, signed `yes` \| `no` | everything is installed |

Answers are one line: `yes` to go on, or `stop`. An unknown `ask` is answered with `stop`. A run that ends without `done` or `stop` counts as "stopped on the way" if a `step` was seen, whatever its exit code is. Exit code 0 without `done` is not a success.

**Steps.** The titles stand in the window, in this order:

| ID | Title | Sections of the script today |
|---|---|---|
| — | Copy TidySafe to the Mac | (PC) |
| `prepare` | Prepare the Mac | Before the installation |
| `program` | Install TidySafe | Signature; User and group; Program and folders; Language model (copy); Rules |
| `access` | Give access to your documents | Documents in TidySafe's folders; Owner of everything; access to the archive folders |
| `verify` | Check the access | Check: what the user tidysafe can and cannot do |
| `protect` | Firewall and access for this PC | Access for notifications (with C137: the token of this PC); Firewall. *Password for the web page* is asked for until C137 step 9, see below |
| `model` | Start the language model | Model server |
| `start` | Start TidySafe | Startup checks; Start |
| `pc` | Connect this PC | Tunnel user (only with `pc-tunnel.pub`) |
| — | Test the connection | (PC) |

**Script functions.** Tried on Linux with bash 5: a line that imitates the protocol, special characters in the password, a refused confirmation, a connection that ends, an unexpected error. macOS has bash 3.2, so it still has to be tested there.

```bash
# --- app begin (tested by deploy/mac/install_test.go) ---
# mark TYPE [FIELD...]: one line for the PC app (SPEC-pc 20.3.2); nothing when run by hand.
mark() {
  [ -n "$APP" ] || return 0
  printf '\n@%s' "$APP"
  for mk_f in "$@"; do printf '\t%s' "$(printf '%s' "$mk_f" | LC_ALL=C tr '\000-\037\177' ' ')"; done
  printf '\n'
}
step() { mark step "$1"; [ -n "$APP" ] || printf '\n== %s\n' "$2"; }   # ID TITLE
ok()   { mark ok "$1";   [ -n "$APP" ] || printf '  ok: %s\n' "$1"; }
warn() { mark warn "$1"; [ -n "$APP" ] || printf '  WARNING: %s\n' "$1"; }
die()  { mark stop "$BEGUN" "$1"; [ -n "$APP" ] || printf '\nSTOPPED: %s\n' "$1" >&2; exit 1; }
# ask ID PROMPT: one line from the app or the terminal, in ANSWER.
ask() {
  mark ask "$1"; [ -n "$APP" ] || printf '%s' "$2"
  IFS= read -r ANSWER || die "the connection ended before the answer"
}
# --- app end ---
```

- `BEGUN` is `no` until the confirmation and `yes` afterwards. The `ERR` trap calls `die` with the line number; the window shows "An unexpected error" and the number only in *Details*.
- **`plan new` and `plan same`:** every line of today's list is checked first: does the user exist, is the program the same, is the certificate there, has each folder the right access? Only what is missing or different is `new`.
- **Password of the web pages:** exists until C137 step 9. Until then a first installation asks for it in the window with `ask web-password`; the answer goes to `tidysafe secrets set ui-password` through a pipe, never as an argument, and `ANSWER` is emptied. Existing installations keep theirs and are not asked. With step 9 the question is deleted.
- **Reasons** (`die`) are rewritten as sentences for people: what is wrong and what to do. Commands go to the raw output.

### 5.2 A fresh installer for every run

Before **every** run of the installer, the app copies the whole kit (as *Update the Mac…* does), except `policy.yaml` and `rules.yaml`. Today *Edit settings…* starts the copy that is already on the Mac with `sudo`. This closes that point of 5c.6.

**What remains:** a program running as the admin user on the Mac could still change the copy in the moment before `sudo`. Such a program could also wait for the next `sudo` of the user, so C136 does not try to prevent it.

If the kit is **newer or older than TidySafe on the Mac**, *Edit settings…* would also change the version. The overview then says so as its first line.

### 5.3 `tidysafe policy get | check | put | value` (SPEC-mac §17.2)

Run by the admin user, who owns `policy.yaml`; the daemon still cannot write it (**I6 unchanged**). No `sudo`. JSON on stdin and stdout, at most 512 KiB, unknown fields refused.

| Command | In | Out |
|---|---|---|
| `policy get` | — | `text`, `version` (sha256) |
| `policy check` | `text` | `problems` [{`line`, `key`, `text`}] |
| `policy put` | `text`, `version` | `problems`, or `needs_installer` [keys], or `changed` [keys] and `applied` |
| `policy value [--policy FILE] KEY` | — | the value as text, a list with one entry per line (for `install.sh`) |

`policy put`:

1. The file's sha256 is no longer `version` → `conflict`; nothing is written.
2. Parse and validate as the daemon does, including the rules in force against the new categories. Problems → nothing is written. `line` is found through the YAML node of the key, 0 if there is none (e.g. a missing key).
3. Compare with the settings in force. If a setting from the list below changed → answer `needs_installer`; **nothing is written**. The app then goes on as in section 3 with `--settings new`.
4. Otherwise: keep the old file as `policy.yaml.<date>` (as the installer does), write the new one in the same folder with the owner, group and mode of §6.2, fsync, rename, and send `reload`.
5. The daemon refuses → put the old file back, `reload` again, answer with its reason. The daemon does not answer → the file stays, `applied: false`: "Saved. In force when TidySafe starts."

**Settings that need the installer:**

| Setting | Why |
|---|---|
| `runtime.mode` between `dry_run` and another mode | write access to the archive is given or taken away (C51) |
| `paths.*`, `control.*`, `secrets.file`, `ui.bind` | read only at start (§7.4); `ui.bind` also stands in the firewall and SSH rules |
| `classification.llm.provider`, `.model`, `.model_digest` | the model must be in the folder of `tidysafe-llm` and is pinned there (C119, C123) |
| `ui.api.enabled` to `true` (until C137) | needs a token |
| `ingest.source` | the folder may have to be created |

This list is a table in `internal/config` with a test that every key of §7.1 is either in it or marked as taken over by itself, so a new key cannot be forgotten.

### 5.4 The installer reads settings through Go

`val`, `folders`, `names` and the `sed` lines for `model` and `provider` are replaced by `bin/tidysafe policy value …`. Checked on 2026-12-22 with today's code: all three are valid for the daemon, and the installer reads them wrongly:

| Valid YAML | The installer reads |
|---|---|
| `archive_folders: ["10_Bank", "11_Rechnungen"]` | no folders |
| `archive_root: '/Volumes/…'` | the path with the quotes |
| indented by 4 spaces | nothing |

What the installer **writes** into the file (first values C96, `model_digest`, and `ui.api` until C137) stays a text change, so comments and layout are kept. After each one it reads the value back with `policy value`, and stops with the key's name if it is not the expected one.

---

## 6. Program structure

```go
// UI is what a maintenance run shows and asks (pcgui in the program, a script in tests).
type UI interface {
    Password(ctx context.Context, p PasswordPage) ([]byte, error)   // ErrCancelled
    Choose(ctx context.Context, p ChoicePage) (int, error)          // fingerprint, questions
    Form(ctx context.Context, p FormPage) (map[string]string, error)
    Overview(ctx context.Context, p OverviewPage) (OverviewAnswer, error)
    Edit(ctx context.Context, p EditPage) error                     // calls p.Check and p.Save
    Progress(steps []Step) Progress                                 // Begin, OK, Warn, Info, Raw, Fail
    Result(ctx context.Context, p ResultPage) (Action, error)
}
```

- It replaces `Console` and `Editor`. The order of a run stays in `pcsetup`, so it is tested without a window, as today.
- `pcsetup/protocol.go`: the parser for §20.3.2, without I/O. It limits a line to 4 KiB and *Details* to 4 MiB (then the oldest lines go), and removes control characters, ANSI sequences and characters that change the writing direction. What it returns is shown as text only.
- `Mac.Interactive` gets the parser instead of a console: password when `[tidysafe-sudo]` arrives (C114), then answers only to `ask`.
- Removed: `Notepad`, `editCopy`, `keepRules`, `lineRelay`, the console allocation for setup, uninstall and maintenance runs. `status`, `diag`, `version` and `setup --plan` still write to the caller's console.

---

## 7. Tests

**§23.5, automatic**

- **Protocol:** every line type; unknown types ignored, unknown `ask` answered with `stop`; wrong nonce, no nonce, a line split at any byte, `\r\n`, overlong lines, control characters; end without `done`. Fuzz target.
- **Runs** with a scripted `UI` and a fake Mac: update, repair, older app, first setup, changed host key, wrong password three times, refusal before and after `BEGUN`, connection lost in every step, disk access twice, *Stop*. In each case: which result is shown, and that the password was cleared.
- **Passwords** appear in no raw output, log or error text.
- **Editor text:** unchanged text byte for byte (LF, CRLF, with and without a last line end, umlauts); line of a problem → position in the field.
- **`policy put`:** conflict, problems with lines, each key of the installer list, plain change, daemon refuses (old file back), daemon stopped, owner and mode of the new file, rules that name a removed category.
- **`install.sh`:** the functions of 5.1; `policy value` with the three variants of 5.4; every `step` ID of the script is known to the window and in its order; no `read` or `printf` of a question outside `ask`.
- **`archtest`:** no `os/exec` on the PC side; `pcsetup` does not import `pcgui`.
- **On Windows (`check.ps1`):** every page is created at 100 %, 150 % and 200 %; no text is cut off, Tab reaches every control, the password field is empty after reading.

**`mac-test.ps1`:** the functions of 5.1 with the Mac's own bash 3.2 and `tr`.

**§23.9, new items for the user's PC**

> 16. *Update the Mac…*: the overview names only what changes; each step gets its check mark; *Details* shows the raw output; at the end *TidySafe is up to date*. No console appears.
> 17. *Edit settings…*: change a label → in force at once, without a second password. A typing error in `mode` → problem with its line, a click goes there, nothing was saved. `dry_run` → `supervised` → password, overview with "write access", progress.
> 18. *Edit rules…*: as 17, without the installer.
> 19. Pull the network cable while the language model starts: *The connection to the Mac was lost*; afterwards *Try again* completes the installation.
> 20. Setup on a PC without TidySafe data (`TIDYSAFE_PC_DATA`): all pages by keyboard only, and at 150 %.

Item 1 changes: "Setup's window has the focus". Items 7 and 8 keep their content, in the window.

---

## 8. Other places in the specification

| Place | Change |
|---|---|
| §20.3 | *Run*: window instead of console; `edit\` and `rules-not-saved.yaml` no longer mentioned |
| §20.3.1 | sections 2 to 4 of this proposal; the fixed commands get `policy get`, `policy check`, `policy put` and, for a first installation, `~/tidysafe-install/bin/tidysafe policy check` |
| §20.3.2 | new: protocol (section 5.1) |
| §20.4.1 | no `AllocConsole` for setup, uninstall and maintenance runs |
| §14.5 | "in the editor of the PC app" instead of Notepad; steps 1 to 5 unchanged |
| SPEC-mac §7.4 | the table of 5.3 |
| SPEC-mac §17.2 | `policy get`, `check`, `put`, `value` |
| SPEC-webui §18.5 | until C137: *Settings → Mode* says "*Edit settings…*, change `mode:`, *Save*, *Install*"; the pages do not mention Notepad or a console. Afterwards SPEC-gui §18.6.6 |
| §20.7.2 | tray items unchanged |
| App. I.3, I.5 | commands without a console; `RICHEDIT50W` (`Msftedit.dll`), `SetThreadExecutionState`, `ShutdownBlockReasonCreate` |
| `INSTALL-MAC.md` A8, B1, B2, B3, B5, B6, part C | the pages of the window; much shorter, because the window says what to do |

**Row for `CHANGES.md`:**

> | C136 | **A window instead of the console** (asked for by the user 2026-12-23: the console is hard to read): setup, *Update the Mac…*, *Edit rules…*, *Edit settings…* and uninstall run in the maintenance window. The installer reports steps, questions and results to it (`install.sh --app`); the overview lists only what changes. Rules and settings are edited in the window, with problems by line, and no copy on the PC. Most settings are in force without the installer (`tidysafe policy put`). The installer reads `policy.yaml` through the Go parser and is copied again before every run. Notepad and the console are gone. New D35. | §5.1, §14.5, §17.2, §18.5, §20.3, §20.3.1, §20.3.2, §20.4.1, §7.4, App. I, §23.5, §23.9 |

---

## 9. Order of work

Each step is a patch of its own that works without the next one.

| Step | What | Works afterwards |
|---|---|---|
| a | `policy get/check/put/value`, table of the installer settings, `install.sh` reads through Go | *Edit settings…* still in Notepad, but without the installer for most changes |
| b | `install.sh --app`, protocol parser, `mac-test.ps1` | console as today |
| c | `pcgui` with the pages password, overview, progress, question, result; *Update the Mac…* in the window | the installer is readable |
| d | Editor; *Edit rules…* and *Edit settings…* in the window; Notepad removed | no copies on the PC |
| e | Setup and uninstall in the window; console removed | no console any more |
| f | `INSTALL-MAC.md`, README, checklist | |

The steps are built together with C137, in the order of **PROPOSAL-C137 section 8**: a, b, c first, d and e after the pages of the interface. The user's test of M5b comes afterwards.

---

## 10. Decisions taken here

Each can be changed with a word:

1. *Edit settings…* asks for the Mac password a second time when the installer is needed (2.2). Alternative: keep it in memory while the editor is open.
2. Step order: installer first (c), then the editor (d).
3. No form for the settings of a first installation.
4. The raw output is not saved on the PC; *Copy* is the only way to keep it.
