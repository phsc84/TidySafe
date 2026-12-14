# TidySafe — Specification

Status: **v0.10, implementation-ready draft** (2026-12-07) · Product name: **TidySafe** · binary, module and service names: `tidysafe`
Audience: implementers (Go). Language of UI, logs and code: English.
Normative terms: **MUST**, **MUST NOT**, **SHOULD**, **MAY** as in RFC 2119.

The specification is split into files by area (see "Documents" below). Together they are self-contained: every file that must exist in the repository at M0 is reproduced in the appendices (A–J). The UI is specified as wireframes in Appendix J.2 (`SPEC-webui.md`); an HTML mockup (`docs/mockups/ui-mockup.html`) is optional.

**Documents.** Section (§) and appendix numbers are global across the files; a reference such as §10.2 or App. I is found via this map.

| File | Sections | Appendices |
|---|---|---|
| `SPEC.md` (this file) | 0–5 overview, decisions, invariants, architecture, repository, package design; 21 security model; 24 milestones; 25 open questions | A `.gitignore`, B privacy guard |
| `SPEC-mac.md` | 6 deployment and privileges; 7 configuration; 17 control socket and CLI; 22 operations and iCloud ingest | C policy, D rules, F launchd, G pf, H sshd, J.1 install checklist |
| `SPEC-pipeline.md` | 8 pipeline; 9 extraction; 10 classification and LLM; 11 naming; 12 executor; 13 modes; 14 review and rules; 15 journal; 16 index | E system prompt |
| `SPEC-webui.md` | 18 web UI (incl. 18.7 alignment with DeskSafe); 19 since and attention | J.2 wireframes |
| `SPEC-pc.md` | 20 PC side: tunnel, app window, notifier, installer | I PC files |
| `SPEC-testing.md` | 23 testing, evaluation, model selection | — |


---

## 0. Changes from v0.9

v0.10 makes the system **learn from the user's approvals**: documents are matched against confirmed documents already in the archive before the LLM is asked.

| # | Change | Section |
|---|---|---|
| C1 | **Classification order:** explicit rules → archive match → LLM. | D26, §10.0, §10.6 |
| C2 | **Archive match:** sender keys (QR-bill IBAN, single foreign IBAN, issuer text); the latest confirmed document from the same sender provides category and issuer label. A sender with several categories in the archive is not matched (LLM, with a category hint). IBANs are stored only as keyed hashes. | §10.8, §16.2 |
| C3 | **Signal terms** per category guard against a sender's first document of a new kind (e.g. a bank's first tax statement). | §7.5, §10.8 |
| C4 | **Corrections teach the system:** approving or correcting in review makes the document the sender's latest reference. New UI action *Correct* on archived files (undo + review in one step). | §14.1, §18.2, §18.5 |
| C5 | Rule drafts are optional and only suggested for ambiguous senders. `index-archive` turns the existing archive into references (`method: imported`). | §14.2, §10.8, §17.2 |
| C6 | Dry-run memo includes `refs_version`, so documents are re-evaluated after the archive has learned. | §8.3, §10.8 |
| C7 | **Folder and file name can be corrected in review**; on request the change is learned as a folder and name scheme for the sender and reused by the archive match. | §11.1, §14.1, §18.5 |
| C8 | **Archive reconciliation:** the user organizes the archive from the PC via SMB; TidySafe detects moves, renames, additions and deletions, shows them on `/since` and learns from moves and renames. Read-only for the archive. | §12.7, §22.5, §6.2 |
| C9 | **Development from the PC, no checkout on the Mac:** the PC cross-compiles the binary and the test binaries; `scripts/mac-test.ps1` copies them to the Mac over SSH (admin user) and runs them there. `scripts/check.ps1` is the PC quality gate; `make` stays for an optional Mac checkout. | D28, §23.1, §23.6, §20.2 |
| C10 | **App window with its own browser profile** (`%USERPROFILE%\tidysafe\Chrome` or `…\Edge`), as in DeskSafe: a running browser would otherwise take the window over and ignore its size. The UI password is saved in that profile; `install-pc.ps1 -Uninstall` deletes it. | D24, §20.3, §20.4, §20.7.2, §20.7.5, App. I |
| C11 | **Configuration constraints made explicit** (found while implementing `config`, M0.3): category labels pass the sanitizer unchanged (they go into file names); "canonical" paths are cleaned and NFC; the kill-switch file lies outside all roots; OCR languages are tesseract codes; `temperature`, `date_window` ≥ 0; `min_confidence` 0–1; `auto_file.categories` exist; `ui.timezone` ≠ `Local`; `llm.model` required while the LLM is enabled. The sanitizer trims a `-` left by truncation (idempotent). Example configs are embedded by `configs/configs.go`. | §7.1, §11, §4.2 |
| C12 | **Secrets details** (M0.4): UI password ≥ 12 characters, ≤ 72 bytes, no control characters; asked twice on a terminal; `secrets set` takes `--policy PATH`; `sender.key` gets the same file checks as `secrets.yaml` and is never replaced. | §6.5, §17.2 |
| C13 | **Filesystem primitives** (M0.5): `x/sys` bindings verified (§12.2); S4 compares the trimmed marker case-insensitively and refuses a symlinked marker; S5 also checks that the existing file stays intact and a free name works. | §12.2, §6.7 |
| C14 | **Index projection details** (M0.6): successor-only `Apply`, constant `applied_at`, re-detected archived files, freed locations, `llm_auto`, `refs_version` triggers, memo key from `meta`, review actions, `stats_daily` keys. | §16.3 |
| C15 | **Control socket details** (M0.8): peer check before parsing, strict args, `not_implemented`, socket mode 0660, stale-socket handling, deadlines. | §17.1 |
| C16 | **Daemon skeleton details** (M0.9): reload of paths/control/secrets needs a restart; resume after index or chain problems re-checks the index first, after a journal failure only a restart helps; health component `llm` (LLM-agnostic, D22) with short detail codes; kill switch fails closed. | §7.4, §12.6, §15.5, §19.3 |
| C17 | **Startup checks and doctor** (M0.10): S3 also refuses a volume that ignores ownership; doctor runs as the daemon user, read-only except the S5 probe; S12 basic until M1; S14/S15 skipped until M4/M2 (§25 question 3); the daemon lists every failed check when it refuses to start. | §6.7, App. J.1, §25 |
| C18 | **CLI skeleton** (M0.11): `--policy PATH` for every command that needs the policy; later commands parse and exit 2; daemon errors mapped to exit codes. | §17.2, §17.3 |
| C19 | **IBAN prefix** (M1.3): a fixed-length country candidate that runs into following characters is also tried with its prefix of the exact length. | §9.5 |
| C20 | **Extraction details** (M1.4): OCR threshold and "longer text wins", HEIC via a sips copy, rlimit values, failure cases. | §9.2 |
| C21 | **Rule details** (M1.5): `enabled`/`priority` required, empty nodes invalid, value normalization, date format variants, window applied by the caller; `tidysafe rules check`; S12 uses the full validation. | §7.2, §10.1, §6.7 |
| C22 | **Date keywords as whole words** (M1.6): no letter directly before or after a keyword; distance in runes. | §10.4 |
| C23 | **Decision details** (M1.7): proposal and `fields` on review rows, `file` in dry run, supervised after rows 10–12, row 18 until M2/M3. | §10.6 |
| C24 | **Naming details** (M1.8): name templates without path characters, the base limit includes the suffix, issuer shortened to fit, segments re-checked after rendering, review name without a usable stem. | §7.1, §11 |
| C25 | **Executor details** (M1.9): no journal record for refused preconditions, no folders in dry run, dry runs not rate-limited, candidate names up to `_99`, verification failure halts instead of moving on, inode range. | §12.3 |
| C26 | **Run loop details** (M1.10): run events only for runs that do something, silent memo/blocked rows, once-only skip and defer events, review items in dry run, IBAN sender keys at extraction, rules reload, M1 interim for moves and error escalation. | §8.1, §8.3, §12.6 |
| C27 | **Test fixtures without fpdf** (M1.11): `docgen` writes its own small PDFs (WinAnsi Helvetica plus a ToUnicode map, so bidi, zero-width and other non-Latin characters reach the text layer, which fpdf cannot do without a bundled font) and a baseline TIFF; `go-pdf/fpdf` is removed from the allowed modules. Scans and HEIC use the real tools through an injected runner, so `os/exec` stays in `extract`. | §4.5, §23.2 |
| C28 | **Invisible marks removed by N()** (after M1.11): the bidi marks U+200E, U+200F, U+061C and the word joiner U+2060 are removed like the zero-width characters; the adversarial corpus showed they survived normalization. | §9.4 |
| C29 | **Moves details** (M2.1): executor preconditions are checked before a file is decided (deferred without a decision while it waits); archive-move failures go to review with the proposal; an identical file under a candidate name is the duplicate flow. | §8.3, §12.3 |
| C30 | **Error escalation details** (M2.2): direct hash for the step to review, blocked result with the step's intent, blocked by inbox name across restarts, `vanished` makes the file `gone`. | §8.3, §12.6, §16.3 |
| C31 | **Review action details** (M2.3): move before journaling, identity and hash check before user moves, refusals (dry run, halted, kill switch, identical target), approve keeps the proposal's `issuer_text`, `undo` by any event seq, `doc_date` and `refs_version` on resolve. | §14.1, §16.3 |
| C32 | **Archive match details** (M2.4): only without rule match or conflict; ambiguous senders not journaled before M3; signal conflicts change no file row; undated references sort last; patterns checked by rendering. | §10.8 |
| C33 | **Existing archive details** (M2.5): `index-archive` works in slices (`after`/`next`), `--rekey` recomputes sender keys, imports run in every mode but not while halted or under the kill switch; what counts as a template-conforming file; `archive_added` with `type`, `trigger` and `copy_of` (Loc), not notable when asked for; `classification` with `method: imported`. **Fix:** a duplicate no longer takes the index row of the archived or reviewed file with the same content. | §10.8, §15.5, §16.3, §17.1, §19.2 |
| C34 | **Reconciliation details** (M2.6): identity is inode and size, journaled with `archive_added`/`archive_moved` (the device number can change between mounts); deletions wait while the archive is changing or partly unreadable; only the changed part of a move is learned, and a category folder of any year is that category's folder; import by a sender's learned scheme; `many_files_missing`; `archive_sync_done` only after changes. | §12.7, §10.8, §15.5, §16.3, §17.1 |
| C35 | **Small archives:** `max_missing_ratio` applies only when at least 5 archived files are missing; fewer are recorded as deletions. Confirmed by the user (2026-12-12). | §12.7, §7.1 |
| C36 | **UI server details** (M2.7): pages read a published snapshot and the read-only index, never the worker; the port is opened first; password changes take effect at once; one password check at a time; `ui.bind` needs a restart; the dashboard shows the start check instead of a scheduled `verify-log`. | §18.3, §18.5, §7.4 |
| C37 | **Fix: learned schemes last** (M2.8): a document filed by archive match keeps the sender's folder and name scheme, and filing from review uses and keeps it. Before, only the first document after the correction got it, and an approval used the category's defaults. | §10.8, §15.5, §16.3 |
| C38 | **Review page details** (M2.8): status chips, virtual items in dry run only, an unchanged form is an approval, refused actions keep the user's input, `versions[]` carries the IDs, preview commands and cache, downloads checked by hash. | §18.2, §18.5, §9.2 |
| C39 | **History, file, rules and config details** (M2.9): route and effect of *Confirm* (`POST /files/{file_id}/confirm`: category, issuer, date, optional scheme; the file is extracted and journaled as `classification` `imported` with the user as actor, nothing moves); the `version` of a file is its last `seq`; filters of the history; what the rules and config pages show. | §18.2, §18.5, §12.7, §15.5 |
| C40 | **Ingest details** (M2.10): the agent works with its own policy and only compares it with the daemon's; *known* means the file is still there with this content; a result that did not arrive is reconciled after the next hello; one agent per upload folder; failed attempts back off; the daemon answers the agent between two files of a scan and raises `ingest_stale`. **Fix:** inbox names are handled in NFC; a decomposed umlaut (as some macOS programs write it) made a file fail until it was blocked. | §22.4.3, §17.1, §8.1, §8.2, §15.5, §19.3 |
| C41 | **Archive folders** (M2.11a): `paths.archive_folders` limits the archive to named folders directly below `archive_root`, so the archive can stay where it is, next to folders TidySafe must not touch. Empty (default): all of `archive_root`. The daemon user gets no access to the other folders. Confirmed by the user (2026-12-13). | §7.1, §6.7, §11.1, §12.3, §12.7, §22.5 |
| C42 | **Folders by own account or client** (M2.11b): for a category with `separate_by`, TidySafe learns folder and name scheme per own account (IBAN) or per client number at the bank instead of per sender; a document of an unknown account or client goes to review and needs a folder from the user. New policy key `clients`. Confirmed by the user (2026-12-13). | §10.8, §10.6, §7.1, §15.5, §16.2 |
| C43 | **Names by month or year** (M2.11c): a learned name scheme also recognizes `YYYY-MM` and `YYYY`, as in `2026-11_Kontoauszug` or `2026_Steuerausweis`. Before, such a name was learned with the month of the first document. | §11.1 |
| C44 | **Learning from the existing archive** (M2.11d): archived files teach without the user's help if their content confirms what folder and name say: through the rules (bank documents) and through names of the form sender, payment date, payment method (invoices). Senders are recognized by features that point to one of them in the archive (company number, web address, name). Invoices named by payment: the method is proposed if the sender's latest three agree, the payment date is never guessed. Folders for old documents teach nothing. PDFs protected only against changes are read. Confirmed by the user (2026-12-13). | §10.8, §10.6, §11, §12.7, §7.1, §9.2, §15.5, §16.2 |
| C45 | **Review shows the result** (M2.11e, requested by the user 2026-12-13): the queue and the review item show folder and file name, with a marker for each open value; in dry run the form can be filled in to see what TidySafe would do, without storing anything. | §18.2, §18.5 |
| C46 | **Full path** (M2.11f, requested by the user 2026-12-13): file page and review item show the full path of a document, or the one TidySafe would give it, as the user sees the archive (`ui.archive_shown_as`, e.g. a network drive). **Fix:** in the preview, the second page covered the first one below its header. | §18.5, §7.1 |
| C47 | **Installation on the Mac** (M2.11g): `deploy/mac/install.sh` installs and updates, `uninstall.sh` removes, `scripts/mac-kit.ps1` builds and copies; everything is read from `policy.yaml`. `docs/INSTALL-MAC.md` documents every step on the Mac. The installer signs the program with a local certificate of the user, so that the permission for an external disk stays after an update. Requested by the user (2026-12-13). | App. J.1, §4.2, §22.5 |
| C48 | **Suffix** (M2.11h, requested by the user 2026-12-13): in review, a free suffix can be added to the name of a document, e.g. `…_bezahlt-CHF-99.00`. It is never learned. An invoice whose name is already taken is not filed as `_2` but goes to review (`name_taken`). | §11.1, §10.6, §10.8, §14.1, §18.5 |
| C49 | **Editing settings** (M2.11h, requested by the user 2026-12-13): the *Rules* and *Config* pages show the full path of their file and a ready command to edit it with vim over SSH (`ui.ssh_host`). The pages stay read-only: the daemon's user cannot write the policy (I6). The installer keeps the settings in force. | §18.5, §7.1, §7.4 |
| C50 | **Audit trail per document** (M2.11i, requested by the user 2026-12-13): the file page says in plain words who decided category, sender, date, folder and file name (the user, a rule, the archive, the settings, the document itself), why, and what happened to the document. The raw events stay below as *Technical log*. `classification` names what pointed to the sender (`features`) and the document a scheme came from (`scheme_ref`). **Fix:** in `dry_run`, a document whose decision stays the same after the archive has learned is not journaled again. | §18.5, §8.3, §15.5 |
| C51 | **Approval before filing** (M2.11j, requested by the user 2026-12-13): the mode `supervised` can be used on the Mac. The installer gives the daemon write access to the archive folders only for `supervised` and `live`, and takes it back for `dry_run`. Without write access the daemon refuses these modes (S4 and reload). | §13, §22.5, §6.7, §7.4 |
| C52 | **UX review of the web UI** (M2.11k, requested by the user 2026-12-14): in `dry_run`, menu and dashboard count the documents that would need the user and show what would be filed; *Since* is not in the menu before its page exists (M4); review item with the form first, missing values marked, seldom used fields folded away, *Previous*/*Next*, and the next document after a decision; *History* shows by default what matters to the user and finds documents by name or folder; technical details come last. `app.js` may have 8 KB. | §18.1, §18.5, App. J.2 |
| C53 | **Automatic check in dry run** (M2.12, from feedback of the user 2026-12-14): the review item checks the entered values on the server by itself as soon as nothing is missing; the button *Show result* is there only without script. **M2 accepted:** changes from Windows over SMB and real iCloud placeholders verified on the target Mac. | §18.5, §22.4, §22.5 |
| C54 | **Language model in the pipeline** (M3.1): what the archive knows about a sender goes into the proposal, not only into the question; a sender the archive knows under another spelling gets its label there; only the issuer decides about `llm_ungrounded_field`, an ungrounded date is dropped, an ungrounded amount only closes the auto-file gate; documents wait for the model server without filling the journal; while the model is thinking, page images and the ingest agent are served, and a command of the user comes after the current document. | §10.2, §10.5, §10.6, §5.2, §8.1, §15.5 |
| C55 | **Rules from the review** (M3.2): TidySafe proposes the conditions, the user ticks them and adds up to three phrases; a page shows the effect on the document and on the archive before the rule is created. Works in `dry_run`, too, because it moves nothing. IBANs stay on the Mac (the form sends keys) and out of the journal. The test set (§14.3 step 2) comes with `eval` (M4). **Fix:** `Referrer-Policy: same-origin`; with `no-referrer` every form sent by a browser was refused (`Origin: null`). | §14.2–§14.4, §18.2, §18.3, §18.5 |
| C56 | **The model's confidence is not shown** (M3.3): measured on 84 documents of the user, `gemma4:12b` was right about the category in 71, and claimed at least 0.90 in every case, wrong ones included (median 1.00 for both). It is journaled, but not shown as certainty, and it cannot open the auto-file gate in a meaningful way: `auto_file` stays off until §23.8 finds a better signal. | §10.7, §18.5, §23.8 |
| C57 | **Since, attention, summary** (M4.1, M4.2): `/since`, the seen cursor, `/anchor`, `/api/summary`, web app manifest with an icon. Attention counts are live and not journaled; `counts` has `filed_archive`. | §19, §18.2, §20.7.3 |
| C58 | **Tax year** (M4.4, from the user's archive): categories with `tax_year: true` file by the year a document is about. Answers question 1 of §25; the user's tax folder got the categories salary certificate, pension fund, purchase of pension benefits, health costs and other tax documents. | §7.1, §7.5, §11 |
| C59 | **PC setup in one script** (M4.3): `scripts\setup-pc.ps1`; the Mac installer creates the tunnel user and the API token. App. I no longer repeats the scripts. | §20.2, §20.3, App. I |
| C60 | **`eval`** (M4.5) works on labels with absolute paths, without index and archive match; flags `--rules FILE` and `--list` instead of `--no-rules` and `--no-archive`. | §17.2, §23.7 |
| C61 | **Model selected** (M4.5): `gemma4:12b` without thinking. 108 documents of the user (counts only): category right in 97, all 10 documents without category recognized, p95 19 s; `qwen3.5:9b` 89, 8 of 10, 12 s. With thinking, 10 of 29 (Gemma) and 5 in a row (Qwen, then stopped) had no answer within 120 s. No candidate passes gate 1 of §23.8 (wrong answers with full confidence), so `auto_file` stays off. A document that runs into the time limit three times goes to review (`llm_invalid_output`). | §23.8, §10.2, §10.7 |

Earlier versions: v0.9 — aligned with DeskSafe (127.0.0.1 only, browser rule, look and shell, request guard, GPL-3.0, Go 1.27), spec split by area. v0.8 — name TidySafe, Chrome app window and web app manifest, PC notifier with `/api/summary` and API token, PC installer, auto-refresh, model shortlist (Gemma 4 12B, Qwen 3.5 9B). v0.7 — LLM-agnostic provider interface (`ollama`, `openai_compat`), model digest pin, starting setup for the Mac mini M4, `llm-check`, public GitHub repo. v0.6 — credit card statements are invoices, iCloud ingest agent, provisional categories, `local.tidysafe.*` labels. v0.5 — no GitHub, local `make` checks, categories with precedence, model-selection procedure, fixed IP `10.10.10.10`. v0.4 — no e-mail, "Since your last visit", SSH tunnel with a passphrase key in the Windows agent, PC journal anchors, loopback-only egress, everything in appendices.


---

## 1. Purpose, scope and decisions

### 1.1 Goals

- **G1** Scan an inbox folder for personal documents (invoices, bank account and credit statements, insurance and tax documents; extensible), classify them, rename them by a fixed scheme and move them into the correct archive folder.
- **G2** Every action is traceable: what happened, when, why (rule, model or user), with which result, and under which configuration fingerprint (§8.5).
- **G3** Fully local operation: no cloud LLM, no subscription, and no outbound network traffic from the daemon. Inference runs on a local model server (Ollama by default, §10.2).
- **G4** Deliberately minimal capability. The system is a deterministic pipeline in which a local LLM may only *propose a classification*.
- **G5** The source code is published in a **public GitHub repository** and stays free of private data (§4).
- **G6** Everything the agent did or needs from the user is shown in one place the next time the user opens the PC (§19).

### 1.2 Non-goals (v1)

The following are out of scope for v1:

- backups (§22.3), deleting files, editing document content;
- e-mail or push notifications sent by the daemon, reading mail, internet access;
- self-modification, or learning without explicit approval;
- recursive inbox scanning, near-duplicate detection;
- multi-user operation, Keychain secrets;
- resuming from a halted state via the web UI;
- a native PC application (the PC uses the web UI in a browser app window, plus PowerShell scripts, §20.7).

### 1.3 Terms

| Term | Meaning |
|---|---|
| Root | One of `inbox`, `review`, `duplicates`, `archive_root`, `state_dir`, `rules_repo` |
| `file_id` | Lowercase hex SHA-256 of the file content (64 chars) |
| Facts | Data extracted from a file (§9) |
| Proposal | Category, issuer, date and account suggested by a rule, the archive match, the LLM or the user |
| Reference | A confirmed archived document that the archive match uses for its sender (§10.8) |
| Sender key | A value identifying the sender of a document: QR-bill IBAN, single foreign IBAN or issuer text (§10.8) |
| Decision | `file`, `review`, `duplicate`, `defer` or `skip`, each with a reason code (§10.6) |
| Fingerprint | Hash identifying the policy, rules, model, prompt and binary version (§8.5) |
| Halted | Persistent state in which the daemon performs no moves (§12.6) |
| Seen cursor | `seq` up to which the user has acknowledged the journal (§19) |
| Attention item | A current condition or open task that needs the user (§19.3) |
| Anchor | A pair `(seq, hash)` of the journal recorded outside the Mac (§20.5) |

### 1.4 Decisions

| ID | Decision | Rationale |
|---|---|---|
| D1 | Document languages are German and English (`deu+eng`). French can be added via config. | Expected corpus |
| D2 | The UI binds to **`127.0.0.1` only** (never `localhost`, `::1` or `0.0.0.0`). Remote access happens **only** through an SSH tunnel. LAN binding is not supported in v1. | Smallest exposure, no TLS certificates; an IP literal avoids IPv6-first resolution and a second Host form |
| D3 | Secrets use a file backend (`secrets.yaml`, 0600, owner `tidysafe`) and contain only bcrypt hashes (UI password, API token). | A headless LaunchDaemon has no unlocked login keychain |
| D4 | The archive volume MUST be APFS, verified by a no-replace rename probe at startup. | `RENAME_EXCL`, case-insensitive collisions |
| D5 | HEIC is supported. A copy is converted with `/usr/bin/sips` for OCR; the original is archived. | Phone uploads |
| D6 | Swiss QR-bill decoding ships in M4, disabled by default. | Deterministic issuer and IBAN |
| D7 | Deployment and test target is macOS arm64 only. Tests run on the Mac (or another Apple-silicon Mac), as test binaries built on the PC (D28). | Single target machine |
| D8 | Minimal dependencies (§4.5). | Smaller supply-chain surface |
| D9 | The LLM is the **best-suited open-weight model** for the hardware, served by any supported local model server (§10.2). It is selected at the end of M3/M4 using the procedure in §23.8; until then, any small instruct model serves for development. | Measured, not guessed; open source as required |
| D22 | The system is **LLM-agnostic**: model and model server are policy settings behind a provider interface. Default server: Ollama. | Confirmed by the user; allows switching models and servers without code changes |
| D10 | Rule history lives in a local git repo **without a remote**, enforced by the daemon. | Rules contain private data |
| D11 | The daemon sends no e-mail or push notifications. Reporting is pull-based: `/since` (§19) and, on the PC, a notifier that polls `/api/summary` through the tunnel and shows Windows toasts (§20.7). | No egress from the daemon, no data leaves home |
| D12 | The PC authenticates with an ed25519 key that has a **passphrase**, held by the **Windows OpenSSH Authentication Agent**. The key is added once and persists across reboots. | No prompt at PC start; a stolen key file alone is useless |
| D13 | The PC is unmanaged; the startup script runs from the user's Startup folder. | Confirmed by the user |
| D14 | Initial categories: `rechnung` (invoices), `kontoauszug` (bank account statements), `versicherung` (insurance documents), `steuern` (tax statements and all tax-relevant documents), `kreditauszug` (bank credit statements). Further categories are added by editing `policy.yaml` (§7.5). | Confirmed by the user |
| D15 | Documents are uploaded **manually** by the user to an **iCloud Drive folder** (`tidysafe-upload`) from the PC or any Apple device. iCloud syncs it to the Mac, where the ingest agent moves new files into the inbox (§22.4). No scanner integration, no SMB. | Confirmed by the user |
| D16 | The Mac mini has the fixed IP address `10.10.10.10`. The PC connects by IP and pins the Mac's SSH host key. | Confirmed by the user |
| D17 | The source repo is **public on GitHub**. Private data (policy, rules, rules repo, journals, documents, keys, evaluation sets, anchors) never goes there (I14). Quality checks run locally via `make` (§23.6); a CI service is optional. | Confirmed by the user |
| D18 | Credit card statements are filed as invoices (`rechnung`). | Confirmed by the user |
| D20 | The Mac mini runs permanently with the admin user logged in. | Confirmed by the user; required for iCloud sync and the ingest agent |
| D23 | The product name is **TidySafe** (`tidysafe`). | Confirmed by the user |
| D24 | On the PC, the UI opens in an app window of **Chrome if installed, else Edge, else the default browser** (1000 × 720), the same rule as DeskSafe. Chrome and Edge run the window with **their own profile** in `%USERPROFILE%\tidysafe\` (§20.4). No browser setting. | Confirmed by the user; one rule for both tools. The own profile is required: a running browser takes an `--app` window over and ignores its size (tested with Chrome and Edge 158, 2026-12-07) |
| D25 | TidySafe is **aligned with DeskSafe**: same look and shell, request guard and headers, browser rule with own profile, `127.0.0.1`, license (GPL-3.0), Go version and repo conventions. Lifecycle, authentication and the no-JS requirement stay different (§18.7). Code is copied with an origin note, not shared as a module. | Confirmed by the user |
| D26 | **Classification order:** explicit rules, then the archive match (latest confirmed document of the same sender), then the LLM. The system learns from approvals and corrections; rules are only needed where one sender sends several kinds of documents. | Confirmed by the user |
| D27 | The user organizes the archive **from the PC via SMB**. TidySafe reconciles the archive with its index and treats moves and renames as corrections it learns from. | Confirmed by the user |
| D21 | Advanced Data Protection is **enabled** for the Apple account (before go-live). | Confirmed by the user; end-to-end encryption of uploaded documents in iCloud |
| D28 | **Development happens on the Windows PC; the Mac has no source checkout.** The PC cross-compiles (`CGO_ENABLED=0`, darwin/arm64) the release binary and the test binaries (`go test -c`), copies them to the Mac with `scp` as the admin user and runs them there over `ssh` (`scripts/mac-test.ps1`, §23.6). The installed binary also comes from the PC build. | Confirmed by the user; no Go toolchain or source on the Mac, one place to build |
| D19 | The inbox is **not** the iCloud folder itself. A separate ingest agent bridges iCloud and the inbox. | iCloud Drive lives in the admin user's home on the internal disk (cross-volume, no atomic rename), is not readable by `tidysafe`, syncs only in a logged-in session, and may hold not-yet-downloaded placeholder files |


---

## 2. Safety invariants

Each invariant MUST be covered by automated tests (§23.4).

| ID | Invariant |
|---|---|
| I1 | **Closed action set.** The daemon may only: (a) move inbox → archive subtree / review / duplicates; (b) move review → archive subtree, on a user resolution only; (c) move archive → review, on a user `undo` only; (d) mkdir below `archive_root`; (e) write inside `state_dir`; (f) append an approved rule to `rules_repo/rules.yaml` and commit it. No model- or document-derived string is ever executed. |
| I2 | **No delete, no overwrite, no content modification** of user documents. Moves use a no-replace rename, and extraction works on copies in `state_dir/tmp`. |
| I3 | **Path confinement.** Every source and destination resolves inside its root. Symlinks, hard links (`st_nlink > 1`), subdirectories and non-regular files in the inbox are skipped, never followed. The archive volume identity is checked before every move. |
| I4 | **The LLM has no tools and no side effects.** Its output is strictly decoded, validated and grounded data (§10.5). |
| I5 | **Document content is untrusted input.** It never reaches code that executes commands, builds paths (except via the sanitizer, §11) or alters configuration. Untrusted-input parsers run as limited child processes. |
| I6 | **Policy is not writable by the daemon user.** This is enforced by ownership and verified at startup and on every scan. |
| I7 | **Log before act, fail closed.** An `action_intent` is fsynced before every move. If the journal or the index fails, the daemon halts. |
| I8 | **Dry-run by default.** A missing or unknown `runtime.mode` means `dry_run`. |
| I9 | **Rate limit and circuit breaker.** N consecutive errors → halted. The halted state persists across restarts. |
| I10 | **Kill switch.** While the kill-switch file exists, no move happens. The daemon cannot create or remove it. |
| I11 | **No outbound network.** The daemon's only network peer is the configured LLM endpoint on loopback. The UI listens on loopback only. |
| I12 | **Single writer.** One process holds the journal lock and performs moves. CLI mutations go through the control socket. |
| I13 | **Attributed user actions.** Every user mutation is authenticated and logged with `actor: user` and an `actor_id`. |
| I14 | **No private data in the source repo.** Policy, rules, state, secrets, journals, documents, evaluation sets, SSH keys and anchors are never tracked. This is enforced by `.gitignore` and the pre-commit privacy guard. The daemon refuses to commit rules into a repo that has a remote. |
| I15 | **Remote access is tunnel-only.** The tunnel user can forward exclusively to `127.0.0.1:<ui port>` and cannot get a shell, a TTY, agent forwarding or other ports. Password authentication is disabled for it. |
| I16 | **Closed ingest action set.** The ingest agent may only: (a) copy a completed file from the upload folder into the inbox (temp file, then no-replace rename); (b) rename the original within the upload folder into `_ingested/YYYY-MM/`; (c) remove its **own** temp files (`inbox/.tidysafe-ingest-*.part`). It never deletes or modifies user files and never parses document content. It acts only after the daemon has journaled its `ingest_intent`, and it stops while the daemon is halted or the kill switch is present. |


---

## 3. Architecture overview

```
 PC: iCloud for Windows ── iCloud Drive/tidysafe-upload ──(Apple sync)──► Mac: ~admin/…/CloudDocs/tidysafe-upload
                                                                        │ tidysafe ingest (LaunchAgent, admin session)
                                                                        ▼ copy → /Volumes/Data/tidysafe/inbox ; original → _ingested/
 PC (Windows, unmanaged)                 Mac mini (macOS)
 ┌───────────────────────────────┐        ┌──────────── tidysafe daemon (user tidysafe) ────────────┐
 │ TidySafe shortcut / Startup   │        │ scan → extract → classify (rules | LLM, loopback)       │
 │  └ tidysafe-start.ps1         │  SSH   │      → decide → executor (only mover)                   │
 │     ├ ssh -N tidysafe ────────┼───────►│ sshd (tidysafe-tunnel) → 127.0.0.1:8484                 │
 │     ├ GET /anchor → anchors   │        │   ui: /since, /review, /history, …   api: /api/summary  │
 │     └ Chrome app window       │        │ journal (JSONL, hash chain) → index (SQLite)            │
 │ Task "TidySafe notify"        │        │ control socket ◄── tidysafe CLI (admin user)            │
 │  └ tidysafe-notify.ps1 → toast│        └─────────────────────────────────────────────────────────┘
 └───────────────────────────────┘         /usr/local/etc/tidysafe/policy.yaml   /Users/tidysafe/rules (local git)
```


---

## 4. Source repository

The source repository is **public on GitHub**. Everything pushed is public, including history, so private data must never be committed, not even temporarily (§4.3).

### 4.1 Source vs. private data

| Source repo (tracked) | Private (MUST NOT be tracked) |
|---|---|
| Go source, tests, synthetic fixture generators | `policy.yaml`, `rules.yaml`, the rules repo |
| `configs/*.example.yaml` with fictitious values (App. C, D) | `state/` (index, journal, caches, `halt.json`, secrets) |
| `docs/SPEC.md`, the mockup with sample data | Real documents, previews, text caches |
| Deploy templates with placeholders (App. F–I) | Evaluation sets, screenshots of real data |
| System prompt (App. E) | SSH private keys, `anchors.log` on the PC |

Security MUST NOT depend on the secrecy of the code, prompt or heuristics. The rules repo (`/Users/tidysafe/rules`) is a separate git repository and never part of the source repo.

### 4.2 Repository layout

```
tidysafe/
├── cmd/tidysafe/main.go
├── internal/
│   ├── cli/          config/       fsx/ (+ fsx/mutate/)   scan/      extract/
│   ├── rules/        dates/        llm/ (+ prompt/system.txt)         grounding/
│   ├── decide/       naming/       executor/              journal/   index/
│   ├── review/       rulesrepo/    control/               ui/ (+ static/app.css, secure.go)  attention/
│   ├── secrets/      pipeline/     eval/                  clock/     archtest/
│   ├── ingest/       (iCloud upload → inbox agent)
│   └── testutil/     (docgen, fakellm, fs fixtures)
├── configs/policy.example.yaml     # App. C
├── configs/rules.example.yaml      # App. D
├── configs/configs.go              # embeds both examples (tests run without the source tree, D28)
├── deploy/launchd/tidysafe.plist        # App. F
├── deploy/launchd/tidysafe-ingest.plist # App. F
├── deploy/pf/tidysafe.anchor            # App. G
├── deploy/ssh/tidysafe-sshd.conf        # App. H
├── deploy/pc/tidysafe-start.ps1    # App. I
├── deploy/pc/tidysafe-notify.ps1   # App. I
├── deploy/pc/install-pc.ps1        # App. I
├── deploy/pc/ssh_config.example    # App. I
├── deploy/mac/install.sh           # installs and updates on the Mac (docs/INSTALL-MAC.md)
├── deploy/mac/uninstall.sh         # removes it
├── docs/INSTALL-MAC.md             # every step on the Mac
├── docs/SPEC.md                    # overview + document map
├── docs/SPEC-{mac,pipeline,webui,pc,testing}.md
├── docs/mockups/ui-mockup.html    # optional
├── scripts/check-private.sh        # App. B
├── scripts/privacy-allowlist.txt   # App. B
├── scripts/check.ps1               # §23.6, PC quality gate (D28)
├── scripts/mac-test.ps1            # §23.6, build on the PC, test on the Mac (D28)
├── scripts/mac-kit.ps1             # builds the program and copies it with the installer to the Mac
├── scripts/setup-ssh.ps1           # §23.6, one-time admin SSH setup on the PC (D28)
├── scripts/mac/run-tests.sh        # §23.6, runs on the Mac, staged by mac-test.ps1
├── .gitignore                      # App. A
├── LICENSE                         # GPL-3.0 (as DeskSafe)
├── go.mod                          # module github.com/phsc84/tidysafe
├── Makefile                        # §23.6
└── README.md
```

**Package responsibilities**

| Package | Responsibility |
|---|---|
| `config` | strict load, validation, fingerprint |
| `fsx` | read-only filesystem helpers, volume checks |
| `fsx/mutate` | no-replace rename, mkdir, fsync dir |
| `scan` | inbox listing, stability tracking |
| `extract` | tool runner, PDF/OCR/HEIC, normalization, IBAN, QR |
| `rules` | rule AST, evaluation, rule dates |
| `dates` | generic date candidates |
| `llm` | provider interface, backends (`ollama`, `openai_compat`), classifier, schema, prompt |
| `grounding` | grounding checks, stopwords |
| `decide` | decision table |
| `naming` | sanitizer, templates, collisions |
| `executor` | moves, recovery, rate limit |
| `journal` | JSONL, JCS, chain, verify, torn tail |
| `index` | SQLite schema, migrations, projection, rebuild |
| `review` | review items, rule drafts, impact analysis |
| `rulesrepo` | append and commit, remote check |
| `control` | Unix socket |
| `ui` | handlers, templates, assets, auth, CSRF |
| `attention` | since view, attention conditions |
| `secrets` | file backend |
| `ingest` | iCloud upload folder → inbox agent (§22.4) |
| `pipeline` | run loop, halted state, kill switch |
| `eval` | evaluation runner |
| `archtest` | dependency-rule tests |

**Minimal `README.md`:** a one-paragraph description, links to `docs/SPEC.md`, the license (GPL-3.0), build and check commands (`make build`, `make check`), and a privacy notice: the repo contains code only, private files are ignored and checked, and the rules repo stays local. `LICENSE` is GPL-3.0, like DeskSafe and RestoreSafe; a `SECURITY.md` is added before the first push.

### 4.3 Privacy guard (I14)

1. `.gitignore` (App. A).
2. `scripts/check-private.sh` (App. B) runs from a pre-commit hook (`scripts/check.ps1 -InstallHook` or `make hooks` installs `.git/hooks/pre-commit` → the script) and as part of `check.ps1` and `make check`. It fails on:
   - forbidden files;
   - IBAN-like tokens not listed in `scripts/privacy-allowlist.txt`;
   - e-mail addresses outside `example.{org,com,net}`, `users.noreply.github.com` and the allowlist;
   - OpenSSH private-key headers.
3. Runtime checks:
   - `rulesrepo` runs `git -C <rules_repo> remote` before every commit. Non-empty output → refuse, raise attention item `rules_repo_has_remote`.
   - Startup check S10 (§6.7).

**Fixtures** are generated at test time with fictitious issuers and allowlisted IBANs (bank code `99999`) in `t.TempDir()`.

### 4.4 Build

```
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath \
  -ldflags "-s -w -X main.version=$(git describe --tags --always --dirty)" -o bin/tidysafe ./cmd/tidysafe
```

Go ≥ 1.27, pinned in `go.mod` (`go 1.27`), the same version as DeskSafe. `tidysafe version` prints the version, commit and Go version.

### 4.5 Allowed dependencies

| Module | Use | License |
|---|---|---|
| `golang.org/x/sys` | rename flags, flock, peer creds, rlimits | BSD-3 |
| `golang.org/x/text` | NFC, case folding | BSD-3 |
| `golang.org/x/crypto` | bcrypt | BSD-3 |
| `go.yaml.in/yaml/v3` (or `gopkg.in/yaml.v3`) | strict YAML | MIT/Apache-2.0 |
| `modernc.org/sqlite` | pure-Go SQLite | BSD-3 |
| `github.com/oklog/ulid/v2` | run IDs | Apache-2.0 |
| `github.com/makiuchi-d/gozxing` | QR decode (M4) | Apache-2.0 |

Adding a module requires updating this table. `make check` runs `govulncheck`.


---

## 5. Package design

### 5.1 Dependency rules (enforced by `internal/archtest` via `go/parser`)

- Only `executor`, `rulesrepo`, `journal` and `ingest` may import `fsx/mutate`.
- `ingest` may import only `config`, `fsx`, `fsx/mutate`, `control` (client) and `clock`. It must not import `extract`, `llm`, `rules`, `index` or `journal`, and it must not open network connections other than the control socket.
- `rules`, `dates`, `grounding`, `decide` and `naming` are pure: no filesystem, network or clock access except via parameters. `llm` may only talk HTTP to the configured endpoint. It contains the `Provider` interface and one file per backend; no other package knows which backend is in use.
- `ui` and `control` never call `executor`. They submit commands to `pipeline` through a channel.
- Only `extract` (tool runner) and `rulesrepo` (git) may import `os/exec`.
- No package imports `net/smtp`, `net/mail` or any HTTP client other than `llm`'s (I11).

### 5.2 Concurrency model

- **Worker goroutine** (`pipeline`): owns the executor, the journal writer and index writes. It processes scan runs and commands (UI resolutions, `seen`, control commands) sequentially from one queue.
- **UI and control goroutines**: read via a read-only SQLite connection. They send `Command{Kind, Args, Actor, Reply chan Result}` to the worker and wait up to 60 s (HTTP 504 / socket `timeout`; the command still completes and is logged).
- **Health goroutine**: probes the LLM endpoint (`Provider.Info`), the archive volume and the disk every 60 s. It submits `health` and `attention_changed` events to the worker on change.
- At most one extractor child process and one LLM request run at a time.

### 5.3 Core types (normative shape)

```go
type FileID string                     // 64 lowercase hex
type RootName string                   // "inbox","review","duplicates","archive_root"
type Loc struct{ Root RootName; Path string }           // Path relative, slash-separated, NFC
type Identity struct{ Dev, Ino uint64; Size int64; MTimeNs int64 }
type FileType string                   // "pdf","jpeg","png","tiff","heic"
type Date struct{ Y, M, D int }        // String() = "YYYY-MM-DD"

type Facts struct {
    Type      FileType
    PageCount int
    OCRUsed   bool
    Encrypted bool
    Text      string            // normalized (§9.4), capped at 1 MiB
    TextHead  string
    IBANs     []string          // sorted, unique, validated
    QR        *QRBill
    Tools     map[string]string // tool -> version
}

type Method string // "rule","archive","llm","user","imported"

type Proposal struct {
    Method     Method
    RuleID     string
    Category   string
    Issuer     string
    Date       *Date
    DateSource string // "rule","generic","llm","user"
    Account    string
    LLM        *LLMInfo
}

type LLMInfo struct {
    Model, ModelDigest, PromptHash string
    ConfidencePM int             // 0..1000
    Grounding    map[string]bool // issuer,date,amount
    DocType      string
}

type DecisionKind string // "file","review","duplicate","defer","skip"
type Decision struct {
    Kind     DecisionKind
    Reason   Reason   // §10.6
    Proposal *Proposal
    Fields   []string // failed grounding fields
}

type AttentionItem struct {
    Kind     string     // §19.3
    Severity string     // "critical","warning","info"
    Since    time.Time
    Detail   string     // codes only, no document content
    Count    int        // e.g. open review items
    Link     string     // UI path
}
```

### 5.4 Interfaces

```go
type Clock interface{ Now() time.Time }
type Extractor interface{ Extract(ctx context.Context, src string, t FileType) (Facts, error) }
type RuleEngine interface{ Evaluate(f Facts, filename string) RuleResult }
type LLM interface {
    Model(ctx context.Context) (ModelInfo, error)
    Propose(ctx context.Context, in LLMInput) (LLMResult, error)
}
type Journal interface {
    Append(ev Event) (Record, error) // assigns seq, ts, prev_hash, hash; fsyncs
    Tail() (seq int64, hash string)
    HashAt(seq int64) (string, error)
}
type Executor interface {
    Move(ctx context.Context, req MoveRequest) (MoveResult, error)
    Recover(ctx context.Context) ([]RecoveryResult, error)
}
type MoveRequest struct {
    Op            Op // file|to_review|to_duplicates|resolve|undo
    FileID        FileID
    Src           Loc
    Expect        Identity
    DstDir        Loc
    BaseName, Ext string
    Actor         Actor
    UserInitiated bool
}
```


---

## 21. Security model

### 21.1 Measures

- OS separation and permissions (§6), verified by `doctor`, the startup checks and `config_tamper` on every scan.
- No shell: allowlisted tools through `internal-exec` with fixed argv (§9).
- Prompt injection: no tools, enum output, nonce delimiters, grounding, the approvals gate, human approval of rules.
- UI per §18.3; tunnel per §20; journal tamper evidence per §15 and §20.5; secrets per §6.5.
- Data at rest: FileVault on the boot disk; an encrypted APFS archive volume that auto-mounts at boot without a GUI login.

### 21.2 Threats

| Threat | Mitigation |
|---|---|
| Document text steering the LLM | I4, I5, schema, grounding, review and approvals gates |
| Malicious file exploiting a parser | child process, rlimits, timeout, no network, tmp copy |
| Inbox tricks (symlinks, hard links, dirs, swapped files) | skip rules, identity check, post-move verification |
| Unmounted volume → writes to the boot disk | `st_dev` + marker before every move |
| Compromised daemon rewriting the policy | ownership (I6), `config_tamper` halt |
| Journal tampering or truncation | hash chain, tail vs index, PC anchors, `verify-log --anchors-file` |
| Network attacker | UI on loopback only; SSH key + passphrase; restricted tunnel user; no daemon egress |
| Stolen PC key file | passphrase; revocation in `authorized_keys`; UI password |
| Private data on GitHub | I14 guard layers |

### 21.3 Egress firewall

The pf anchor (App. G) allows `tidysafe` only to reach Ollama on loopback. Go-live verification:

- `sudo -u tidysafe /usr/bin/curl -m 5 https://example.com` must fail;
- the UI must still work through the tunnel.


---

## 24. Milestones

| M | Scope | Definition of done |
|---|---|---|
| M0 | Local repo from the appendices, privacy guard + hooks, `Makefile`; config; startup checks + `doctor`; fs primitives + probe; journal (JCS, chain, lock, torn tail, verify-log incl. anchors); index + projection + reindex; control socket; secrets; CLI skeleton | `doctor` green on the target; JCS fuzz/round-trip; reindex equals live on 10k synthetic events; `check.ps1` and `mac-test.ps1` green (§23.6) |
| M1 | Scan, stability, extraction (incl. HEIC, internal-exec), normalization, IBANs, rule engine, dates, decide, executor in dry_run + memo | 50 synthetic docs → expected decisions; no event growth on re-scan; crash points pass |
| M2 | Naming/collisions, duplicates, `index-archive` (incl. sender keys and imported references), **archive match (§10.8)**, *Correct*, **archive reconciliation and SMB share (§12.7, §22.5)**, review store, UI (dashboard, review, history, file, rules, config), supervised + live, undo, retry, halted, kill switch, **ingest agent + iCloud setup (§22.4)** | handler tests incl. 401/403/409/421/423; I1–I3, I7–I10, I12, I13, I16 green; on the target: a file dropped on the PC reaches the inbox and `_ingested/`, and the dataless flag behavior is verified |
| M3 | LLM client, schema, prompt, grounding, approvals gate, rule drafts, impact analysis, append + commit | injection corpus green; impact < 5 s / 10k; remote refusal |
| M4 | Attention evaluation, `/since` + seen, `/anchor`, tunnel setup (App. H, I), PC scripts (start, notify, installer), `/api/summary`, web app manifest, eval tooling, QR-bill (optional), **model selection (§23.8)** | since/seen/anchor tests; manual tunnel checklist (§20) passed; eval reports for all candidates; model chosen and pinned |
| M5 | Hardening: pf, install checklist, go-live | §23.7 criteria met; `mode: live` |


---

## 25. Open questions

1. **Folder structure and samples (pending from the user).** These will settle:
   - the final folders and descriptions (§7.5, App. C);
   - whether deductible invoices (medical, childcare, education) go to `steuern` or `rechnung`;
   - whether tax documents are filed by tax year (a `{tax_year}` placeholder) or by document year.

   The samples also seed the private evaluation set (§23.8) and stay outside the source repo.
2. **Model:** decided (C61): `gemma4:12b` without thinking.
3. **Doctor checks S14 and S15** run `sshd -T` and `launchctl print`, but §5.1 allows `os/exec` only in `extract` and `rulesrepo`. Decide with M2/M4: allow a small, fixed-argument runner for doctor (e.g. in `extract`'s tool runner), or check the files directly (sshd config, LaunchAgent plist) without executing anything.


---

# Appendices

## Appendix A — `.gitignore`

```gitignore
# ---------------------------------------------------------------------------
# TidySafe — keep ALL private runtime data out of the public repository (I14).
# Example configs are named *.example.yaml and are NOT matched below.
# ---------------------------------------------------------------------------

# Private configuration
policy.yaml
rules.yaml
# local rules repo if created inside the checkout (NOT internal/rules/, the Go package)
/rules/
secrets.yaml
*.secret
.tidysafe-root
STOP

# SSH material and PC anchors
id_*
*_tunnel
*_tunnel.pub
known_hosts
anchors.log

# Runtime state, journals, indexes, caches
/state/
/audit/
*.jsonl
*.db
*.db-wal
*.db-shm
*.db.bak-*
/cache/

# Documents and images (fixtures are generated at test time; use SVG for UI assets)
*.pdf
*.jpg
*.jpeg
*.png
*.tif
*.tiff
*.heic

# Private evaluation sets and reports
evalset/
testset/
eval-report*.json

# Build and tooling output
/bin/
/dist/
coverage.out
*.test
*.prof

# OS / editor
.DS_Store
.env
.env.*
.idea/
.vscode/*
!.vscode/settings.json
!.vscode/extensions.json
!.vscode/launch.json
```

## Appendix B — Privacy guard

### `scripts/check-private.sh`

```bash
#!/usr/bin/env bash
# Privacy guard (SPEC §4.3, invariant I14).
# Fails if git-tracked files contain private runtime data, private keys,
# real-looking IBANs or e-mail addresses outside the allowed example domains.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

allow="scripts/privacy-allowlist.txt"
self="scripts/check-private.sh"
fail=0
report() { printf 'privacy-guard: %s\n' "$1" >&2; fail=1; }

# 1. Forbidden files
forbidden='(^|/)(policy|rules|secrets)\.ya?ml$|\.jsonl$|\.db(-wal|-shm)?$|\.(pdf|jpe?g|png|tiff?|heic)$|(^|/)\.tidysafe-root$|(^|/)state/|(^|/)audit/|(^|/)anchors\.log$|(^|/)id_[a-z0-9]+$|_tunnel$'
while IFS= read -r f; do
  [ -n "$f" ] && report "forbidden file is tracked: $f"
done < <(git ls-files | grep -E "$forbidden" || true)

# 2. Private key material
if git grep -nI -e '-----BEGIN OPENSSH PRIVATE KEY-----' -e '-----BEGIN [A-Z ]*PRIVATE KEY-----' -- . ":(exclude)$self" ":(exclude)docs/SPEC.md" >/dev/null; then
  report "private key material found (git grep 'PRIVATE KEY')"
fi

# 3. IBAN-like tokens not on the allowlist
iban_re='[A-Z]{2}[0-9]{2}( ?[A-Z0-9]{4}){3,7}( ?[A-Z0-9]{1,3})?'
hits=$(git grep -nIoE "$iban_re" -- . ":(exclude)$allow" ":(exclude)$self" || true)
while IFS= read -r line; do
  [ -z "$line" ] && continue
  loc="${line%:*}"
  tok="${line##*:}"
  norm=$(printf '%s' "$tok" | tr -d ' ')
  grep -qxF "$norm" "$allow" || report "IBAN-like value not allowlisted at $loc: $norm"
done <<< "$hits"

# 4. E-mail addresses outside example domains / allowlist
mail_re='[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'
ok_domains='@(example\.(org|com|net)|users\.noreply\.github\.com)$'
hits=$(git grep -nIoE "$mail_re" -- . ":(exclude)$allow" ":(exclude)$self" || true)
while IFS= read -r line; do
  [ -z "$line" ] && continue
  loc="${line%:*}"
  addr="${line##*:}"
  if ! printf '%s' "$addr" | grep -qE "$ok_domains" && ! grep -qxF "$addr" "$allow"; then
    report "e-mail address not allowed at $loc: $addr"
  fi
done <<< "$hits"

if [ "$fail" -ne 0 ]; then
  echo "privacy-guard: FAILED — remove the data or (for fictitious values) add them to $allow" >&2
  exit 1
fi
echo "privacy-guard: OK"
```

### `scripts/privacy-allowlist.txt`

```text
# Fictitious values that may appear in the public repository (one per line, exact match).
# IBANs: normalized (no spaces), checksum-valid, bank code 99999 for all fixtures.
LI7899999000000123456
LI2199999000000777001
CH1299999000000654321
# E-mail addresses outside the always-allowed example domains
tidysafe@localhost
tidysafe-tunnel@pc
```
