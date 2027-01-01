# TidySafe — Specification: User interface and "Since your last visit"

Part of the TidySafe specification; overview, decisions and invariants: [SPEC-core.md](SPEC-core.md); which file holds which section: [README.md](README.md). Section and appendix numbers are global across all files.

This file replaces `SPEC-webui.md` (C137). The user interface is a native Windows window in the PC app (`tidysafe-pc`, §20). The Mac has no web page any more; it answers the app through the API of §18.3.

---

## 18. User interface

### 18.1 Principles

1. **The Mac decides, the PC draws.** Everything that needs knowledge of documents, rules or settings is computed on the Mac: proposals, targets, reasons, results, masking, order, counts and their words. The app has no domain logic and computes no folder, name or date.
2. **What the window shows is what happens.** *File now* files exactly to the full path and file name on the screen; the Mac refuses if its own result differs (§18.6.3).
3. **One primary button per page.** Nothing that moves files happens without a click on a button that says so.
4. **Nothing typed is lost** by a refresh, a refusal or a lost connection.
5. **Plain words.** Internal names, event names and file IDs are only in the *Technical* view and the *Technical log*.
6. **Text from documents is untrusted** (I5) and only ever shown as text (§18.9).
7. **Look as before:** the reduced look of the web UI stays (§18.4), in the visual language of RestoreSafe (its SPEC-gui §3.3), from which it came.

### 18.2 Structure

```
 PC: tidysafe-pc.exe                                             Mac: tidysafe daemon
 ┌──────────────────────────────────────────────┐               ┌─────────────────────────────┐
 │ window (own thread)     pcgui, pcgui/widget  │               │ internal/api                │
 │   ▲ view models (pure)  pcgui/view           │   SSH tunnel  │   handlers → wire types     │
 │   │ wire types          internal/wire  ──────┼── direct-tcpip┼─► 127.0.0.1:<ui port>       │
 │ client                  pcapp/client.go      │   JSON, PNG   │   read-only index, snapshot │
 │ tunnel, poller, tray    pcapp                │               │   commands → worker         │
 └──────────────────────────────────────────────┘               └─────────────────────────────┘
```

| Package | Side | Content |
|---|---|---|
| `internal/wire` | both | Types of the API and the API number. Pure: standard library only, no function that does I/O. The only package both programs share besides `version` |
| `internal/api` | Mac | HTTP handlers, token check, limits. Was `internal/ui`: the functions that build the page data stay, templates, static files, forms, cookies and CSRF go |
| `internal/pcapp/client.go` | PC | Requests through the live tunnel; errors as Go errors |
| `internal/pcgui/view` | PC | Pure functions from wire types and input to what each page shows; every fixed text of the window (`strings.go`). No Windows import |
| `widget`, `win32` of [safekit](https://github.com/phsc84/safekit) | PC | Controls and thin Windows layer, shared with RestoreSafe and DeskSafe (`docs/SPEC-toolkit.md` there) |
| `internal/pcgui` | PC | Window, shell, one file per page. Renders view models, forwards input, decides nothing |

Import rules (§5.1, enforced by `archtest`): `view` imports `wire` and the standard library only; only `pcgui` imports the toolkit; no daemon package imports `pcapp`, `pcgui` or `pcsetup`, and the other way round.

### 18.3 The API

#### 18.3.1 Transport and access

- HTTP/1.1 on `ui.bind` (`127.0.0.1:<port>`, D2). Reachable from the PC only through the tunnel (I15). The app dials `direct-tcpip` itself; **it opens no local port on the PC**.
- **Token:** every request needs `Authorization: Bearer <token>`, `/healthz` excepted. Each paired PC has its own token (32 random bytes, `ts_…`), created by the installer, stored on the PC with DPAPI and on the Mac as SHA-256 (§6.5). The comparison takes constant time. Missing or wrong → 401 without a body; after 5 failures in 5 minutes each further one waits 2 s.
- **Browsers are refused:** a request with an `Origin`, `Cookie` or any `Sec-Fetch-*` header → 403, whatever its token. `Host` must be exactly `127.0.0.1:<port>`, otherwise 421. As a browser never has the token by itself, a web page cannot act for the user, and CSRF tokens are not needed.
- **Answers:** `application/json`, `image/png`, `text/csv` or `application/octet-stream`; always `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`. No HTML at any address.
- **Limits:** request body 64 KiB, strict JSON (unknown field → 400); answer at most 8 MiB in the client, except downloads. At most 4 requests at once per token.
- Pages never wait for the worker: state from the snapshot, data from the read-only index, as before. During a `reindex` → 503.

#### 18.3.2 Version

`wire.API` is a number, raised with every change that an older partner would not understand. It stands in every answer. Before the first page, the app asks `GET /v1/hello`.

| Case | What the window shows |
|---|---|
| same number | the page |
| Mac older (also 404) | "TidySafe on the Mac is older than this app." with *Update the Mac…* (primary) |
| Mac newer | "This app is older than TidySafe on the Mac. Use the newer tidysafe-pc.exe." |

There is no compatibility layer, because the app carries the Mac program of its own build (C111). `/v1/summary` keeps its meaning across numbers, so notifications go on when the numbers differ.

#### 18.3.3 Requests

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | `ok`; no token, no data (installer, go-live check) |
| GET | `/v1/hello` | API number, version |
| GET | `/v1/summary?after=` | counts and attention for the poller (§20.7.3); was `/api/summary` |
| GET | `/v1/anchor?seq=` | journal anchor (§20.5); was `/anchor`, now with the token |
| GET | `/v1/dashboard?waiting_page=&page=&to=&reveal=` | Dashboard |
| POST | `/v1/seen` | `{to_seq, log}`; with `log` only the changes in the Log were seen (§19.1). Also while halted, it moves no files |
| GET | `/v1/waiting/{id}?reveal=` | one document that waits for the user |
| POST | `/v1/waiting/{id}/preview` | `{values}` → target, what is missing, errors by field, name taken (§18.6.3). **Changes nothing**, is not journaled, never reaches the worker |
| POST | `/v1/waiting/{id}/file` | `{version, values, expect}` |
| POST | `/v1/waiting/{id}/unfile`, `/reopen` | `{version}` |
| POST | `/v1/waiting/{id}/delete` | `{version}` → into the trash (§12.8) |
| POST | `/v1/waiting/{id}/return` | `{version}`; the same, after the app has saved and checked the document in Downloads (§18.7) |
| POST | `/v1/waiting/approve` | `{items: [{id, version, expect}]}`, at most 50; `supervised` only. `expect` is the path in the list, as for `file` (C221) |
| GET | `/v1/waiting/{id}/places` | where account, date and sender of the proposal stand on the page images (§18.6.3, C245). Places only, no text of the document. Asked for after the page; may wait for the worker, which reads the words once |
| GET | `/v1/waiting/{id}/rule?reveal=` | TidySafe's proposal for a rule |
| POST | `/v1/waiting/{id}/rule/check` | `{rule}` → what it would do; stores nothing |
| POST | `/v1/waiting/{id}/rule` | `{rule, accept}` → creates it |
| GET | `/v1/documents?from=&to=&result=&method=&category=&q=&sort=&desc=&page=` | *Documents*, 50 per page, as every list |
| GET | `/v1/documents.csv?` the same | all matching rows (C105, C129 rules unchanged) |
| GET | `/v1/documents/{file_id}?reveal=` | document page |
| GET | `/v1/documents/{file_id}/pages/{n}` | page image, n ≤ 5, PNG |
| GET | `/v1/documents/{file_id}/original` | the file; place, link count and hash are checked first (404 if moved or changed) |
| POST | `/v1/documents/{file_id}/correct` | `{version}` → `{review_id}` |
| POST | `/v1/documents/{file_id}/confirm` | `{version, values}` |
| POST | `/v1/documents/{file_id}/restore` | `{version}` → out of the trash; it waits again |
| GET | `/v1/bin?page=` | *Bin*: what is in the trash, `from` and `up_to` (first and last event of the whole list) |
| POST | `/v1/bin/empty` | `{up_to}` → removes everything up to this event for good (§12.8) |
| POST | `/v1/uploads/look` | `{}` → the ingest agent looks into the upload folder now (C236); `conflict` if `ingest.enabled` is off |
| GET | `/v1/rules?sort=&desc=&reveal=`, `/v1/rules/{id}?reveal=` | rules in force |
| GET | `/v1/settings?sort=&desc=&reveal=` | settings in force, read-only (I6); `sort` and `desc` order the categories |
| GET | `/v1/log?from=&to=&category=&q=&sort=&desc=&page=` | *Log* |
| GET | `/v1/log/technical?from=&to=&event=&file=&page=` | every event |

`actor_id` of every action is `pc:<name of the PC>` (I13). Older records keep `ui:<name>`; both are shown as "You".

#### 18.3.4 Errors

A refused request answers `{"api": n, "error": {"code", "message", "fields"}}`. `message` is a finished sentence; `fields` maps field names to a text.

| Status | `code` | In the window |
|---|---|---|
| 400 | `bad_request` | "The app and the Mac do not understand each other", *Copy details* |
| 401 | `token` | state *Error*: *Run setup* |
| 404 | `not_found` | "This document no longer exists" and back to the list. Only for an address with an ID; a page that always exists answers 503 instead |
| 409 | `conflict` | the item is loaded again, the input stays, the message stands above it |
| 422 | `fields` | each message at its field; focus on the first one |
| 423 | `stopped` | "Nothing was changed. TidySafe is stopped on the Mac." |
| 503 | `busy`, `unavailable` | "Nothing was changed. Try again in a moment.", *Try again* |
| 504 | `pending` | "TidySafe is still working on it." The app loads the item every 5 s until its version changes, for at most 2 minutes |

**An action whose answer is lost** (connection broken after sending) is never repeated by itself. The Mac may still be carrying it out, so the app proceeds as for 504 when the connection is back: it loads the item every 5 s, for at most 2 minutes. Version changed → its result is shown. Unchanged after that → "This was not done, as far as the Mac knows. Try again.", and the button is there again. Trying again is safe: if the first request was carried out after all, the second one is refused because of its version (409).

#### 18.3.5 Types (normative shape)

```go
package wire

const API = 1

// Every answer to a page request: the shell and the page.
type Envelope[T any] struct {
	API   int   `json:"api"`
	Shell Shell `json:"shell"`
	Page  T     `json:"page"`
}

type Shell struct {
	Mode     string `json:"mode"`      // dry_run, supervised, live
	ModeText string `json:"mode_text"` // what it means
	Stopped  *Stop  `json:"stopped,omitempty"`
	Waiting  int    `json:"waiting"` // Waiting for you
	New      int    `json:"new"`     // new since the last visit
	Version  string `json:"version"`
	Refresh  int    `json:"refresh_seconds"` // 0 = off
	Tail     int64  `json:"tail_seq"`
}

type Stop struct{ Text, Why, Code string }

// Target is a place in the window, never an address.
type Target struct {
	Page string            `json:"page"` // dashboard, waiting, document, documents, rule, rules, settings, log, technical
	ID   string            `json:"id,omitempty"`
	With map[string]string `json:"with,omitempty"` // filters of the page
}

type Tone string // "", ok, info, warning, critical

type Fact struct {
	Name string  `json:"name"`
	Text string  `json:"text"`
	Tone Tone    `json:"tone,omitempty"`
	To   *Target `json:"to,omitempty"`
}

type Option struct{ ID, Label string }

type Pages struct{ Page, Pages, Total int }

// Place is where a document is or would be. Values that are not known yet stand as ‹…› in it.
type Place struct {
	Folder string `json:"folder"`         // as the user sees the archive
	File   string `json:"file"`           // with its extension
	Full   string `json:"full"`           // the full path
	Exists bool   `json:"exists"`         // the document is there now
	Root   string `json:"root,omitempty"` // ui.archive_shown_as; "" = path on the Mac
}

type Attention struct {
	Severity, Text, Since string
	To                    *Target
}

type WaitingRow struct {
	ID, Name, Reason, Why, Age string
	Place                      Place
	Open                       []string // what is missing
	Version                    int64
	Selectable                 bool
}

type DocumentRow struct {
	FileID, Name, Time, Result, Sender string
	Category, Date, Decided            string // Documents only
	Waiting                            bool
	Place                              *Place
	To                                 Target
}

type Dashboard struct {
	Attention               []Attention
	Waiting                 []WaitingRow
	WaitingAt               Pages
	Bulk                    bool // supervised
	Since                   string
	New                     []DocumentRow
	NewAt                   Pages
	From, To                int64 // the range: From < seq <= To
	Hash                    string
	FoundInArchive, Changes int
}

type Values struct {
	Category  string `json:"category"`
	Sender    string `json:"sender"`
	Date      string `json:"date"` // as typed
	MonthOnly bool   `json:"month_only"`
	Payment   string `json:"payment"`
	Folder    string `json:"folder"` // "" = computed
	File      string `json:"file"`   // "" = computed; without extension
	Suffix    string `json:"suffix"`
	Learn     bool   `json:"learn"`
}

// Places is where the values of a proposal stand on the page images (C245).
type Places struct{ Account, Date, Sender Found }

type Found struct {
	Text string // for the user: "Page 1", or why nothing is framed
	At   []Spot
}

// Spot is a part of page 1 to 5, in ten-thousandths of its width and height.
type Spot struct{ Page, Left, Top, Right, Bottom int }

type Preview struct {
	Place         Place             // what would happen now
	Folder, File  string            // the computed ones, shown as placeholders
	Open          []string          // what is missing, in the words of the form
	Fields        map[string]string // errors by field
	Taken         bool              // another document has this name
	Paid          bool              // named by payment: "Paid on", "Paid with"
	Payment       string            // the usual one of this sender; the app fills it in if empty
	OnlyUserKnows bool              // the folder has to be entered
	NoDay         bool              // folder and name are the same without the day of the date (C145)
}

type Waiting struct {
	ID, FileID, Name, Status, Reason, ReasonText string
	Check                                        []string
	Note                                         string
	Version                                      int64
	Prev, Next                                   string
	Position, Total                              int
	CanFile, CanTry, CanReopen, CanDelete        bool // CanDelete: also move back to Downloads
	Images                                       Images
	Values                                       Values
	Preview                                      Preview
	Categories, Payments                         []Option
	Senders, Known, Folders                      []string
	Printed                                      string
	Source                                       Fact
	Facts                                        []Fact
	Masked                                       bool
	CanRule, SeveralKinds                        bool
	Like                                         *Like // of the similar document (C215)
}

type Like struct{ Sender, Payment, Suffix string }

type Images struct {
	Pages int // that can be shown, at most 5
	More  string
}
```

The other pages (`Document`, `Documents`, `RuleDraft`, `Rules`, `Rule`, `Settings`, `Log`, `Technical`) carry the fields of today's data objects in `internal/ui` (`fileBody`, `documentsBody`, `ruleDraftBody`, `rulesBody`, `ruleBody`, `configBody`, `logBody`), with these replacements: links → `Target`, previous/next links → `Pages`, `selected` flags → the value in the filter, everything about CSRF and forms → gone. All field names are lower snake case in JSON. `Document` has `Trash {Text, CanRestore}` while the document is in the trash.

Conventions:

- **Times** are finished strings in `ui.timezone` (C129). Empty values are empty; the app shows "—".
- **Masking** (§18.8) has happened on the Mac. `reveal=1` answers one request unmasked; the app keeps no unmasked answer after the page is left.
- **Order and page** are decided by the Mac; the app sorts nothing.

### 18.4 The window

- **One window**, in the resident app, on a thread of its own with its own message loop. Tray, tunnel and poller never wait for it. A panic in it is caught and logged; the window closes, the app goes on. Closing the window keeps the app in the tray.
- **Size:** 1000 × 900 at 96 dpi the first time, less on a low screen (C131); at least 820 × 600. Size, place and maximized state are kept in `state.json` (`window`); a place that is on no screen any more is ignored.
- **Title:** "<page> – TidySafe". Icon and app ID of TidySafe (`TidySafe.PC`).
- **Opens at once:** the frame is there within half a second, before the Mac has answered. "Loading…" appears only after 300 ms.
- **Colors, fonts and sizes:** the theme of RestoreSafe (SPEC-gui §3.3 there), the source of today's `app.css`: surface, sidebar 160, cards with 8 px corners, Segoe UI Variable, Segoe Fluent Icons, accent `#0F6CBD`. Light only; high contrast uses the system colors.
- **Mode colors** as before: dry run purple, supervised amber, live green. A state always has a word, never only a color.

**Shell:** sidebar with TidySafe, the six pages, and at the foot the mode (click: *Settings → Mode*) and the Mac's version (tooltip: commit). *Dashboard* carries two counts, *Waiting for you* and *New*, each with a tooltip. Above the content: breadcrumb, title, one line of description. Between them and the page the **bar**, one at a time:

| Bar | When | Text and button |
|---|---|---|
| Stopped (red) | halted or kill switch | reason in words (C130), what to do on the Mac |
| Offline (grey) | tunnel down or no answer for 5 s | "The Mac is not reachable since 09:12. What you see is from 09:11.", *Reconnect now* |
| Daemon down (red) | tunnel up, no daemon | "TidySafe is not running on the Mac.", *Update the Mac…* repairs it |
| Blocked / Error (red) | §20.4.4 | cause and fix, *Run setup* |
| Message | after an action | "scan_0042.pdf was filed as …", closes with the next action or × |

**Without a connection** the last page stays readable, all buttons that need the Mac are disabled, input stays. When the connection is back, the page loads again by itself. If nothing was loaded yet, the page shows the state in the middle. Nothing is kept on the disk.

**A page changes at once** (C238): while its controls are made anew, a picture of the window as it was covers it. It goes when the new page is painted completely. The whole page is made anew, never only a part of it, so that it cannot show something old; the layout runs while the page is hidden (C239).

**Navigation:** breadcrumb, *Back* (Alt+Left, mouse button), the sidebar. Every page remembers its filters, order and scroll position until the window is closed.

### 18.5 Controls

| Element | Windows control and rules |
|---|---|
| Tables | `SysListView32`, report mode, full-row select. Click on a header sorts (the Mac sorts), with an arrow in the header; dragging sets the width, double-click on the edge fits it; *Reset column widths* in the header's context menu. Widths are kept per table in `state.json` (`columns`, numbers only). What is cut off has a tooltip. Double-click or Enter opens the row |
| Row menu | right click, Shift+F10 or menu key: *Open*, *Open folder*, *Copy folder*, *Copy file name*, *Copy full path*; the same actions stand as buttons under the table for the selected row |
| Check boxes in tables | only *Waiting for you* in `supervised`; the header box selects all that can be selected |
| Text fields | standard edit fields with a cue text; a value is shown from its first character if the field has room for it (C201); the message of a wrong field stands below it and is its accessible description. Input that does not fit is cut off at the limit of the field, and the same place says so ("Only 40 characters fit here. The rest was left out.") until there is room again; for a line of filters below the line, with the name of the field (C224) |
| Suggestions | sender and folder: edit field with a list below that filters while typing (at most 8 visible); ↓ goes into it, Esc closes it. Free text is always possible |
| Date | edit field, cue `YYYY-MM-DD`, with a calendar button. The Mac reads `2026-12-03` and `3.12.2026`; when the field is left, the Mac's form is shown |
| Choice | drop-down list |
| Page images | own control: all pages below each other, fit to width; `Ctrl`+wheel and `Ctrl`+`+`/`-`/`0` zoom from 50 % to 300 %; dragging moves; page number at the corner. Images load as they come into sight |
| Facts | two columns, name and value. Values can be copied (context menu, `Ctrl+C`) |
| Confirmations | `TaskDialog` with named buttons, without links |
| Links | buttons in link style for places in the window. `SysLink` is not used for anything that comes from the Mac (§18.9) |

**Keyboard**

| Key | Does |
|---|---|
| `Alt+1` … `Alt+6` | Dashboard, Documents, Bin, Rules, Settings, Log |
| `F5` | load again |
| `Ctrl+F`, `/` | text filter (*Documents*, *Log*); `/` not while typing |
| `Alt+Left` | back |
| `Ctrl+Enter` | *File now*, only on a waiting document and only if the button is enabled |
| `Ctrl+PageUp`, `Ctrl+PageDown` | previous, next waiting document |
| `Esc` | closes a list or dialog; never leaves a page |

Enter in a text field never files a document. Every function is reachable by keyboard, the focus is visible, tab order follows the reading order.

### 18.6 Pages

Wireframes: Appendix J.2.

#### 18.6.1 Dashboard

1. **Needs your attention:** active items (§19.3) by severity, with *Open*. Only if there are any.
2. **Waiting for you:** every open item, oldest first (in `dry_run` the virtual ones too): original name, to check, folder, file name, please add, age. In `supervised`: check boxes and *Approve n selected*. If none is complete: "Nothing can be approved from the list: every document here still lacks something." Empty: "Nothing is waiting for you."
3. **New since your last visit:** one row per document (§19.2), newest first: time, original name, result, sender, folder, file name. More than 20 files found in the archive are only counted. Changes that are not about a document: "3 changes in the Log"; the link opens the Log without filters, and the line goes once they were shown there (C243). *Mark as seen* moves the cursor to the end of the range shown; what arrives later stays new. An upload appears with its result, so together with its row in *Waiting for you*, and not while it is still being read; if a run ends without a result, it appears then (C225). The time of the last visit stands beside the title, after the number of documents if there are any. Empty: "Nothing new.", or "Nothing has happened yet." before the first visit. The card shows no numbers of events and no checksum: the PC app compares the anchors itself (§20.5, C229).

*Check for uploads* below *Waiting for you* (C236) is for a user who waits for an upload: the Mac looks into the upload folder at once (SPEC-mac §22.4.3), and the page loads every 2 s until a new document appears, for at most 90 s. Then a message says that iCloud may still be uploading.

*Mark as seen* is primary only if nothing is waiting. **Refresh:** every `ui.since.refresh_seconds` while the window is visible, and when a poll finds something new; not while rows are checked, a menu is open or a column is dragged. Selection and scroll position stay.

#### 18.6.2 Documents

Filters *From*, *To*, *Result*, *Decided by*, *Category*, *Text*; they apply when a choice is made, in text fields after 400 ms or Enter. *Clear* appears once a filter is set. *Result* also has *In the bin* and *Moved to Downloads* (C143). Table and content as C105: arrived, original name, category, sender, date, decided by, result, place. Under it: page, number of documents, *Save as CSV…*. A filter that cannot be read shows its message and no rows.

#### 18.6.3 A document that waits for you

Left the page images, right in this order: *File this document*, *From the similar document*, *What TidySafe knows*, *Always the same?*. At 1000 × 900 everything needed for the decision fits without scrolling.

**File this document**

- Reason in words, what to check, then the **result**: full path (of the folder, without the file name), file name, *please add* (C141). Values still missing stand as ‹…› and are highlighted.
- **Fields:** category (by precedence), sender (suggestions: possible senders first, then known ones), date with *Only month and year* (C133; not shown if folder and file name have no day anyway, unless it is ticked or was ticked in the proposal, C145), and for invoices named by payment *Paid on* and *Paid with* instead. *Other folder or file name, suffix* is folded away; it opens by itself if one of these has a value or an error, the name is taken, or only the user knows the folder. The computed folder and name are the cue texts of their fields. *Use this folder and name scheme for future documents from this sender*.
- **Account** (C245; not if the policy has no accounts): a line between sender and date with the label of the own account the document belongs to and its IBAN, masked like everywhere else. It is the account of §10.8, which decides the folder and the name. If there is none, the line says why: no IBAN in the document, none of an own account, several own accounts (with their labels), or another IBAN before the own one (C212).
- **Where the values were found** (C245): the page images frame the places of account, date and sender, each in a color of its own, and a sign in this color stands beside the label of the field. Below the images, one line per value, in the order of the form, explains its color and says on which page the value stands, or why nothing is framed. The lines are there from the start, so nothing on the page moves when the answer comes, and the page does not wait for it.
  - *Account:* every place of the IBAN of the line above. If it is not clear which account it is, the IBANs in question: those of the own accounts, and the one before them.
  - *Date:* the place the date was taken from, which is the one with the strongest keyword (§10.4); if it came from somewhere else, for example a rule, the letterhead or the language model, every place where it is printed. For a proposal of a month only, nothing.
  - *Sender:* the first place of the words that identified it (`issuer_text`), else of its name.
  - Nothing is framed by guess. A value that is not printed on the pages with an image says so; a rule or a similar document never stands in for a place in the text. At most 50 places per value.
  - The frames belong to the proposal: the one of date or sender goes when the user changes the field, and comes back with the old value.
- **Live result:** 200 ms after the last input the app sends the fields to `/preview` and shows the answer. One request at a time; a newer input cancels the older one. The result comes from the same code that files the document. The copy of these rules in `app.js` is gone.
- **File now** is enabled when nothing is missing, no field has an error, and the result on the screen belongs to the present input. It sends the input, the item's version and `expect`, the full path and file name shown. If the Mac's own result differs from `expect`, it files nothing → 409: "The target has changed. Check it again."
- While the action runs, the button says "Filing…" and nothing can be sent twice.
- **Leave unfiled:** the file stays in the review folder; it can be reopened.
- **After filing** the next waiting document opens, after the last one the Dashboard, with the message what was filed where. A learned name without a date is mentioned (§11.1).
- **`dry_run`:** the fields work, the result is shown; *File now* is disabled with "Dry run: nothing is filed".
- **Input stays** in memory per document until it is filed or the window is closed, also when another page is opened. *Reset to proposal* appears once something was changed.

**From the similar document** (C215), if the proposal comes from an archived document: its sender, *Paid with* (for invoices named by payment) and suffix, each with *Take over*, which puts the value into the form, and *Take over all*. A value that is in the form already says *Taken over*. Sender and payment method are those TidySafe knows, else those in the name of the invoice. Not offered: the date, which belongs to the other document, payment methods that are not in the policy any more, and values that would be masked.

**What TidySafe knows:** source of the proposal (rule, similar document with link, language model, learned), the other similar documents in the proposed folder as *Also similar*, each with its folder and a link (C261), facts, *Show the full IBAN*, *Who decided what, and why* (→ document page). Facts of the model as before (C54, C56): its confidence only in the technical log.

**Always the same?** → *Create a rule*, recommended for a sender with several kinds of documents.

**Does not belong here?** (C143; for an open or unfiled document, not in `dry_run`)

- *Move back to Downloads* saves the document in the Downloads folder of this PC, or the folder chosen in *Settings*, and takes it out of TidySafe (§18.7). The message says where it is.
- *Delete…* asks first, then puts it into the bin. The message says until when it can be restored.
- Both open the next waiting document, like *File now*. A stopped daemon disables both.

*Previous*, *n of m* and *Next* follow the order of the Dashboard.

#### 18.6.4 Create a rule

Left *What the rule says*: conditions as sentences with check boxes, words the document contains (one field more than filled ones), category, sender, *Order* folded away. Right *What it would do*: decides this document or why not; note if the date stays open; to how many archived documents it applies; the table of those that would be treated differently. *Check* computes the right side; after any change on the left it is marked "Changed. Check again." and *Create rule* is disabled. If archived documents would be treated differently, *I have looked at them, the rule is right* has to be ticked. *Create rule r-0008* is primary only then. It creates exactly the rule that was checked.

#### 18.6.5 A document

While the document waits for the user, the path above the title is *Dashboard › File this document* and leads back to its form, as does the button of the same name (C214).

Images and *Save original…* · *Document*: filed as / would be filed as, folder with *Open folder* and *Copy*, status, facts, how it was recognized · *Confirm this document* (files the user put into the archive, §12.7) · *Something is wrong?* with *Correct* (disabled in `dry_run`) · *Who decided what* (table) · *What happened* (steps in words, repeated checks counted) · *Technical log*, closed: file ID and events with their masked data.

*Correct* opens the document as waiting (§18.6.3) with its values filled in. To delete a filed document, correct it first.

A document in the bin has the card *In the bin*: when it was deleted or moved back, until when it is kept, and *Restore*, which opens it as waiting. Its history also says what became of the uploaded original (§22.4.7).

#### 18.6.6 Rules, Settings, Log

- **Rules:** below the description the path of the file on the Mac, with *Copy* (C242). *Edit rules…* (primary) starts the maintenance window (§20.3.1). Refused changes with their reason on top. Table: ID, active, order, category, sender, conditions, used, last used, origin. Every column sorts (C139); it opens in the order of evaluation, and rows that are equal in the chosen column stay in it. A rule's page: conditions, date rule, note, origin, last 10 documents.
- **Settings** has two views, *Mac* (as it opens) and *PC* (C232, C240). A line below the two buttons says whose settings they are and what a change needs; below it stands the path of their file, with *Copy* (C242). **On the Mac:** *Mode* first: the three modes with what they do and the access to the archive, the one in force marked. *Edit Mac settings…* (primary) starts the maintenance window. Then categories, by precedence; every column sorts (C139). Then the sections of C109 with one entry per line. Read-only (I6).
- **Settings, PC** (C232): everything in `config.json` (SPEC-pc App. I.1), so that nobody has to open the file. It needs no password and no connection, and counts at once; the way to it is there even before the Mac has answered. Cards:
  - *Move back:* the folder for documents moved back (§18.7), *Change folder…* with the folder dialog of Windows and, once one is chosen, *Use the Downloads folder of Windows* (C231).
  - *Window and notifications:* the two switches of the tray menu, and three times as lists: how often the Mac is asked, how often a notification may sum up, and how long the Mac may be out of reach before a notification says so. A time set by hand in the file is in its list too.
  - *Open folder:* the archive folder on a server that the user has agreed to (§18.7); *Ask again* takes that back. A drive letter needs no agreement and is not shown.
  - *Connection:* address, admin user, port and the fingerprint of the Mac's key, read-only: a wrong value would cut this PC off. Setup sets them.
  - *Remove TidySafe…* starts the maintenance window (§20.3.3).

  *Edit PC settings…* in the tray menu opens this view (C241).

  If the settings could not be read at the start, nothing is saved, so that the damaged file is not replaced by defaults; the message says to run setup.
- **Log:** *Overview* and *Technical*. Overview: *Health now*, *Last check of the inbox*, then the list with filters *From*, *To*, *Category*, *Text* (C106). The changes the Dashboard announced are bold until the user leaves the page (C243). Technical: every event with number, filters *Event* and *Document*.

#### 18.6.7 Bin

What the user deleted or moved back to Downloads (C143, C144), newest first: when, original name, why, kept until. 50 per page. The page says that uploaded originals are in the Mac's Trash, which the user empties on the Mac (C154).

- *Restore* for the selected row: the document waits for the user again. The page stays, so that several can be restored one after the other. Disabled if the same document has arrived again meanwhile.
- *Open* leads to the document's page (§18.6.5), with its images and *Restore*.
- *Empty bin…* asks first, with the number of documents, then removes all of them for good. The question says that originals in the Mac's Trash stay there (C154). What was put into the bin after the page was loaded stays. The message says how many were removed, and whether some had to stay.
- Both are disabled in `dry_run` and while the daemon is stopped.

### 18.7 Files and folders on the PC

- **Open folder** shows the document selected in Explorer (`SHOpenFolderAndSelectItems`). Only for a document that is there (`exists`) and if `ui.archive_shown_as` is a path of the PC. It never opens the document itself.
- **The path comes from the Mac, so it is checked:** only paths below `ui.archive_shown_as` are opened, after cleaning (`..`, other drives, `\\?\`, streams and device names are refused). If the archive is on a server (`\\server\…`), the first use asks once "Open folders below `\\server\Archive`?" and stores this folder in `config.json` (`archive_folder`); if the Mac names another server folder, the question comes again. A manipulated Mac could otherwise make Windows log in to a foreign server. A drive letter needs no question (C207): it leads only where the user has connected it.
- **Save original…, Save as CSV…:** the Windows dialog, name as proposed by the Mac after cleaning. The download goes to a temporary file in the same folder and is renamed at the end. The saved original gets the mark of a file from the Internet (`Zone.Identifier`, zone 3), because documents are untrusted; Office and Reader then open it protected. The file gets the modification time the Mac sends with it (`Last-Modified`), so it keeps the time the document had before the upload (C235). Its creation time is set to the same: iCloud Drive for Windows raises the modification time of a new file to its creation time if that is later (C244). Documents taken in before C235 have the time they were taken in.
- **Move back to Downloads** (C143): the app saves the document under its original name in the folder chosen in *Settings → PC* (`move_back_folder` in `config.json`, C231), or without a choice in the Downloads folder of Windows (`FOLDERID_Downloads`), never over another file (`name (2).pdf`), with the same mark and time. Its SHA-256 must be the document's `file_id`; otherwise nothing is left behind and nothing changes on the Mac. Only when the file is on the disk does the app ask the Mac to give up its copy (`/return`). If the Mac refuses or cannot be reached, the document still waits there, and the message says where the copy on the PC is. If the folder does not exist, nothing changes, and the message names it; TidySafe neither creates it nor falls back to another.
- Nothing else is written: no cache, no page images, no history.

### 18.8 Masking

Unchanged (`ui.mask_sensitive`): IBANs as country, check digits and last 4 (`LI78 •••• •••• •••• 3456`), amounts as `•••`, on the Mac, in every text of the API and in the data of events. *Show the full IBAN* asks for the page once more with `reveal=1`; it is neither stored nor logged.

### 18.9 Text from the Mac is data

- Control characters and characters that change the writing direction are removed by the client before anything is shown; line breaks become spaces, except in the data of the technical log. Texts are cut at 4,000 characters, that data at 64 KiB.
- `&` is shown as such (`SS_NOPREFIX`), no text from the Mac goes into `SysLink`, a `TaskDialog` with links, a format string or a program call.
- `Target` is a closed list of pages; an unknown one is ignored. IDs are checked for their form (`rv-` + 6 digits, 64 hex digits, `r-` + digits) before they go into an address.
- **Images:** PNG only, decoded by Go's `image/png`. The size is read first: at most 6,000 × 9,000 pixels and 32 MiB of data, otherwise "This page cannot be shown".

### 18.10 Limits

| Topic | Requirement |
|---|---|
| Speed | frame ≤ 0.5 s; a page over the LAN ≤ 0.5 s after the click (without images); live result ≤ 0.3 s after the pause |
| Window thread | no file, network or image work on it; results come through posted messages; an answer to an older request is dropped |
| Memory | ≤ 150 MB with a document of 5 pages open; images are released when the page is left |
| Scaling | 100, 125, 150 and 200 %, also when moving between screens |
| Accessibility | names and roles for every control, contrast at least 4.5:1, high contrast, nothing told only by color |
| Language | English, sentence case, the words of today's pages |

### 18.11 Alignment with DeskSafe

Look, colors, shell and the order of the keys stay like DeskSafe's pages, so both tools keep feeling like one family (D25). DeskSafe's window is native too since 2026-12-24. §20.8 lists what is still shared.

---

## 19. "Since your last visit" and attention

### 19.1 Concept

- The journal is the record of everything that happened. The **seen cursor** (`meta.last_seen_seq`) marks how far the user has looked. The Dashboard shows all *notable* events with `seq > last_seen_seq`, plus all *currently active* attention items regardless of the cursor.
- **Mark as seen** sends the `to_seq` of the page on the screen, so events that arrived later stay unseen. It is logged as a `seen` event.
- **The Log has a cursor of its own** (`meta.last_seen_log_seq`, C243), because looking at the Log says nothing about the documents. The changes that are not about a document are new after the later of the two cursors; only those the Overview lists count. `GET /v1/log` names them all in `new`, whatever the filter and the page. Once each of them was on the page, the app sends their highest number with `log: true`; it is logged as `log_seen`. One that a filter or another page hides stays announced. If sending fails, they stay announced, and the next look at the Log tries again.
- Attention items (§19.3) never disappear by being marked as seen. They disappear only when their condition ends.

### 19.2 Notable events

`events.notable = 1` for:

- `action_result` with status `ok` or `recovered_*` (all ops);
- `review_created` (not virtual) and `review_resolved`;
- `rule_created`, `rules_edited` (C107), `mode_changed`, `config_rejected`;
- `config_loaded` when `policy_sha256` or `rules_sha256` changed;
- `halted`, `resumed`, `kill_switch`, `attention_changed`;
- `health` with `ok: false`, `journal_repaired`, `error`;
- `undo`, `retry`;
- `ingest_result` (all statuses), `ingest_started`, `ingest_stopped`;
- `archive_moved`, `archive_removed`, `archive_added` (§12.7; not with `trigger: index_archive`, an import the user asked for), shown as "You moved … → …" with what TidySafe learned;
- in `dry_run`: `decision` (as "would …").

### 19.3 Attention items

| Kind | Severity | Active while | *Open* leads to |
|---|---|---|---|
| `halted` | critical | `halt.json` present | Log |
| `kill_switch` | critical | kill-switch file present (any directory entry; a stat error other than "not found" also counts, fail closed) | Log |
| `chain_mismatch` | critical | set at a startup verification failure until verify succeeds | Log |
| `config_rejected` | critical | last load attempt rejected | Settings |
| `config_tamper` | critical | policy writable | Settings |
| `archive_unavailable` | warning | volume missing/marker mismatch > `attention.archive_unavailable_after` | Log |
| `disk_low` | warning | measured free space < `min_free_disk_mb`; free space that cannot be read (the volume is missing) raises none, `archive_unavailable` covers it (C101) | Log |
| `llm_unavailable` | warning | LLM endpoint unhealthy > `attention.llm_unavailable_after` | Log |
| `llm_not_isolated` | warning | S17 for more than 10 minutes: the model server does not run as `tidysafe-llm` (C123) | Log |
| `egress_open` | warning | S16 for more than 10 minutes: the egress firewall does not drop the daemon's packets (pf off or anchor not loaded, e.g. after a macOS update; C93) | Log |
| `file_blocked` | warning | ≥ 1 file blocked (count) | Documents, *Blocked* |
| `rules_repo_has_remote` | warning | detected at the last commit attempt | Rules |
| `rules_commit_failed` | warning | last commit failed | Rules |
| `review_open` | info, or warning if any item is older than `attention.review_older_than` | ≥ 1 open, non-virtual item (count) | Dashboard |
| `deferred` | info | ≥ 1 file deferred > 1 h (count, by reason) | Documents, *Postponed* |
| `ingest_stale` | warning | no ingest heartbeat for > `ingest.stale_after` while `ingest.enabled` (typical cause: admin user logged out, Mac restarted, agent not loaded) | Log |
| `icloud_not_downloaded` | warning | ≥ 1 upload file still a cloud placeholder for > `ingest.not_downloaded_after` (count) | Log, *Technical*, `ingest_deferred` |
| `uploads_left` | warning | ≥ 1 file or folder in the upload folder that the agent does not take over, for more than an hour (count; §22.4.3, C223) | Log, *Technical*, `ingest_deferred` |
| `ingest_blocked` | warning | the agent answers, but has not been able to take over anything for > `ingest.stale_after` (§22.4.3, C223) | — |
| `ingest_failed` | warning | ≥ 1 file whose last ingest attempt failed (count) | Log, *Technical*, `ingest_result` |

`ingest_stale` is evaluated at every scan interval (M2.10), together with `ingest_stopped`; any command of the agent ends it. So is `ingest_blocked`. After a start of the daemon, `ingest_blocked` and `uploads_left` stay as they were until the first heartbeat.
Details (M4.1, C57; `pipeline/attention.go`): `file_blocked`, `review_open`, `deferred`, `icloud_not_downloaded`, `uploads_left` and `ingest_failed` are evaluated after every scan, and after each action in the window that changes a waiting document, before its answer (C202): file, leave unfiled, approve, correct, delete, move back, restore. Only transitions are journaled: active, ended, other severity. Their counts are not part of the events; pages and `/v1/summary` show the current ones. `deferred` and `icloud_not_downloaded` measure since the daemon's start. `ingest_failed` looks at the last attempt of each file within 7 days.

Transitions emit `attention_changed`. The `attention` table holds the active set.

### 19.4 Where it is shown

The Dashboard (§18.6.1) shows the active attention items and the documents of the range `last_seen_seq < seq ≤ to_seq`; the *Log* (§18.6.6) shows the changes that are not about a document. *Mark as seen* sends the `to_seq` of the page on the screen. A GET never moves a cursor; the app moves the one of the Log after it has shown the changes (§19.1). On a first installation (`last_seen_seq` absent) the range starts at seq 1.

---

# Appendices

## Appendix J.2 — UI wireframes

Normative for content, order and words, not for pixels.

**Shell and Dashboard** (`supervised`)

```
┌ Dashboard – TidySafe ──────────────────────────────────────────────────── ─ □ × ┐
│ TidySafe       │ TidySafe › Dashboard                                           │
│                │ Dashboard                                                      │
│▌⌂ Dashboard 2 5│ What needs you, and what is new.                               │
│ ☰ Documents    │ ┌ scan_0040.pdf was filed as M:\Archive\Rechnungen\2026\… × ┐  │
│ ⚙ Rules        │ └───────────────────────────────────────────────────────────┘  │
│ ⓘ Settings     │ ┌ Waiting for you  2 ───────────────────────────────────────┐  │
│ ◷ Log          │ │ ☐ Original name   To check       Folder         File name …│  │
│                │ │ ☑ IMG_2210.heic   Check the …    Versicherun…   2026-11-20…│  │
│                │ │ ☐ brief_2026.pdf  Date missing   Rechnungen\‹…› ‹date›_Mus…│  │
│                │ │ [Approve 1 selected]   [Open]                             │  │
│                │ └───────────────────────────────────────────────────────────┘  │
│                │ ┌ New since your last visit — 2026-12-22 19:40  5 ──────────┐  │
│                │ │ Time   Original name  Result           Sender     Folder …│  │
│                │ │ 14:31  scan_0042.pdf  Filed            Musterwerk Rechnu… │  │
│                │ │ 14:31  IMG_2210.heic  Waiting for you  Versiche…  Versic… │  │
│ [SUPERVISED]   │ │ 3 changes in the Log   [Open folder] [Copy folder]        │  │
│ 2026-12-22     │ │ [Mark as seen]                                            │  │
└────────────────┴─┴───────────────────────────────────────────────────────────┴──┘
```

**A document that waits for you**

```
│ Dashboard › IMG_2210.heic                       ‹ Previous   1 of 2   Next ›      │
│ IMG_2210.heic                                                                     │
│ ┌ Preview ──────────────┐ ┌ File this document ───────────────────────────────┐   │
│ │                       │ │ Check the proposal of the language model          │   │
│ │  page 1               │ │ Full path   M:\Archive\Versicherungen\2026        │   │
│ │                       │ │ File name   2026-11-20_Versicherung-Muster_….heic │   │
│ │                       │ │ Please add  Nothing, this is complete.            │   │
│ │  page 2               │ │                                                   │   │
│ │              1 / 2    │ │ Category  [Versicherung                        ▾] │   │
│ │ ■ Sender   Page 1     │ │ Sender  ■ [Versicherung Muster AG              ▾] │   │
│ │ ■ Account  Page 1     │ │ Account ■ Privat, LI21 •••• 7001                  │   │
│ │ ■ Date     Page 1     │ │ Date    ■ [2026-11-20][▦]                         │   │
│ │ [Save original…]      │ │ ☐ Only month and year                             │   │
│ └───────────────────────┘ │ ▸ Other folder or file name, suffix               │   │
│                           │ [File now]  [Leave unfiled]   Reset to proposal   │   │
│                           └───────────────────────────────────────────────────┘   │
│                           ┌ What TidySafe knows ──────────────────────────────┐   │
│                           │ Proposal  Language model                          │   │
│                           │ IBAN      LI21 •••• •••• •••• 7001   Show         │   │
│                           │ Who decided what, and why                         │   │
│                           └───────────────────────────────────────────────────┘   │
│                           ┌ Always the same? ─────────────  Create a rule ────┐   │
```

**Documents**

```
│ From [          ][▦] To [          ][▦] Result [Any ▾] Decided by [Any ▾]          │
│ Category [Any category ▾]  Text [Name, sender, folder or file ID        ]  Clear  │
│ Arrived ▼         Original name   Category  Sender      Date        Decided by  …  │
│ 2026-12-22 14:31  scan_0042.pdf   Rechnung  Musterwerk  2026-11-03  Rule r-0001 …  │
│ [Open] [Open folder] [Copy folder]                                                │
│ ‹ Previous   Page 1/17 · 812 documents   Next ›                   [Save as CSV…]   │
```

**Without a connection**

```
│ ┌ The Mac is not reachable since 09:12. What you see is from 09:11.  [Reconnect now]┐
│ (the page stays readable; buttons that need the Mac are grey; typed text stays)     │
```

**Create a rule**

```
│ ┌ What the rule says ──────────────────┐ ┌ What it would do ─────────────────────┐ │
│ │ If all of this applies:              │ │ OK     It decides this document.      │ │
│ │ ☑ The IBAN of the QR bill is LI21…   │ │ Check  It also applies to 14 documents│ │
│ │ ☐ The sender's web address is …      │ │        in your archive. 2 would be    │ │
│ │ It contains [Prämienrechnung       ] │ │        treated differently.           │ │
│ │             [                      ] │ │ Document          Filed as    Sender  │ │
│ │ then it is:                          │ │ 2025-03-01_…      Rechnung    Muster  │ │
│ │ Category [Versicherung            ▾] │ │ ☐ I have looked at them, the rule is  │ │
│ │ Sender   [Versicherung Muster      ] │ │   right                               │ │
│ │ ▸ Order                              │ │ [Create rule r-0008]                  │ │
│ │ [Check]                              │ │                                       │ │
│ └──────────────────────────────────────┘ └───────────────────────────────────────┘ │
```
