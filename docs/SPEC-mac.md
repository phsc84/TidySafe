| `rules_read` | – | `text`, `version`, `next_id` (§14.5, C132) |
| `rules_save` | `text`, `version` | `problems` [{line, text}], `rules`, `unchanged`, `commit`, `commit_failed`, `added`, `removed`, `changed` (§14.5, C132) |
| `eval_archive` | `from?` (year), `after?` (file_id), `llm?`, `sample?`, `list?` | documents, not_readable, no_date, outcomes, by_known, by_category, values, `list`, `next` (§23.7, C127, C263); `conflict` if the model is to be asked and is not available |
# TidySafe — Specification: Deployment, configuration, operations and CLI on the Mac

Part of the TidySafe specification; overview, decisions and invariants: [SPEC-core.md](SPEC-core.md); which file holds which section: [README.md](README.md). Section and appendix numbers are global across all files.

---

## 6. Deployment and privilege model (Mac)

### 6.1 Principals

| Principal | Role |
|---|---|
| `root` | Installs the binary, LaunchDaemon, pf anchor and sshd config |
| `tidysafe` | Non-admin, shell `/usr/bin/false`, hidden. Runs the daemon. |
| `tidysafe-tunnel` | Non-admin, shell `/sbin/nologin` (§20.2, C74), hidden, no home content except `.ssh/authorized_keys`. Used only for the SSH tunnel (§20). |
| `tidysafe-llm` | Non-admin, shell `/usr/bin/false`, hidden, member of no other group. Runs the model server (App. K, D34). |
| Admin user | Owns `/usr/local/etc/tidysafe`; uses the CLI; signed in to iCloud; runs the ingest LaunchAgent in its GUI session. UID in `control.allowed_uids`. |
| Group `tidysafe` | `tidysafe` and the admin user (**not** `tidysafe-tunnel`) |

### 6.2 Directories and permissions

| Path | Owner:group | Mode |
|---|---|---|
| `/usr/local/bin/tidysafe` | root:wheel | 0755 |
| `/usr/local/etc/tidysafe/` | admin:tidysafe | 0750 |
| `/usr/local/etc/tidysafe/policy.yaml` | admin:tidysafe | 0640 |
| `/usr/local/var/tidysafe/` (socket dir) | tidysafe:tidysafe | 0750 |
| `/Volumes/Data/tidysafe/inbox` | tidysafe:tidysafe | 0770 (the ingest agent writes as the admin user via group `tidysafe`, §22.4) |
| `~admin/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload` (+ `_ingested/`) | admin (managed by iCloud) | default; set to "Keep Downloaded" |
| `~admin/Library/LaunchAgents/local.tidysafe.ingest.plist` | admin | 0644 |
| `/Volumes/Data/tidysafe/review`, `/duplicates` | tidysafe:tidysafe | 0750 |
| `/Volumes/Data/Archive` (`archive_root`) | tidysafe:tidysafe | 0770 + inherited ACL for group `tidysafe` (§22.5), so the admin user can change it via SMB |
| `/Volumes/Data/Archive/.tidysafe-root` | admin:tidysafe | 0640, `chflags hidden,uchg` (not visible on the share, protected against accidental deletion) |
| `/Volumes/Data/Archive/.tidysafe-probe/` | tidysafe:tidysafe | 0750, `chflags hidden` |
| `/Users/tidysafe/rules` | tidysafe:tidysafe | 0750 |
| `/Users/tidysafe/state` | tidysafe:tidysafe | 0700 |
| `/Users/tidysafe/state/secrets.yaml` | tidysafe:tidysafe | 0600 |
| `/Users/tidysafe-tunnel/.ssh` | root:wheel | 0755 |
| `/Users/tidysafe-tunnel/.ssh/authorized_keys` | root:wheel | 0644 |
| `/etc/ssh/sshd_config.d/tidysafe.conf` | root:wheel | 0644 |

`authorized_keys` is owned by root, so the tunnel user cannot change its own restrictions. sshd's `StrictModes` accepts root ownership.

### 6.3 State directory

```
state/
  tidysafe.db, tidysafe.db-wal, tidysafe.db-shm     # index (rebuildable)
  halt.json                          # present = halted
  audit/YYYY-MM.jsonl, audit/.lock, audit/torn/
  cache/text/<file_id>.txt.gz        # rebuildable
  cache/preview/<file_id>/<n>.png    # disposable
  cache/preview/<file_id>/words.json # disposable; the words on these pages with their places (§9.2)
  tmp/                               # cleaned at start
  log/tidysafe.log, log/launchd.err
  secrets.yaml
  sender.key                         # HMAC key for IBAN sender keys (§10.8), 0600
```

**What stays of a document that is gone** (C149): the text, the page images and the words on them are as private as the document. They are deleted at once when it is purged from the bin (§12.8), and otherwise 30 days after the document has disappeared: deleted in the archive (§12.7), vanished from review, or taken out of the inbox. Until then it may only have been moved for a while. The daemon looks for such files at the start and once a day, in every mode; a text whose document the index does not know goes by its own age. If the inbox itself is missing, nothing is concluded from it.

### 6.4 LaunchDaemon

See App. F. `SIGTERM` → finish the current step (max 30 s), log `daemon_stopped`, exit 0. `SIGHUP` → reload.

### 6.5 Secrets

`secrets.yaml` (0600, owner `tidysafe`):

```yaml
pc_tokens:
  - { name: "PC-NAME", sha256: "9f…", created: "2026-12-27T09:12:00Z" }
```

- One token per paired PC (C137): 32 random bytes, base64url, prefix `ts_`. Only its SHA-256 is stored: 256 random bits cannot be guessed, so no slow hash is needed.
- `sudo -u tidysafe tidysafe secrets set pc-token NAME [--policy PATH]` creates the token of this PC, or replaces it, and prints it **once**, for the installer. `NAME` has 1–32 characters of `[A-Za-z0-9_-]`; the installer takes the name of the PC (§20.2 step 5). `secrets list` shows names and dates, `secrets remove pc-token NAME` shuts one PC out.
- The daemon reads the file for every check, so a removed token stops working at once.
- The daemon refuses to start if the mode is not 0600 or the owner is not `tidysafe` (also for symlinks and non-regular files, and for a malformed entry). A missing file or no token is allowed: then nobody can use the interface. The same checks of mode and owner apply to `state/sender.key` (32 bytes), which is created once at first start and never replaced.

### 6.6 Installation

The full checklist is in Appendix J.1 (`SPEC-mac.md`).

### 6.7 Startup checks (also `tidysafe doctor`, read-only)

| ID | Check | On failure |
|---|---|---|
| S1 | Policy loads strictly and validates | refuse start |
| S2 | Paths absolute, canonical, non-overlapping | refuse start |
| S3 | inbox, review, duplicates, archive_root share one `st_dev`; `statfs` type is `apfs`; the volume honors ownership (not mounted with "Ignore ownership on this volume", `MNT_IGNORE_OWNERSHIP`), because §6.2 separates the users by owner and group | refuse start |
| S4 | `.tidysafe-root` is a regular file (not a symlink) whose content, trimmed, equals `paths.archive_root_id` (case-insensitive: `uuidgen` prints uppercase); every folder of `paths.archive_folders` exists and is not a symlink; outside `dry_run` the daemon's user can write into them (C51) | refuse start |
| S5 | No-replace rename probe in `state_dir/tmp` and `archive_root/.tidysafe-probe/` returns `EEXIST` on collision, leaves both files intact, and succeeds onto a free name; the probe removes only its own files (`mutate.Probe`) | refuse start |
| S6 | `tidysafe` cannot write `policy.yaml`, its directory or the kill-switch directory (`faccessat` `W_OK`) | refuse start |
| S7 | Journal lock acquired; chain tail verifies; tail equals `index.meta` | halted |
| S8 | Tool paths exist, are executable and not writable by `tidysafe` | refuse start |
| S9 | `secrets.yaml`, if it is there: mode and owner correct, every entry well-formed (§6.5) | refuse start |
| S10 | `rules_repo` is a git repo without remotes; `state_dir`, `rules_repo` and the policy dir are not inside a git tree with a remote. A git file that cannot be read fails the check, because a remote cannot be ruled out | refuse start |
| S11 | LLM endpoint reachable and model present (`Provider.Info`); a configured digest pin matches | attention `llm_unavailable` |
| S12 | Rules file valid | refuse start (keep old rules on reload) |
| S13 | `ui.bind` host is exactly `127.0.0.1` with a fixed port | refuse start |
| S14 (`doctor` only) | Tunnel files, read without running a program: `/Users/tidysafe-tunnel/.ssh/authorized_keys` and `/etc/ssh/sshd_config.d/tidysafe.conf` are regular files of root that group and others cannot write; every key line starts with the restriction prefix of App. H for the port of `ui.bind`, and there is at least one; the `Match User tidysafe-tunnel` block has the values of App. H (first value counts, as in sshd) and a `ClientAliveInterval`; `/etc/ssh/sshd_config` includes `sshd_config.d/*`; no other drop-in has a `Match` block, or cannot be read. Skipped while no PC is paired (no `authorized_keys`). The installer's `sshd -T` check (§20.2) stays the authoritative one. | doctor warning |
| S15 (`doctor` only, run as the admin user) | Ingest: the LaunchAgent file `~/Library/LaunchAgents/local.tidysafe.ingest.plist` exists, `ingest.source` is readable (iCloud Drive access granted), `_ingested/` is writable or creatable, the inbox is writable via group `tidysafe`, and the daemon reports the agent as running with a readable source and able to work (`status`). Skipped when ingest is off or the user's home does not hold `ingest.source` (doctor run as the daemon user). A file that cannot be read for lack of permission is never reported as missing: the result is "not checked as uid <n>: run doctor as the admin user" (the admin user's `~/Library` is private, so the daemon user cannot see the LaunchAgent file, C88). | doctor warning |
| S16 | Egress firewall active (App. G, C93): a TCP connection to `127.0.0.1:1` (no listener) is dropped by pf and times out after 2 s; "connection refused" means the packet got through, so pf or the anchor is not active. Checked by the health probe (component `egress`) and by doctor; run as the admin user, doctor skips it (C91). The attention item is raised after 10 minutes, so that a restart (pf entry every 5 minutes, App. G) raises none | attention `egress_open` |
| S17 | The process listening on the port of `classification.llm.endpoint` belongs to the user `tidysafe-llm` (C123). The owner comes from the kernel's list of sockets (`sysctl net.inet.tcp.pcblist_n`), which every user can read, so no program is run. Nobody listening is S11's finding, not this one's. Checked by the health probe (component `llm_user`) and by doctor as either user. The attention item is raised after 10 minutes, so that an installation raises none | attention `llm_not_isolated` |

**How the checks run** (M0.10). The daemon runs S2–S13 before it opens the journal and refuses to start, listing every failed check; S7 is the tail check of §15.4 when the journal is opened, S11, S16 and S17 are reported by the health probe and never refuse the start. `tidysafe doctor` runs the same checks without starting anything and is meant to run as the daemon user (`sudo -u tidysafe tidysafe doctor`): S6, S8 and S9 are about that user and are skipped as root. Run as the admin user (a uid in `control.allowed_uids`), doctor skips S5–S10 and S16 with "not checked as uid <n>: run doctor as the daemon user": the state directory is private to the daemon user and the checks are about that user (C91). The daemon never skips them. Its only writes are the S5 probe files, which it removes again. Its last line reports the daemon: "daemon: running"; "daemon: not running" if nothing answers on the control socket; and, when the user may not ask it (`control.allowed_uids`, which holds the admin user, not the daemon user), "daemon: status only for the admin user (uid <n> may not ask)" instead of an error (C88). S7 in doctor is read-only (no journal lock): the index tail must be a record of the journal and not ahead of it. Until the rule engine exists (M1), S12 checks that `rules.yaml` is a regular file with `version: 1` and a `rules` list. S14 and S15 read files and the daemon's `status` and run no program (§25 question 3, decided in M4.7, C71): `sshd -T` needs root and `launchctl` would need `os/exec` outside `extract` and `rulesrepo` (§5.1). So `sudo -u tidysafe tidysafe doctor` checks S14, and `tidysafe doctor` as the admin user checks S15. Doctor exits 1 if any check fails.


---

## 7. Configuration

### 7.1 `policy.yaml` reference

Strict decoding: unknown keys are errors. The full example is in Appendix C. **Order** (C269): the file is sorted by how often its owner changes something: 1. operation (`runtime`), 2. what is the owner's own (`accounts`, `clients`, `contracts`, `payments`), 3. where documents go (`categories`, `name_templates`), 4. how a document is processed (`ingest` to `archive_sync`), 5. display and warnings, 6. what the installer needs (`paths`, `control`, `secrets`). The program does not depend on the order. The keys of `ingest` are in §22.4.2. The installer takes out the settings of the former web pages (`ui.username`, `ui.ssh_host`, `ui.api`; C150) and the former settings of the uploads (`ingest.scan_interval`, `ingest.stable_after`; C230), and says so in its overview.

| Key | Type | Default | Constraint |
|---|---|---|---|
| `version` | int | — | `3` |
| `runtime.mode` | enum | `dry_run` | `dry_run \| supervised \| live` |
| `runtime.scan_interval` | duration | `10s` | 10s–10m; how often the daemon looks into the inbox and the ingest agent into the upload folder (C230) |
| `runtime.stable_after` | duration | `20s` | 10s–30m; a file is taken when it has not changed for this long, in both places and in the archive (C230) |
| `runtime.max_files_per_run` | int | 50 | 1–500 |
| `runtime.max_file_size_mb` | int | 100 | 1–500 |
| `runtime.max_moves_per_hour` | int | 60 | 1–1000 |
| `runtime.circuit_breaker.consecutive_errors` | int | 5 | 1–50 |
| `runtime.kill_switch_file` | path | — | absolute, canonical, not inside a root; dir not writable by `tidysafe` (startup check) |
| `runtime.min_free_disk_mb` | int | 2048 | ≥ 100 |
| `accounts` | map IBAN→label | `{}` | valid IBAN; label passes the sanitizer unchanged |
| `clients` | map number→label | `{}` | own client numbers at banks as printed on their documents: 5–20 digits, with `.`, `-` or space between them, unique; label not empty (§10.8) |
| `contracts` | map number→label | `{}` | numbers of contracts, cards and insured persons as printed: at least 5 digits, at most 30 letters and digits, with `.`, `-` or space between them, unique; label not empty; several numbers with one label are one contract (§10.8, C264) |
| `payments` | map name→`bank`\|`card` | `{}` | payment methods as they stand in invoice names (one part between `_`, §11); needed by a name template with `{payment}` |
| `categories.<id>.tax_year` | bool | false | `{year}` of the folder is the year the document is about (§7.5, C58) |
| `categories.<id>.separate_by` | enum | — | `account` (needs `accounts`) or `client` (needs `clients`): each own account or client has its own folder (§10.8, C42) |
| `categories.<id>.{dir,template,label,description}` | | — | id `^[a-z][a-z0-9_]{1,31}$`; dir relative with `{year}`/`{month}` only; description required, ≤ 300; label passes the sanitizer unchanged (§11; it is inserted into file names); template is a key of `name_templates` |
| `categories.<id>.precedence` | int | — | 1–999, unique; lower = preferred when several categories fit (§7.5) |
| `categories.<id>.signal_terms` | []string | `[]` | ≤ 30 terms of ≤ 60 chars; matched case-folded in `text_head` (§7.5, §10.8) |
| `name_templates.<id>` | string | — | known placeholders (§11); the text outside placeholders has no `/`, `\` or NUL, and the template does not start with `.` |
| `file_types` | []enum | `[pdf,jpeg,png,tiff,heic]` | |
| `ignore_patterns` | []regex | see App. C | RE2, on the base name |
| `extraction.timeout` | duration | `60s` | 5s–10m |
| `extraction.pdf_text_min_chars` | int | 80 | 0–10000 |
| `extraction.ocr.{enabled,languages,max_pages,dpi}` | | `true,[deu,eng],10,300` | pages 1–50, dpi 150–600; languages non-empty when enabled, each a tesseract code `^[a-z]{3}(_[a-z]+)?$` |
| `extraction.text_head_chars` | int | 2000 | 200–10000 |
| `extraction.qr_bill.enabled` | bool | false | |
| `extraction.date_window.{past_years,future_days}` | int | 20, 31 | ≥ 0 |
| `classification.testset_dir` | path | "" | |
| `classification.archive_match.enabled` | bool | true | §10.8 |
| `classification.archive_match.min_issuer_chars` | int | 5 | 3–40 |
| `classification.archive_match.ambiguity_lookback_days` | int | 760 | 31–3650 |
| `classification.llm.enabled` | bool | true | |
| `classification.llm.provider` | enum | `ollama` | `ollama \| openai_compat` |
| `classification.llm.endpoint` | URL | `http://127.0.0.1:11434` | host MUST be loopback; for `openai_compat` the base URL with or without `/v1` |
| `classification.llm.model_digest` | string | "" | optional pin (required in practice for `openai_compat`, which reports none) |
| `classification.llm.disable_thinking` | bool | `true` | `ollama` only: sends `think: false` to reasoning models |
| `classification.llm.max_tokens` | int | 512 | 64–4096 |
| `classification.llm.model` | string | — | required while `classification.llm.enabled`; no cloud model (`…:cloud`, `…-cloud`; C119) |
| `classification.llm.{temperature,seed,num_ctx}` | | `0, 42, 8192` | temperature ≥ 0; num_ctx 2048–131072 |
| `classification.llm.timeout` | duration | `120s` | 10s–10m |
| `classification.llm.max_input_chars` | int | 6000 | 500–50000 |
| `classification.llm.auto_file.{enabled,min_confidence,categories,min_prior_approvals}` | | `false,0.85,[],3` | min_confidence 0–1; categories exist; approvals ≥ 1 |
| `archive_sync.old_folders` | []string | `[]` | names of folders the user moves old documents to, e.g. `_old` (§12.7) |
| `archive_sync.enabled` | bool | true | §12.7 |
| `archive_sync.interval` | duration | `15m` | 1m–24h |
| `archive_sync.learn` | bool | true | learn from moves and renames |
| `archive_sync.max_missing_ratio` | float | `0.2` | 0.01–1; above it, with at least 5 files missing, nothing is recorded |
| `archive_sync.ignore_patterns` | []regex | `['^Thumbs\.db$', '^desktop\.ini$', '^~\$', '^\.DS_Store$', '^\._']` | RE2, on the base name |
| `ui.bind` | host:port | `127.0.0.1:8484` | host must be `127.0.0.1` (S13, D2) |
| `ui.timezone` | IANA | `Europe/Zurich` | display, date window; `Local` is not accepted |
| `ui.mask_sensitive` | bool | true | §18.8 |
| `ui.archive_shown_as` | string | `""` | `archive_root` as the user sees it, e.g. `M:\Archive` (then shown with `\`); for display, the folder to copy (C104) and *Open folder* (§18.7); `""` = the path on the Mac |
| `ui.since.max_rows` | int | 500 | 50–5000 rows per page of *New since your last visit* |
| `ui.since.refresh_seconds` | int | 60 | 0 (off) or 15–3600; the Dashboard loads itself again (§18.6.1) |
| `attention.archive_unavailable_after` | duration | `15m` | |
| `attention.llm_unavailable_after` | duration | `1h` | |
| `attention.review_older_than` | duration | `168h` | marks old review items as a warning |
| `paths.inbox/review/duplicates/archive_root/state_dir/rules_repo` | path | — | absolute, canonical (cleaned, no trailing `/`, NFC; symlinks are checked at startup), non-overlapping |
| `paths.archive_root_id` | uuid | — | equals `.tidysafe-root` |
| `paths.archive_folders` | []string | `[]` | names of folders directly in `archive_root` (one segment, rules of §11.1 `dir`); `[]` = the whole `archive_root`. Every `categories.<id>.dir` begins with one of them. TidySafe reads, files and learns only there (C41); compared NFC and case-insensitively |
| `paths.tools.{pdfinfo,pdftotext,pdftoppm,tesseract,git,sips}` | path | — | absolute |
| `control.socket` | path | `/usr/local/var/tidysafe/control.sock` | |
| `control.allowed_uids` | []int | — | non-empty, no 0 |
| `secrets.file` | path | `<state_dir>/secrets.yaml` | |

### 7.2 `rules.yaml` grammar

```yaml
version: 1
rules:
  - id: r-0001                    # ^r-\d{4,}$, unique
    enabled: true
    priority: 100                 # 0..10000, lower first
    match: <node>
    set: { category: <id>, issuer: <label> }
    date: { regex: <re2, exactly 1 capture group>, format: <go layout> }   # optional
    meta: { created_at: <rfc3339>, created_by: review|manual, origin: <rv-id or "">, note: <≤200> }
```

```
node     := { all: [node, ...] } | { any: [node, ...] } | { not: node } | leaf
leaf     := { field: <field>, <operator>: <value> }   # exactly one operator key
field    := text | text_head | filename | ibans | qr_iban | qr_creditor
operator := contains | contains_any | equals | regex
```

| Operator | On string fields | On `ibans` (set) |
|---|---|---|
| `contains` | `casefold(N(value))` is a substring of `casefold(field)` | membership of the normalized IBAN |
| `contains_any` | any element as `contains` | any element |
| `equals` | `casefold(N(value)) == casefold(field)` | invalid |
| `regex` | RE2 on the normalized field, original case | invalid |

- Absent `qr_*` fields never match; `not` on them is true.
- Limits: ≤ 1000 rules; ≤ 32 nodes per rule; depth ≤ 4; regex ≤ 512 bytes; `contains_any` ≤ 50 items of ≤ 200 chars.
- Details (M1.5): `enabled` and `priority` are required (a missing `enabled` does not silently disable a rule); an empty node (e.g. `all: [ - ]`) is invalid; values of `contains`, `contains_any` and `equals` are whitespace-collapsed, NFC and case-folded like the field; IBAN values are compared without spaces in uppercase. A date `format` is also tried in its zero-padded or unpadded variant (`02.01.2006` ↔ `2.1.2006`); the rule engine returns the distinct dates and the caller applies the date window before counting them (§10.1, §10.4).
- **Months** (C133): a `format` without a day gives a date without a day (§10.4). A name of a month in the capture is read in German or English (the names of §10.4) where the format has `January` or `Jan`. Example for a payslip: `date: { regex: '(?i)abrechnungsmonat:\D{0,80}?(\p{L}+ \d{4})', format: "January 2006" }`.

### 7.3 Rule validation

1. Schema and limits hold; IDs unique; category exists; regexes compile. The date regex has exactly one capture group, and `format` must round-trip `2.1.2006`, or `January 2006` if it has no day (C133).
2. `issuer` matches `^[\p{L}\p{N} ._&+'’-]{1,40}$` (`+` and the apostrophe: C268).
3. New rules: origin check and impact analysis (§14.3).
4. Appends: the byte-prefix check (§14.4).

### 7.4 Reload

Triggers: `SIGHUP`, the socket `reload` command, or a changed mtime/size of `policy.yaml` or `rules.yaml` (polled per scan).

- Validation is complete before anything changes; the swap happens between files.
- An invalid config keeps the old one and logs `config_rejected` (attention item).
- `paths.*`, `control.*`, `secrets.file` and `ui.bind` are read only at start: a reload that changes them is rejected (`config_rejected`, "restart required") and the old policy stays active.
- A change of `runtime.mode` to `supervised` or `live` without write access to the archive folders is rejected with the hint to run the installer (C51).
- Every load logs `config_loaded`; a mode change also logs `mode_changed`.
- Every other setting counts from the next file on, `scan_interval` from the next scan on (C178). A part of the daemon that keeps a setting for itself gets it again with every reload (`applySettings`).

**Settings that need the installer** (C136). The daemon takes every other setting over by itself. The list is a table in `internal/config`; a test fails if a key of §7.1 is missing there.

| Setting | Why |
|---|---|
| `runtime.mode` between `dry_run` and another mode | write access to the archive is given or taken away (C51) |
| `paths.*`, `control.*`, `secrets.file`, `ui.bind` | read only at start; `ui.bind` also stands in the firewall and SSH rules |
| `classification.llm.provider`, `.model`, `.model_digest` | the model must be in the folder of `tidysafe-llm` and is pinned there (C119, C123) |
| `ingest.source` | the folder may have to be created |

### 7.5 Categories

**Initial set** (App. C):

| ID | Meaning | Folder | Template | Label | Precedence |
|---|---|---|---|---|---|
| `steuern` | Tax statements and all tax-relevant documents: tax returns, assessments, tax invoices, salary statements (Lohnausweis), bank tax statements (Steuerauszug, Zins-/Vermögensausweis), donation receipts, other documents issued for tax purposes | `Steuern/{year}` | `document` | Steuerdokument | 10 |
| `versicherung` | Insurance documents: policies, premium invoices, benefit statements, insurer correspondence | `Versicherungen/{year}` | `document` | Versicherung | 20 |
| `kreditauszug` | Bank credit statements: loan and mortgage statements from banks (**not** credit cards) | `Bank/Kredite/{year}` | `statement` | Kreditauszug | 30 |
| `kontoauszug` | Bank account statements | `Bank/Kontoauszuege/{year}` | `statement` | Kontoauszug | 40 |
| `rechnung` | Invoices and bills, **including credit card statements**, not covered by a more specific category | `Rechnungen/{year}` | `document` | Rechnung | 90 |

**Example only:** the user's own set (C58, §25 question 1) has more categories, among them five for tax documents with `tax_year: true`. The mechanism (IDs, precedence, templates) is final.

**Overlaps.** One document gets exactly one category. If several fit, the category with the lowest `precedence` wins. Examples:

- an insurance premium invoice → `versicherung`;
- a bank's annual tax statement → `steuern`;
- a loan interest statement → `kreditauszug`;
- a credit card statement → `rechnung`;
- a utility bill → `rechnung`.

Precedence is applied in three places:

1. **LLM:** the category list in the user message is sorted by precedence, and the prompt instructs the model to choose the first fitting category (§10.2, App. E).
2. **Rules:** rules carry their own priorities. When a draft is created from a review item, the user's chosen category is used as is.
3. **In the window:** the category select is sorted by precedence and shows each description as help text.

**Signal terms.** A category may list `signal_terms`: words that are typical for it and rare elsewhere (App. C). They are used by the archive match (§10.8 step 5) and by the auto-file gate of the model (§10.7, C255), only to ask instead of filing: a document from a sender whose references are all `kontoauszug` is not filed by the archive match if its `text_head` contains a `steuern` signal term such as "Steuerauszug". It goes to the LLM and to review instead, so the first document of a new kind from a known sender is never filed silently. Signal terms are a guard, not a classifier; keep them short and specific.

**Tax year** (C58). A category with `tax_year: true` uses the year a document is **about** for `{year}` in its folder: a salary certificate about 2025, dated January 2026, goes into 2025. The document states its year by a word like *Steuerjahr*, *Jahr* or *Lohnausweis* with a year, a period from 1 January to 31 December, or *per 31.12.*, at its beginning. It counts if it is the year of the date or the year before; otherwise, and if the document names several years, the year of the date is used. Folders set or moved by the user are learned with the same year. `{date}` in the name stays the document's date.

**Extending the set** is a user action in `policy.yaml`. Add an entry with a new, never-used ID, a folder, a template, a label, a description and a unique precedence, then reload (§7.4).

- Existing archived files are not moved or renamed.
- Removing or renaming a category ID is rejected while a rule references it, also a disabled one (rules validation fails, the old config stays active, and attention item `config_rejected` is raised). If `rules.yaml` is changed already and fits the new categories, the policy is accepted and the rules are read again. A refused policy is looked at again after the rules have changed (C183).
- Archived files keep their folder. The index keeps the old ID as a plain string. No new document is filed like them, but they still show who the sender is and that it sends several kinds of documents (SPEC-pipeline §10.8, C184, C252).
- After adding categories, the evaluation set SHOULD be extended and `tidysafe eval` re-run (§23.8).


---

## 17. Control socket and CLI

### 17.1 Protocol

- Unix stream socket, NDJSON, ≤ 512 KiB (`rules_save` carries the whole `rules.yaml`, C132), one request per connection.
- Peer UID from `LOCAL_PEERCRED`, checked against `allowed_uids`.

```json
{"id":"c1","cmd":"undo","args":{"target":"1045"}}
{"id":"c1","ok":true,"result":{"review_id":"rv-000231","seq":1201}}
{"id":"c1","ok":false,"error":{"code":"halted","message":"daemon is halted (circuit_breaker)"}}
```

| `cmd` | args | result |
|---|---|---|
| `status` | — | mode, halted, kill_switch, last_run, counts, attention[], unseen_notable, last_seq/hash, fingerprint |
| `run_once` | `dry_run?` | run_id, counts |
| `reload` | — | fingerprint |
| `resume` | — | — |
| `undo` | `target` (seq or file_id) | review_id |
| `retry` | `file_id` | — |
| `reindex` | — | last_seq |
| `index_archive` | `limit?`, `rekey?`, `after?` | hashed, duplicates_found, moved, removed, added, imported, rekeyed, skipped, errors, `next` |
| `resolve` | `review_id`, `action`, `values?`, `version` | seq |
| `ingest_hello` | `version`, `source_ok` | `open[]` (ingest intents without result: `intent_seq`, `src_name`, `dst_name`, `size`, `file_id`, `duplicate`, `known`), `config` (`inbox`, `source`, `done_subdir`); refused with `halted`/`kill_switch` |
| `ingest_intent` | `src_name`, `size`, `file_id`, `dst_name` | `accepted` (bool), `intent_seq`, `known`; refused with `halted`/`kill_switch` |
| `ingest_result` | `intent_seq`, `status`, `dst_name?`, `done_path?`, `error?` (a short code) | seq |
| `ingest_deferred` | `src_name`, `reason` | — (deduplicated by the daemon) |
| `ingest_heartbeat` | `pending`, `not_downloaded`, `left?` (counts), `blocked?` (bool), §22.4.3 | `hello` (bool: say hello again), `discard[]` (`done_path`, `file_id`; at most 100, §22.4.7); not journaled, kept in memory |
| `ingest_discarded` | `done_path`, `status` (`trashed`, `missing`, `changed`, `failed`) | — |
| `ingest_wait` | `max_ms` (1–30000) | `look` (bool); answered when the time is up, or at once if the user asks for a look (§22.4.3, C236); beside the worker, not journaled |

Errors: `bad_request`, `forbidden`, `not_found`, `conflict`, `halted`, `kill_switch`, `busy`, `timeout`, `internal`, `not_implemented` (a command this version does not know).

Details (M0.8, `internal/control`):
- The peer UID is checked **before** the request is interpreted; an unknown peer gets `forbidden` and learns nothing else. User commands are journaled with `actor_id: uid:<n>`.
- Requests and `args` are decoded strictly (unknown keys → `bad_request`); identifiers are validated (`seq`, `file_id` 64 hex, `rv-` + 6 digits). Error messages contain codes and identifiers only; an unexpected handler error is reported as `internal` without its text.
- The socket is created with mode 0660 in the 0750 `tidysafe:tidysafe` directory (§6.2), so the admin user can connect through group `tidysafe`; the UID check is the authorization. At start a stale socket (nobody answers) is replaced, a live one means another daemon runs (refuse start), and any other file at the path is never removed.
- `index_archive` (M2.5) works for about 20 s per call, in path order, and answers with `next`, the path to pass as `after` in the next call (empty = done). Between two calls the worker serves the inbox and other commands. `limit` counts newly hashed files. The CLI repeats the call until the archive is done and adds up the counts; it can be interrupted and started again at any time. `moved` and `removed` count what the reconciliation (§12.7) found at the start of the first call.
- Ingest commands (M2.10) answer `conflict` while `ingest.enabled` is false, and `ingest_intent` before the first hello. Names must be single path segments. `ingest_result` is accepted once per intent, also while halted, because it reports what has already happened. `status` shows `ingest` {running, source_ok, pending, not_downloaded, left, blocked}, null if disabled.
- Read and write deadlines are 10 s each; the handler gets 60 s (§5.2) before `timeout`.

### 17.2 Commands

```
tidysafe daemon [--policy PATH]
tidysafe doctor [--policy PATH]
tidysafe status [--json]
tidysafe stop | tidysafe resume
tidysafe run --once [--dry-run]
tidysafe undo <seq|file_id>
tidysafe retry <file_id>
tidysafe reindex
tidysafe index-archive [--limit N] [--rekey]   # hash archive files, extract sender keys, import references (§10.8)
tidysafe verify-log [--audit-dir DIR] [--from YYYY-MM] [--anchor SEQ:HASH ...] [--anchors-file PATH]   # journal: state_dir/audit, or --audit-dir
tidysafe rules check [FILE | --json]
tidysafe rules get | rules put   # rules.yaml as JSON on stdout / from stdin, for Edit rules… of the PC app (C132)
tidysafe policy get | policy check | policy put   # policy.yaml as JSON, for Edit Mac settings… of the PC app (C136)
tidysafe policy value [--policy PATH] KEY   # one setting as text, for install.sh (C136)
tidysafe secrets set pc-token NAME | list | remove pc-token NAME [--policy PATH]   # the tokens of the PCs (§6.5)
tidysafe eval --testset DIR [--model NAME] [--thinking on|off] [--max-tokens N] [--rules FILE] [--list] [--json OUT]
tidysafe eval --archive [--from YEAR] [--llm] [--sample N] [--list] [--json OUT]   # self-test on the archive (§23.7, C127, C263)
tidysafe llm-check [--policy PATH] [--provider P] [--endpoint URL] [--model NAME] [--file TEXT]   # development helper; settings from the policy (default: the example policy), flags override
tidysafe ingest [--policy PATH]   # ingest agent, runs as the admin user (LaunchAgent, §22.4)
tidysafe version
tidysafe internal-exec ...        # hidden
```

`tidysafe stop` creates the kill-switch file (`O_EXCL`, 0640, timestamp and user) without needing the daemon. `tidysafe resume` removes it, then sends `resume`.

Every command that needs the policy (socket path, kill-switch path, state directory) accepts `--policy PATH` (default `/usr/local/etc/tidysafe/policy.yaml`). Answers of the daemon map to §17.3: not reachable → 3, `forbidden` → 4, `halted`, `kill_switch` and `conflict` → 6, `bad_request` and `not_implemented` → 2, others → 1.

**`policy`** (C136) is run by the admin user, who owns `policy.yaml`; the daemon still cannot write it (I6). JSON on stdin and stdout, at most 512 KiB, unknown fields refused.

| Command | In | Out |
|---|---|---|
| `policy get` | — | `text`, `version` (sha256 of the file) |
| `policy check` | `text` | `problems` [{`line`, `key`, `text`}]; `line` is 0 if there is none, e.g. for a missing key. Without problems also `mode` (`runtime.mode` of the text), `changed` and `needs_installer` [keys]: what a save would change. Writes nothing |
| `policy put` | `text`, `version` | `problems`, or `needs_installer` [keys], or `changed` [keys], `saved` and `applied` |
| `policy value KEY` | — | the value as text; a list with one entry per line, a map its values |

`policy put`: (1) the file is no longer `version` → `conflict`, exit 6. (2) Parse and validate as the daemon does, and the rules in force against the new categories; an unknown `runtime.mode` is a problem here, not `dry_run` (I8), because somebody can correct it. (3) A changed setting of the table in §7.4 → `needs_installer`; nothing is written. (4) Otherwise the old file is kept as `policy.yaml.<date>`, the new one replaces it atomically with the same owner, group and mode (§6.2), and `reload` is sent. (5) The daemon refuses → the old file is put back and the reason is a problem. The daemon does not answer → the file stays, `applied` is false.

**`rules check --json`** (C136) reads {`text`} and answers with `problems` [{`line`, `text`}], `rules` and `next_id`, as `rules put` checks (§14.5); it saves nothing and does not need the daemon.

`eval --thinking` overrides `classification.llm.disable_thinking` (`on` = thinking enabled) and `--max-tokens` overrides `classification.llm.max_tokens` for that run only; both are recorded in the eval report.

### 17.3 Exit codes

| Code | Meaning |
|---|---|
| 0 | ok |
| 1 | error |
| 2 | usage |
| 3 | daemon not reachable |
| 4 | forbidden |
| 5 | verification failed |
| 6 | refused by state |


---

## 22. Operations

### 22.1 Failure handling

| Condition | Behavior |
|---|---|
| LLM server down | rules continue; LLM files deferred; attention after the threshold |
| Archive missing / marker mismatch | no moves; defer; attention; never create `archive_root` |
| Disk low | no moves; attention |
| Corrupt or encrypted PDF | review `extraction_failed` |
| Crash | launchd restart → torn-tail repair → recovery |
| Halted | `tidysafe resume` only |
| SQLite corrupt | halted → `tidysafe reindex` |
| Mac unreachable from the PC | the PC app shows *Offline* in its tray icon within about 2 minutes and a balloon after 10, and reconnects by itself (§20.4) |
| Clock jump | `seq` authoritative; monotonic clock for the rate limit; journal files never go back a month (SPEC-pipeline §15.3); a bin that seems due waits an hour (§12.8) |

### 22.2 Operational log

`log/slog` JSON to `state/log/tidysafe.log`, rotated at 10 MiB × 5. Debug via `TIDYSAFE_DEBUG=1`. It contains no document text, issuers or IBANs: `file_id` and codes only. Five files in all: `tidysafe.log` and `tidysafe.log.1` … `.4` (oldest dropped). If the file cannot be opened or written, the daemon logs to stderr (launchd: `log/launchd.err`) and keeps running; the log directory is created only below an existing `state_dir`. A refused start is also printed on stderr.

### 22.3 Backups and extensions

TidySafe makes no backups itself (D33). Two independent copies:

| Copy | Tool | Covers | Where it is described |
|---|---|---|---|
| 1 | **Time Machine** on the Mac | everything: settings, rules repo, `state/` (journal, `sender.key`, `secrets.yaml`), TidySafe's own folder, the archive | `GUIDE-install.md` Part D (check that nothing is excluded) |
| 2 | **RestoreSafe** on the PC | the archive, through the archive drive (§22.5); encrypted, on a disk or NAS other than the Mac's | `GUIDE-install.md` Part D |

- What must survive: the archive (irreplaceable), the journal and the rules repo (history; not rebuildable), `sender.key` (without it, the first scan renews the keys from the cached texts, and `index-archive --rekey` those of files without one), the settings. Rebuildable: `tidysafe.db`, `cache/`.
- The Time Machine target MUST NOT be the archive volume itself. The journal, rules and settings are never on the archive drive, so copy 2 alone restores the documents and their folder structure; TidySafe then learns again from the archive (`index-archive`).
- Never to a public remote (I14).
- **Not planned:** a daemon-side `run_backup(profile)` (it would need a policy allowlist, its own executor, fixed argv, intent/result journaling and an I1 amendment).

### 22.4 Uploading documents via iCloud (ingest agent)

#### 22.4.1 Flow

```
PC / iPhone ── drop file ──► iCloud Drive/tidysafe-upload ── Apple sync ──► Mac (admin session)
  tidysafe ingest: stable + downloaded? ──► ingest_intent (daemon journals) ──► copy to inbox/.tidysafe-ingest-<ulid>.part
           ──► verify SHA-256 ──► no-replace rename to inbox/<name> ──► move original to tidysafe-upload/_ingested/YYYY-MM/
           ──► ingest_result ──► the daemon processes the inbox file as usual
```

The user sees on the PC that a file has been taken: it disappears from the `tidysafe-upload` root and appears in `_ingested/YYYY-MM/`. tidysafe takes nothing out of iCloud, except the original of a document the user has deleted or moved back: it goes to the Mac's Trash (§22.4.7). Emptying `_ingested/` occasionally (to free iCloud storage) is a manual user task.

Documents can still be dropped directly into the inbox on the Mac (Finder, admin user) when iCloud is not wanted.

#### 22.4.2 Configuration (`policy.yaml`, App. C)

| Key | Default | Constraint |
|---|---|---|
| `ingest.enabled` | `true` | |
| `ingest.source` | — | absolute, canonical; inside `~admin/Library/Mobile Documents/com~apple~CloudDocs/`; not inside any root |
| `ingest.done_subdir` | `_ingested` | single path segment |
| `ingest.max_files_per_scan` | `50` | 1–500 |
| `ingest.not_downloaded_after` | `2h` | attention threshold |
| `ingest.heartbeat_interval` | `5m` | |
| `ingest.stale_after` | `15m` | > heartbeat_interval |

The agent reuses `runtime.scan_interval` and `runtime.stable_after` (C230: one pair of settings for uploads and inbox), `runtime.max_file_size_mb`, `file_types` and `ignore_patterns`.

#### 22.4.3 Agent algorithm

```
start: ingest_hello → reconcile open intents (below); remove leftover inbox/.tidysafe-ingest-*.part
every scan_interval (and heartbeat every heartbeat_interval):
  list source (non-recursive); skip done_subdir, dotfiles, *.icloud placeholders, dirs, symlinks, hard links
  for each entry (max max_files_per_scan):
    lstat: regular, nlink == 1
    dataless (st_flags & SF_DATALESS) → ingest_deferred(not_downloaded); continue
    identity unchanged for runtime.stable_after (and PDF %%EOF) else continue
    size > max / extension not in file_types → ingest_deferred(too_large|unsupported); continue
    hash := sha256(read file, O_NOFOLLOW)
    r := ingest_intent(name, size, hash, dst_name = name)    # daemon journals first (I7)
    if !r.accepted: stop the scan (halted / kill switch)
    if r.known: move original → done; ingest_result(duplicate_skipped); continue
    copy to inbox/.tidysafe-ingest-<ulid>.part (O_EXCL, 0640), fsync; re-hash copy
      mismatch → remove own temp; ingest_result(content_changed); continue (retried later)
    give the copy the modification time of the upload (C235)
    no-replace rename temp → inbox/<name>; EEXIST → inbox/<file_id[:8]>_<name>
    fsync inbox dir
    no-replace rename original → source/_ingested/YYYY-MM/<name> (suffix " (2)" … on EEXIST)
    ingest_result(ok, dst_name, done_path)
```

- **Dataless detection:** iCloud placeholders have the `SF_DATALESS` flag (`0x40000000`) in `stat.st_flags`. Older-style `.<name>.icloud` stubs are hidden files and are only counted. The agent never forces a download, because reading a dataless file would block on the network. *Verify the flag value and behavior on the target macOS version in M2.*
- **Reconciliation** of an intent without a result:
  - inbox file with that hash exists → ensure the original is in `_ingested/` (move it if it is still in the root with the same hash) → `recovered_ok`;
  - otherwise → remove the own temp, if any → `recovered_not_copied` (the original stays and is retried).
- **Details** (M2.10, `internal/ingest`):
  - **Paths come from the agent's own policy**, never from the daemon. The hello answer is only compared; if the folders differ (policy changed, daemon not restarted), the agent does nothing. It follows policy changes without a restart.
  - **Hello** is repeated when the daemon asks for it in the heartbeat answer (daemon restarted, agent was stale, `ingest` settings changed), when `source_ok` changes, and after any command that failed. So an intent whose result did not arrive is reconciled in the next round.
  - **`known`**: the index has the file, and it is still at that place with this hash. Otherwise the upload is copied, and the duplicate flow (§11) decides. In `open[]`, `known` is evaluated again: a copy that the daemon has already moved out of the inbox counts as copied (`recovered_ok`); `duplicate` says that the intent was journaled as known (→ `duplicate_skipped`).
  - **Names:** `dst_name` is the name in NFC with `\` replaced by `_`. If the collision name would exceed 255 bytes, it is `<file_id[:8]>.<ext>`. If both names are taken: `failed`, `name_exhausted`.
  - **The original is moved only if it is unchanged** since it was hashed. If a newer version has arrived meanwhile, it stays and is taken as an upload of its own (`ok` without `done_path`). The month folder uses `ui.timezone`.
  - **Failures** (`copy`, `name_exhausted`, `move_original`) are retried after 1 min, 5 min, 30 min, then every 2 h. Changed content waits for `stable_after` again. A PDF without `%%EOF` that does not change any more is reported once as `not_stable`.
  - **Uploads that are left** (C223, `ingest/left.go`): an entry of the upload folder that has not changed for an hour and is still there is one the agent cannot take over: another file type, too large, incomplete, not readable, a hard link, a symlink or a folder (except `done_subdir`). Dotfiles and `ignore_patterns` do not count, placeholders of iCloud have their own count, and a file that only waits for its turn is not left. The heartbeat has the number (`left`); an entry the journal does not name yet is reported with `ingest_deferred` (`unsupported` for what is not a regular file, else `not_stable`). The hour starts again with the agent.
  - **A look at once** (C236, `ingest/pause.go`): between two rounds the agent waits at the daemon with `ingest_wait` instead of sleeping. If the user has clicked *Check for uploads*, the answer comes at once; for 20 s the agent then looks every second and takes an upload that has not changed for 2 s instead of `runtime.stable_after`. iCloud puts a file into the folder as a whole; `%%EOF`, the hash and the identity are checked as always. Without an answer (daemon down, older version) the usual interval counts.
  - **`blocked`** in the heartbeat: the agent is there, but cannot take over anything, because it cannot read the upload folder, does not reach the inbox or works with other folders than the daemon (C223).
  - **One agent per upload folder:** each round holds an flock on the folder (no lock file). A second agent does nothing.
  - SIGTERM: the file in progress is finished. The log (stderr) contains no file names.
- **Daemon down:** `ingest_intent` cannot be journaled, so the agent does nothing and retries. I7 holds for the agent too.
- **Mode:** ingest runs in all modes (`dry_run` included), because it only transports files into the inbox. It obeys the halted state and the kill switch.

#### 22.4.4 Mac requirements

- The admin user is signed in to iCloud with iCloud Drive enabled, and stays **logged in** (screen locked is fine). iCloud only syncs in a logged-in session. After a restart with FileVault, someone must log in. For planned restarts, `sudo fdesetup authrestart` avoids that. A missing session shows up as attention item `ingest_stale`.
- Finder: the `tidysafe-upload` folder is set to **Keep Downloaded**, so new files arrive as real files. *Optimize Mac Storage* may then stay on (checked on the target, macOS 27.2, 2026-12-13); turning it off would download the whole iCloud Drive. If uploads stay "not downloaded" (`tidysafe status`), turn it off.
- The first run of `tidysafe ingest` needs access to iCloud Drive. macOS asks for it (Privacy & Security → Files and Folders); if no prompt appears, grant access manually. *Verify the exact privacy category on the target in M2.*
- The Mac must not sleep (Energy settings: prevent automatic sleeping).
- **Advanced Data Protection** (ADP) is enabled for the Apple account (D21), so iCloud Drive content is end-to-end encrypted while stored at and passing through Apple.
  - Check it on the Mac under System Settings → [your name] → iCloud → *Advanced Data Protection* (On/Off), or on an iPhone under Settings → [your name] → iCloud.
  - Enabling it requires a recovery contact or a recovery key. Apple can no longer help with account recovery.
  - Every device signed in to the account must meet Apple's minimum software versions, including iCloud for Windows; the setup lists the devices that block it.
  - tidysafe works the same with ADP on or off; it cannot detect the setting.

#### 22.4.5 PC requirements

- iCloud for Windows with iCloud Drive enabled. Files are dropped into `iCloud Drive\tidysafe-upload`.
- Files appear on the Mac after iCloud has uploaded and synced them, typically within minutes. The Dashboard shows them as "ingested".

#### 22.4.6 Behavior notes

- Uploaded files belong to the admin user and the group `staff`, like the user's other files (C69): the agent gives its copy its own primary group (`fchown`) right after creating it; the inbox would give it the group `tidysafe`. The daemon reads it through an ACL entry the copy inherits from the inbox (`group:tidysafe allow list,readattr,readextattr,readsecurity,file_inherit`, set by the installer) and keeps through every move, also into the archive. It can move the file, because moving needs write access to the directories, not ownership of the file. The installer gives copies of older versions (group `tidysafe`) in inbox, review and duplicates the same entry and the group `staff`, and checks the mechanism with a test file.
- Folders inside `tidysafe-upload` are skipped (except `_ingested`, which is never scanned). Upload files individually.
- The same document uploaded twice is detected by its hash: the agent moves the second original to `_ingested/` without copying it (`duplicate_skipped`).
- iCloud conflict copies (e.g. `scan 2.pdf`) are ordinary files and are handled by the hash check.

#### 22.4.7 Originals of deleted documents

When the user deletes a waiting document or moves it back to Downloads (§12.8), its original below `_ingested/` goes, too (I16 (d), C143).

- The daemon names the originals in the answer to the heartbeat (`discard`), so it takes up to `ingest.heartbeat_interval`. The user's action is in the journal by then. It names none while halted or with the kill switch.
- The agent takes only `<done_subdir>/YYYY-MM/<name>` in its own upload folder, without symlinks: a regular file with one link and the SHA-256 `file_id`. It moves it into `~/.Trash` of the admin user with a no-replace rename (`name (2).pdf` … if the name is taken). iCloud then removes it from the upload folder on every device. The user empties the Trash.
- It reports `ingest_discarded`: `trashed`; `missing` (not there, or not such a path); `changed` (other content, it stays); `failed` (reported once, tried again after 1 min, 5 min, 30 min, then every 2 h). An original whose content is not on the Mac (dataless) waits; no download is forced.
- A restored document keeps its original, unless that is in the Trash already.
- *To verify on the target:* whether macOS lets the LaunchAgent write to `~/.Trash`. If not, the original stays, and the document's page says so.

### 22.5 Working on the archive from the PC (SMB)

The user organizes the archive on the PC: `archive_root` is shared by the Mac (*System Settings → General → Sharing → File Sharing*) and mounted on the PC as a network drive. TidySafe picks up the changes by reconciliation (§12.7).

- An admin user can also open whole volumes over SMB without any share. If the archive is already used this way, no share is needed.
- **Share only `archive_root`.** Inbox, review, duplicates, `state_dir` and the rules repo are not shared. New documents reach TidySafe through iCloud (§22.4); review decisions are made in the window, not by moving files in `review/` (a file removed from there is closed as `vanished`, §14.1).
- **Account:** the admin user (SMB login from the PC, stored in the Windows Credential Manager). It is in group `tidysafe`.
- **Permissions:** folders and files created via SMB belong to the admin user, and so do the documents the daemon files (§22.4.6). Folders the daemon creates belong to the user `tidysafe` (only root can give them away) until the next installer run gives them to the admin user. An inherited ACL on `archive_root` gives group `tidysafe` full access to both, so either side can move, rename and delete:

  ```
  sudo chmod -R +a "group:tidysafe allow list,add_file,search,delete,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,file_inherit,directory_inherit" /Volumes/Data/Archive
  ```

  With `paths.archive_folders`, the inherited ACL is set on **each of these folders** and not on `archive_root`. On `archive_root` itself the daemon user only needs to see the names, find the marker and use its probe folder, so group `tidysafe` gets one entry that is not inherited:

  ```
  sudo chmod +a "group:tidysafe allow list,search,readattr,readextattr,readsecurity" <archive_root>
  ```

  **Files without a real owner:** on a disk that ignored ownership before, files have the owner 99 (`_unknown`), and macOS treats **every** user as their owner, also after `diskutil enableOwnership`: modes and ACLs then protect nothing, and `ls` shows each user their own name. Before setting the ACLs, give everything in `archive_root` to the admin user (`chown -h` to `<admin>:staff`, without `.tidysafe-root` and `.tidysafe-probe`) and check it as the user `tidysafe`: `sudo -u tidysafe stat -f %u <folder>` must not show the ID of `tidysafe`, and it must not be able to write into the archive folders or open the others.

  **Top folder of an external disk (C200):** macOS gives it to `root`. Once the disk respects ownership, the admin user could not create anything there any more, also not over SMB. The installer therefore gives the folder itself, not recursively, to `<admin>:staff`, if it has another owner.

  **Change time (C69):** a change of owner, group or ACL gives a file a new change time (`ctime`), and backup programs that compare it count the file as changed: RestoreSafe's differential backup reads the archive over SMB and then saves every file again. The installer therefore changes only what is not yet right: owner and group only of entries with another owner or group than `<admin>:staff`, and the ACL of an archive folder only when the check below fails for it (first installation, change of mode). Running the installer again changes no file that is already right.

  While `mode` is `dry_run`, read access is enough for the archive folders (`list,search,readattr,readextattr,readsecurity,file_inherit,directory_inherit`); the full ACL above is set when `supervised` or `live` is switched on. The installer does this by the mode in `policy.yaml` (C51), in each folder where TidySafe cannot read everything or can write when the mode does not file, or the other way round: it removes both entries and adds the one for the mode, because `chmod -a` takes single rights out of an entry instead of removing only an identical one. Then it checks as the user `tidysafe`, in every folder, that writing is possible or not possible.

  The other folders keep their owner and mode (0700: not readable for `tidysafe`). `archive_root` and the archive folders keep their owner (the admin user) in this case; §6.2 describes an archive of TidySafe's own.

  Verified on the target (2026-12-14): files and folders created from Windows inherit the ACL. That the user `tidysafe` can rename them is checked with the switch to `supervised` (`GUIDE-install.md`, B5).
- **What the user can do from the PC:** move, rename, create and delete files and folders anywhere in the archive. TidySafe shows each change on the Dashboard and learns from moves and renames (§12.7). Moving the newest document of a sender to another folder or giving it another name scheme changes where the next one goes.
- **What to avoid:** renaming or deleting `archive_root` itself or the hidden `.tidysafe-root` (the daemon then stops moving files, `archive_unavailable`); editing documents in place (an edited file has a new hash and is treated as replaced).
- Windows adds `Thumbs.db` and `desktop.ini`, Office creates `~$…` lock files; these are ignored (`archive_sync.ignore_patterns`). Windows sends NFC names; comparisons are NFC and case-insensitive like APFS.


---

# Appendices

## Appendix C — `configs/policy.example.yaml`

```yaml
# tidysafe policy — EXAMPLE with fictitious values. Copy to /usr/local/etc/tidysafe/policy.yaml
# (owner: admin user, group tidysafe, mode 0640) and adapt. Never commit the real file.
# Sorted by how often you change something; the order of the settings does not matter to TidySafe.
version: 3

# --- 1. Operation ---

runtime:
  mode: dry_run                    # dry_run | supervised | live
  scan_interval: 10s               # looks for new files, in the upload folder and the inbox
  stable_after: 20s                # a file is read when it has not changed for this long
  max_files_per_run: 50
  max_file_size_mb: 100
  max_moves_per_hour: 60
  circuit_breaker: { consecutive_errors: 5 }
  kill_switch_file: /usr/local/etc/tidysafe/STOP
  min_free_disk_mb: 2048

# --- 2. What is yours: accounts, numbers, ways to pay ---

accounts:                          # own accounts -> label for {account?} (fictitious IBAN)
  "LI7899999000000123456": Privat

clients: {}                        # own client numbers at banks -> label, e.g. {"0012345": Bank-Anna}

contracts: {}                      # numbers of contracts, cards, insured persons -> label, e.g. {"K-100200-1": Handy-Anna}

payments: {}                       # payment methods in invoice names -> bank | card, e.g. {"Hausbank": bank, "Kreditkarte": card}

# --- 3. Where documents go and how they are named ---

# One category per document; lowest precedence wins when several fit (SPEC §7.5).
categories:
  steuern:
    dir: "Steuern/{year}"
    template: document
    label: Steuerdokument
    precedence: 10
    signal_terms: [Steuerauszug, Steuerverzeichnis, Steuererklärung, Veranlagung, Lohnausweis, Zinsausweis, Spendenbestätigung]
    # tax_year: true               # {year} = the year the document is about, e.g. 2025 for a certificate of January 2026
    description: "Tax statements and all tax-relevant documents: tax returns, assessments, tax invoices, salary statements, bank tax statements, donation receipts, documents issued for tax purposes"
  versicherung:
    dir: "Versicherungen/{year}"
    template: document
    label: Versicherung
    precedence: 20
    signal_terms: [Police, Versicherungspolice, Prämienrechnung, Leistungsabrechnung]
    description: "Insurance documents: policies, premium invoices, benefit statements, insurer correspondence"
  kreditauszug:
    dir: "Bank/Kredite/{year}"
    template: statement
    label: Kreditauszug
    precedence: 30
    signal_terms: [Hypothek, Darlehen, Kreditauszug, Zinsabrechnung]
    description: "Bank credit statements: loan and mortgage statements from banks (not credit card statements)"
  kontoauszug:
    dir: "Bank/Kontoauszuege/{year}"
    template: statement
    label: Kontoauszug
    precedence: 40
    description: "Bank account statements"
  rechnung:
    dir: "Rechnungen/{year}"
    template: document
    label: Rechnung
    precedence: 90
    description: "Invoices and bills, including credit card statements, not covered by a more specific category"

name_templates:
  document:  "{date}_{issuer}_{label}"
  statement: "{date}_{issuer}_{label}{account?}"

# --- 4. How a document is processed: upload, reading, recognizing, changes in the archive ---

ingest:                            # iCloud upload folder -> inbox (SPEC §22.4); replace ADMIN
  enabled: true
  source: "/Users/ADMIN/Library/Mobile Documents/com~apple~CloudDocs/tidysafe-upload"
  done_subdir: _ingested
  max_files_per_scan: 50
  not_downloaded_after: 2h
  heartbeat_interval: 5m
  stale_after: 15m

file_types: [pdf, jpeg, png, tiff, heic]

ignore_patterns: ['^\.', '\.(part|tmp|crdownload)$', '^~\$']

extraction:
  timeout: 60s
  pdf_text_min_chars: 80
  ocr: { enabled: true, languages: [deu, eng], max_pages: 10, dpi: 300 }
  text_head_chars: 2000
  qr_bill: { enabled: false }
  date_window: { past_years: 20, future_days: 31 }

classification:
  testset_dir: ""
  archive_match: { enabled: true, min_issuer_chars: 5, ambiguity_lookback_days: 760 }   # SPEC §10.8
  llm:
    enabled: true
    provider: ollama               # ollama | openai_compat (LM Studio, llama-server, mlx_lm.server, Ollama /v1)
    endpoint: http://127.0.0.1:11434   # MUST be loopback
    model: "gemma4:12b"            # chosen by measurement (SPEC §23.8, C61)
    model_digest: ""               # pin for backends that do not report a digest (openai_compat)
    disable_thinking: true         # ollama only: send think=false for reasoning models
    max_tokens: 512                # raise to 4096 if the eval winner uses thinking
    temperature: 0
    seed: 42
    num_ctx: 8192
    timeout: 120s
    max_input_chars: 6000
    auto_file: { enabled: false, min_confidence: 0.85, categories: [], min_prior_approvals: 3 }

archive_sync:                      # changes made in the archive via SMB (SPEC §12.7, §22.5)
  enabled: true
  interval: 15m
  learn: true
  max_missing_ratio: 0.2
  old_folders: []                  # names of folders you move old documents to, e.g. ["_old"]
  ignore_patterns: ['^Thumbs\.db$', '^desktop\.ini$', '^~\$', '^\.DS_Store$', '^\._']

# --- 5. Display and warnings ---

ui:
  bind: 127.0.0.1:8484             # loopback only; the PC app comes through its SSH tunnel (§20)
  timezone: Europe/Zurich
  mask_sensitive: true
  archive_shown_as: ""             # archive_root as you see it on the PC, e.g. 'M:\Archive'; "" = path on the Mac
  since: { max_rows: 500, refresh_seconds: 60 }   # 0 = no auto-refresh

attention:
  archive_unavailable_after: 15m
  llm_unavailable_after: 1h
  review_older_than: 168h

# --- 6. Installation: folders, tools, access. A change here needs the installer ---

paths:
  inbox: /Volumes/Data/tidysafe/inbox
  review: /Volumes/Data/tidysafe/review
  duplicates: /Volumes/Data/tidysafe/duplicates
  archive_root: /Volumes/Data/Archive
  archive_root_id: "00000000-0000-4000-8000-000000000000"   # content of <archive_root>/.tidysafe-root
  archive_folders: []                # only these folders of archive_root, e.g. ["10_Bank", "11_Rechnungen"]; [] = all of it
  state_dir: /Users/tidysafe/state
  rules_repo: /Users/tidysafe/rules
  tools:
    pdfinfo:   /opt/homebrew/bin/pdfinfo
    pdftotext: /opt/homebrew/bin/pdftotext
    pdftoppm:  /opt/homebrew/bin/pdftoppm
    tesseract: /opt/homebrew/bin/tesseract
    git:       /usr/bin/git
    sips:      /usr/bin/sips

control:
  socket: /usr/local/var/tidysafe/control.sock
  allowed_uids: [501]

secrets:
  file: /Users/tidysafe/state/secrets.yaml
```

## Appendix D — `configs/rules.example.yaml`

```yaml
# tidysafe rules — EXAMPLE with fictitious issuers and IBANs. The real rules.yaml lives in the
# local rules repo (no git remote!) and is never committed here.
version: 1
rules:
  - id: r-0001
    enabled: true
    priority: 100
    match:
      all:
        - { field: text_head, contains_any: ["Musterwerk Energie AG"] }
        - { field: text, regex: '(?i)rechnung|abrechnung' }
        - not: { field: text_head, contains: "Mahnung" }
    set: { category: rechnung, issuer: Musterwerk }
    date:
      regex: '(?i)rechnungsdatum[:\s]+(\d{1,2}\.\d{1,2}\.\d{4})'
      format: "2.1.2006"
    meta: { created_at: 2026-12-03T09:12:44Z, created_by: manual, origin: "" }

  - id: r-0002
    enabled: true
    priority: 100
    match:
      all:
        - { field: ibans, contains: "LI7899999000000123456" }
        - { field: text_head, contains: "Kontoauszug" }
    set: { category: kontoauszug, issuer: Beispielbank }
    meta: { created_at: 2026-12-03T09:20:00Z, created_by: review, origin: rv-000012 }

  - id: r-0003
    enabled: true
    priority: 50
    match:
      any:
        - { field: qr_iban, equals: "LI2199999000000777001" }
        - { field: text_head, contains: "Versicherung Muster AG" }
    set: { category: versicherung, issuer: Versicherung-Muster }
    meta: { created_at: 2026-12-03T09:25:00Z, created_by: review, origin: rv-000019 }

  - id: r-0004
    enabled: true
    priority: 40                   # before r-0002: a bank's tax statement is `steuern`, not `kontoauszug`
    match:
      all:
        - { field: text_head, contains: "Beispielbank" }
        - { field: text_head, contains_any: ["Steuerauszug", "Steuerverzeichnis", "Zinsausweis"] }
    set: { category: steuern, issuer: Beispielbank }
    meta: { created_at: 2026-12-03T09:30:00Z, created_by: manual, origin: "" }
```

## Appendix F — `deploy/launchd/tidysafe.plist`

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Install as /Library/LaunchDaemons/<label>.plist (root:wheel 0644). Label: local.tidysafe.daemon. -->
<plist version="1.0">
<dict>
  <key>Label</key>                <string>local.tidysafe.daemon</string>
  <key>UserName</key>             <string>tidysafe</string>
  <key>GroupName</key>            <string>tidysafe</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/tidysafe</string>
    <string>daemon</string>
    <string>--policy</string>
    <string>/usr/local/etc/tidysafe/policy.yaml</string>
  </array>
  <key>RunAtLoad</key>            <true/>
  <key>KeepAlive</key>            <true/>
  <key>ThrottleInterval</key>     <integer>30</integer>
  <key>Umask</key>                <integer>23</integer>
  <key>ProcessType</key>          <string>Background</string>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>/usr/bin:/bin</string></dict>
  <key>StandardOutPath</key>      <string>/dev/null</string>
  <key>StandardErrorPath</key>    <string>/Users/tidysafe/state/log/launchd.err</string>
</dict>
</plist>
```

### `~ADMIN/Library/LaunchAgents/local.tidysafe.ingest.plist` (repo: `deploy/launchd/tidysafe-ingest.plist`)

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Per-user LaunchAgent of the admin user (needs the GUI session for iCloud). Replace ADMIN.
     Load: launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.tidysafe.ingest.plist -->
<plist version="1.0">
<dict>
  <key>Label</key>                  <string>local.tidysafe.ingest</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/tidysafe</string>
    <string>ingest</string>
    <string>--policy</string>
    <string>/usr/local/etc/tidysafe/policy.yaml</string>
  </array>
  <key>LimitLoadToSessionType</key> <string>Aqua</string>
  <key>RunAtLoad</key>              <true/>
  <key>KeepAlive</key>              <true/>
  <key>ThrottleInterval</key>       <integer>30</integer>
  <key>Umask</key>                  <integer>23</integer>
  <key>ProcessType</key>            <string>Background</string>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>/usr/bin:/bin</string></dict>
  <key>StandardOutPath</key>        <string>/dev/null</string>
  <key>StandardErrorPath</key>      <string>/Users/ADMIN/Library/Logs/tidysafe-ingest.err</string>
</dict>
</plist>
```

## Appendix G — `deploy/pf/tidysafe.anchor` and its boot entry

The installer writes the anchor to `/etc/pf.anchors/tidysafe` (root:wheel 0644), with the port of
`ui.bind` in place of `8484` (in the rules for both users). It does **not** edit `/etc/pf.conf`: macOS updates may replace that
file, and Apple's own file already evaluates every anchor below `com.apple/` (`anchor "com.apple/*"`).
The boot entry loads the anchor there and enables pf (C93).

```pf
# pf anchor for tidysafe (SPEC App. G). Loaded as com.apple/tidysafe by the LaunchDaemon
# local.tidysafe.pf; /etc/pf.conf stays as Apple ships it.
# The daemon (user tidysafe) may only talk to Ollama on loopback and answer the UI.
# pf matches a connection to a listening port against the user who listens, so the daemon's
# replies to the UI (from the SSH tunnel) are packets of tidysafe too: the second rule lets them out.
# "flags any no state": a pass rule otherwise matches only SYN packets (pf adds flags S/SA), and a
# reply carries an ACK, so it would fall through to the block rule.

pass out quick on lo0 proto tcp from any to 127.0.0.1 port 11434 user tidysafe
pass out quick on lo0 proto tcp from 127.0.0.1 port 8484 to 127.0.0.1 user tidysafe flags any no state
block drop out quick proto { tcp udp } from any to any user tidysafe

# The model server (user tidysafe-llm, App. K, C123) answers on loopback and talks to its own runner
# there, on a random port. It must not reach SSH, file or screen sharing or the UI, must not pose as the
# UI while the daemon is down, and has no network.
block drop out quick on lo0 proto tcp from any to any port { 22 445 5900 8484 } user tidysafe-llm
block drop out quick on lo0 proto tcp from any port 8484 to any user tidysafe-llm
pass out quick on lo0 proto tcp from 127.0.0.1 to 127.0.0.1 user tidysafe-llm flags any no state
block drop out quick proto { tcp udp } from any to any user tidysafe-llm
```

### `/Library/LaunchDaemons/local.tidysafe.pf.plist` (repo: `deploy/launchd/tidysafe-pf.plist`)

Runs as root at boot and every 5 minutes (`RunAtLoad`, `StartInterval` 300): it loads the anchor
(`/sbin/pfctl -a com.apple/tidysafe -f /etc/pf.anchors/tidysafe`) and, if pf is not enabled, enables it
(`pfctl -E`, which takes a reference on pf being enabled). The repetition covers the boot order:
macOS loads `/etc/pf.conf` by itself at boot, maybe after this entry. Apple's own rules pass
everything else, so enabling pf changes nothing for other programs.

- **Install and update:** the installer writes both files, loads the entry, and checks with
  `pfctl -a com.apple/tidysafe -s rules` (the rules, with the port of `ui.bind`; pfctl shows the block rule as two, for tcp and udp) and `pfctl -s info`
  (`Status: Enabled`), and after the start that `/healthz` answers on the port of `ui.bind` (its replies pass the firewall). If the rules are not active after 10 seconds, the installer loads the anchor and enables pf itself, with the commands of the entry, and checks again for up to 20 seconds; if that fails too, it prints what pf has loaded and its status, and stops (C102).
- **Uninstall:** `pfctl -a com.apple/tidysafe -F all`, then both files are removed. pf stays enabled
  until the next restart, with Apple's rules only.
- **Seen by the daemon:** S16 (§6.7).

## Appendix H — Mac SSH configuration

### `/etc/ssh/sshd_config.d/tidysafe.conf` (repo: `deploy/ssh/tidysafe-sshd.conf`)

```sshdconfig
# Tunnel-only account for the PC (SPEC §20, invariant I15). Adjust the port if ui.bind changes.
Match User tidysafe-tunnel
    AuthenticationMethods publickey
    PasswordAuthentication no
    KbdInteractiveAuthentication no
    PubkeyAuthentication yes
    AllowTcpForwarding local
    PermitOpen 127.0.0.1:8484
    PermitListen none
    GatewayPorts no
    X11Forwarding no
    AllowAgentForwarding no
    AllowStreamLocalForwarding no
    PermitTunnel no
    PermitTTY no
    PermitUserRC no
    ClientAliveInterval 30
    ClientAliveCountMax 3
    ForceCommand /usr/bin/false
```

Validate with `sudo sshd -t`. Check the effective values with `sudo sshd -T -C user=tidysafe-tunnel,host=pc,addr=127.0.0.1`.

### `/Users/tidysafe-tunnel/.ssh/authorized_keys` (root:wheel 0644; one line per PC)

```text
restrict,port-forwarding,permitopen="127.0.0.1:8484",command="/usr/bin/false" ssh-ed25519 AAAA…(the PC app's key, pc-tunnel.pub)… tidysafe-tunnel@pc
```

## Appendix K — the model server (user `tidysafe-llm`)

Decision D34 (C123). `/Library/LaunchDaemons/local.tidysafe.llm.plist` (repo: `deploy/launchd/tidysafe-llm.plist`, root:wheel 0644) runs `ollama serve` from Homebrew as `tidysafe-llm`, on `127.0.0.1:11434`, with one model and one request at a time, without Ollama's cloud (`OLLAMA_NO_CLOUD`). `OLLAMA_DEBUG` stays off: a debug log may contain document text. A LaunchDaemon gets the GPU without a login session (tried on the target 2026-12-22: 100 % GPU).

| Path | Owner:group | Mode |
|---|---|---|
| `/usr/local/var/tidysafe-llm/` | root:tidysafe-llm | 0750 |
| `/usr/local/var/tidysafe-llm/models/` (files 0640) | root:tidysafe-llm | 0750 |
| `/usr/local/var/tidysafe-llm/home/`, `log/` | tidysafe-llm:tidysafe-llm | 0700 |

The server can read its model and not change it: `/api/pull`, `/api/create` and `/api/delete` fail.

**Installer:**

1. It requires `provider: ollama` and at least the Ollama version this was tested with (`OLLAMA_MIN`); an older one is updated with Homebrew.
2. The model comes from the admin user's `~/.ollama/models` if it is there. Otherwise a server of the admin user, which runs only for this on port 11435, downloads it into `~/.tidysafe-model`, removed afterwards.
3. The files of this one model are copied (on the same volume as clones, without extra space). Every file is checked against its name, which is its SHA-256. The indexes are written last, so an interrupted copy does not count as a model. Newer Ollama versions keep two: `manifests/` and `manifests-v2/`, whose entries are links into `blobs/`; both are copied, with the lists they name. Files of variants that were never downloaded are skipped.
4. The Ollama of the admin user is stopped and its entry kept as `<name>.plist.tidysafe`. The new server is started and asked one question as the user `tidysafe`, through the firewall. If it does not answer, the installer shows its last lines, puts the old server back and says so; S17 then stays a warning.
5. It checks as `tidysafe-llm` that the archive folders, inbox, review, state, settings, control socket and the admin's home folder cannot be listed, that `models/` cannot be written, and that neither the Internet nor SSH answers. What is still reachable is named as a warning with the remedy; the installation goes on, because the server is separated further than before in any case.
6. `classification.llm.model_digest` is filled in if it is empty, or if the model was changed and the old model's digest is still there (enforced since C119). A digest entered on purpose stays.

`golive-check.sh` repeats the checks of step 5 (§23.7). The uninstaller (§20.3.3) removes the user, the group, the model's copy and the entry, and gives the admin user's Ollama its entry back, unless Ollama is removed too.

## Appendix J.1 — Installation checklist (Mac, then PC)

1. **Everything on the Mac:** [`GUIDE-install.md`](GUIDE-install.md), parts A and B. The installer is `deploy/mac/install.sh`, copied by `scripts/mac-kit.ps1`. It creates the user `tidysafe`, the folders of §6.2, the marker, the rights on the archive (read access while `dry_run`, §22.5) and the four launchd entries (daemon, ingest agent, pf, App. G, model server, App. K), sets up what Part A no longer asks for (tools, Ollama and the model, file ownership, iCloud folder, energy settings; C96), signs the program with a certificate of its own in a keychain only root can open (so that Full Disk Access for an external disk survives updates; C96), and checks the result as the user `tidysafe`.
2. The tunnel user, App. H and the API token are set up by the installer when the PC app has handed over its key (§20.2, §20.3).
3. PC: run `tidysafe-pc.exe` (§20.3). Install iCloud for Windows with iCloud Drive and check that `tidysafe-upload` appears.
4. Mac: `sudo -u tidysafe tidysafe doctor` must show no failure (S1–S14, S16 and S17 are checked for the daemon user; `tidysafe doctor` as the admin user checks S15). PC: a reboot must start the tray app and open the TidySafe window without any prompt, and a test event on the Mac must produce a balloon within 3 minutes.
5. Drop a few test documents into `iCloud Drive\tidysafe-upload` on the PC. Check that they move to `_ingested/` and show up on the Dashboard as ingested and decided (still `dry_run`).
6. `tidysafe index-archive` (admin user) teaches TidySafe the existing archive: files in a category folder with a template name become references, all others are hashed for duplicate detection (§10.8). Try `--limit 20` first. Backups: §22.3.
