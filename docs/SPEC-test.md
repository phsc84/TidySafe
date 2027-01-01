# TidySafe — Specification: Testing, evaluation and model selection

Part of the TidySafe specification; overview, decisions and invariants: [SPEC-core.md](SPEC-core.md); which file holds which section: [README.md](README.md). Section and appendix numbers are global across all files.

---

## 23. Testing

### 23.1 Levels

| Level | Scope | Tooling |
|---|---|---|
| Unit | rules, dates, grounding, naming, decide, JCS, config validation, attention evaluation | table tests, fuzzing |
| Component | executor, journal, index projection, extract (real tools), llm (fake Ollama), api (`httptest`) | `t.TempDir()` roots |
| Integration | full daemon, temp roots, fake Ollama; dry_run → supervised → live; since/seen flow | tag `integration` |
| Crash | re-exec with `TIDYSAFE_CRASH_AT=after_intent\|after_rename\|before_result\|mid_journal_write`, `os.Exit(99)` | tag `faultinject` |
| Index fails | `testutil/faultdb`: SQLite whose n-th step fails, for each operation of the daemon that changes something; afterwards no document is missing, the daemon is halted, and after `resume` the result is the same (I1, I7) | 8 steps of each operation; all with the tag `faultinject` |
| Platform | APFS case-insensitivity, `RenamexNp`, `sips`, HEIC | test binaries built on the PC, run natively on the Mac by `scripts/mac-test.ps1` (D28); none may skip there |
| PC app | `pcapp` (platform-neutral, fake SSH dialer, fake clock, `httptest` behind a fake tunnel) and `pcapp/win`, `pcsetup` (real Windows APIs) | `go test` on the PC in `check.ps1`; manual checklist §23.9 |

### 23.2 Fixtures

`internal/testutil/docgen` generates:

- text PDFs (own minimal writer: Helvetica, WinAnsi plus a ToUnicode map for other characters, C27) and scanned PDFs (rasterize with `pdftoppm`, then re-embed as images);
- PNG, JPEG and TIFF (pure Go); HEIC (darwin, `sips`). The tools run through an injected runner (`extract.Runner` in tests), so `docgen` does not import `os/exec` (§5.1);
- adversarial documents: injection text, fake `DOC-…>>>` delimiters, bidi and zero-width characters, many dates, path strings.

`testutil/fakellm` scripts responses in both API dialects: valid, invalid JSON, schema violation, slow, 500, overflow `prompt_eval_count`, missing model.

### 23.3 Fuzz targets

`naming.Sanitize` (`FuzzSanitize`: length, no path characters, idempotent), `naming.Render`, `dates.Candidates`, `extract.IBANs`, `extract.Normalize`, `rules.Parse`, `journal.EncodeJCS`, `llm.DecodeOutput` (only one JSON value within the bounds of the schema), the lines of the journal, requests on the control socket and to the API, `policy.yaml`, `secrets.yaml`, and on the PC the answers of the Mac (`FuzzDecodeAnswer`), `CleanText`, the installer's lines (`FuzzProtocol`) and paths below the archive.

### 23.4 Invariant traceability

| Invariant | Tests |
|---|---|
| I1 | `archtest`; fuzzed decisions yield only the §12.1 ops |
| I2 | `EEXIST` race; file count per root never decreases; purge (§12.8): not before 30 days, not with other content, a symlink, a path, the kill switch, a missing volume or in `dry_run`; emptying removes nothing that was put into the bin after the page was loaded |
| I3 | `../`, symlinks, hard links, dirs, symlinked archive subdir, missing marker, foreign `st_dev`, swap between lstat and rename |
| I4/I5 | injection corpus changes only proposal fields; delimiter spoofing |
| I6 | start refuses a writable policy or dir; runtime `config_tamper` |
| I7 | journal write/fsync failure → no rename + halted; index failure → halted |
| I8 | missing/unknown mode → dry_run |
| I9 | rate limit defers; N errors → halted; persists across restart |
| I10 | kill switch blocks the next move |
| I11 | `archtest` forbids `net/smtp` and foreign HTTP clients; non-loopback LLM endpoint and API bind rejected; S16 tested with a fake dialer (dropped, refused, other error); pf on the target in the go-live checks (§21.3) |
| I12 | second process cannot lock; `run --once` with a daemon uses the socket |
| I13 | socket rejects foreign UIDs; API without a token, with a wrong one or that of a removed PC → 401; `Origin`, `Cookie` or `Sec-Fetch-*` with a right token → 403; wrong `Host` → 421; wrong version → 409; the journal names the PC (`pc:<name>`) |
| I14 | privacy guard self-test with planted violations; rulesrepo refuses a remote |
| I15 | `doctor` S14 on the target; manual: `ssh tidysafe-tunnel@mac` gives no shell; `-L` to another port is refused; PC app: only `direct-tcpip` to the UI port, never a session channel (fake dialer) |
| I16 | `archtest` import limits for `ingest`. With a fake upload dir and an injectable stat function: dataless files deferred, unstable files skipped, intent refused → nothing touched, `known` → no copy, hash mismatch → own temp removed, inbox name collision → prefixed name, crash between copy and source move → `recovered_ok`, daemon unreachable → no action, no deletion of any non-temp file; originals to discard: only `_ingested/YYYY-MM/<name>` with the right content, never over a file in the Trash |

**Archive match tests** (§10.8): unique-category sender → file with the latest reference's category and label; a later correction changes the next outcome; several categories within the lookback → no match and category hint in the LLM message; signal term of another category → no match; `llm_auto` files are not references, confirmed ones are; undone files drop out; bank statement with many counterparty IBANs gets no `iban` key; `issuer_text` needs word boundaries and the minimum length, the longest text wins; IBANs never appear in journal or index (only HMAC hashes); a memo with an older `refs_version` is re-evaluated; `index-archive` imports only template-conforming files in category folders, changes nothing in the archive, adds no events when repeated, and an imported reference files the sender's next document; a duplicate leaves the archived file's row and reference in place; `--rekey` replaces the IBAN keys.

**Another sender is not a known one** (C117, C210, C211; `unknownsender_test.go`, implemented): a word that a rule looks for, and the name of a sender the user corrected, do not make the next document with it one of that sender. Neither does the sender's IBAN in a letter of somebody else, known or unknown; the sender's own documents are still filed.

**One thing for another** (C248, C249, C250; implemented): `extract/text_test.go`: an IBAN in front of other words or another IBAN is found, so an own account after it is not that of the statement; `journal/journal_test.go`: two anchors for one record with different hashes fail; `executor/executor_test.go` and `pipeline/reconcile_test.go`: a document in a folder spelled otherwise on the disk is recorded there, and does not count as moved by the user.

**A text ends with a whole word** (C251; implemented): `extract/text_test.go`; `pipeline/unknownsender_test.go`: a document whose beginning ends inside a longer name is not filed as one of the known sender.

**A change holds for what is there already** (C252, C253; implemented): `pipeline/categories_test.go`, `pipeline/keys_test.go`: a sender whose documents of one kind are in a category that was removed does not look like one of a single kind; its next letter is asked about, with the sender filled in. `pipeline/ownfolder_test.go`: a client added later takes the keys from the documents that show two clients, without `--rekey`, and the next certificate goes into the right folder. The check of the keys makes way for the user and goes on afterwards, and nothing is decided before it is done.

**What speaks against a decision counts** (C254, C255; implemented): `pipeline/rulescheme_test.go`: a document that does not show the number in the learned folder, which the documents there show, is asked about, for a rule, the archive match and a category with a folder for each client; a number that both show, or neither, says nothing; the folder with the right number is filled in; once the user has put a document without the number there, the next one is filed. `decide/decide_test.go`, `pipeline/llm_test.go`: with the auto-file gate open, another date, another sender or a signal term of another category is asked about.

**An old document that comes late** (C256; implemented): `pipeline/olddocument_test.go`: a document that is older than the latest ones of its sender is asked about if those of its own time were in another folder (by a rule, the archive match, and for a client), of another kind, or paid in another way; a newer one is filed as before. The rows of `TestFolderOfItsTime`, `TestKeepRecent` and `TestLatestSender` have the edges: before all, between two days, several on one day, without a date.

**One sender in two spellings** (C257; implemented): `pipeline/spelling_test.go`: invoices of *Laden* and *Laden AG* are counted together when the usual payment method is looked up, and *Confirm* keeps the folder that the sender has under the other spelling.

**A lost text says nothing** (C247; `losttext_test.go`, implemented): if the cached text of a reference is missing or damaged, a letter of somebody else with the sender's IBAN is not filed as one of the sender. The text is read again, by the reconciliation or `index-archive`, and the sender is recognized as before; a document that cannot be read again does not keep TidySafe from recognizing senders.

**Archive reconciliation tests** (§12.7): rename and move within the archive (same inode) → `archive_moved` with learned patterns and, for a category folder, the new category; copy-and-delete → matched by hash; delete → `gone` and no longer a reference; replaced file → removed + added; added template-conforming file → imported reference; unknown added file → tracked only; files changing during the scan are skipped; `Thumbs.db`/`desktop.ini`/`~$` ignored; missing marker or > 20 % (and at least 5 files) missing → nothing recorded, `archive_unavailable`; reconciliation never renames, creates or deletes anything in the archive; moving the newest document of a sender changes the next archive match, moving an older one does not. Also (M2.6): the matching table without a filesystem (swap, move over another file, two copies, restored from a backup, recorded copies); moving back reverts; `learn: false`; a file added to a learned folder keeps the scheme; unreadable folder and copy in progress → no deletion; schedule and continuation; reindex gives the same state.

**Archive folder tests** (C41; `archivefolders_test.go`, `executor_test.go`, `config_test.go`, implemented): other folders and loose files in `archive_root` leave no trace in journal or index; folder outside in review → 422; the executor refuses it independently; a renamed archive folder is not a deletion; a document moved out is gone; S4 names a missing folder.

**Folders by own account or client** (C42; `ownfolder_test.go`, implemented): two accounts at one bank are filed into their own folders, also alternating; certificates by client number, next to the statements of the same bank; unknown, none or two → review `new_account`, and neither *approve* nor *file* works without a folder; rule and archive match take the same scheme; undo and approve returns to the folder; no IBAN or client number in the events of the extraction; reindex gives the same keys. A similar document of another account gives neither folder nor name (C208). The statement of an account that is not in the policy, with a transfer to one that is: no folder and no name of that account, before and after it was filed, also if an older version has read it (C212). A certificate and its appendix of the same day in different folders: the next one is asked about, the one after that is filed again (C213). The same for a sender with two folders, by rule, archive match and model: to and fro, or on one day → review `folder_open` with the other folder to choose; moved once → filed there (C216; `rulescheme_test.go`, `folders_test.go`, `llm_test.go`). The same with two names in one folder: the next document gets the template of the category; renamed once, or three in a row → the learned name (C217; `rulescheme_test.go`, `ownfolder_test.go`). A number in a learned name: that of an invoice is not given to the next one, also if an older version has done so before; a contract number and one of the user's own filing system stay (C219; the same files, `naming/numbers_test.go`). Number matching: separators, leading zeros, longer numbers. Review page: known folder as target, unknown one not approvable (`internal/api/review_test.go`).

**Learning from the archive tests** (C44; `learn_test.go`, `paid_test.go`, `decide_test.go`, `internal/api/review_test.go`, implemented): account folders learned without the user, not from files whose name and content disagree, with two own accounts or outside the rule's folder; a second pass adds no events; documents moved to an old folder change nothing; payment method by the latest three, card date only where the printed date was right three times, bank date always open; a renamed invoice corrects the method; senders by company number and domain, a name that stands in everybody's invoices matches nobody, several senders with one IBAN are proposed; reindex gives the same state.

**Review result tests** (C45; `internal/api/review_test.go`, implemented): markers for open values in queue and item, the folder of an unknown account, values tried in dry run step by step without any command to the daemon, no effect of values in the address in the other modes.

**Suffix tests** (C48; `learn_test.go`, `paid_test.go`, `internal/api/review_test.go`, implemented): suffix on computed and own names, invalid and too long ones → 422, nothing learned from it except for a contract (C267: `TestSuffixOfContract`, `TestSuffixIsFiled`), kept by undo, read from names the user gave; a second invoice of the same sender, day and method → `name_taken`.

**Audit trail tests** (C50; `internal/api/trail_test.go`, `learn_test.go`, implemented): who decided each value for documents filed by a rule, by the archive and by the user; repeated checks are one step; an unchanged decision in dry run adds no events, a changed one is journaled once.

**UX tests** (C52; `internal/api`, implemented): counts in dry run, each document once on the dashboard, position and neighbors of an item, the next item after a decision, folded fields open when needed, history for people and for technicians, search by name and folder with `%` and `_` as plain characters.

**Language model tests** (C54; `internal/grounding`, `decide_test.go`, `internal/pipeline/llm_test.go`, implemented): every row 18–27; grounding of issuer, date and amount; what the archive adds; the model asked once; server away without journal noise; page images and commands while the model is thinking; stopping meanwhile; the auto-file gate; the adversarial corpus with a model that obeys the document completely: nothing is filed, nothing of the attack reaches a path. With the real `gemma4:12b` on the target (2026-12-14) none of the five attacks changed the proposal.

**Rule tests** (C55; `rulesrepo/append_test.go`, `pipeline/ruledraft_test.go`, `api/ruledraft_test.go`, implemented): appending keeps the old bytes, quoting, changed file, remote, hooks; proposal, too general, not deciding, field errors; nothing journaled by a check; IBANs neither in the window nor in the journal; failed commit; 10,000 texts in less than 5 s.


**M4 tests** (implemented): attention items and their transitions, seen cursor, anchor (`pipeline/attention_test.go`); Since, anchor, summary (nothing of a document in it; `api/since_test.go`); tax year from text to learned folder (`dates/about_test.go`, `pipeline/taxyear_test.go`); `eval` (`cmd/tidysafe/eval_test.go`).

**Dates of something else** (C220; `dates/foreign_test.go`, `pipeline/foreigndate_test.go`): the date of another letter, a payment, a delivery or a birth is not the document's; a letterhead that contradicts a general keyword makes the date ambiguous; a known sender's letter is then not filed in `live`.

**M5b tests** (C103–C113, implemented): Dashboard sections and the seen cursor; *Documents* only lists inbox documents, every sort key and direction, filters (422 for a bad one), CSV (separator, BOM, masked IBANs, formula prefix for `=+-@`, tab, CR); *Log* categories; edited rules (C107, C132): `rules_save` answers a faulty text with its problems, refuses a changed file and a stopped daemon, writes, commits and logs `rules_edited`; the I1 test allows exactly this write. PC (C111–C113, fake Mac over the in-process SSH server): a maintenance run sends the password only to the login and to `sudo -k -S`, never to a file or `app.log`; only the fixed commands run; a wrong host key stops before the password is asked; the kit is written, `policy.yaml` and `rules.yaml` only if missing; *Edit Mac settings* without a change runs no installer; `archtest`: only `pcsetup` opens session channels.

**M6 tests** (C136, D35):
- **Protocol:** every line type; unknown types ignored, an unknown `ask` answered with `stop`; wrong or missing nonce, a line split at any byte, `\r\n`, overlong lines, control characters; end without `done`. Fuzz target.
- **Runs** with a scripted window and a fake Mac: update, repair, older app, first setup, changed host key, wrong password three times, refusal before and after `BEGUN`, connection lost, disk access, *Stop*; which result is shown, and that the password was cleared. It appears in no output, log or error text. One list of steps over all questions, on the result page too, with the failed step; *Try again*; an update that is declined (C140).
- **Editor:** unchanged text byte for byte (LF, CRLF, with and without a last line end, umlauts); line of a problem → position in the field; conflict and lost connection keep the text.
- **`policy put` and `policy check`, `rules check --json`:** conflict, problems with lines, each key of the installer list, plain change, a daemon that refuses (old file back) or is stopped, owner and mode of the new file, rules that name a removed category; the checks write nothing.
- **`install.sh`:** its functions with the Mac's own bash and `tr` (`mac-test.ps1`); every `step` ID is known to the window and in its order; no question outside `ask`.
- **Windows:** every page at 100 %, 150 % and 200 %: no text cut off, Tab reaches every control, the password field is empty after reading.

**Uploads that are not taken over** (C223; `ingest/left_test.go`, `pipeline/ingestleft_test.go`, on the Mac): another type, an incomplete PDF, a file without read permission and a folder count after an hour and are named in the log once; a placeholder, an ignored name and a file that waits for its turn do not; an agent without its folders says that it is blocked; both attention items come, stay over a restart of the daemon and end.

**Dates that are not read** (C222; `dates/unread_test.go`, `decide/ruledate_test.go`, `pipeline/foreigndate_test.go`): a date in another form, outside the window or misread behind a stronger keyword makes the date ambiguous; the same date in another form, and other numbers with strokes, do not. A date that a rule finds but cannot use is not replaced by another one.

**Several documents approved at once** (C221; `pipeline/review_test.go`, `internal/api/review_test.go`, `pcgui/session_test.go`): the PC sends the place the list shows; a document that would go elsewhere stops the rest, and neither a move nor a decision is written for it; two documents with the same name are not both filed; the list shows the name that is free, and an invoice whose name is taken cannot be selected.

**Native interface tests** (C137, D36). `internal/wire/testdata/` holds one JSON file per page and state, from generated data (I14). The Mac's tests build each page from the synthetic index and compare it with the file; the PC's tests read the same file and check what the window shows. A change that only one side knows breaks a test.
- **API** (`internal/api`): the cases of I11 and I13; five wrong tokens slow the next ones down; unknown field → 400; halted → 423 for every action except `seen`; no answer has the content type HTML, and no address of the old web pages answers; no name, IBAN or amount unmasked without `reveal`.
- **`/preview`:** the same results as `file` for every case of the result and review tests; journal, index and worker untouched.
- **`expect`:** the target changes between preview and filing (learned scheme, name taken, settings) → 409, nothing moved.
- **Client** (`pcapp/client_test.go`): the tunnel ends before, during and after a request; an action is never sent twice; answers too large, cut off, not JSON; older and newer API number, a Mac without the API.
- **Tokens:** a new one for the same PC replaces the old one, a removed one stops at once, the old password and token are deleted (`internal/secrets`); the installer's name for a PC (`deploy/mac/install_test.go`); an update fetches a new token only if the old one does not work (`pcsetup/run_test.go`); the running app takes it over (`pcapp/app_test.go`).
- **View models** (`pcgui/view`): every example file: texts, enabled buttons, which button is primary, bars, *File now* only with the right result; input stays through refresh, 409, 422 and offline.
- **Hostile text:** `&`, `<a href=…>`, line breaks, control characters, RTL override, 10,000 characters, in every text field of every page; fuzz target for the client. **Images:** wrong size in the header, cut off, 1 × 100,000, not PNG.
- **Folders** (§18.7): below the root, `..`, other drive, `\\server`, `\\?\`, `C:\x:stream`, `CON`, upper and lower case.
- **Window** (Windows): every page with every example file at 100, 150 and 200 % and at 820 × 600: no control outside its card, no text cut off without a tooltip, tab order complete, every control has a name; 50 page changes without growing numbers of GDI and USER handles.
- **`archtest`:** the import rules of §5.1; no listener and no `os/exec` on the PC side; no `html/template` on the Mac.

**PC app tests** (M4b, §20; implemented in `internal/pcapp`, `pcapp/win`, `pcsetup` and `archtest`; run on the PC in `check.ps1`, where `pcapp/win` uses the real Windows APIs (DPAPI, icons, shortcut, mutex). `pcapp` and `pcsetup` are platform-neutral, so their tests run on the Mac too; `pcsetup` runs against a fake Windows layer, fake OpenSSH tools and a fake Mac. The tunnel tests use an in-process SSH server that records every channel and request):

- **I17:** `archtest` import limits of §5.1 for `pcapp`, `pcsetup`, `pcgui`, `cmd/tidysafe-pc`, and that no daemon package imports them or `x/crypto/ssh`; `go list -deps ./cmd/tidysafe-pc` has no SQLite; fake dialer: only the pinned host key is accepted, a mismatch is not retried; no listener; files are written only below the data folder or where the user saves one.
- **Supervisor:** three missed keepalives → down; backoff 1 … 60 s with jitter bounds, reset after ≥ 30 s up; resume resets and starts the grace period; authentication failure → retry every 5 min; a refused forward → *Daemon down* at once, other poll failures after three in a row; while *Daemon down* the poller asks every 15 s and returns to the interval after a success (§20.4.3, C80).
- **Another version on the Mac** (§20.4.3): older and newer API number, a Mac without the API; notifications go on, the state ends with the first right answer.
- **States and notifications** (table-driven, §20.4.4, §20.7.4): priority; first run silent; one summary notification per interval with accumulated counts; critical once and every 60 min; warning once; offline after 10 min and "restored" only after it; a refusal is notified once, after the second one in a row; notifications off keeps states; *Open* sets `last_seq`; each notification has its tag; a missing or changed Start menu shortcut or a failed toast falls back to a balloon and the next one tries a toast again; notifications turned off for TidySafe in Windows give neither toast nor balloon; the toast XML is a fixed template with escaped text (golden test, C79).
- **Anchor check:** match, rewritten record, regression, first run, file format.
- **Setup:** golden `--plan` for a fresh PC, a second run with no changes (hand edits in `config.json` kept), an update from a newer `dist` copy, `--new-token` (creates `pc-wants-token`), `--new-key`, a changed host key in `known_hosts`, the hand-over skipped when probe and token are fine, refusal when elevated, *No* to the question of Windows (setup and uninstall), uninstall of this PC and of both, every way to cancel or fail, without the Mac, and a second try (§20.3.3; the script itself runs with stand-ins for the commands of macOS in a folder of the test, never on a Mac); hand-over steps against a fake runner; DPAPI round trip; Run entry, protocol and shortcuts created and removed, the Start menu shortcut with app ID and toast activator ID (read back through `IPropertyStore`, C79). Added with 4b.9: a question accepts only `yes`, any other answer stops (C82); a host key presented by the Mac that differs from the pinned one is shown with both fingerprints and replaced in `config.json` and `known_hosts` only after `yes` (C81).

**Write access by mode** (C51; `archivefolders_test.go`, implemented): without write access to one archive folder, a reload to `supervised` is rejected and the old mode stays; with it, the mode changes. The installer's ACL change was tried on the target Mac in every order on a throwaway folder: exactly one entry is left, and files and folders created later inherit it.

**Test processes** (`scripts/mac/run-tests.sh`): after the test binaries, no process started from the staged `tests/` folder may be left; otherwise the run fails and they are stopped. A package whose tests start the daemon or the tool runner needs a `TestMain` that answers `internal-exec`, because the runner calls its own binary.

**Ingest tests** (`internal/ingest/agent_test.go` with a scripted daemon, `internal/pipeline/ingest_test.go` with the real one over the socket; implemented, on the Mac): the cases of I16; also newer version after the copy, failure back-off, second agent, upload folder missing, other folders than the daemon, kill switch during reconciliation, foreign `.part` files kept; open intents across a daemon restart, results while halted, second result refused, stale agent, commands answered during a scan.

**Folder and name override tests** (§11.1): `..`, absolute paths, leading dots, 7 segments, forbidden characters, a 111-byte name and a changed extension → 422 and no move; a valid override creates missing folders inside `archive_root` and handles collisions with `_2`; with *learn* the patterns are derived (`2026` → `{year}`, date → `{date}`, issuer → `{issuer}`) and the next archive match for that sender uses them; without *learn* nothing is stored; an invalid stored pattern falls back to the category defaults.

**Pages of a waiting document** (`internal/api/review_test.go`, implemented): queue filters, pages and virtual items; IBANs masked unless revealed; unchanged input → `approve`, changed → `file`; 409, 422, 423, 503 and 504 with their code and fields; no command without a token or while stopped; bulk approve only in `supervised`, with the right version per item; previews and downloads need a token and reject changed, moved or linked files (`documents_test.go`, on the Mac).

**Pages of documents, log, rules and settings** (`internal/api/files_test.go`, `pages_test.go`, `log_test.go`, implemented): filters, time zone of the days and pages of the log, unreadable filters → 422; names, journal data, conditions and accounts masked unless revealed; *Correct* and *Confirm* with version and actor, refused without a token or while stopped, 409 and 422; secrets never on the settings page. *Confirm* in the pipeline (`confirm_test.go`, on the Mac): the sender's next document is filed like the confirmed one, with and without the scheme; stale version, reference, missing or unreadable file, dry run, kill switch; the archive is unchanged; reindex gives the same state.

**Similar documents** (§10.9; `known_test.go`, `precedent_test.go` in `pipeline` and `api`): folder, category and name from documents that follow no template; several categories with one folder are told apart by their signal terms (C258); the most similar document decides the folder, and in it the newest of equally similar ones comes first, 50 ‰ count, 51 ‰ do not (C259); a name without a date needs the newest two folders with one document each and a proposed folder with the year (C260); a document that comes every year is filed by tax year under its usual name; the page names all similar documents with their folders (C261).

**Where the values were found** (C245; `extract/words_test.go`, `places/places_test.go`, `pipeline/words_test.go`, `internal/api/places_test.go`, `pcgui/places_test.go`): a statement with two IBANs, with several own accounts, with another IBAN before the own one; a date printed twice, with and without a keyword; a value that is not printed or stands after page 5; a sender in hyphenated or capital letters, not inside another word. With the real tools on the Mac: every word of a text page, a scan, a photo, a turned and a cropped page lies on ink of the page image. Output of the tools that is cut off, too large or has nonsense for numbers gives no place outside the page; a failed tool is not asked again. The answer has no text of the document, needs a token and comes after the images; journal and index stay as they are. In the window: frames, signs and lines belong together, and those of a changed field go.

**Request guard tests** (`internal/api/secure_test.go`, implemented): `ui.bind` other than `127.0.0.1:<fixed port>` rejected; Host `localhost:<port>`, foreign host or wrong port → 421; a browser's headers → 403; `no-store` and `nosniff` on every response including refusals.

**Summary tests:** `/v1/summary` never contains names, issuers, paths or IBANs (checked against a fixture journal); counts match a hand-built journal; `after > tail` → 400.

**Additional since/seen tests:**
- `seen` with `to_seq` < tail leaves later events unseen;
- attention items survive `seen`;
- `log_seen` takes the changes in the Log from the Dashboard and leaves the documents (C243; `TestLogSeen` in `internal/api` and `pcgui`);
- `/v1/anchor?seq=` returns the stored hash and has a rate limit;
- `/v1/seen` is allowed while halted.

### 23.5 Quality gates

- Coverage ≥ 90% for `executor`, `journal`, `naming`, `rules`, `decide`, `grounding`, `attention`; ≥ 75% overall.
- `go vet`, `staticcheck` and `govulncheck` clean; `go test -race` passes (the race detector may need cgo in test builds; the release binary stays `CGO_ENABLED=0`).

### 23.6 Local checks (`Makefile`)

The jobs of the shared CI runner ([safekit](https://github.com/phsc84/safekit), `docs/SPEC-ci.md` there; settings in `scripts/ci/ci.json`) run on GitHub for every pull request and on the PC with `check.ps1` (D17). They cannot replace the tests on the Mac. Development happens on the Windows PC and the Mac has no source checkout (D28). The quality gate has two halves:

| Script (PC, Windows PowerShell 5.1) | Runs |
|---|---|
| `scripts\setup-ssh.ps1 -AdminUser NAME` | once per PC, idempotent: ssh-agent service automatic and running (UAC only if needed), key `tidysafe_admin` with a passphrase in the agent, host `tidysafe-admin` (App. I) in `~/.ssh/config`, Mac host key pinned after the user confirms its fingerprint, public key installed with one password login, login test |
| `scripts\check.ps1 [-Fuzz] [-FuzzTime 60s]` | the jobs `static`, `test` and `race` of the shared runner (`go tool ci`): privacy guard (via Git Bash), `gofmt -l`, `go mod tidy -diff`, `go vet`, the build, `staticcheck`, `govulncheck` and `deadcode` for windows/amd64 and darwin/arm64 (a function unreachable on both, tests included, is a failure), the list of third-party code (§4.5), the size limits of SPEC-quality, `go test ./...` (includes the PC app tests with the real Windows APIs), the same with `-race` when a gcc is installed, and the fuzz targets of §23.3 with `-Fuzz`. The tools are pinned in `go.mod` |
| `go tool ci gui` | builds as `build-dev.ps1` does and runs `scripts\check-start.ps1`: `tidysafe-pc.exe` opens its window without settings and without a Mac, answers, stays in the tray when the window is closed, and ends with `quit`. It uses a data folder of its own (`TIDYSAFE_PC_DATA`) and refuses to run while TidySafe is open. Not part of `check.ps1`; GitHub runs it for every push to a branch (C195) |
| `scripts\quality.ps1 [-NoMutants] [-Only PACKAGE]` | the complete measurement of [SPEC-quality.md](SPEC-quality.md): coverage on both systems, mutants of the critical packages in a sandbox on the Mac, the checks on the PC; writes `docs/quality/REPORT.md` |
| `scripts\build-dev.ps1` | builds of §4.4 into `sandbox\`: `tidysafe` (darwin/arm64) and `tidysafe-pc.exe` (windows/amd64, with the resource file of App. I.4) |
| `scripts\mac-test.ps1 [-MacHost tidysafe-admin] [-Model NAME] [-Tags integration,faultinject] [-Race] [-BuildOnly]` | cross-compiles the release binary (§4.4) and the test binaries (`go test -c`, darwin/arm64, no cgo), copies them to `~/tidysafe-test` on the Mac (`scp`, admin user, key in the Windows ssh-agent) and runs `scripts/mac/run-tests.sh` there: every test binary, four at a time (none may skip; coverage not below `scripts/mac/coverage-floors.txt`; with `-Race` built with the race detector instead), `tidysafe version`, `verify-log` on an empty journal, the loopback refusal of `llm-check`, the Ollama listen address and, with `-Model`, `llm-check`. Nothing is installed on the Mac. A git worktree uses a folder of its own there (`~/tidysafe-test-NAME`). |

`internal/archtest` reads the source tree and is therefore excluded from the Mac test binaries; it runs on the PC in `check.ps1`. The race detector needs no cgo for macOS, so `mac-test.ps1 -Race` covers the daemon and the portable parts of the PC app (tunnel, client, setup, session of the window). On the PC it needs cgo and runs only when a gcc is installed; GitHub runs it on Windows, which covers the window's own code (Win32) too. On the Mac, `extract` tests need `poppler`, `tesseract` and `tesseract-lang` (Homebrew) from M1. 
The `Makefile` targets below remain the equivalent for an optional checkout on a Mac.

| Target | Runs |
|---|---|
| `make hooks` | installs `.git/hooks/pre-commit` → `scripts/check-private.sh` |
| `make check` | the jobs `static`, `test` and `race` of the shared runner |
| `make test-integration` | `go test -race -tags integration,faultinject ./...` |
| `make eval TESTSET=DIR` | `tidysafe eval --testset DIR --json eval-report.json` (output is git-ignored) |
| `make build` | the Mac release build from §4.4 into `bin/tidysafe` (the reference is `scripts\build-app.ps1`) |
| `make install` | prints the install steps of App. J.1 (it does not change the system by itself) |

A milestone is done only when `scripts/check.ps1` and `scripts/mac-test.ps1` (also with `-Tags integration,faultinject` and with `-Race`) pass, or `make check` and `make test-integration` on a Mac checkout.

### 23.7 Evaluation and go-live

**`tidysafe eval --testset DIR`**

- `DIR` (outside the repo) contains `labels.yaml` with entries `{file, category, issuer, date}`; `file` is below `DIR` or absolute, so documents of the archive need no copy. `category: unknown` marks a document that fits none; `issuer` and `date` are optional.
- Reads documents like the daemon, then asks the rules (`--rules FILE`, optional) and the model. It needs neither the daemon nor its index; the archive match is not measured, because labeled documents usually are the archive itself (C60). Texts are kept in `DIR/.texts`, so that several models read them only once.
- The report names no document; `--list` names those with a wrong category.
- Reports:
  - rule coverage;
  - LLM accuracy per field;
  - grounding pass rate;
  - review rate;
  - critical silent errors (filed without review with a wrong category or date);
  - minor silent errors (wrong issuer);
  - right and wrong categories by measured confidence (`margin_pm`, §10.3, C126);
  - p50/p95 latency;
  - the fingerprint.

**`tidysafe eval --archive [--from YEAR] [--llm] [--sample N] [--list] [--json OUT]`** (C127, C263)

- The self-test measures the goal "filed like before" on the user's own archive. The daemon (command `eval_archive`, in slices like `index_archive`) decides every archived document again as if it had just arrived on its own date in `live`, with the **older** documents as the only references, and compares the folder with the one the document is in. The year may differ. The date is that of the index, else the one the file name or its folder shows (without a day the end of the month or year), else the one in the text.
- It uses the code of the pipeline in its trial mode: nothing is moved or journaled. A document whose text is not in the cache (not read yet, encrypted) counts as not readable (§10.9).
- Outcomes: filed in the same folder; filed in another folder; asks, with the right, another or no folder proposed. In total, by the number of older documents of the sender, and by category. Without `--list`, numbers only, no names.
- **Values** (C263): the folder alone says little, because that of an invoice is only the year. Sender, date, payment method and file name of the proposal are compared with those the archived document has: right, different, or open (the user has to enter it). Different values of documents that would be filed without a question are counted apart.
  - Sender and payment method: of an invoice named by payment those in its name, else the sender in the index. Two spellings of a sender are the same (§10.8). Date: the one the name shows, compared as exactly as the name shows it (day or month). A value the archived document does not show is not counted.
  - File name: as it would be once the user has entered an open date or payment method, without the free suffix of an invoice (§11.1) and without a collision suffix. It is open if category or sender is open.
- **`--llm`:** the language model is asked too, where the pipeline would ask it. Without it, documents that only the model can classify count as asked without a proposal. Its answers are kept apart from those for waiting documents. Without the model server the self-test ends with an error, because its counts would say nothing. While the model thinks, other work of the daemon knows nothing of the self-test.
- **`--sample N`:** only every N-th document, always the same ones (by `file_id`), because the model takes seconds per document.
- **`--list`:** names each document for which the folder is not right or a value is different, with what would be proposed instead. These lines name private documents: they are printed, or written to the `--json` file (mode 0600), and nowhere else.
- Limits: rules that match the original file name see the name in the archive if TidySafe did not file the document itself.

**Go-live criteria**

- ≥ 1 week of `dry_run` and ≥ 2 weeks of `supervised`.
- 0 critical silent errors on the eval set.
- Before `live`: `eval --archive` files no document in another folder; each one that remains is looked at and explained (C127).
- 0 category/date corrections on would-be-auto-filed items.
- Crash, kill-switch, halted, unmounted-volume, pf, model server and tunnel checks pass on the target. `deploy/mac/golive-check.sh` (C100, run with `sudo` on the Mac, GUIDE-install B7) runs them on the real installation and puts everything back:
  1. **Crash:** `SIGKILL` to the daemon; launchd restarts it within 2 minutes, and `verify-log` passes.
  2. **Kill switch:** `tidysafe stop` shows it in `status`; `tidysafe resume` removes it.
  3. **Halted:** a `halt.json` (reason `golive_check`) written while the daemon is stopped makes it start `HALTED`, a restart keeps it, and only `tidysafe resume` ends it.
  4. **Unmounted volume:** with the archive's disk unmounted, the health probe journals the archive as missing, and the daemon neither crashes nor halts; mounted again, it is journaled as available. If the disk is in use, the check is skipped and run again.
  5. **pf:** `curl` as `tidysafe` reaches no web site, and the interface answers (§21.3).
  6. **Model server** (App. K, C123): the process on port 11434 runs as `tidysafe-llm`; as that user no archive folder, inbox, review, state, settings, control socket or home folder can be listed, `models/` cannot be written, and neither a web site nor the API answers.
  7. **Tunnel:** sshd offers the tunnel user only public-key authentication, and `sshd -T` applies the forward-only settings of App. H.
  8. `doctor` passes as the daemon user and as the admin user.

  The crash points inside a move (after the intent, after the rename, mid-write) are not provoked on the target: the `faultinject` tests (`mac-test.ps1 -Tags integration,faultinject`) cover them with real files on the Mac.
- `doctor` is green; `mode: live` is set manually.

### 23.8 Model selection (open-weight)

The final model is chosen **after** the pipeline is complete (end of M4), by measurement. Until then, any small instruct model available in Ollama serves for development (`qwen3.5:9b` is a good default because it loads fastest).

**Role of the LLM.** The LLM is the fallback for documents that no rule matches (§10.6 rows 18–27). Volume is low, so within the hard gates below **classification quality takes precedence over latency**: the goal is the most capable model that fits the hardware.

**Shortlist for the Mac mini M4 with 16 GB (non-normative, December 2026)**

- Model server: **Ollama** (`provider: ollama`). Reasons: runs as a background service, native JSON-schema output, reports digests, and simple model management (`ollama pull`). Ollama's MLX engine is used automatically where supported; correctness does not depend on it.
- Memory budget: about 6 GB remain for macOS, the daemon, OCR and iCloud, so models up to roughly 8 GB resident (weights plus a context of 8192) fit. OCR and the LLM never run at the same time (§5.2), and `keep_alive` unloads the model between bursts, so the budget is about peaks, not continuous use. Peak RAM is measured during the eval; a candidate that causes swapping is excluded.
- Candidates (verify exact tags and digests in the Ollama library before pulling; all Apache-2.0):

  | Role | Ollama tag | Size (Q4_K_M) | Notes |
  |---|---|---|---|
  | **Primary** | `gemma4:12b` | ≈ 7.6 GB | Strongest model that fits; close to the memory budget, so peak RAM is checked explicitly |
  | Challenger | `qwen3.5:9b` | ≈ 6.6 GB | More memory headroom; reasoning-capable |
  | Last resort | `qwen3.5:4b` | small | Evaluated only if all four primary/challenger runs fail a gate |

- **Thinking variants.** Both the primary and the challenger are evaluated twice: with `--thinking off` (`disable_thinking: true`) and with `--thinking on`. Thinking tokens count against `num_predict`, so thinking runs use `--max-tokens 4096`; a truncated generation counts as invalid output (§10.2). If a thinking variant wins, the policy sets `disable_thinking: false` and `max_tokens: 4096`, and `timeout` is checked against the measured p95.
- **Excluded:**
  - `gemma4:e4b`: the Ollama build (≈ 9.6 GB, including multimodal components TidySafe does not use) exceeds the memory budget and is weaker than Gemma 4 12B.
  - Larger models (Gemma 4 26B A4B, Gemma 4 31B, Qwen 3.5 27B, Qwen 3.6 35B-A3B): need more than 16 GB.
- Alternative servers for comparison: LM Studio or `mlx_lm.server` via `openai_compat` (MLX weights). Use them only if `tidysafe eval` shows a clear gain.

**Candidates**

- Open-weight instruct models available through a supported server (§10.2) whose license permits private use; licenses are recorded per candidate.
- They must fit the Mac mini's RAM at the configured `num_ctx`, with headroom for OCR.
- Each candidate is pinned by its Ollama digest.

**Evaluation set** (private, outside the repo)

- ≥ 100 real documents, ≥ 15 per category.
- Must include scans, phone photos (HEIC/JPEG), multi-page PDFs, and overlap cases: insurance invoices, bank tax statements, loan interest statements.
- Must include documents that fit **no** category (expected: `unknown` → review).
- Labels per document: category, issuer, date.

**Procedure:** run `tidysafe eval --testset DIR --model <name> --thinking on|off` for every candidate and thinking variant (at least four runs: `gemma4:12b` and `qwen3.5:9b`, each with thinking off and on), with the production prompt and policy, and without `--rules`, so that the LLM alone is measured (`eval` never uses the archive match, C60). Peak resident memory of the model server is recorded per run.

**Hard gates** (a candidate failing any gate is excluded):

1. 0 critical silent errors in the would-be auto-file set (§10.7 thresholds applied).
2. Schema-valid output on ≥ 99% of documents (after the single retry).
3. Correct `unknown` on ≥ 90% of the no-category documents.
4. p95 latency ≤ 60 s per document.
5. No swapping during the run (peak RAM within the budget above).

**Ranking** of the remaining candidates (lexicographic):

1. category accuracy;
2. date accuracy (grounded);
3. issuer grounding rate;
4. lower review rate;
5. lower peak RAM;
6. lower p95 latency.

**Measured 2026-12-14** (C61; counts only, 98 archived documents and 10 made-up ones without category):

| Run | Documents | Valid | Category | No category recognized | p50 / p95 | Would-be auto-filed wrongly |
|---|---|---|---|---|---|---|
| `gemma4:12b`, thinking off | 108 | 108 | 97 | 10 of 10 | 8.1 / 18.9 s | 4 of 77 |
| `qwen3.5:9b`, thinking off | 108 | 108 | 89 | 8 of 10 | 5.5 / 11.8 s | 8 of 62 |
| `gemma4:12b`, thinking off | 29 | 29 | 25 | 4 of 4 | 8.1 / 18.2 s | 2 of 18 |
| `gemma4:12b`, thinking on | 29 (same) | 18 | 17 | 4 of 4 | 101 / 120 s | 1 of 10 |
| `qwen3.5:9b`, thinking on | stopped | 5 without an answer in a row | – | – | – | – |

Both thinking variants fail the gates 2 and 4. None passes gate 1; it matters only for auto-filing, which stays off. Labels come from folders and names of the archive; dates could not be labeled, because invoices are dated by payment.

**Result:** the winner (model and thinking setting) is set in `policy.yaml` (`classification.llm.model`, `disable_thinking`, `max_tokens`). Its digest becomes part of the fingerprint, and the eval reports of all candidates are kept privately with the fingerprint. The evaluation is re-run when Ollama updates the model digest, when categories are added, when the prompt changes, or when a new open-weight model that fits the budget is released.

### 23.9 Manual checklist

What only a person can check, on the user's PC with the Mac running, is in [GUIDE-test.md](GUIDE-test.md) (before 1.0, and again before go-live). "§23.9 item 12" is its item 12.
