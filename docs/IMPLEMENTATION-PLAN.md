# TidySafe — implementation plan

Working plan for the coding agent and the developer. The specification (`docs/SPEC*.md`) is
normative; this file only orders the work. Tick tasks off in this file as they are merged.

## State at hand-over (2026-12-07, spec v0.10)

| Done | Where | Tests |
|---|---|---|
| Journal: JCS subset, hash chain, fsync, flock, torn-tail repair, monthly files, `Verify` with anchors | `internal/journal` | unit + fuzz (`FuzzJCSRoundTrip`) |
| LLM layer: `Provider` interface, `ollama` + `openai_compat` backends, classifier, strict decoding, sender-category hint | `internal/llm` | unit with `httptest` servers |
| UI request guard (Host/Origin/headers/CSP) and DeskSafe styles | `internal/ui/secure.go`, `internal/ui/static/app.css` | unit |
| CLI: `version`, `verify-log`, `llm-check` | `cmd/tidysafe` | smoke |
| PC scripts: start, notifier, installer | `deploy/pc` | manual on Windows (§23.1); replaced by the PC app in M4b |
| Deploy templates, example configs, privacy guard, `Makefile` | `deploy/`, `configs/`, `scripts/` | guard self-check |


Known gaps in the done parts (fix in M0):

- ✅ (done in 0.12) `verify-log` takes `--audit-dir`; switch to `--policy` (state dir from the config) once `config` exists, keep `--audit-dir` as an override for tests.
- ✅ (done in 0.4) `journal` uses `syscall.Flock`; move to `golang.org/x/sys/unix` when that module is added (§4.5).
- ✅ (done in 0.12) `llm-check` uses built-in example categories; read them from the policy once `config` exists.

## M0 — Foundations (SPEC §24)

Goal: a daemon skeleton that starts, verifies itself and refuses to start when anything is unsafe.

| # | Task | Spec | Notes |
|---|---|---|---|
| 0.1 | ✅ Add allowed modules: `x/sys`, `x/text`, `x/crypto`, `go.yaml.in/yaml/v3`, `modernc.org/sqlite`, `oklog/ulid/v2`; `go mod tidy` | §4.5 | commit `go.sum`. Each module is added with the first package that imports it (`go mod tidy` drops unused ones); `archtest` rejects modules outside §4.5. Done for M0: `x/sys`, `x/text`, `x/crypto`, `yaml/v3`, `modernc.org/sqlite`; `oklog/ulid/v2` comes with the run IDs in M1 |
| 0.2 | ✅ `internal/archtest`: import rules of §5.1 as a test | §5.1 | done: §5.1 rules, allowed modules (§4.5), no cgo, wall clock in pure packages, HTTP client only in `llm`; runs on the PC only (needs the source) |
| 0.3 | ✅ `internal/config`: strict YAML load (unknown keys = error), all keys of §7.1 with defaults and constraints, categories incl. `precedence` and `signal_terms`, `archive_match`, `archive_sync`, `ui.*`; fingerprint (§8.5) | §7, §8.5, App. C | done: table test per constraint, example policy loads (embedded via `configs`), pinned fingerprint; constraints the spec left open added to §7.1 (C11) |
| 0.4 | ✅ `internal/secrets`: file backend, mode/owner check, `secrets set ui-password` / `api-token`, `sender.key` creation | §6.5, §10.8 | done: bcrypt cost 12, password ≥ 12 chars (C12), atomic writes, `sender.key` never replaced (`EnsureSenderKey`, wired at daemon start in 0.9); CLI `secrets set` |
| 0.5 | ✅ `internal/fsx` + `fsx/mutate`: canonical paths, root confinement, `RenamexNp(RENAME_EXCL)`, mkdir via `os.Root`, dir fsync, volume and marker checks, S5 probe | §12.2, §6.7 | done: `fsx` (identity, `CheckRel`, `CheckCanonical`, `CheckDirChain`, marker S4, volume S3, free space), `fsx/mutate` (`RenameNoReplace`, `Mkdir` via `os.Root`, `SyncDir`, `Probe` S5); darwin tests green on the Mac. Startup checks call `Probe` through `executor` (0.10, §5.1) |
| 0.6 | ✅ `internal/index`: schema 0001 (§16.2 incl. `sender_keys`, `dir_pattern`, `refs_version`), projection `Apply` for all events of §16.3, read-only pool, `reindex` | §16 | done: replay == live on 10k synthetic events (reopens, rejected records; mutation-checked), CatchUp + Rebuild from a real journal on the Mac; `journal.Replay`; projection details in §16.3 (C14) |
| 0.7 | ✅ Journal ↔ index: tail check at start, replay when behind, `chain_mismatch` halt | §15.4 | done: `index.SyncWithJournal` (replay when behind, `chain_mismatch` with detail otherwise); the halt itself is wired in 0.9 |
| 0.8 | ✅ `internal/control`: Unix socket, NDJSON, peer UID check, commands `status`, `reload`, `resume`, `reindex` | §17.1 | done: server (peer UID via LOCAL_PEERCRED, NDJSON, 64 KiB, strict args for all §17.1 commands), client (`control.Call`). The behavior of `status`, `reload`, `resume`, `reindex` is the pipeline's Handler (0.9); others return `not_implemented` until their milestone |
| 0.9 | ✅ `internal/pipeline` skeleton: worker queue, halted state (`halt.json`), kill switch, SIGTERM/SIGHUP, health goroutine | §5.2, §12.6 | done: start (journal, index tail check, `sender.key`, tmp), worker owns all writes, fail-closed halts (journal/index failure, chain_mismatch), `status`/`reload`/`resume`/`reindex`, reload by SIGHUP/socket/file change, health with §19.3 thresholds; `tidysafe daemon`. No scanning yet (M1) |
| 0.10 | ✅ Startup checks S1–S13 and `tidysafe doctor` (S14, S15 as warnings) | §6.7 | done: `pipeline.RunChecks` (daemon refuses start with all failures listed), `tidysafe doctor`; a failing case per check on the Mac; S3 refuses volumes that ignore ownership; S12 basic until M1; S14/S15 skipped until M4/M2 (§25 question 3) |
| 0.11 | ✅ CLI skeleton: all commands of §17.2 parse; unimplemented ones exit 2 with "not yet implemented (Mx)" | §17.2, §17.3 | done: `status [--json]`, `stop`, `resume`, `reindex` (plus `daemon`, `doctor`, `secrets`, `verify-log`, `llm-check`, `version`); `run`, `undo`, `retry`, `index-archive`, `rules check`, `eval`, `ingest`, `internal-exec` parse and exit 2 "not yet implemented (Mx)"; exit codes per §17.3 |
| 0.12 | ✅ Fix the known gaps above | — | done: `verify-log --policy` (state_dir/audit, `--audit-dir` override); `llm-check` takes categories and LLM settings from `--policy` or the embedded example policy (flags override); journal flock via x/sys already in 0.4 |
| 0.13 | ✅ Operational log file: `log/slog` JSON to `state/log/tidysafe.log`, rotated at 10 MiB × 5 (§22.2) | §22.2 | done: rotating writer in `cmd/tidysafe` (5 files × 10 MiB), stderr fallback, used by `tidysafe daemon` |

**✅ M0 done (2026-12-08).** Acceptance on the Mac: `doctor` all green (S1–S13; S14/S15 skipped until M4/M2) on a complete test installation with `gemma4:12b`; the daemon started, answered `status`, honored `stop`/`resume`, stopped on SIGTERM; `verify-log` OK; log file written. JCS and sanitizer fuzzing green; replay == live on 10k events; `check.ps1` and `mac-test.ps1` green. Open before the first real installation: the archive volume ignores ownership (§25-style decision, see SPEC C17, S3).

**Done when:** `doctor` is green on the Mac with a test policy; JCS fuzz and round-trip pass;
reindex equals live on 10k synthetic events; `scripts/check.ps1` and `scripts/mac-test.ps1` are green (SPEC §23.6, D28).

## M1 — Scan, extraction, rules, dry run

Scan and stability (§8.2), tool runner `internal-exec` with rlimits (§9.1), extraction incl.
OCR and HEIC (§9.2–§9.5), normalization, IBANs, rule engine (§10.1), dates (§10.4), decision
table rows 1–13 (§10.6), executor in `dry_run` with memo incl. `refs_version` (§12, §13),
crash recovery (§12.5). **Done when:** 50 generated documents give the expected decisions,
re-scans add no events, all crash points pass.

Interim rules for M1: a document without a matching rule is decided `review / no_rule` (row 18)
until the archive match (M2) and the LLM (M3) exist. The executor is built completely (real
no-replace move, verify, recovery) so the crash points can be tested; the pipeline uses it only
in `dry_run` until M2 enables `supervised` and `live`. Name rendering (§11 placeholders) comes
forward from M2 because the dry-run intent needs a target; collisions (`_2` … `_99`) stay in M2.
Prerequisite on the Mac: `brew install poppler tesseract tesseract-lang` (App. J.1 step 1).

| # | Task | Spec | Notes |
|---|---|---|---|
| 1.1 | ✅ `internal/scan`: inbox listing (`ReadDir` + `Lstat`), skip reasons `ignored`/`symlink`/`hardlink`/`not_regular` once per (name, identity, reason), stability tracker incl. PDF `%%EOF` | §8.2 | done: `List`, `SkipLog`, `Tracker` (clock passed in), `PDFComplete`; tested on the Mac |
| 1.2 | ✅ Tool runner: `tidysafe internal-exec` (rlimits, `syscall.Exec`), env, `Setpgid`, timeout kills the group, output caps | §9.1 | done: `extract.Runner` + `ExecWithLimits`, `tidysafe internal-exec`; rlimits, fixed env, group kill on timeout and output caps tested on the Mac |
| 1.3 | ✅ Type detection by magic bytes and extension, normalization `N(s)`, `text_head`, IBAN finder | §9.3–§9.5 | done: `DetectType`, `ExtensionMatches`, `Normalize`, `TextHead`, `IBANs` (prefix rule C19); fuzz targets `FuzzNormalize`, `FuzzIBANs` |
| 1.4 | ✅ Extraction: `pdfinfo`, `pdftotext`, OCR fallback below `pdf_text_min_chars`, images via `tesseract`, HEIC via `sips`, encrypted → `extraction_failed`, text cache (gzip), tool versions | §9.2, §8.3 | done: `extract.Extractor` (PDF text, OCR fallback, images, HEIC, versions), `CacheText`; tested on the Mac with text PDF, scanned PDF, PNG, JPEG, TIFF, HEIC (Poppler 26.12, Tesseract 5.5.5); `docgen.TextPDF`/`ImagePDF` started early |
| 1.5 | ✅ `internal/rules`: `rules.yaml` grammar and validation, evaluation with priority/shadowing/conflict, rule dates; `tidysafe rules check`; full S12 | §7.2, §7.3 (1–2), §10.1 | done: parse + validation (all limits), evaluation (W, conflict, shadowed, text_head hit), rule dates; `tidysafe rules check`; S12 full; `FuzzParse` found a nil-node crash (fixed). `dates.Date`/`Window` added |
| 1.6 | ✅ `internal/dates`: generic extractor (patterns, months de/en, keyword weights, periods, date window) | §10.4 | done: `Candidates`, `Generic` (patterns, months de/en, keyword weights as whole words, periods, two-digit years, window); `FuzzCandidates` |
| 1.7 | ✅ `internal/decide`: decision table rows 1–13 and 18, reasons | §10.6 | done: `Decide` rows 1–13 and 18, `ResolveDate` (rule date, then generic), `InWindow`; a test per row and for the row order |
| 1.8 | ✅ `naming.Render`: placeholders of §11, `{account?}`, base-name limit | §11 | done: `Target` (folder and name, `{account?}`, 110-byte base incl. suffix), `Render`, `ReviewName`; unsafe templates refused in config too; `FuzzRender`. Collisions in M2 |
| 1.9 | ✅ `internal/executor`: move sequence (§12.3) incl. dry run and memo, rate limit, crash recovery, crash points (`TIDYSAFE_CRASH_AT`, tag `faultinject`) | §12, §13 | done: `Move` (§12.3 incl. dry run, collisions, verify), `RateLimiter`, `PendingIntents` + `Recover` (§12.5); crash points after_intent, after_rename, before_result, mid_journal_write pass on the Mac (`mac-test.ps1 -Tags faultinject`); I1, I2, I3, I7 tests |
| 1.10 | ✅ Pipeline run loop: `run_started`/`run_finished` with ULID run ids, per-file flow, per-file errors with backoff and circuit breaker, `run --once` (CLI and socket) | §8.1, §8.3, §12.6 | done: `runScan`/`processFile` (scan → copy+hash → silent rows → extraction → rules/dates → decide → executor dry run → review item), start recovery and rate seed, backoff and circuit breaker, `run_once` + `tidysafe run --once`; adds `oklog/ulid/v2`. Open for M2: review/`blocked` after the backoff steps (§12.6) |
| 1.11 | ✅ `internal/testutil/docgen`: text PDFs, scanned PDFs, JPEG/PNG/TIFF/HEIC, adversarial documents | §23.2 | done: own PDF writer with ToUnicode map, line wrap and page overflow instead of fpdf (C27, fpdf dropped from §4.5), `Encode` (PNG, JPEG, baseline TIFF), `Tools` (`Rasterize`, `ScannedPDF`, `Image`, `HEIC` via an injected runner), `AdversarialDocs` (injection, fake delimiters, bidi/zero-width/homoglyph, many dates, paths; each with forbidden markers); extract tests on the Mac use them |
| 1.12 | ✅ M1 acceptance: 50 generated documents → expected decisions; re-scan adds no events; all crash points pass | §24 | done: `pipeline.TestM1Acceptance` (tag `integration`): 50 docgen documents (text, scanned, PNG/JPEG/TIFF/HEIC, adversarial) cover rows 1, 2, 4–13 and 18 with the exact dry-run targets (24 file, 23 review, 1 duplicate, 1 never complete, 1 memoized copy) plus 5 non-documents; nothing moved, no IBAN in the journal, injected text never reaches a target; 3 re-scans and a tick add no events. Crash points after_intent, after_rename, before_result, mid_journal_write pass. `mac-test.ps1 -Tags integration,faultinject` green |

**✅ M1 done (2026-12-11).** Acceptance on the Mac with Poppler and Tesseract: run 2 of the 50 documents takes about 9 s. Row 3 (`blocked`) and the escalation after the backoff steps come with M2 (§12.6).

## M2 — Filing, archive learning, review UI, ingest

Naming and collisions (§11, §11.1), duplicates, `index-archive` with sender keys and imported
references, **archive match** (§10.8), **archive reconciliation** and the SMB setup (§12.7,
§22.5), review store and actions incl. *Correct* (§14.1), web UI pages with the DeskSafe shell
(§18), `supervised` and `live`, undo, retry, halted/kill switch, ingest agent and iCloud (§22.4).
**Done when:** handler tests incl. 401/403/409/421/423 pass; I1–I3, I7–I10, I12, I13, I16 green;
on the Mac a file dropped on the PC reaches the inbox and `_ingested/`, and SMB moves are
recognized and learned.

Order: moves first (references only exist once files are filed), then the review actions that
make references, then the archive match and the two ways the archive teaches (import,
reconciliation), then the UI on top of the finished commands, then ingest. Steps on the target
Mac (SMB share and ACL, iCloud, the archive volume's ownership, SPEC C17/S3) are collected in
2.11 and 2.12.

| # | Task | Spec | Notes |
|---|---|---|---|
| 2.1 | ✅ Real moves in `supervised` and `live`: `file`, `to_review`, `to_duplicates`; preconditions before a decision; archive-move failures → review; identical file at the target → duplicates | §12.1, §12.3, §13, §11 | done: `Executor.Precheck`, duplicate flow in `freeName`, run loop outcomes (C29); live, supervised, rate limit, collisions, blocked folder, missing marker tested on the Mac |
| 2.2 | ✅ Per-file errors after the backoff: one `to_review` (`action_failed`), then `blocked` + attention `file_blocked`; `tidysafe retry` (socket + CLI); review items whose file vanished → `vanished` | §12.6, §8.4, §14.1, §17.2 | done: escalation (C30), `block`, `retry` (socket + CLI), `closeVanished`, projection `vanished` → `gone`; step to review in live and dry run, blocked across a restart, retry, vanished tested on the Mac |
| 2.3 | ✅ Review store and actions (pipeline commands, used by CLI tests now and the UI later): `approve`, `file` with folder/name override and scheme learning, `unfile`, `reopen`, bulk approve, `version` conflicts, `resolve` op, approvals; `undo` (CLI) and *Correct* | §14.1, §11.1, §12.1, §17.2 | done: `Resolve` (approve, file with §11.1 overrides and scheme learning, unfile, reopen), `BulkApprove`, `Undo` (socket `resolve`/`undo`, CLI `undo`), `naming` override checks and patterns, `rules.ValidIssuer`; projection `doc_date` + `refs_version` on resolve (C31); tested on the Mac |
| 2.4 | ✅ Archive match: sender keys incl. `issuer_text`, references, sender group and lookback, ambiguity, signal terms, learned patterns; rows 14–17; classification fields | §10.8, §10.6 | done: `archiveMatch` (iban, issuer_text; lookback, ambiguity, signal terms, latest reference, learned patterns), decide rows 15–17 (C32); issuer-text match with scheme, signal conflict, ambiguous sender, IBAN match tested on the Mac |
| 2.5 | ✅ `tidysafe index-archive [--limit] [--rekey]`: hash the archive, sender keys, imported references | §10.8, §17.2 | done: `indexArchive` in slices (`after`/`next`), `naming.ParseName`/`DirMatches`, `classification` `imported`, copies, retry, `--rekey`, CLI (C33); fixed: a duplicate took the archived file's index row; tested on the Mac |
| 2.6 | ✅ Archive reconciliation: scan, matching table, events, learning, safety (marker, `max_missing_ratio`), interval and start | §12.7 | done: `planSync` (matching table, pure), `syncTick`/`syncMoves` after the inbox scan, learning from moves, import by learned schemes, `many_files_missing`, part of `index-archive` (C34); tested on the Mac with local renames, over SMB in 2.11/2.12 |
| 2.7 | ✅ UI server and shell: Basic auth (cache, delay), CSRF, PRG flash, templates and embedded static, DeskSafe shell, banner and 423 while halted, `/healthz`, Dashboard | §18.1–§18.5, §18.7 | done: `internal/ui` (auth, CSRF, flash, hashed assets, shell, dashboard), `pipeline.View`/`Read` for other goroutines, `tidysafe daemon` serves the UI (C36); other pages show a notice until 2.8, 2.9 and M4; `app.js` comes with the first page that needs it; the whole daemon with UI tested on the Mac |
| 2.8 | ✅ UI review: queue, item (previews, masked facts, proposal source, form with folder/name), approve/file/unfile/reopen/bulk; 409/422/423 | §18.2, §18.5, §18.6 | done: queue, item page, actions, bulk approve, previews and download, `app.js` (`internal/ui/review.go`, `item.go`; `pipeline/documents.go`; `extract/preview.go`) (C38); fixed: learned folder and name schemes were lost after one document and ignored in review (C37); handlers tested on the PC, previews, downloads and schemes on the Mac. Grounding and *Create rule* follow in M3 |
| 2.9 | ✅ UI history, file detail (timeline, preview, download, *Correct*, *Confirm*), rules, config | §18.2, §18.5 | done: history with filters, file page with masked timeline, *Correct* and *Confirm*, rules and config read-only (`internal/ui/history.go`, `files.go`, `config.go`; `pipeline/confirm.go`) (C39); fixed: a refused `rules.yaml` was journaled again at every scan; pages tested on the PC, *Confirm* and *Correct* on the Mac |
| 2.10 | ✅ Ingest agent: socket commands (hello, intent, result, deferred, heartbeat), agent algorithm, dataless files, reconciliation of open intents, LaunchAgent template | §22.4, I16 | done: `internal/ingest`, `tidysafe ingest`, daemon side in `pipeline/ingest.go`, `ingest_stale`, agent state in `tidysafe status` (C40); fixed: inbox files with decomposed umlauts in their name were blocked; tested on the Mac with a local folder and a simulated dataless flag, with real iCloud files in 2.11. Open: `icloud_not_downloaded` and `ingest_failed` (M4), doctor S15 (§25 question 3) |
| 2.11a | ✅ `paths.archive_folders`: the archive is limited to named folders of `archive_root` | §7.1, §12.7, §22.5 | done (C41): config, S4, executor, review, scan, learned schemes; tested on the Mac |
| 2.11b | ✅ Folders by own account or client: `separate_by`, `clients`, keys `account` and `client`, scheme per account or client, review reason `new_account` | §10.8, §10.6 | done (C42): `pipeline/ownfolder.go`; tested on the Mac |
| 2.11c | ✅ Learned name schemes by month (`{year}-{month}`) and year | §11.1 | done (C43) |
| 2.11d | ✅ Learning from the existing archive: bank documents through the rules, invoices through sender, payment date and method in their names; senders by company number and domain; payment proposals in review | §10.8, §10.6, §11, §12.7 | done (C44): `pipeline/learn.go`, `features.go`, `naming/paid.go`; tested on the Mac and with a copy of the real archive |
| 2.11e | ✅ Review shows folder and file name with the open values marked; trying values in dry run; usual payment method proposed when the sender is chosen | §18.5 | done (C45): `ui/result.go`; pages checked as screenshots |
| 2.11f | ✅ Full path on file page and review item (`ui.archive_shown_as`); fixed: preview pages covered each other | §18.5 | done (C46); preview checked in the browser with real page proportions |
| 2.11g | ✅ Installer, uninstaller and complete guide for the Mac; signature with a local certificate | App. J.1 | done (C47): `deploy/mac/`, `scripts/mac-kit.ps1`, `docs/INSTALL-MAC.md`. The disk permission surviving an update: confirmed 2026-12-20 with the installer's own certificate (C96) |
| 2.11h | ✅ Free suffix for a file name in review; a second invoice with the same name goes to review | §11.1, §18.5 | done (C48) |
| 2.11i | ✅ Audit trail per document in plain words; unchanged decisions are journaled once | §18.5, §8.3 | done (C50): `ui/trail.go`; page checked as a screenshot |
| 2.11j | ✅ Approval before filing on the Mac: write access by mode in the installer, checked by the daemon | §13, §22.5 | done (C51); ACL change tried on the target in a throwaway folder. The user switches with the first stable release (`INSTALL-MAC.md`, B5). Open until then: first approved document on the target |
| 2.11k | ✅ UX review of the web UI | §18.5 | done (C52); all pages checked as screenshots in `dry_run` and `supervised` |
| 2.11 | ✅ On the target Mac: SMB share of `archive_root` with the ACL (§22.5), iCloud setup (§22.4.4), archive volume ownership decision (C17/S3), privacy prompt | §22.4, §22.5 | with the user; installed 2026-12-13 in `dry_run`: ownership, read access for the daemon, Full Disk Access, iCloud upload of three files (one a known duplicate) into the inbox and `_ingested/`. Account folders are learned from the archive (2.11d). A real iCloud placeholder (`dataless`, evicted with `brctl`) was deferred without being read or downloaded, and copied after its download. Write access comes with `supervised` (2.11j) |
| 2.12 | ✅ M2 acceptance: handler tests incl. 401/403/409/421/423; I1–I3, I7–I10, I12, I13, I16; a file dropped on the PC reaches the inbox and `_ingested/`; SMB moves recognized and learned | §24 | done 2026-12-14: full suite with `integration,faultinject` on the Mac; on the target with a second instance and made-up documents (home folder, file sharing to the PC): a document moved and renamed from Windows was recognized, the next one of the sender followed with folder and name pattern; files added and deleted from Windows recognized. The button *Show result* is replaced by an automatic check (C53) |

**✅ M2 done (2026-12-14).** The target stays in `dry_run` until the first stable release.

## M3 — LLM in the pipeline, rules from review

Wire `internal/llm` into the pipeline (rows 18–27), grounding (§10.5), approvals and the auto-file
gate (§10.7), rule drafts, impact analysis, append and commit (§14.2–§14.4).
**Done when:** the injection corpus is green, impact analysis < 5 s for 10k texts, a rules repo
with a remote is refused.

| Task | What | Spec | State |
|---|---|---|---|
| 3.1 | ✅ Language model in the pipeline: rows 18–27, grounding, hint for known senders, waiting for the server, worker stays responsive, auto-file gate, approvals | §10.2–§10.7 | done (C54): `pipeline/llm.go`, `grounding`, `decide/llm.go` |
| 3.2 | ✅ Rules from the review: draft, origin and impact check, append, commit, page *New rule* | §14.2–§14.4 | done (C55): `pipeline/ruledraft.go`, `rulesrepo/append.go`, `ui/ruledraft.go`. The test set comes with `eval` (M4) |
| 3.3 | ✅ Acceptance: adversarial corpus, 10,000 texts, remote refused; real model and real browser on the target | §24 | done 2026-12-14 (C56): 84 archived documents of the user, counts only: category right in 71 (bank and insurance 42 of 42, invoices 24 of 28, tax folder 5 of 14), sender printed in the document in 77, about 12 s per document |

**✅ M3 done (2026-12-14).** Open for M4/M5: the tax folder holds many documents that look like invoices (SPEC §25 question 1); descriptions or rules have to say which ones belong there. Answered by 4.4 (C58).

## M4 — Since, PC side, evaluation

Attention (§19.3), `/since` and seen, `/anchor`, `/api/summary`, manifest, tunnel setup (App. H, I),
PC scripts tested on Windows, `tidysafe eval`, optional QR-bill, **model selection** (§23.8).

| Task | What | Spec | State |
|---|---|---|---|
| 4.1 | ✅ Attention items of documents and uploads, seen cursor, counts | §19.1–§19.3 | done (C57): `pipeline/attention.go` |
| 4.2 | ✅ `/since`, `/anchor`, `/api/summary`, manifest, icon | §18.2, §19.4, §20.5, §20.7 | done (C57): `ui/since.go`, `ui/api.go` |
| 4.3 | ✅ PC: tunnel user by the Mac installer, `setup-pc.ps1`, app window, notifier | §20 | done (C59); scripts run on Windows 11 against a trial instance. The Mac side stays; the PC scripts are replaced in M4b (C62). The tunnel user works on the target since 4b.8 (C74) |
| 4.4 | ✅ Tax year; tax folder of the user split into five categories | §7.5, §11 | done (C58): 43 of 47 tax documents right, the others 35 of 35 (counts only) |
| 4.5 | ✅ `tidysafe eval`, model selection | §23.7, §23.8 | done (C60, C61): `gemma4:12b` without thinking |
| 4.6 | QR-bill | §9.6 | dropped for v1 (C95, the user 2026-12-19): the IBAN of a QR-bill is printed as text, too |
| 4.7 | ✅ Doctor checks S14 (tunnel) and S15 (ingest): §25 question 3 decided as proposed, files only, no program run | §6.7, §25 | done (C71): `pipeline/doctoronly.go`; tested on the Mac with temp trees; S14 ok on the target in 4b.8 |

## M4b — PC app (`cmd/tidysafe-pc`, spec v0.12)

Spec: `SPEC-pc.md` §20 and App. I, D29–D33, I17, C62–C68. The Mac side of 4.3 (tunnel user,
`pc-tunnel.pub`, `api-token`) and `/api/summary` stay as they are; only the PC side is replaced.
Development and tests run on the PC itself, so the Windows code is tested in `check.ps1`; nothing of
this milestone needs `mac-test.ps1` except 4b.7.

Order: the platform-neutral core first (testable with fakes), then the Windows layer, then setup, then the checklist with the user.

| Task | What | Spec | State |
|---|---|---|---|
| 4b.1 | ✅ Spec and rules: §5.1 import rules for `pcapp`, `pcsetup`, `cmd/tidysafe-pc` in `archtest` (HTTP client in `pcapp`, `os/exec` in `pcsetup`, no daemon package, no SQLite, no daemon package importing `x/crypto/ssh`; no call of `NewSession`, `RequestPty` or `OpenChannel` other than `direct-tcpip` anywhere in the packages of `tidysafe-pc`, D30); `CLAUDE.md` rules 4 and the PowerShell convention | §5.1, I17 | done (C72): rules `pc-imports`, `daemon-imports-pc`, `pc-ssh-session`, `os/exec` only in `pcsetup` and the browser launcher; `TestPCBinaryDeps` runs `go list -deps` |
| 4b.2 | ✅ `scripts\build.ps1`: `dist\tidysafe` and `dist\tidysafe-pc.exe`; `deploy/pc/winres/winres.json` and the committed `.syso` as in DeskSafe; `mac-kit.ps1` takes the Mac binary from `dist\` | §4.4, App. I.4, C66, C70 | done: icons from `deploy/pc/icons/gen.go` (C72) |
| 4b.3 | ✅ `pcapp` core: `config.json`/`state.json`, DPAPI behind an interface, supervisor on `x/crypto/ssh` (pinned key, `direct-tcpip` only, keepalive, backoff, error classes), sleep/network events as inputs | §20.4.2, §20.4.3 | done: `pcapp/config.go`, `files.go`, `secrets.go`, `tunnel.go`; tested against an in-process SSH server |
| 4b.4 | ✅ Local port and offline page (GET refresh, POST "not sent"), poller, anchor check, state machine, balloon rules | §20.4.4–§20.4.6, §20.5, §20.7.4 | done: `localport.go`, `api.go`, `anchor.go`, `app.go`, `notify.go`. Fixed during the tests: two state updates could reach the tray in the wrong order |
| 4b.5 | ✅ `pcapp/win`: tray icon and menu, balloons, message window (`open`, `quit`), single instance, power and address-change events, DPAPI, browser launch with own profile (copy of DeskSafe's `internal/launch` with its tests), start errors in a message box | §20.7.1, §20.7.2, §20.8, App. I.5 | done; the app ran on the PC against a fake Mac (local SSH server): connected, bridged, offline page for GET and POST, *Quit* |
| 4b.6 | ✅ `pcsetup`: install and update (start from outside the install folder), own console, host key from `known_hosts`, key, probe, hand-over over the admin login (`scp`, `pc-wants-token`, installer run), token, connection test, Run entry, protocol, shortcuts, `--plan`, `--new-token`, `--new-key`, `uninstall` (self-move to `%TEMP%`); `status`, `diag`, `test-notify` | §20.3, App. I.3 | done: `pcsetup/setup.go`, `uninstall.go`; no migration from the C59 scripts, which were never deployed (C73); tested with a fake Windows layer, fake OpenSSH tools and a fake Mac |
| 4b.7 | ✅ Mac side: `ClientAliveInterval` in App. H (`deploy/ssh/tidysafe-sshd.conf`, installer check unchanged); `secrets set api-token` message and the installer's closing hint (`install.sh`: "run scripts\\setup-pc.ps1 again") name the PC app | App. H, §6.5 | done; `ClientAliveInterval` was already in App. H; `/api/summary` has `version` (C72) |
| 4b.8 | ✅ With the user: checklist §23.9 on the PC against the target (also the open item of 4.3); then delete `deploy/pc/*.ps1`, `scripts\setup-pc.ps1` and the host `tidysafe` in `ssh_config.example`; README status table | §23.9 | done (2026-12-19): items 1–11 and 13–15 passed; 10 without the 60-minute repeat (covered by a test), 12 skipped (no second Windows account), 14 "Edge only" by starting Edge as the app does. Fixed on the way: tunnel user shell (C74), translation offer (C75), balloons never shown (C76, C77, C78). Findings for 4b.9 |
| 4b.9 | ✅ Findings of 4b.8: (1) notifications as Windows toasts that stay in the notification center (app ID on the Start menu shortcut, toast through WinRT with `x/sys/windows`, click opens the window through `tidysafe:`, balloon as fallback); (2) *Daemon down*: retry every 15 s instead of the poll interval; (3) setup: its console takes the focus, and its questions are answered by typing `yes` like the Mac installer; (4) *Blocked*: message in plain words without `setup-ssh.ps1`, setup shows the new host key and asks; (5) the local offline page in the TidySafe look, with a title per state; (6) *Open* does not start the browser while another program holds the UI port; (7) Edge signs its own profile in to the Microsoft account and syncs: the window opens in Chrome only, and setup requires it; (8) test for the "no browser" fallback; (9) the installer replaces the old key line of the same PC; (10) the window's taskbar icon is blurry: the browser test showed that Chrome enlarges a small favicon whatever the page offers, so the PC app gives the window TidySafe's app ID and relaunch icon (DeskSafe too); (11) doctor run as the daemon user: S15 says "not checked" instead of "missing", plain status line; (12) *Open* brings an open window to the front instead of opening another one | D24, §20.3, §20.4, §20.7, §20.8, App. I.5, SPEC-mac §6.7 | done (2026-12-19): spec C79–C90; (1) PR #53, (2)–(12) PR #54, DeskSafe PRs #19 and #20. Tested by the user on the PC and the Mac: toasts, console focus, one window brought to the front, sharp taskbar icon, offline page and recovery, one key line per PC after setup --new-key, doctor as the daemon user. (4) *Blocked* covered by tests only. Found in the test: doctor as the admin user failed the daemon-user checks (C91, fixed: they are skipped) |

**Done when:** `check.ps1` is green with the PC app tests and the I17 rules; §23.9 passed on the
user's PC; the C59 PC scripts are gone from the repo.

## M5 — Hardening and go-live

Spec: C93–C95 (decided with the user 2026-12-19). The open questions of SPEC §25 were all decided
before M5. The user stays in `dry_run` until the first stable release (5.6), then `supervised`.

| # | Task | Spec | Status |
|---|---|---|---|
| 5.1 | ✅ pf: `deploy/pf/tidysafe.anchor` with the UI-port rule, written by the installer with the port of `ui.bind`; LaunchDaemon `local.tidysafe.pf` (`pfctl -E -a com.apple/tidysafe`); installer checks rules and `Status: Enabled`; uninstaller removes both | App. G, C93 | done (2026-12-20, PR #58): on the target the rules load, `curl` as `tidysafe` times out, the UI works after the fix C97 |
| 5.2 | ✅ S16 egress check: dial `127.0.0.1:1`, timeout = dropped, refused = open; at the start, in the health probe and in doctor (skipped as the admin user); attention `egress_open` with its dashboard text | §6.7, §19.3, C93 | done (2026-12-20, PR #58): doctor on the target: S16 ok |
| 5.3 | ✅ Certificate (C96, replaces the login keychain of C94): the installer makes its own certificate with `openssl` in `/usr/local/var/tidysafe-signing` and signs with it; then B3 once; the next update confirms that Full Disk Access survives (open item of 2.11g) | INSTALL-MAC A9, C94 | done (2026-12-20, PR #58): second install with the same certificate kept Full Disk Access (open item of 2.11g closed) |
| 5.3b | ✅ Shorter "once per Mac" (C96): the installer installs tools, Ollama and the model, switches on file ownership, creates the iCloud folder, sets the energy settings, fills in the archive ID, the user number and `ADMIN`, opens *Full Disk Access* on the screen; `mac-kit.ps1` copies the examples; INSTALL-MAC part A rewritten | C96 | done (2026-12-20, PR #58): installer run on the target; the steps for a fresh Mac (tools, Ollama, ownership, iCloud folder) were already done there and are tested by the next fresh install |
| 5.4 | ✅ On the target: install checklist App. J.1 and the go-live checks of §23.7: crash, kill switch, halted, unmounted volume, pf (§21.3: `curl` as `tidysafe` fails, UI through the tunnel works), tunnel; `doctor` green as both users | App. J.1, §21.3, §23.7 | coded (C100): `golive-check.sh`; `mac-test.ps1 -Tags integration,faultinject` green 2026-12-20; pf and S16 checked with 5.1, 5.2; first run 2026-12-20: 16/16, but check 4 passed "back" too early (fixed in the script) and showed `disk_low` for the missing disk (C101); second run with C101 installed, 2026-12-20: 16 passed, 0 failed, 0 skipped, no attention afterwards; done |
| 5.5 | Backups (§22.3): Time Machine to the NAS, everything included, last backup 2026-12-19 (checked by Claude); RestoreSafe backs up the archive drive (the user) | §22.3 | done (2026-12-19) |
| 5.6 | Release 1.0 (after M5b, decided by the user 2026-12-20); then `supervised` (INSTALL-MAC B5, write access of §22.5) for at least 2 weeks | §23.7 | open |
| 5.7 | `mode: live`, set by the user when the criteria of §23.7 are met | §23.7 | open |

## M5b — UI usability (before 1.0)

Spec: C103–C113, from the user's UI review of 2026-12-20 (mode: no switch in the page; rules
edited in the page, which widens I1 (f); folders by copying; the Mac installed, updated and its
settings edited from the PC app, no shell commands). SPEC-gui §18.6.

| # | Task | Spec | Status |
|---|---|---|---|
| 5b.1 | Dashboard as the start page: attention, *Waiting for you*, *New since your last visit*, *Mark as seen*; *File now*; menu Dashboard · Documents · Rules · Settings · Log; old addresses removed; PC app and manifest open `/` (with the new addresses of C110) | C103, C110, §18.5, §19.4, §20.4, §20.7 | done (PR #64) |
| 5b.2 | Folder to copy (`ui.archive_shown_as`) and **Copy** buttons for folders and commands | C104, C108 | done with 5b.1 (PR #64); folder also on Documents |
| 5b.3 | *Documents*: one row per inbox document, filters, sorting, CSV | C105 | done (PR #65) |
| 5b.4 | *Log*: categories, health now, last inbox check, *Technical* view | C106 | done (PR #65) |
| 5b.5 | Rules editor with Check and Save, `rules_edited`, commit | C107, §14.5 | done (PR #66) |
| 5b.6 | *Settings*: *Mode* section with the steps, lists one per line, wide sections | C108, C109 | done (PR #67) |
| 5b.7 | PC app: Mac kit embedded (`build.ps1`), maintenance runs with the embedded client and the password once per run, *Update the Mac…*, version check in setup | C111, §20.3.1 | done (PR #68) |
| 5b.8 | PC app setup: Mac address, admin name, host key fingerprint to compare; no `setup-ssh.ps1` for users | C112, §20.3 | done (PR #68) |
| 5b.9 | *Edit settings…* (Notepad, installer `--settings new`) and *Settings → Mode* steps | C113 | done (PR #69) |
| 5b.10 | INSTALL-MAC and README follow (no shell commands left for the user except Homebrew and the fingerprint at the Mac; *Review* → *Waiting for you*); the user tests in Chrome on the PC | — | done (PR: guides); the user tests all of M5b |

## M5c — Review of 2026-12-22 (before `supervised`)

Architecture, security, recognition and UI were reviewed on 2026-12-22 (based on PR #71).

| # | Task | Spec | Status |
|---|---|---|---|
| 5c.1 | Bugs: folders follow the year, rules use the learned folder, unknown and corrected senders, model checked before each document, recovery after a remount, SSH algorithms, dates with spaces | C115–C122 | coded; the user tests with M5b |
| 5c.2 | UI: column widths and scrolling, one look, words and paths, window 1000 × 900 | C128–C131 | coded; the user tests with M5b |
| 5c.3 | Model server as its own user `tidysafe-llm`; first the check whether it gets the GPU | C123, D34, App. K | coded: `deploy/launchd/tidysafe-llm.plist`, installer, S17 (the trial server got the GPU: 100 %); installed and tested with *Update the Mac…* |
| 5c.4 | Reading tools (Poppler, Tesseract, `sips`) in a file sandbox | C124, §9.1 | coded: `extract/sandbox.go` |
| 5c.5 | Self-test on the archive, then precedents, measured confidence | C127 (SPEC-testing §23.7), C125 (§10.9), C126 (§10.3, §10.4) | coded: `pipeline/evalarchive.go`, `precedent.go`, `llm/margin.go`, `dates/letterhead.go` |
| 5c.7 | Rules and settings edited the same way: buttons, Notepad, Mac password | C132, §14.5, §20.3.1 | coded: `pcsetup/rules.go`; the user tests with M5b |
| 5c.8 | Dates without a day, e.g. payslips | C133, §10.4, §7.2 | coded: `dates/date.go`, `rules/eval.go`, forms; the user tests with M5b |
| 5c.9 | Versions as dates, warning if the app is older than the Mac | C134, §4.4, §20.3.1 | coded: `version`, `pcsetup/version.go`, `scripts/version.ps1`; the user tests with M5b |
| 5c.6 | Smaller findings: doctor checks that the archive volume is encrypted (§21.1); delete cached text and page images of removed documents; the PC app warns if no anchor check succeeded for 24 h; the installer copied again before every maintenance run; counts for the next notification lost when the PC app is closed | — | open: each needs a spec change first |

C123–C127 are all implemented; their proposal is deleted (see [CHANGES.md](CHANGES.md)).

## M6 — Native interface (before the user's test of M5b)

One set of windows on the PC instead of web pages, console and Notepad (C136, C137). Each step is a patch of its own; the web pages worked until 6.9.

| # | Task | Spec | Status |
|---|---|---|---|
| 6.1 | `tidysafe policy get/check/put/value`, table of the settings that need the installer; the scripts read `policy.yaml` through the program | C136, §7.4, §17.2 | done |
| 6.2 | `install.sh --app`, protocol parser | C136, §20.3.2 | done |
| 6.3 | `pcgui` with `win32` and `widget` from RestoreSafe; maintenance window; *Update the Mac…* | C136, D35, §20.3.1 | done |
| 6.4 | `internal/wire`, `/v1/…` beside the pages, example files, `/preview`, `expect` | C137, SPEC-gui §18 | done |
| 6.5 | client; window with bars, Dashboard, Documents | C137, SPEC-gui | done |
| 6.6 | waiting document with live result and page images; document page | C137, SPEC-gui | done |
| 6.7 | create a rule, Rules, Settings, Log, *Open folder* | C137, SPEC-gui | done |
| 6.8 | editor for rules and settings; setup and uninstall in the window | C136, §20.3 | done |
| 6.9 | a token per PC; local port, web pages, password and Chrome removed | C137, D36, §6.5 | done |
| 6.10 | `SPEC-gui.md` replaces `SPEC-webui.md`; guides and checklist | C136, C137 | done |
| 6.11 | remove TidySafe completely: entry in the installed apps, *Remove TidySafe…*, `uninstall.sh --app` | C146, §20.3.3 | done |

## Refactoring before 1.0

[PLAN-refactoring.md](PLAN-refactoring.md): proposed 2026-12-23, waits for the user's decisions.

## Open inputs from the user

- The four questions in [PLAN-refactoring.md](PLAN-refactoring.md) section 9. SPEC §25 has no open question (checked at the start of M5).
