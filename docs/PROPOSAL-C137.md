# TidySafe — Spec proposal C137: a native user interface

Based on commit `3c271bd` (C134) and on PROPOSAL-C136. Status: **implemented (M6)**; the specification counts. For 1.0 (decided by the user 2026-12-23).
For the repository: `docs/PROPOSAL-C137.md`. The interface itself is specified in full in **`SPEC-gui.md`**, which replaces `SPEC-webui.md`. This document says what changes everywhere else, and in which order.

**C137 replaces C135 (WebView2).** The C135 patch is not merged. Section 7 says what can be taken from it. If the numbers C137 or D36 are already used, take the next free ones.

---

## 1. What changes, in short

| Today | With C137 |
|---|---|
| web pages from the Mac, shown in Chrome | windows drawn by `tidysafe-pc` |
| the Mac answers with HTML | the Mac answers with JSON; the functions that build the page data stay |
| `app.js` computes folder and name a second time while typing | the Mac computes them, with the code that files the document |
| password for the pages, saved in Chrome | none: each paired PC has its own token |
| port 8484 open on the PC for every program | no open port on the PC |
| offline page, CSRF, cookies, CSP | not needed |
| folder to copy | *Open folder* in Explorer, and copy |

Unchanged: everything about documents, rules, learning, journal and modes; the tunnel; tray and notifications; the reduced look and the words of the pages.

**Lost on purpose:** the interface can no longer be opened from another device with a browser. If that is ever wanted, the API is the place to start.

---

## 2. Decisions and invariants (`SPEC.md`)

New row in §1.4:

> | D36 | **The user interface is native** (C137): Win32 windows in the PC app, from RestoreSafe's window code. The daemon has an API and no web page. **The Mac decides, the PC draws:** the app has no domain logic, and both programs share only the pure packages `wire` and `version`. Replaces D24. | Decided by the user (2026-12-23): Chrome was the most annoying part; no browser engine, no diagnostic data, a smaller attack surface and full integration into Windows are worth the effort |

| Place | Change |
|---|---|
| §1.2 | the non-goal "a native GUI on the PC" is deleted; new non-goal: "an interface for other devices or systems than Windows" |
| §1.3 | *PC app*: "the Windows program with the window, the tray icon, the tunnel, notifications and setup" |
| D2 | "The UI binds to" → "The API binds to" |
| D3 | "contain only hashes (tokens of the PCs)" |
| D11, D32 | `/since`, `/api/summary` → Dashboard, `/v1/summary` |
| D24 | "**Superseded by D36** (C137)." |
| D25 | aligned with DeskSafe in "look, license, Go version, repository conventions and the Windows parts of §20.8"; browser rule and request guard are deleted |
| D30 | "The tunnel key and the token are stored with DPAPI"; the sentence on the UI password is deleted |
| D31 | "an offline page on the local port" → "the state in the window" |
| **I11** | "The UI listens on loopback only" → "The API listens on loopback only" |
| **I13** | "Every user mutation is authenticated with the token of a paired PC or by the peer UID of the socket, and logged with `actor: user` and an `actor_id`" |
| **I15** | unchanged |
| **I17** | delete "It listens only on `127.0.0.1:<ui port>`. It never stores the UI password and never adds credentials to browser requests." New: "**It opens no port.** It stores its token with DPAPI and sends it only through the tunnel. It starts no program with data from the Mac; Explorer is opened only below the folder the user has confirmed (§18.7). It writes … and where the user saves a file." |
| §3, §4.2 | picture and layout: `internal/wire`, `internal/api` (was `ui`), `internal/pcgui` |
| §4.5 | **no new module** |
| §5.1 | import rules of §18.2: the PC packages may also import `wire` and `pcgui`; `os/exec` nowhere on the PC side; `pcapp` stays the only package with an HTTP client on the PC |
| §21.2 | *Stolen PC key file*: "DPAPI blob, useless on another PC or account; the token is needed too; both are removed on the Mac". New row: *A web page or program on the PC*: "no port on the PC; on the Mac no request without the token, none from a browser" |

---

## 3. A token instead of the password

**Why no password any more.** The password protected the open port on the PC: every program could reach the page. That port is gone. What remains is the tunnel, which needs the key of this PC. Typed once and then saved, as in Chrome today, a password protects no better than a token beside the key: a program running as the same Windows user could read both.

| | Password | Token per PC |
|---|---|---|
| Strength | what the user chose, at least 12 characters | 256 random bits |
| Setup | choose, type twice, type at the first login | nothing |
| Several PCs | one for all | one each; one PC can be shut out alone |
| In the journal | `ui:admin` | `pc:<name>` |
| Protection at an open, unlocked PC | none once it is saved | none |

What needs more than the token stays with the Mac password: settings, rules, installation, and so also switching to `live` (C136).

**`secrets.yaml`** (§6.5):

```yaml
pc_tokens:
  - { name: "PC-NAME", sha256: "9f…", created: "2026-12-27T09:12:00Z" }
```

- SHA-256 is enough for 256 random bits (bcrypt slows down guessing of chosen passwords); so no login cache is needed any more.
- `tidysafe secrets set pc-token NAME` (as `tidysafe`; replaces the token with this name; prints it once), `secrets list` (names and dates), `secrets remove pc-token NAME`. `set ui-password` and `set api-token` are deleted.
- `NAME`: from the comment of `pc-tunnel.pub` (`tidysafe-pc@<COMPUTERNAME>`), 1–32 characters of `[A-Za-z0-9_-]`.
- **S9:** mode and owner of the file; every entry well-formed. No token at all is allowed: then nobody can use the interface.
- The file is read for every check, so a removed token stops working at once.
- **Installer:** creates the token when `pc-wants-token` is there, as today, and leaves it in `api-token` for the app. After the first token per PC, it deletes `ui_password_bcrypt` and `api_token_bcrypt`.
- `/v1/anchor` needs the token now, so nobody else can use up its limit. That closes the point *Journal anchor* of the review of 2026-12-22, together with the 24 hours warning of 5c.6.

**Settings** (§7.1): `ui.username`, `ui.api.enabled` and `ui.api.rate_limit_per_hour` are no longer used; still accepted, like `ui.ssh_host`, so existing settings stay valid. `ui.archive_shown_as` also serves *Open folder*. `ui.since.max_rows` limits the rows per page of *New since your last visit*.

---

## 4. PC side (`SPEC-pc.md`)

| Place | Change |
|---|---|
| §20.1 | picture and table without browser and local port; component *Window* → §18.4 |
| §20.3 prerequisites | Chrome is deleted; nothing is needed but Windows and Remote Login on the Mac |
| §20.3 step 7 | the token is per PC |
| §20.3 step 9 | the links `tidysafe-edit-rules:` and `tidysafe-edit-settings:` are removed from `HKCU`; `tidysafe:` stays (DeskSafe) |
| §20.3 *Several PCs* | every paired PC has window and notifications |
| §20.3 *afterwards* | no `Chrome\`. The first start after C137 deletes `Chrome\` and `Edge\` with the saved password; if in use, at the next start |
| §20.4.2 | no local port; with `--logon` the window opens at once and shows *Connecting* |
| §20.4.3 | *Local port* and *Local port taken* are deleted. **The window uses the live connection of the supervisor**, never one of its own; at most 6 channels at once (4 for the window, 1 poller, 1 reserve) |
| §20.4.4 | *Error* without "port taken"; new: *Mac older / newer than the app* (icon normal, bar in the window; notifications go on) |
| §20.4.5 | *Offline page* → *The window without a connection*: §18.4 |
| §20.4.6 | *Open*: window to the front, restored if minimized, on the page it shows; if there is none, a new one on the Dashboard. The anchor check runs beside it and never delays the window. A notification about a waiting document opens the Dashboard. The check of the foreign port (C84) is deleted |
| §20.6 | paragraph *UI password* → section 3 above |
| §20.7.1 | *App window* → §18.4. Finding a window by its title (C89, C99), its icon from outside (C90) and the manifest are deleted |
| §20.7.3 | `/v1/summary`, no rate limit per hour (the interval of the poller stays) |
| §20.8 | shared with DeskSafe: data folder, resources, manifest, build, look. The browser window is listed as different |
| App. I.1 | `ui_port` = port of `ui.bind` on the Mac, nothing on the PC; new `archive_folder` (§18.7) |
| App. I.2 | `state.json`: `window`, `columns`; implausible values are ignored |
| App. I.3 | `open` as before; no command opens a browser |

---

## 5. Mac side

| Place | Change |
|---|---|
| `internal/ui` → `internal/api` | handlers return `wire` types. **Kept:** the queries and the functions that build the data (`loadWaiting`, `loadNew`, `result`, `computed`, `trail`, `findDocuments`, `eventText`, …) and their tests. **Deleted:** templates, `app.css`, `app.js`, `assets.go`, `flash`, CSRF, Basic auth, `manifest`, sort and page links |
| new | `/preview` (from `try`), `expect` in `file`, dates as `3.12.2026`, JSON errors (from `explain`) |
| `ResolveItem` and the other commands | unchanged; the comparison with `expect` runs in the worker, directly before the intent (I7) |
| §17.1 | the control socket is unchanged; its commands are not part of the API |
| §21.3, App. G | rules unchanged; comments and messages say "the interface" instead of "web page". Installer and go-live check ask `/healthz` |
| `INSTALL-MAC.md` | B4: *TidySafe opens on the PC* instead of `ssh -L`; the password of the web page is gone from B2 and part C |

**`CLAUDE.md`** of the repository: first paragraph (native window instead of web UI), sources of truth (D1–D36), rule 4 (`wire` is shared, `pcgui`), rule 6 ("the API bind, Host checks"), and *UI styles* (`app.css` → the theme in `pcgui/widget`, a change there is made in RestoreSafe too).

`tidysafe status`, `stop`, `resume` and the other commands stay the way to look at the Mac without the PC app.

---

## 6. Tests

**One set of examples for both sides.** `internal/wire/testdata/` holds one JSON file per page and state, from generated data (I14). The Mac's tests build the page from the synthetic index and compare it with the file; the PC's tests read the same file and check what the window shows. A change that only one side knows breaks a test.

| Area | Tests |
|---|---|
| **API** (§23.4 I11, I13; replaces the tests of forms and headers) | no token, wrong token, token of a removed PC → 401; `Origin`, `Cookie`, `Sec-Fetch-Site` with a right token → 403; wrong `Host` → 421; unknown field → 400; halted → 423 for every action except `seen`; version → 409; no answer has the content type HTML; no name, IBAN or amount unmasked without `reveal` |
| **`/preview`** | the same results as `file` for all cases of the present `result` and `review` tests; journal, index and worker untouched |
| **`expect`** | target changes between preview and filing (learned scheme, name taken, settings) → 409, nothing moved |
| **Client** | tunnel ends before, during and after a request; an action is never sent twice; answers too large, cut off, not JSON; older and newer API number |
| **View models** | every example file: texts, enabled buttons, which button is primary, bars, *File now* only with the right result; input stays through refresh, 409, 422 and offline |
| **Hostile text** | `&`, `<a href=…>`, line breaks, control characters, RTL override, 10,000 characters, in every text field of every page; fuzz target for the client |
| **Images** | wrong size in the header, cut off, 1 × 100,000, not PNG |
| **Folders** | table for §18.7: below the root, `..`, other drive, `\\server`, `\\?\`, `C:\x:stream`, `CON`, upper and lower case |
| **Window** (`check.ps1`, Windows) | every page is created with every example file at 100, 150 and 200 %, and at 820 × 600: no control outside its card, no text cut off without a tooltip, tab order complete, every control has a name; 50 page changes without growing numbers of GDI and USER handles |
| **`archtest`** | rules of §18.2; no `net.Listen` and no `os/exec` on the PC side; no `html/template` on the Mac |

**§23.9, for the user.** Items 11 (foreign port) and 14 (Chrome) are deleted; in item 1 the test without Chrome goes; item 4 checks the bar of §18.4 instead of the offline page. New:

> 21. Uninstall Chrome or rename its *App Paths* key: nothing changes for TidySafe. `netstat -ano` shows no listening port of `tidysafe-pc.exe`.
> 22. File ten documents only by keyboard. Then ten by mouse.
> 23. While typing in a waiting document: pull the network cable, wait for the bar, plug it in: the text is still there, *File now* works.
> 24. The same document in two PCs, or corrected in the archive while it is open: *File now* refuses with a clear message.
> 25. *Open folder* for a filed document: Explorer shows it selected. *Save original…*, open it in the PDF reader: protected view.
> 26. 100, 150 and 200 %, a second screen, high contrast; Narrator reads a waiting document so that it can be filed.
> 27. A week of normal use. What was better in the web page?

---

## 7. What can be taken from C135

- Window place in `state.json`, one window brought to the front, the thread with its own message loop, removal of the Chrome check and of the `Chrome\` folder.
- Not: the package `webview`, the login dialog, `ui-login.dpapi`, the rules for addresses.

The trial program is no longer needed.

**DeskSafe** keeps its browser window for now. Its decision 3 ("no embedded engine") stays right.

---

## 8. Order of work

C136 and C137 share the window code, so they are built together. Each step is a patch of its own, `check.ps1` stays green, and **the web pages work until step 9**.

| Step | From | What | Afterwards |
|---|---|---|---|
| 1 | C136 a | `policy get/check/put/value`, installer reads through Go | most settings without the installer |
| 2 | C136 b | `install.sh --app`, protocol parser | – |
| 3 | C136 c | `pcgui` with `win32` and `widget`; maintenance window; *Update the Mac…* | the installer is readable |
| 4 | C137 | `wire`, `/v1/…` beside the pages, example files, `/preview`, `expect` | API complete and tested |
| 5 | C137 | client; window with shell, bars, Dashboard, Documents; `tidysafe-pc.exe open --native` for trying | first real use |
| 6 | C137 | waiting document with live result and page images; document page | **filing in the new window** |
| 7 | C137 | create a rule, Rules, Settings, Log, *Open folder* | everything is there |
| 8 | C136 d, e | editor; setup and uninstall in the window | no console, no Notepad |
| 9 | C137 | tokens per PC; *Open* opens the new window; local port, web pages, password and Chrome removed | one interface |
| 10 | both | `SPEC-gui.md` replaces `SPEC-webui.md`, `INSTALL-MAC.md`, README, checklist §23.9 | 1.0 candidate |

- **Try it after step 6:** the waiting document is the page that is used most and is the hardest to build. If something is wrong with the approach, it shows there, and the web pages still work.
- Between steps 4 and 9 both interfaces exist; changes to the pages wait until step 9. Until then `/v1/…` accepts today's API token, and the web pages keep their password.
- In the plan: a milestone **M6 — Native interface**, before the user's big test of M5b, which then tests the new window. M5b items about the web pages are closed without that test.

**Row for `CHANGES.md`:**

> | C137 | **Native user interface** (decided by the user 2026-12-23; replaces C135): the pages are windows of the PC app, with the look and words of the web UI. The daemon answers with an API (`/v1/…`) instead of web pages; it computes everything, also the result while typing, and files only what the window shows (`expect`). Chrome, the port on the PC, the offline page and the password of the pages are gone; each paired PC has its own token. *Open folder* shows a document in Explorer. `SPEC-gui.md` replaces `SPEC-webui.md`. New D36, D24 superseded; D2, D3, D25, D30, D31, I11, I13, I17 adapted. | SPEC-gui; §1–§5, §6.5, §7.1, §20, §21, §23.4, §23.5, §23.9, App. I |

---

## 9. Decisions taken here

1 is confirmed; the others can each be changed with a word.

1. **No password for the interface**, a token per PC instead (section 3). **Confirmed by the user (2026-12-23).**
2. The web pages are removed completely (step 9), not kept as a second way in.
3. *Open folder* only shows the document; it does not open it.
4. Light colors only, as before.
5. Lists stay divided into pages of 50 rows, as today.
