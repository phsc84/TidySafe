# TidySafe — Specification: Web UI and "Since your last visit"

Part of the TidySafe specification; version and changes: [SPEC.md](SPEC.md), [CHANGES.md](CHANGES.md). Overview, decisions, invariants and the document map: [SPEC.md](SPEC.md). Section and appendix numbers are global across all files.

---

## 18. Web UI

### 18.1 Implementation

- `net/http` with Go 1.22+ patterns and `html/template`; templates and static assets are embedded.
- No external CSS or JS. `app.js` (≤ 16 KB) is on every page and adds only progressive enhancement (live target preview, select-all, *Copy* beside a command, `/` shortcut, column widths, refresh of the Dashboard). Every action works without JS.
- Look and shell follow DeskSafe (§18.7).

### 18.2 Routes

| Method | Path | Auth | Purpose |
|---|---|---|---|
| GET | `/?page=` | yes | Dashboard: attention, waiting for you, new since your last visit (§19, C103) |
| POST | `/seen` | yes | `csrf`, `to_seq` |
| GET | `/waiting/{id}` | yes | Review item (C110; *Waiting for you*) |
| POST | `/waiting/{id}/approve` | yes | `csrf`, `version`, `create_rule` |
| POST | `/waiting/{id}/file` | yes | `csrf`, `version`, `category`, `issuer`, `date`, `dir`, `name`, `learn_scheme`, `create_rule` |
| POST | `/waiting/{id}/unfile`, `/reopen` | yes | `csrf`, `version` |
| POST | `/waiting/approve-selected` | yes | `csrf`, `ids[]` ≤ 50, `versions[]` (`<id>:<version>` of every listed item, because a browser sends only the checked `ids[]`) |
| GET | `/waiting/{id}/rule?category=&issuer=&use=&p=&priority=` | yes | rule draft and its checks; stores nothing; without `priority`: TidySafe's proposal (C55) |
| POST | `/waiting/{id}/rule` | yes | `csrf`, the checked values, `accept`: creates the rule |
| GET | `/documents?from=&to=&result=&method=&category=&q=&sort=&dir=&page=` | yes | Documents, 50 per page (C105) |
| GET | `/documents.csv?` the same filters | yes | CSV of all matching documents, `Content-Disposition: attachment` (C105) |
| GET | `/log?from=&to=&category=&q=&sort=&dir=&view=&event=&file=&page=` | yes | Log, 50 per page; `view=technical` lists every event (C106) |
| GET | `/documents/{file_id}` | yes | File detail (C110) |
| GET | `/documents/{file_id}/preview/{n}.png` | yes | n ≤ 5 |
| GET | `/documents/{file_id}/download` | yes | `Content-Disposition: attachment` |
| POST | `/documents/{file_id}/correct` | yes | `csrf`, `version`: archived file → review with current values pre-filled (§14.1); redirects to the review item |
| POST | `/documents/{file_id}/confirm` | yes | `csrf`, `version`, `category`, `issuer`, `date`, `learn_scheme`: archived file that is only tracked → reference (§12.7) |
| GET | `/rules`, `/rules/{id}` | yes | rules in force |
| GET | `/rules/edit` | yes | editor with `rules.yaml` and its `version` (C107) |
| POST | `/rules/edit` | yes | `csrf`, `version`, `text`, `action` (`check` or `save`); body up to 256 KiB (§14.5) |
| GET | `/settings` | yes | Settings, read-only (the policy is not writable by the daemon, I6; C110) |
| GET | `/anchor?seq=` | **no** | `{"seq","hash","ts"}` of the tail, or of record `seq` if given; rate limit 10/min |
| GET | `/api/summary?after=` | **token** | counts and attention since `after` (§20.7.3); bearer token, rate-limited |
| GET | `/manifest.webmanifest` | no | web app manifest (§20.7.1) |
| GET | `/healthz` | **no** | `ok` |
| GET | `/static/{file}` | no | hashed names, immutable cache |

**Old addresses (C110).** The paths are named after the pages. The old ones (`/since`, `/since/seen`, `/review…`, `/files/…`, `/history`, `/config`) are removed and answer 404; nothing forwards them. Before C110 the spec used them for these pages: `/since` → `/`, `/review/{id}` → `/waiting/{id}`, `/files/{file_id}` → `/documents/{file_id}`, `/history` → `/documents` and `/log`, `/config` → `/settings`.

- POSTs use Post/Redirect/Get (303 + signed one-time flash cookie). Validation errors return 422.
- `/anchor` and `/healthz` reveal no document data. They are unauthenticated so the PC app needs no password for them.

### 18.3 Authentication and request checks

- **Basic auth:** `ui.username` plus bcrypt, with a 10-min in-memory verify cache. After 5 failures in 5 min, add a 2 s delay per attempt. Applies to all routes marked *yes*.
- **API token:** `/api/*` accepts only `Authorization: Bearer <token>` (checked against `api_token_bcrypt`, same cache and delay), never Basic auth or cookies; the UI routes never accept the token. Missing or wrong token → 401 with no body. Rate limit `ui.api.rate_limit_per_hour` → 429. API responses are `application/json`, `Cache-Control: no-store`, and are not affected by halted state (read-only).
- **Request guard** (`internal/ui/secure.go`, same rules as DeskSafe SEC-3/SEC-4/SEC-5), applied to every request including static files and refusals:
  - `Host` must be exactly `127.0.0.1:<port>`, otherwise 421. `localhost:<port>` is refused too; the PC app and the SSH forward use `127.0.0.1`.
  - `Origin`, when present, must be exactly `http://127.0.0.1:<port>`, otherwise 403.
- **CSRF:** `token = base64url(HMAC-SHA256(k, user|path|day))`, with `k` random per process; today and yesterday are accepted. If present, `Sec-Fetch-Site` must be `same-origin` or `none`.
- **Headers:**
  - `Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'` — DeskSafe's policy, except `form-action 'self'` (DeskSafe has no forms and uses `'none'`)
  - `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin` (C55; with `no-referrer` browsers send `Origin: null` for forms, and the guard refuses them)
  - `Cache-Control: no-store` (except static)
- **Concurrency:** the form `version` must match, otherwise 409 with a re-render and the message "This item changed. Review again."

### 18.4 State-dependent behavior

- **Halted or kill switch:** a red banner on every page shows the reason, since when, and "Resume on the Mac with `tidysafe resume`". POST buttons are disabled and POSTs return 423. **Exception:** `POST /since/seen` stays allowed, because it moves no files.
- **`dry_run`:** purple badge; virtual items are not resolvable.
- **`supervised`:** amber badge; bulk approve is available.

### 18.5 Pages

Wireframes are in Appendix J.2.

**UI rework (M5b, C103–C109).** It replaces the items below where they differ.

- **Menu:** *Dashboard* · *Documents* · *Rules* · *Settings* · *Log*, with the counts of *Waiting for you* and of *New since your last visit* at *Dashboard*. Pages are titled as in the menu; `/config` is titled *Settings*.
- **Dashboard (`/`, C103):**
  1. **Needs your attention:** the active attention items (§19.3), only if there are any, sorted by severity.
  2. **Waiting for you:** every open review item (in `dry_run` also the virtual ones, as the queue listed them), oldest first, whether seen or not: original name, what is missing or to check (reason), proposal (folder and file name with markers, §18.5 *Result*), age. A click opens the review item. In `supervised`: checkboxes and *Approve selected* (as the queue had). Empty: "Nothing is waiting for you."
  3. **New since your last visit:** one row per document with a notable event after `last_seen_seq` (§19.2), newest first, `ui.since.max_rows` per page: time of its last event, original name, result (*Filed*, *Would be filed* in `dry_run`, *Waiting for you*, *Duplicate*, *Postponed*, *Blocked*, *Left unfiled*, *Removed*, *Moved by you*), sender, folder and file name; for a filed document the folder to copy (C104). A click opens the review item if the document is waiting for the user, otherwise its file page. Then *Mark as seen* (§19.1) and the anchor footer. Empty: "Nothing new since <time>."
  4. Changes that are not about a document (mode, settings, rules, halts) are counted in one line, "3 changes in the Log", linked to `/log` from the seen cursor.
- **Review item:** the main button is **File now** (was *Approve & file*). It files exactly what the page shows as *Full path*. In `dry_run` it is disabled with the note "dry_run: nothing is filed; the page shows what would happen". After filing, the next item of *Waiting for you* opens, after the last one the Dashboard.
- **Folder to copy (C104):** the folder of a filed document as the user sees it on the PC: `ui.archive_shown_as` joined with the folder below `archive_root` (with `\` if the setting contains one), else the path on the Mac. It is the document's own subfolder, e.g. `M:\00_Gemeinsam\10_Banken&Finanzen\<folder of the document>` with `archive_shown_as: 'M:\00_Gemeinsam'`, never only the archive root. A **Copy** button next to it copies the folder, not the file. Shown on the Dashboard, on *Documents* and on the file page.
- **Documents (`/documents`, C105):**
  - One row per document whose first event is `file_detected` (it came in through the inbox), all of them, however old. Files only known from reading the archive (`archive_added`) are not listed.
  - Columns: *Arrived* (time of `file_detected`), *Original name*, *Category*, *Sender*, *Date* (of the document), *Decided by* (Rule `r-…`, Archive, Model, You, —), *Result* (as on the Dashboard), *Place* (folder and file name now; the folder to copy if filed). Values as in the index now, masked as everywhere (§18.6).
  - Filters: `from`/`to` (days in `ui.timezone`, of *Arrived*), `result` (`waiting`, `filed`, `would_file`, `duplicate`, `postponed`, `blocked`, `unfiled`, `removed`, `moved`), `method` (`rule`/`archive`/`llm`/`user`), `category`, `q` (part of the original name, sender or place, or a `file_id` of 8 or more characters). A filter that cannot be read answers 422 with a message and no rows.
  - Sorting: every column header is a link that sorts by it (`sort` = the column, `dir` = `asc`/`desc`; the same header again turns the direction). Default: *Arrived*, newest first. The filters stay when sorting and paging.
  - **Download as CSV** (`/documents.csv`) with the same filters and order, all rows: the columns above plus `file_id` and the full place; `;` as separator, UTF-8 with BOM, RFC 4180 quoting. IBANs are masked. A cell that starts with `=`, `+`, `-`, `@`, a tab or a CR gets a leading `'`, so that a spreadsheet does not run it as a formula (document names are untrusted, I5).
- **Log (`/log`, C106):**
  - On top **Health now**: model with digest, archive with marker, free disk, journal seq and hash, when journal and index were last checked against each other; and **Last check of the inbox** (time, duration, counts).
  - The list: what is not about one document, newest first, with time, category, what happened in plain words, by whom. Categories: *Settings* (`config_loaded` when `policy_sha256` or `rules_sha256` changed, `config_rejected`, `mode_changed`), *Rules* (`rule_created`, `rules_edited`), *Safety* (`halted`, `resumed`, `kill_switch`, `journal_repaired`), *Health* (`health`, `attention_changed`), *Uploads* (`ingest_started`, `ingest_stopped`), *System* (`daemon_started` with its version, `daemon_stopped`, `error` without a file).
  - Filters: `from`/`to`, `category`, `q` (text in the summary); sorting by *Time* or *Category* as on *Documents*.
  - **Technical** (`view=technical`): every event with number and event name, filters `event` and `file` as the old *History* had (`event=all` included).
  - Only what TidySafe on the Mac records is listed; the PC app writes its own `app.log` (§20.3).
- **Rules:** *Edit rules.yaml* opens `/rules/edit` (§14.5): a monospace editor with the file, the next free rule ID, **Check** and **Save**. Errors stand above the editor with their line, and the editor keeps the text. Saved: back to `/rules` with "Saved, commit <short hash>". Without script the same form works; `app.js` keeps the Tab key in the editor (two spaces) and warns before leaving with unsaved changes. The vim command stays below as the other way. *Settings* likewise names *Edit settings…* in the tray instead of the vim command (C113).
- **Settings → Mode (C108):** the first section: the mode in force and what it does (the table of INSTALL-MAC B5), and the steps to change it (C113): (1) *Edit settings…* in the TidySafe tray menu on the PC, (2) type the Mac password, (3) change the line `mode: …` in Notepad, save, close it and press Enter, (4) confirm the installer's summary with `yes`; the installer grants or removes the write access. The mode badge in the menu links here. The page changes nothing (I6).
- **Copy (C108):** every command and every folder shown on a page has a **Copy** button (`app.js`, `navigator.clipboard`; the page at `127.0.0.1` is a secure context). Without script the text stays selectable.
- **Tables (C128):** the same in every table.
  - **Column widths:** the right edge of every column header (not the check boxes) is a grip: drag it, double-click it to fit the content (at most 700 px), or focus it and use `←`/`→` (16 px) and `Enter` (fit). At least 40 px. The widths are kept in the browser (`localStorage`, `tidysafe.columns.<table>`, by column name, nothing but numbers); *Reset column widths* below the table appears once a width was changed. The last column fills the table; wider tables scroll. `app.js` sets the widths through the CSSOM, because the CSP allows no inline style. Without script the usual widths apply.
  - The table scrolls in its own frame, no higher than the window, so the header and the horizontal scroll bar stay in sight. Its scroll bars are always drawn when there is more to see, also where the system hides them until one scrolls. The row under the pointer is highlighted, and text can be selected.
  - What is cut has a tooltip with the full text. A folder to copy is cut at its start, so the end that tells folders apart stays visible.
- **Refresh of the Dashboard (C128):** `app.js` loads the page again after `ui.since.refresh_seconds`, but not while documents are selected, text is marked or a column is dragged (it tries again every 5 s), and it keeps the scroll position. Without script a `<meta http-equiv="refresh">` in `<noscript>` does it. A refused form (status other than 200) is not loaded again.
- **One look (C129):**
  - Times are `YYYY-MM-DD HH:MM` in `ui.timezone` on every page, like the dates of documents; the technical log adds the seconds.
  - Categories appear with their label everywhere (table, filter, CSV); a category no longer in the settings keeps its ID. The same thing has the same name on every page: *Sender*, *Active*, *Order*, *Used*, *Last used*. An empty value is "—". States start with a capital letter.
  - 12 px between cards, 8 px inside a card, 12 px before a form; primary buttons are as wide as their text (at least 96 px), one per page: *Check* on *New rule* is no longer primary once *Create rule* is there.
  - *Settings* lists the narrow sections first, then *Paths*, *Reading documents* and *Fingerprint* over the full width. The rules editor is as high as the window allows, with *Check* and *Save* in sight.
- **Words and paths (C130):**
  - The *Halted* banner says the reason of §12.6 in words, and what to do before `tidysafe resume`; the internal word is its tooltip.
  - The rules editor and the refusal on *Rules* put the messages of the YAML decoder in words: an unknown field with the fields that can stand there, a value of the wrong kind with what is expected, a field given twice, invalid YAML.
  - A folder is shown with the separator of `ui.archive_shown_as`, like the full path beside it (`\` for a Windows drive), on the Dashboard, *Documents* (CSV, too), the review item and *Who decided what*. The field *Folder* accepts both. The templates in *Settings* and the technical log show `/`, as `policy.yaml` and the journal have it.
  - Every message box has a border. In dry run the review item says once that nothing is filed.
- **Settings easier to read (C109):** lists (own accounts, client numbers, payment methods, file types, archive folders, signal terms) show one entry per line. *Reading documents*, *Paths* and *Fingerprint* take the full width.

Details (M2.7):
- Pages never wait for the worker. The state (mode, halted, health, deferred files) comes from a snapshot the worker publishes after every step, the kill switch is looked up per request, and the data comes from the read-only index. During a `reindex` pages answer 503.
- The daemon opens `ui.bind` before anything else and does not start if the port is taken. If the web server fails later, the daemon stops with exit code 1 and launchd starts it again. `ui.bind` is read only at start (§7.4).
- `secrets.yaml` is read for every login check and the cache is bound to the stored hash, so a new UI password works at once and the old one stops at once. Only one password check runs at a time, so parallel attempts do not avoid the 2 s delay; a remembered login is never delayed. A correct login resets the failure count.
- The flash cookie is `HttpOnly`, `SameSite=Strict`, valid for one minute and removed when it is shown. Form bodies are limited to 64 KiB (256 KiB on `/rules/edit`, C107).
- **Since (M4.2, C57):** as §19.4. The count in the menu and the list contain what is about documents: `review_created`, `review_resolved`, results of moves except those into and out of review, `undo`, `retry`, changes in the archive, uploads, errors; in `dry_run` the last decision of each document. If more than 20 files were found in the archive, they are only counted, with a link to the history. *Mark as seen* posts the number of the last event on the page; later pages keep showing the same range.
- **UX review (M2.11k, C52):**
  - **Dry run** is explained where it matters: in the description of dashboard and review and as the tooltip of the mode badge. The count in the menu and the dashboard include the virtual items the queue lists.
  - **Dashboard:** every tile is a link; the first one is *Need your decision*, marked if it is not 0. In `dry_run` the next two are *Would be filed* (inbox files whose last decision is `file`) and *In the archive*; in the other modes *Filed today* and *Duplicates today*. Then *Postponed* and *Blocked after errors*. *Recent documents* lists each document once, with its last result.
  - **Queue:** status chips only if there is more than one. *Approve selected* only if at least one document on the page is complete; `app.js` shows how many are selected.
  - **Item:** reason, result, the values to check, and the buttons stand first and fit on a screen of 900 px; the facts follow. Markers of open values and empty required fields are highlighted. Own folder, own file name, suffix and *use this scheme* are folded away; they are open if one of them has a value or an error, the name is taken, or only the user knows the folder. *Previous* and *Next* follow the order of the queue. After *Approve & file* and *Leave unfiled* the next item opens, after the last one the queue.
  - **File page:** the path stands only once for archived files; the file ID is in the technical log.
  - The UI says *Sender* everywhere, never *Issuer*.
- **Proposals of the language model (M3.1, C54, C56):** the item names the model as the source and asks for a check. A sender that does not stand in the document is not filled in, but shown as *Possible senders*. The audit trail says what the model read, and what the archive or the settings made of it. The confidence is only in the technical log.
- **New rule (M3.2, C55):** left *What the rule says* (conditions as sentences, phrases, category, sender; the order is folded away), right *What it would do* (decides this document or why not, number of archived documents it applies to, list of those that would be treated differently). *Create rule* sends exactly what was checked. Every review item with a text has the link *Create a rule*, recommended for a sender with several kinds of documents.
- **Review (M2.8):**
  - The queue has chips for the status (*Open*, *Left unfiled*, *Filed*, *Vanished*) above the reason chips. In `dry_run` it also lists the virtual item of a file's last decision while the file is in the inbox; in the other modes virtual items are hidden.
  - *Approve & file* posts the form to `/file`. If nothing was changed, the action is `approve`, otherwise `file`. `/approve` does the same without a form.
  - A refused action shows the item again as it is now, with the message and the values the user entered: 409 (conflict, with the daemon's reason), 422 (message per field), 423 (halted or kill switch; also for `unfile` and `reopen`, §18.4), 503 (queue full), 504 (no answer within 60 s; the action is still carried out). Bulk approve outside `supervised` is 409.
  - The shown target is computed by the same code that files the document, including a learned scheme (§10.8). `app.js` updates it while typing. Folder suggestions are the folders of archived files that §11.1 accepts (at most 300).
  - **Result** (M2.11e, C45): the queue shows *Folder*, *File name* and *Please add*; the item shows the same above the form. A value that is not known yet stands as a marker in the folder or name, e.g. `Muster & Co_‹paid on›_Hausbank.pdf`. `app.js` updates it while typing. Printed due and invoice dates are shown at the date field. When a sender with the same payment method in its latest three invoices (§10.8) is chosen and no method is set, that method is filled in.
  - **Full path** (M2.11f, C46): the item shows the full path below the result. The file page starts with a summary: *Filed as* for an archived file, *Would be filed as* for one in the inbox or in review (target of the last decision, or of the review item with markers for open values and a link to it). Both use `ui.archive_shown_as` for `archive_root`.
  - **Audit trail** (M2.11i, C50) on the file page, linked from the review item (*Who decided what, and why*). *Who decided what*: one row each for category, sender, date, folder and file name with the value, who decided it (You, Rule `r-…`, Learned from your archive, Settings, Read from the document, Open) and the reason, with links to the documents it was learned from. *What happened*: the steps in plain words; the same check repeated with the same result is one step with its count. The events stand below, closed, as *Technical log*. Values from documents are text, never markup; IBANs are masked as everywhere.
  - ***Rules* and *Config*** (M2.11h, C49) begin with *Change it*: the full path of `rules.yaml` or `policy.yaml` on the Mac and the command to edit it with vim from the PC (`ui.ssh_host`; rules as the user `tidysafe`, who owns them). The daemon reloads both files by itself (§7.4); the pages show a refused change.
  - **Suffix** (M2.11h, C48): an optional field below the file name (§11.1). If another filed document already has the resulting name, the item says so.
  - **Dry run:** the form is shown for virtual items too. `app.js` sends it 0.4 s after the last input, once nothing is missing, and shows the errors per field and whether the name is taken (C53); without script the button *Show result* does the same. It is sent with GET to the item page, which checks the values as filing would (422 texts per field) and shows the result; nothing is stored, journaled or sent to the worker. In the other modes values in the address are ignored.
  - A learned file name without the date (§11.1) is filed, with a warning afterwards.
  - Page images are rendered by the worker, one document at a time, and cached (§9.2, §6.3). Pages do not wait for them, only the images do. All pages are in one scroll area and the pager links to them, so paging does not lose input.
  - `/documents/{file_id}/download` and the previews check place, link count and hash first; a file that was moved or changed is 404. The original is sent as `application/octet-stream` and never displayed in the UI's origin.
  - The reference of an archive match links to its file page. Grounding, *Create rule* and the categories of an ambiguous sender come with M3, the QR-bill with M4.
- **History (M2.9, C52):** newest first. Without `event`, only what matters to the user is listed (results of moves, decisions of the user, changes the user made in the archive, mode, refused settings, stops, errors), without the files found by the first reading of the archive, with time, document, what happened and by whom. `event=all` lists everything; with `event` set, number and event name are shown, too. `from` and `to` are days in `ui.timezone`, both included. `event` is an event name of §15.5. `method` is how the file of the event is filed now (`llm` includes `llm_auto`). `file` is a part of the original name or of the place, or a `file_id` or its first 8 or more characters; such a search also finds documents of the first reading of the archive. A filter that cannot be read answers 422 with a message and no rows.
- **File (M2.9):**
  - The `version` of both forms is the `seq` of the file's last event (`files.last_seq`); if the file changed meanwhile, the answer is 409 and nothing happens.
  - *Correct* is `undo` with `via: ui` (§14.1). It is shown for every archived file and disabled in `dry_run`, where nothing moves.
  - *Confirm* is shown for archived files without a method. The category is pre-filled if the folder belongs to exactly one category, the date if the name contains one. It moves nothing and works in every mode. Refused actions keep the input, with the same codes as in review.
  - The timeline shows every event of the file, oldest first. `data` is shown as JSON with each text masked; hashes stay as they are.
  - If the page count is unknown (the file was never read), only the first page is previewed.
- **Rules (M2.9):** the rules in force, by priority. `/rules/{id}` adds the conditions, the date rule, the note and the last 10 documents the rule matched. Values of conditions are masked. If the changed `rules.yaml` was refused, the page says why.
- **Config (M2.9):** the policy in force. While `config_rejected` is active, the page says why the changed policy was refused. Secrets are never shown, only the path of their file; own accounts are masked.
- **Dashboard:** "today" is the day in `ui.timezone`; *filed* counts `file` and `resolve`; *deferred now* counts the inbox files that the last scan left waiting. Dry-run results appear as "would file …". As no scheduled `verify-log` exists, *Health* shows when journal and index were last checked against each other (the daemon's start, §15.4).
- File names are masked for IBANs like all other values (§18.6); `?reveal=1` works on the dashboard, too.

| Page | Required content |
|---|---|
| Shell | DeskSafe shell (§18.7): sidebar with product name, nav (Dashboard [waiting · new], Documents, Rules, Settings, Log; C103), mode badge, user and version at the foot; breadcrumb and page title above the content; banner slot |
| Dashboard | §19.4 and *UI rework* above (C103) |
| Review item | previews with pager; facts (masked IBANs); reason and failed fields; **proposal source** (rule ID, or "archive match" with a link to the reference file and its date, or LLM with model and confidence; for an ambiguous sender its categories); proposal form, pre-filled and editable (correct before filing, §14.1), including **folder** (with suggestions from existing archive folders) and **file name** (extension fixed); empty = computed, the computed value shown as placeholder (§11.1); option *Use this folder and name scheme for future documents from this sender*; computed target; grounding; actions; *Create rule* → draft editor with checks and accept tick |
| Documents | filters; sortable table arrived/original name/category/sender/date/decided by/result/place; pagination; CSV (C105) |
| Log | health now, last inbox check; filters; sortable table time/category/what/by whom; *Technical* view; pagination (C106) |
| File detail | header; how it was classified (method, rule ID or reference file); timeline with expandable masked `data`; preview and download; *Correct* button for archived files; *Confirm* for files the user added via SMB that are not yet references (§12.7) |
| Rules | *Edit rules.yaml* (C107); id, enabled, priority, category, issuer, conditions summary, hits, last hit, origin |
| Settings | *Mode* with the steps to change it (C108); fingerprint components, mode, paths, categories, templates, LLM settings, attention thresholds |

### 18.6 Masking

With `ui.mask_sensitive: true`:

- IBANs render as country, check digits and last 4 (`LI78 •••• •••• •••• 3456`); amounts render as `•••`.
- `?reveal=1` reveals values for one response only. It is not persisted or logged.
- Journal `data` shown in the UI passes through the same masker.

### 18.7 Alignment with DeskSafe (look, shell, keyboard)

TidySafe's UI looks and handles like DeskSafe (`SPEC-webui.md` UI-1 to UI-3 there), so both tools feel like one family on the PC.

- **Styles:** `internal/ui/static/app.css` starts as a copy of DeskSafe's `web/css/app.css` (origin noted in its header): the RestoreSafe light palette and metrics as CSS custom properties, Segoe UI Variable text, Segoe Fluent Icons from the system (no web fonts), and `forced-colors: active` for high contrast. The page is rendered on the PC, so the Windows fonts are available although the server runs on the Mac. The token block is kept identical to DeskSafe's; TidySafe-specific rules are appended.
- **Shell:** sidebar (160 px) with the product name, the nav items of §18.5 with glyphs, and at the foot the mode badge, the user and the version; the current page is marked with `aria-current="page"` and the accent bar. Above the content: breadcrumb (`TidySafe › <Page>`, or `Review › rv-000231` on detail pages), title and one-line description, as in DeskSafe.
- **No translation offer:** the layout's `<html>` has `lang="en" translate="no"` and `<meta name="google" content="notranslate">`, as in DeskSafe, so Chrome and Edge on a non-English Windows do not offer to translate the UI (C75).
- **Components:** cards, info lines, result lines, buttons (one primary per page) and tables reuse DeskSafe's classes and sizes.
- **Keyboard:** `Alt+1` Dashboard, `Alt+2` Documents, `Alt+3` Rules, `Alt+4` Settings, `Alt+5` Log, implemented with `accesskey` (works without JS in Chrome and Edge on Windows); `/` focuses the text filter of *Documents* and *Log* (`app.js`). Visible focus everywhere.

**Deliberately different from DeskSafe:**

| Topic | DeskSafe | TidySafe | Why |
|---|---|---|---|
| Lifecycle | process ends with the window | permanent daemon; on the PC a resident tray app (§20.4) | TidySafe works while nobody looks |
| Authentication | session token in the URL fragment | Basic auth, CSRF, API token | persistent login through the tunnel |
| JavaScript | required (JS modules) | optional (server-rendered) | every action moves files and is journaled; forms must work without JS |
| Port | random per start | fixed (`ui.bind`) | the tunnel, saved password and installed app need a stable origin |
| Window place | remembered between starts (DeskSafe AR-7) | always 1000 × 900 (§20.7.1) | the PC app starts the browser window but does not own it, so it cannot see its place |
| Platform | Windows, offline | macOS daemon, PC via tunnel | |

The Windows side of both programs (browser launcher, data folder, resources, build) is aligned in §20.8.


---

## 19. "Since your last visit" and attention

### 19.1 Concept

- The journal is the record of everything that happened. The **seen cursor** (`meta.last_seen_seq`) marks how far the user has looked. `/since` shows all *notable* events with `seq > last_seen_seq`, plus all *currently active* attention items regardless of the cursor.
- **Mark as seen** posts the `to_seq` that was rendered on the page, so events that arrived later stay unseen. It is logged as a `seen` event.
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

| Kind | Severity | Active while | Link |
|---|---|---|---|
| `halted` | critical | `halt.json` present | `/` |
| `kill_switch` | critical | kill-switch file present (any directory entry; a stat error other than "not found" also counts, fail closed) | `/` |
| `chain_mismatch` | critical | set at a startup verification failure until verify succeeds | `/` |
| `config_rejected` | critical | last load attempt rejected | `/settings` |
| `config_tamper` | critical | policy writable | `/settings` |
| `archive_unavailable` | warning | volume missing/marker mismatch > `attention.archive_unavailable_after` | `/` |
| `disk_low` | warning | measured free space < `min_free_disk_mb`; free space that cannot be read (the volume is missing) raises none, `archive_unavailable` covers it (C101) | `/` |
| `llm_unavailable` | warning | LLM endpoint unhealthy > `attention.llm_unavailable_after` | `/` |
| `llm_not_isolated` | warning | S17 for more than 10 minutes: the model server does not run as `tidysafe-llm` (C123) | `/` |
| `egress_open` | warning | S16 for more than 10 minutes: the egress firewall does not drop the daemon's packets (pf off or anchor not loaded, e.g. after a macOS update; C93) | `/` |
| `file_blocked` | warning | ≥ 1 file blocked (count) | `/documents?result=blocked` |
| `rules_repo_has_remote` | warning | detected at the last commit attempt | `/rules` |
| `rules_commit_failed` | warning | last commit failed | `/rules` |
| `review_open` | info, or warning if any item is older than `attention.review_older_than` | ≥ 1 open, non-virtual item (count) | `/` |
| `deferred` | info | ≥ 1 file deferred > 1 h (count, by reason) | `/documents?result=postponed` |
| `ingest_stale` | warning | no ingest heartbeat for > `ingest.stale_after` while `ingest.enabled` (typical cause: admin user logged out, Mac restarted, agent not loaded) | `/` |
| `icloud_not_downloaded` | warning | ≥ 1 upload file still a cloud placeholder for > `ingest.not_downloaded_after` (count) | `/log?view=technical&event=ingest_deferred` |
| `ingest_failed` | warning | ≥ 1 file whose last ingest attempt failed (count) | `/log?view=technical&event=ingest_result` |

`ingest_stale` is evaluated at every scan interval (M2.10), together with `ingest_stopped`; any command of the agent ends it. 
Details (M4.1, C57; `pipeline/attention.go`): `file_blocked`, `review_open`, `deferred`, `icloud_not_downloaded` and `ingest_failed` are evaluated after every scan. Only transitions are journaled: active, ended, other severity. Their counts are not part of the events; pages and `/api/summary` show the current ones. `deferred` and `icloud_not_downloaded` measure since the daemon's start. `ingest_failed` looks at the last attempt of each file within 7 days.

Transitions emit `attention_changed`. The `attention` table holds the active set.

### 19.4 Page content (Dashboard `/`, C103; was `/since`)

Since C103 the Dashboard shows this range as *New since your last visit*, one row per document (§18.5 *UI rework*); the changes that are not about a document are in the *Log*. The cursor, *Mark as seen*, the anchor footer and the refresh stay as below. Items 3–5 describe the content before C103, which the Dashboard and the Log now split.


1. **Header:** "Since your last visit — <local time of last_seen_at>" · `seq <last_seen_seq+1> … <tail>`.
2. **Needs your attention:** active items sorted by severity, each with since, detail and link. Empty → "Nothing needs your attention."
3. **Summary counts** for the range: filed (rule / LLM / user), sent to review, duplicates, resolved by you, rules created, errors.
4. **Changes:** mode changes, rules created (ID, origin, commit), config changes (old/new short hashes), halts and resumes.
5. **Activity:** notable events grouped by local day, newest first, max `ui.since.max_rows` per page with pagination. Each row shows time, kind, original name → destination (masked as configured) and method.
6. **Mark as seen** button (form with `to_seq` = the rendered tail) and the anchor footer `seq · hash`.

If `ui.since.refresh_seconds > 0`, `/` (and before C103 `/since`) is loaded again after N seconds by `app.js`, without script by `<meta http-equiv="refresh" content="N">` (§18.5 *Refresh of the Dashboard*, C128), so an open app window stays current. The refresh never posts anything; the seen cursor moves only by the button.

On first install (`last_seen_seq` absent) the range starts at seq 1.


---

# Appendices

## Appendix J.2 — UI wireframes

Normative for content and order, not for pixels. An optional HTML mockup `docs/mockups/ui-mockup.html` may render the same pages.

**Shell (all pages, DeskSafe layout, §18.7; menu of C103)**

```
┌────────────────┬─────────────────────────────────────────────────────────────┐
│ TidySafe       │ TidySafe › Dashboard                          (breadcrumb)  │
│                │ Dashboard                                                   │
│ ⌂ Dashboard 2·5│ One-line description                                        │
│ ☰ Documents    │ ■ Halted since 13:52. Several documents in a row could not… │
│ ⚙ Rules        │   with `tidysafe resume`. (only when halted or kill switch; │
│ ⓘ Settings     │   all action buttons disabled)                              │
│ ◷ Log          │ ┌ card ──────────────────────────────────────────────────┐  │
│                │ │ page content (wireframes below)                        │  │
│ [DRY RUN] → Settings › Mode                                                  │
│ admin   1.0.0  │                                                             │
└────────────────┴─────────────────────────────────────────────────────────────┘
```

**Dashboard (`/`, C103)**

```
┌ Needs your attention ─────────────── (only if any) ───────────────────────────────┐
│ ● warning  Archive not available since 14:02 (missing)                    → Log   │
└────────────────────────────────────────────────────────────────────────────────────┘
┌ Waiting for you (2) ───────────────────────────────────────────────────────────────┐
│ [Approve selected]   ← supervised only                                             │
│ ☐ IMG_2210.heic   Check the model's proposal   Versicherungen/2026/…‹date›…   2 h  │
│ ☐ brief_2026.pdf  Date missing                 Rechnungen/‹year›/…            1 d  │
└────────────────────────────────────────────────────────────────────────────────────┘
┌ New since your last visit — Tue 2 Dec 19:40 (5) ───────────────────────────────────┐
│ 14:31  scan_0042.pdf   Filed        Musterwerk   Rechnungen\2026  [Copy]           │
│                        2026-11-03_Musterwerk_Rechnung.pdf                          │
│ 14:31  IMG_2210.heic   Waiting for you  Versicherung Muster AG                     │
│ 14:30  scan_0040.pdf   Duplicate    —            duplicates/3c9e…_scan-0040.pdf    │
│ 3 changes in the Log                                   ‹ Prev   Page 1/1   Next ›  │
└────────────────────────────────────────────────────────────────────────────────────┘
[ Mark as seen ]                                        Anchor: seq 1046 · 0b5d…e771
```

**Documents (`/documents`, C105)**

```
[From][To][Result ▾][Decided by ▾][Category ▾][Text      ][Filter]        [Download as CSV]
Arrived ▼   Original name   Category   Sender       Date        Decided by  Result   Place
14:31       scan_0042.pdf   rechnung   Musterwerk   2026-11-03  Rule r-0001 Filed    Rechnungen\2026\… [Copy]
(every header sorts; the same header again turns the direction)        ‹ Prev  Page 1/9  Next ›
```

**Log (`/log`, C106)**

```
┌ Health now ────────────────────────────────┐ ┌ Last check of the inbox ───────────┐
│ Model ● gemma4:12b c759… · Archive ● marker │ │ 14:31:08 · 6.4 s · 2 filed, 1 new  │
│ Disk 812 GB · Journal seq 8318 · 5a6f…      │ └────────────────────────────────────┘
│ journal and index checked at the start      │
└─────────────────────────────────────────────┘
[From][To][Category ▾][Text      ][Filter]                      (Overview | Technical)
Time ▼         Category   What happened                                   By
12:43:57       Health     The archive is available again                  TidySafe
12:42:55       Health     The archive is missing (missing)                TidySafe
12:30:16       System     TidySafe 36ccb77 started                        TidySafe
11:02          Rules      rules.yaml edited: r-0008 added (commit 8e1f2a0) you
```

**Rules editor (`/rules/edit`, C107)**

```
Edit rules.yaml                                     next free ID: r-0008
(errors: "line 42: unknown field 'catgory'")
┌──────────────────────────────────────────────────────────────────────┐
│ rules:                                                               │
│   - id: r-0001                                                       │
│     …                                                (monospace)     │
└──────────────────────────────────────────────────────────────────────┘
[Check] [Save] [Cancel]      Or on the Mac: ssh -t tidysafe-admin "…vim…"  [Copy]
```

**Review item (`/waiting/{id}`)**

```
← Review    IMG_2210.heic [llm_proposal] rv-000231
┌ Preview ───────────────┐ ┌ Facts ─────────────────────────────────────────────┐
│  page image            │ │ heic · 2 pages · OCR · IBAN LI21 •••• … 7001 · QR ✓ │
│  ‹ Page 1/2 ›          │ │ Source: LLM · model · confidence 0.78               │
│  Download original     │ │   (or: archive match → reference file and date)     │
└────────────────────────┘ ├ Proposal ──────────────────────────────────────────┤
                           │ Category [versicherung ▾]                          │
                           │ Issuer   [Versicherung Muster AG]  (error text)     │
                           │ Date     [2026-11-20]              (error text)     │
                           │ Grounding ✓ issuer ✓ date ✓ amount                  │
                           │ Folder   [Versicherungen/2026        ] (empty=auto)│
                           │ Name     [2026-11-20_Versicherung-Muster] .heic    │
                           │ Target   archive_root/Versicherungen/2026/2026-11-20_… │
                           │ ☑ Use this folder and name scheme for future        │
                           │   documents from this sender (only if changed)      │
                           │ ☐ Create rule from this resolution                  │
                           │   ┌ Rule draft r-0008 ───────────────────────────┐  │
                           │   │ [qr_iban ▾][equals ▾][LI21…7001]        [×]  │  │
                           │   │ [text_head ▾][contains ▾][Versicherung …][×] │  │
                           │   │ [+ Condition]  Priority [100]                │  │
                           │   │ ✓ Origin  ✓ Test set 0/84  ! Archive 2 docs  │  │
                           │   │ table of affected archived files             │  │
                           │   │ ☐ I accept these changes                     │  │
                           │   └──────────────────────────────────────────────┘  │
                           │ [File now] [Leave unfiled] [Event timeline]         │
                           └────────────────────────────────────────────────────┘
Dry-run: purple note "virtual review item — cannot be resolved"; actions hidden.
```

**File detail, Rules, Settings**

```
File:     name [status] · file_id · location (folder to copy, C104) · category · date · IBAN (masked) · timeline (expandable data) · Preview · Download
          [Correct]  → moves the file back to review with its values pre-filled; the corrected values teach the sender (§14.1)
Rules:    [Edit rules.yaml] (C107) · id · on · prio · category · issuer · conditions summary · hits · last hit · origin
Settings: Mode with the steps to change it (C108) · fingerprint + components · mode · categories table · templates · LLM · attention thresholds
```
