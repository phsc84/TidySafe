# TidySafe — Specification

Status: living · Product name: **TidySafe** · binary, module and service names: `tidysafe` (Mac), `tidysafe-pc` (PC)
Audience: implementers (Go). Language of UI, logs and code: English.
Normative terms: **MUST**, **MUST NOT**, **SHOULD**, **MAY** as in RFC 2119.

The specification is split into files by area ([README.md](README.md)). Together they are self-contained: every file that must exist in the repository at M0 is reproduced in the appendices (A–J). The user interface is specified in `SPEC-gui.md`, with wireframes in Appendix J.2.

**Documents.** Section (§) and appendix numbers are global across the files; [README.md](README.md) says which file holds which section.

---

## 0. Changes

The spec files describe the current state only. What changed up to 2026-12-24 is in [CHANGES.md](CHANGES.md) (C1–C157), later changes are in [PLAN.md](PLAN.md).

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

- making backups itself (backups are Time Machine and RestoreSafe, §22.3, D33), deleting documents on its own (the user can, §12.8), editing document content;
- e-mail or push notifications sent by the daemon, reading mail, internet access;
- self-modification, or learning without explicit approval;
- recursive inbox scanning, near-duplicate detection;
- multi-user operation, Keychain secrets;
- resuming from a halted state in the window;
- an interface for other devices or systems than Windows, or in a browser (given up on purpose with C137; the API would be the place to start).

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
| PC app | `tidysafe-pc.exe`, the Windows tray program: tunnel, state, notifications, setup (§20) |

### 1.4 Decisions

| ID | Decision | Rationale |
|---|---|---|
| D1 | Document languages are German and English (`deu+eng`). French can be added via config. | Expected corpus |
| D2 | The API binds to **`127.0.0.1` only** (never `localhost`, `::1` or `0.0.0.0`). Remote access happens **only** through an SSH tunnel. LAN binding is not supported in v1. | Smallest exposure, no TLS certificates; an IP literal avoids IPv6-first resolution and a second Host form |
| D3 | Secrets use a file backend (`secrets.yaml`, 0600, owner `tidysafe`) and contain only hashes (tokens of the PCs). | A headless LaunchDaemon has no unlocked login keychain |
| D4 | The archive volume MUST be APFS, verified by a no-replace rename probe at startup. | `RENAME_EXCL`, case-insensitive collisions |
| D5 | HEIC is supported. A copy is converted with `/usr/bin/sips` for OCR; the original is archived. | Phone uploads |
| D6 | Swiss QR-bill decoding is **not in v1** (C95; was: ships in M4, disabled by default). The rule fields `qr_iban` and `qr_creditor` stay and never match while nothing decodes them (§7.2). | The IBAN of a QR-bill is printed as text too, so the gain is small |
| D7 | The daemon's deployment and test target is macOS arm64 only. Its tests run on the Mac (or another Apple-silicon Mac), as test binaries built on the PC (D28). The PC app (D29) targets Windows 10 1809+/11 amd64; its tests run on the PC in `check.ps1`. | Single target machine for the daemon; the PC is the development machine anyway |
| D8 | Minimal dependencies (§4.5). | Smaller supply-chain surface |
| D9 | The LLM is the **best-suited open-weight model** for the hardware, served by any supported local model server (§10.2). It is selected at the end of M3/M4 using the procedure in §23.8; until then, any small instruct model serves for development. | Measured, not guessed; open source as required |
| D10 | Rule history lives in a local git repo **without a remote**, enforced by the daemon. | Rules contain private data |
| D11 | The daemon sends no e-mail or push notifications. Reporting is pull-based: the Dashboard (§19, C103) and, on the PC, the PC app, which polls `/v1/summary` through the tunnel and shows notifications (§20.7, D32). | No egress from the daemon, no data leaves home |
| D12 | **Superseded by D30** (v0.12). Was: the tunnel key has a passphrase and is held by the Windows OpenSSH agent. | — |
| D13 | The PC is unmanaged. The PC app is installed in `C:\Program Files\TidySafe`; only copying and deleting the program needs administrator rights (C138). Settings and keys belong to the user, and the app runs without these rights and starts at logon through its `HKCU` Run entry (D29). | Confirmed by the user |
| D14 | Initial categories: `rechnung` (invoices), `kontoauszug` (bank account statements), `versicherung` (insurance documents), `steuern` (tax statements and all tax-relevant documents), `kreditauszug` (bank credit statements). Further categories are added by editing `policy.yaml` (§7.5). | Confirmed by the user |
| D15 | Documents are uploaded **manually** by the user to an **iCloud Drive folder** (`tidysafe-upload`) from the PC or any Apple device. iCloud syncs it to the Mac, where the ingest agent moves new files into the inbox (§22.4). No scanner integration, no SMB. | Confirmed by the user |
| D16 | The Mac mini has the fixed IP address `10.10.10.10`. The PC connects by IP and pins the Mac's SSH host key. | Confirmed by the user |
| D17 | The source repo is **public on GitHub**. Private data (policy, rules, rules repo, journals, documents, keys, evaluation sets, anchors) never goes there (I14). Quality checks run on GitHub and on the PC, with one runner that does not depend on GitHub (§23.6). | Confirmed by the user |
| D18 | Credit card statements are filed as invoices (`rechnung`). | Confirmed by the user |
| D19 | The inbox is **not** the iCloud folder itself. A separate ingest agent bridges iCloud and the inbox. | iCloud Drive lives in the admin user's home on the internal disk (cross-volume, no atomic rename), is not readable by `tidysafe`, syncs only in a logged-in session, and may hold not-yet-downloaded placeholder files |
| D20 | The Mac mini runs permanently with the admin user logged in. | Confirmed by the user; required for iCloud sync and the ingest agent |
| D21 | Advanced Data Protection is **enabled** for the Apple account (before go-live). | Confirmed by the user; end-to-end encryption of uploaded documents in iCloud |
| D22 | The system is **LLM-agnostic**: model and model server are policy settings behind a provider interface. Default server: Ollama. | Confirmed by the user; allows switching models and servers without code changes |
| D23 | The product name is **TidySafe** (`tidysafe`). | Confirmed by the user |
| D24 | **Superseded by D36** (C137). It said that the interface opens in an app window of Chrome only, with its own profile (C85). | – |
| D25 | TidySafe is **aligned with DeskSafe**: look, license (GPL-3.0), Go version, repository conventions and the Windows parts of §20.8. The window toolkit and the tools for development are shared in the module safekit since 2026-12-25; other common code is copied with an origin note, and a change to one copy is made to the other. DeskSafe has had a native window too since 2026-12-24. | Confirmed by the user |
| D26 | **Classification order:** explicit rules, then the archive match (latest confirmed document of the same sender), then the LLM. The system learns from approvals and corrections; rules are only needed where one sender sends several kinds of documents. | Confirmed by the user |
| D27 | The user organizes the archive **from the PC via SMB**. TidySafe reconciles the archive with its index and treats moves and renames as corrections it learns from. | Confirmed by the user |
| D28 | **Development happens on the Windows PC; the Mac has no source checkout.** The PC cross-compiles (`CGO_ENABLED=0`, darwin/arm64) the release binary and the test binaries (`go test -c`), copies them to the Mac with `scp` as the admin user and runs them there over `ssh` (`scripts/mac-test.ps1`, §23.6). The installed binary also comes from the PC build. | Confirmed by the user; no Go toolchain or source on the Mac, one place to build |
| D29 | The PC side is **one Go program, `tidysafe-pc.exe`**: a resident tray app (no window of its own) that is also its own setup and uninstaller, built from this repository (`cmd/tidysafe-pc`). No scripts, no scheduled task; administrator rights only to copy and delete the program (C138). | Confirmed by the user (2026-12-15): fewer parts, a supervised tunnel, one double-click |
| D30 | The tunnel uses an **embedded SSH client** (`golang.org/x/crypto/ssh`). The tunnel key and the token are stored with **DPAPI** (user scope). At run time neither OpenSSH nor the ssh-agent is used; setup uses the admin login (`tidysafe-admin`, which installing and updating needs anyway) once per PC. Supersedes D12. **Since C111** the admin login of setup and of the other maintenance runs (*Update the Mac*, *Edit rules*, *Edit Mac settings*, §20.3.1) also uses the embedded client, with the Mac password typed in the maintenance window and never stored; OpenSSH stays for development only (D28). | Confirmed by the user: no dependency on the agent service; offline theft of the key file stays useless; same exposure as the agent in a compromised session. Setup stays on OpenSSH (confirmed by the user, 2026-12-15): the PC needs it anyway for installing, updating and development, so `x/crypto/ssh` for setup would remove no dependency; the interactive installer run (`sudo`, questions) is what `ssh.exe -t` does well, while Go would need an agent client, an `ssh_config` parser and a PTY with a raw console; and the program then contains no code that opens an SSH session, so admin rights on the Mac stay with OpenSSH, the agent and its passphrase (checked by `archtest`, §5.1) |
| D31 | The PC app **supervises the tunnel**: keepalive, reconnect, sleep/resume, state in the tray icon within about 2 minutes, a notification after 10 minutes offline, the state in the window. | A silently dead tunnel hid even critical attention items |
| D32 | Notifications are **tray icon states plus balloons**; the app polls every 10 seconds (C227; before, every 2 minutes). | Confirmed by the user |
| D33 | **Backups:** Time Machine on the Mac (everything, Part D of `GUIDE-install.md`) and **RestoreSafe** on the PC (the archive, through the archive drive, encrypted). TidySafe makes no backups itself. | Confirmed by the user (RestoreSafe); Time Machine already covers journal, rules and settings, so no export command is needed |
| D34 | **The model server is an untrusted compute service** (C123). It gets text over loopback and returns text. It runs as a hidden user of its own, `tidysafe-llm`, which can read no document, cannot reach the control socket or the API, cannot change its own model and has no network (App. G, App. K). | Confirmed by the user (2026-12-22). As the admin user it could have read every document, answered *resolve* and *undo* over the control socket and changed files that later run with `sudo` |
| D35 | **Everything the user does on the Mac from the PC happens in one native window**, the *maintenance window* (§20.3.1): setup, *Update the Mac…*, *Edit rules…*, *Edit Mac settings…*, uninstall. It is a native window in a process of its own. `install.sh` stays the installer on the Mac and reports to the window line by line (§20.3.2). No console and no Notepad. | Confirmed by the user (C136): the console is hard to read. A process of its own, so that the resident app with the tunnel key never holds the Mac password |
| D36 | **The user interface is native** (C137): Win32 windows in the PC app, from RestoreSafe's window code. The daemon has an API and no web page. **The Mac decides, the PC draws:** the app has no domain logic, and both programs share only the pure packages `wire`, `version` and `clock`. Replaces D24. | Decided by the user (2026-12-23): Chrome was the most annoying part; no browser engine, no diagnostic data, a smaller attack surface and full integration into Windows are worth the effort |


---

## 2. Safety invariants

Each invariant MUST be covered by automated tests (§23.4).

| ID | Invariant |
|---|---|
| I1 | **Closed action set.** The daemon may only: (a) move inbox → archive subtree / review / duplicates; (b) move review → archive subtree, on a user resolution only; (c) move archive → review, on a user `undo` only; (d) mkdir below `archive_root`; (e) write inside `state_dir`; (f) append an approved rule to `rules_repo/rules.yaml`, or save that file after a checked edit of the user (C107; since C132 only over the control socket), and commit it; (g) move review → trash and back, on a user action only, and remove a file from the trash 30 days later or when the user empties it (§12.8, C143, C144). No model- or document-derived string is ever executed. |
| I2 | **No delete, no overwrite, no content modification** of user documents. The only exception is the purge of the trash (§12.8): a document the user has deleted or moved back, after 30 days or when the user empties the bin, with its content checked. Moves use a no-replace rename, and extraction works on copies in `state_dir/tmp`. |
| I3 | **Path confinement.** Every source and destination resolves inside its root. Symlinks, hard links (`st_nlink > 1`), subdirectories and non-regular files in the inbox are skipped, never followed. The archive volume identity is checked before every move. |
| I4 | **The LLM has no tools and no side effects.** Its output is strictly decoded, validated and grounded data (§10.5). |
| I5 | **Document content is untrusted input.** It never reaches code that executes commands, builds paths (except via the sanitizer, §11) or alters configuration. Untrusted-input parsers run as limited child processes. |
| I6 | **Policy is not writable by the daemon user.** This is enforced by ownership and verified at startup and on every scan. |
| I7 | **Log before act, fail closed.** An `action_intent` is fsynced before every move. If the journal or the index fails, the daemon halts. |
| I8 | **Dry-run by default.** A missing or unknown `runtime.mode` means `dry_run`. |
| I9 | **Rate limit and circuit breaker.** N consecutive errors → halted. The halted state persists across restarts. |
| I10 | **Kill switch.** While the kill-switch file exists, no move happens. The daemon cannot create or remove it. |
| I11 | **No outbound network.** The daemon's only network peer is the configured LLM endpoint on loopback. The API listens on loopback only. (The PC app has its own limit, I17.) |
| I12 | **Single writer.** One process holds the journal lock and performs moves. CLI mutations go through the control socket. |
| I13 | **Attributed user actions.** Every user mutation is authenticated with the token of a paired PC or by the peer UID of the control socket, and logged with `actor: user` and an `actor_id`. |
| I14 | **No private data in the source repo.** Policy, rules, state, secrets, journals, documents, evaluation sets, SSH keys and anchors are never tracked. This is enforced by `.gitignore` and the pre-commit privacy guard. The daemon refuses to commit rules into a repo that has a remote. |
| I15 | **Remote access is tunnel-only.** The tunnel user can forward exclusively to `127.0.0.1:<ui port>` and cannot get a shell, a TTY, agent forwarding or other ports. Password authentication is disabled for it. |
| I16 | **Closed ingest action set.** The ingest agent may only: (a) copy a completed file from the upload folder into the inbox (temp file, then no-replace rename); (b) rename the original within the upload folder into `_ingested/YYYY-MM/`; (c) remove its **own** temp files (`inbox/.tidysafe-ingest-*.part`). (d) move an original below `_ingested/` whose document the user has deleted or moved back into the admin user's Trash, if its content is that document (§22.4.7). It never deletes or modifies user files and never parses document content. It acts only after the daemon has journaled its `ingest_intent`, and it stops while the daemon is halted or the kill switch is present. |
| I17 | **PC app confinement.** `tidysafe-pc` connects only to the paired Mac (SSH, pinned host key, never trust on first use) and through the tunnel only to `127.0.0.1:<ui port>`; the resident app opens no SSH session channel; only the maintenance runs the user starts (setup, *Update the Mac*, *Edit rules*, *Edit Mac settings*; §20.3.1, C111) log in as the admin user, with the password typed for that run in the maintenance window, and run only their fixed commands. **It opens no port.** It stores its token with DPAPI and sends it only through the tunnel. It starts no program with data from the Mac; Explorer is opened only below the folder the user has confirmed (§18.7). It writes only below its data and program folders, `HKCU`, its shortcuts, where the user saves a file, and in Downloads when the user moves a document back (§18.7). It imports no daemon package (§5.1); it carries the Mac kit as embedded data, which it never runs on the PC (C111). |


---

## 3. Architecture overview

```
 PC: iCloud for Windows ── iCloud Drive/tidysafe-upload ──(Apple sync)──► Mac: ~admin/…/CloudDocs/tidysafe-upload
                                                                        │ tidysafe ingest (LaunchAgent, admin session)
                                                                        ▼ copy → /Volumes/Data/tidysafe/inbox ; original → _ingested/
 PC (Windows, unmanaged)                 Mac mini (macOS)
 ┌───────────────────────────────┐        ┌──────────── tidysafe daemon (user tidysafe) ────────────┐
 │ tidysafe-pc.exe (tray app)    │        │ scan → extract → classify (rules | archive | LLM)       │
 │  ├ embedded SSH, key in DPAPI │  SSH   │      → decide → executor (only mover)                   │
 │  ├ direct-tcpip ──────────────┼───────►│ sshd (tidysafe-tunnel) → 127.0.0.1:8484                 │
 │  ├ anchor check, poller       │        │   api: /v1/… (JSON, PNG), token per PC                  │
 │  ├ tray icon + toasts         │        │ journal (JSONL, hash chain) → index (SQLite)            │
 │  └ native window (pcgui)      │        │ control socket ◄── tidysafe CLI (admin user)            │
 │    no port, no browser        │        └─────────────────────────────────────────────────────────┘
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
| `docs/SPEC-core.md` | Real documents, previews, text caches |
| Deploy templates with placeholders (App. F–I) | Evaluation sets, screenshots of real data |
| System prompt (App. E) | SSH private keys, `anchors.log` on the PC |

Security MUST NOT depend on the secrecy of the code, prompt or heuristics. The rules repo (`/Users/tidysafe/rules`) is a separate git repository and never part of the source repo.

### 4.2 Repository layout

```
tidysafe/
├── cmd/tidysafe/main.go            # Mac binary (darwin/arm64)
├── cmd/tidysafe-pc/main.go         # PC app (windows/amd64, D29)
├── internal/
│   ├── config/       secrets/      clock/       version/    archtest/
│   ├── fsx/          (+ mutate/)   scan/        extract/
│   ├── dates/        rules/        llm/         (+ prompt/system.txt)
│   ├── grounding/    decide/       naming/      executor/    places/
│   ├── journal/      index/        (+ migrations/)          rulesrepo/
│   ├── pipeline/     control/      api/
│   ├── ingest/       (iCloud upload → inbox agent)
│   ├── wire/         (types of the API between both programs; testdata = one example answer per page)
│   ├── pcapp/        (PC app: tunnel, client, poller, states; win/ = Windows-only layer)
│   ├── pcsetup/      (PC app setup, uninstall and maintenance runs; kit/ = the installer for the Mac)
│   ├── pcgui/        (windows of the PC app: view/, guitest/; win32/ and widget/ = toolkit from RestoreSafe)
│   └── testutil/     (docgen/ = fictitious documents, corpus/ = a large fictitious archive, faultdb/ = an index that fails)
├── configs/policy.example.yaml     # App. C
├── configs/rules.example.yaml      # App. D
├── configs/configs.go              # embeds both examples (tests run without the source tree, D28)
├── deploy/launchd/tidysafe.plist        # App. F
├── deploy/launchd/tidysafe-ingest.plist # App. F
├── deploy/launchd/tidysafe-pf.plist     # App. G
├── deploy/launchd/tidysafe-llm.plist    # App. K
├── deploy/pf/tidysafe.anchor            # App. G
├── deploy/ssh/tidysafe-sshd.conf        # App. H
├── deploy/pc/ssh_config.example    # App. I.6 (admin login only)
├── assets/icon/                    # App. I.4: application icon (SVG, .ico, PNG)
├── deploy/pc/icons/                # App. I.4: tray icons (gen.go draws them)
├── winres/winres.json              # §4.4, App. I.4: the version; resources of tidysafe-pc.exe
├── deploy/mac/install.sh           # installs and updates on the Mac (docs/GUIDE-install.md)
├── deploy/mac/uninstall.sh         # removes it
├── docs/GUIDE-install.md             # every step on the Mac
├── CLAUDE.md                       # imports docs/CONTRIBUTING.md
├── docs/README.md                  # index of the documents, with the map of the sections
├── docs/                           # CONTRIBUTING, PLAN, SPEC-*, GUIDE-*: SPEC-docs
├── docs/quality/                   # level of quality and maturity: data and report
├── scripts/check-private.sh        # App. B
├── scripts/privacy-allowlist.txt   # App. B
├── scripts/ci/ci.json              # settings of the shared CI runner (safekit)
├── scripts/apply-rulesets.ps1      # .github/rulesets → GitHub: what a merge into main needs
├── scripts/check.ps1               # §23.6, PC quality gate (D28)
├── scripts/check-start.ps1         # §23.6, starts and quits the built PC program (C195)
├── scripts/mac-test.ps1            # §23.6, build on the PC, test on the Mac (D28)
├── scripts/quality.ps1            # SPEC-quality, complete measurement on PC and Mac
├── scripts/build-dev.ps1           # §4.4: sandbox\tidysafe and sandbox\tidysafe-pc.exe (C192)
├── scripts/build-release.ps1       # §4.4: ZIP, checksum and release notes in dist\ (C192)
├── scripts/build-common.ps1        # §4.4: shared steps, as in RestoreSafe and DeskSafe
├── scripts/build-app.ps1           # §4.4: what only TidySafe needs
├── scripts/licences.json           # §4.5: the two programs, for the check of the licences
├── scripts/mac-kit.ps1             # copies sandbox\tidysafe with the installer to the Mac
├── scripts/setup-ssh.ps1           # §23.6, one-time admin SSH setup on the PC (D28)
├── scripts/mac/run-tests.sh        # §23.6, runs on the Mac, staged by mac-test.ps1
├── .gitignore                      # App. A
├── LICENSE                         # GPL-3.0 (as DeskSafe)
├── THIRD_PARTY_LICENSES            # §4.5: the modules in both programs and their licences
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
| `clock` | the current time, replaceable in tests; used by both programs |
| `yamltext` | the errors of the YAML decoder as texts with their line (§14.5); pure |
| `version` | reads and compares the version of a build (§4.4, C134); pure, used by both programs |
| `wire` | the types of the API between the daemon and the PC app (SPEC-gui §18.3, C137); pure, the only package besides `version` and `clock` used by both programs |
| `llm` | provider interface, backends (`ollama`, `openai_compat`), classifier, schema, prompt |
| `grounding` | grounding checks, stopwords |
| `decide` | decision table |
| `naming` | sanitizer, templates, collisions |
| `places` | finds the IBAN, the date and the sender of a proposal among the words on the page images (§9.2, SPEC-gui §18.6.3) |
| `executor` | moves, recovery, rate limit |
| `journal` | JSONL, JCS, chain, verify, torn tail |
| `index` | SQLite schema, migrations, projection, rebuild |
| `rulesrepo` | append and commit, remote check |
| `control` | Unix socket |
| `api` | the API `/v1/…` for the PC app: handlers, token check, limits, the data of each page (SPEC-gui §18.3), the since view (§19) |
| `secrets` | the tokens of the PCs, `secrets.yaml` (§6.5) |
| `ingest` | iCloud upload folder → inbox agent (§22.4) |
| `pcapp` | PC app: supervisor, client of the API, poller, notification rules, state machine, anchor check; `pcapp/win`: tray, notifications, DPAPI, registry, shortcuts |
| `pcsetup` | PC app setup, uninstall and maintenance runs (§20.3); it talks to an interface `UI`, not to a window |
| `pcgui` | the windows of the PC app: the maintenance window (§20.3.1, D35) and the user interface (SPEC-gui); `pcgui/view`: its pages as data, without Windows, I/O or clock. The controls come from `win32` and `widget` of safekit |
| `pipeline` | the worker: scan, decision, moves, halted state and kill switch; review items and rule drafts (§14); attention conditions (§19.3); archive reconciliation (§12.7); the bin (§12.8); the self-test with the archive (§23.7) |
| `archtest` | tests of the dependency rules, the permitted modules and this table |
| `testutil` | fictitious documents and archives for tests |

The commands of `tidysafe` (§17) are in `cmd/tidysafe`.

**Minimal `README.md`:** a one-paragraph description, links to `docs/SPEC-core.md`, the license (GPL-3.0), build and check commands (`make build`, `make check`), and a privacy notice: the repo contains code only, private files are ignored and checked, and the rules repo stays local. `LICENSE` is GPL-3.0, like DeskSafe and RestoreSafe; a `SECURITY.md` is added before the first push.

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
  -ldflags "-s -w -X main.version=$VERSION" -o sandbox/tidysafe ./cmd/tidysafe
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -H=windowsgui -X main.version=$VERSION" -o sandbox/tidysafe-pc.exe ./cmd/tidysafe-pc
```

`VERSION` (C134, C192) is made by the tool `winres` of safekit from the number in `winres/winres.json`, the only place where it is set: `1.0.0` for a release, `1.0.0+dev.<time of the commit, UTC>.<commit>` for a build after it, e.g. `1.0.0+dev.20270110T0900Z.0a1b2c3`. With uncommitted or untracked files it ends in `.modified`, and the time is that of the build. People see the number and the date (`1.0.0, 10 January 2027, 10:00`), for a release the number; the log, the journal, `tidysafe version` and `tidysafe-pc status` keep the whole text. Which of two versions is newer (`internal/version`): the higher number; with the same number, a build after the release, then the later time. A version of another form is from before C192 and counts as older.

`scripts\build-dev.ps1` runs both on the PC, into `sandbox\`; `scripts\build-release.ps1` does it on `main` and writes the ZIP, its checksum and the release notes to `dist\`. RestoreSafe and DeskSafe are built with the same scripts (C192); what only TidySafe needs is in `scripts\build-app.ps1`. Go ≥ 1.27: `go.mod` names the exact version (such as `go 1.27.5`), as in DeskSafe and RestoreSafe, so an older Go with known security holes in its standard library can't build a release (C190). It is raised with every new Go version. `tidysafe version` prints the version, commit and Go version.

### 4.5 Allowed dependencies

| Module | Use | License |
|---|---|---|
| `golang.org/x/sys` | rename flags, flock, peer creds, rlimits; PC app: `windows` (DPAPI, registry, tray, shell) | BSD-3 |
| `golang.org/x/text` | NFC, case folding | BSD-3 |
| `golang.org/x/crypto` | PC app: `ssh`, `ssh/knownhosts` | BSD-3 |
| `go.yaml.in/yaml/v4` | strict YAML | MIT/Apache-2.0 |
| `modernc.org/sqlite` | pure-Go SQLite | BSD-3 |
| `github.com/oklog/ulid/v2` | run IDs | Apache-2.0 |
| `github.com/phsc84/safekit` | PC app: `win32`, `widget`, the window toolkit shared with RestoreSafe and DeskSafe; tests: `guitest` | GPL-3.0 |

Adding a module requires updating this table, and a module nothing uses any more leaves it (`internal/archtest`). `check.ps1` runs `govulncheck`. The programs `ci`, `quality`, `winres` and `licences` of safekit, and `staticcheck`, `govulncheck` and `deadcode`, are tools for development (`tool` in `go.mod`), not part of the programs.

`modernc.org/libc` (indirect) has exactly the version in the `go.mod` of the `modernc.org/sqlite` in use, as its documentation demands; both change together. Dependabot leaves it alone, and `internal/archtest` compares the two.

**Licences (C187).** `THIRD_PARTY_LICENSES` lists every module in the two programs with its licence, as in DeskSafe; the job `static` compares it with what is built (`go tool licences check`, C197). The ZIP of a release has it, `LICENSE` and the licence texts of the modules as built (`Go-modules.txt`, written by `go tool licences write`) in the folder `licenses` next to `tidysafe-pc.exe`.


---

## 5. Package design

### 5.1 Dependency rules (enforced by `internal/archtest` via `go/parser`)

- Only `executor`, `rulesrepo`, `journal` and `ingest` may import `fsx/mutate`.
- `ingest` may import only `config`, `fsx`, `fsx/mutate`, `control` (client) and `clock`. It must not import `extract`, `llm`, `rules`, `index` or `journal`, and it must not open network connections other than the control socket.
- `rules`, `dates`, `grounding`, `decide`, `naming` and `yamltext` are pure: no filesystem, network or clock access except via parameters. `llm` may only talk HTTP to the configured endpoint. It contains the `Provider` interface and one file per backend; no other package knows which backend is in use.
- `api` and `control` never call `executor`. They submit commands to `pipeline` through a channel. No daemon package imports `html/template` or `text/template`: there is no web page (D36).
- Only `extract` (tool runner) and `rulesrepo` (git) may import `os/exec`.
- No package imports `net/smtp`, `net/mail` or any HTTP client other than `llm`'s (I11) and `pcapp`'s (PC binary only; through the tunnel, I17).
- PC side: `cmd/tidysafe-pc`, `pcapp` (with `pcapp/win`), `pcsetup` and `pcgui` (with `view`) import only the standard library, `x/sys/windows`, `x/crypto/ssh` (+ `knownhosts`), `clock`, `version`, `wire`, each other and the embedded icons (`deploy/pc/icons`); no daemon package. `pcsetup` does not import `pcgui`; `view` imports only `wire`. Only `pcgui` itself imports the toolkit (`win32`, `widget` of safekit), whose own tests make sure that it touches no files, network or other programs. No daemon package imports `pcapp`, `pcsetup`, `pcgui` or `x/crypto/ssh`. No PC package calls `ssh.Client.NewSession`, `ssh.Session.RequestPty` or opens any other channel than `direct-tcpip` (I15, I17, D30), except `pcsetup/mac.go`, the admin login of the maintenance runs (§20.3.1, C111). `go list -deps ./cmd/tidysafe-pc` contains no SQLite.
- No PC package imports `os/exec` or calls `net.Listen` (or any other listener): the app opens no port (I17). Only `pcapp` and `pcsetup` import `golang.org/x/crypto/ssh`; only `pcsetup` opens session channels (the maintenance runs, §20.3.1). Opening `app.log` and, at the end of setup, the installed app go through `ShellExecuteW` like a double-click (§20.3 step 10, §20.7.2).
- Windows-only code is in `pcapp/win` (build tag `windows`); the rest of `pcapp` is platform-neutral behind interfaces (SSH dialer, clock, Windows layer).

### 5.2 Concurrency model

- **Worker goroutine** (`pipeline`): owns the executor, the journal writer and index writes. It processes scan runs and commands (UI resolutions, `seen`, control commands) sequentially from one queue. The ingest agent and page images have a queue of their own, which it also serves while the model thinks and while it reads a document of the archive (C234).
- **API and control goroutines**: read via a read-only SQLite connection. They submit a function to the worker (`Daemon.Do`) and wait up to 60 s (HTTP 504 / socket `timeout`; the command still completes and is logged).
- **Health goroutine**: probes the LLM endpoint (`Provider.Info`), the archive volume and the disk every 60 s. It submits `health` and `attention_changed` events to the worker on change. They have a queue of their own, too: nobody waits for them, so they never break off what the worker is doing (C234).
- At most one extractor child process and one LLM request run at a time; only a page image the user looks at is made beside a document of the archive that is being read (C234).

### 5.3 Core types

The code defines the types; this table says what they mean and where they are.

| Type | File | Meaning |
|---|---|---|
| file ID | `string` | SHA-256 of the content, 64 lowercase hex characters |
| root name | `executor/executor.go` | `inbox`, `review`, `duplicates`, `archive_root`, `trash` |
| `executor.Loc` | `executor/executor.go` | root and path; the path is relative, slash-separated and NFC |
| `fsx.Identity` | `fsx/fsx.go` | device, inode, size and modification time: the same file in the same state |
| `dates.Date` | `dates/date.go` | `YYYY-MM-DD`; day 0: only the month is known, `YYYY-MM` (C133) |
| `extract.FileType` | `extract/text.go` | `pdf`, `jpeg`, `png`, `tiff`, `heic` |
| `extract.Facts` | `extract/extract.go` | what was read from a document; the text is normalized (§9.4) and at most 1 MiB |
| `decide.Proposal` | `decide/decide.go` | category, issuer, date, account and the method behind them: `rule`, `archive`, `llm`, `user`, `imported` |
| `decide.Decision` | `decide/decide.go` | `file`, `review`, `duplicate`, `defer` or `skip`, with a reason (§10.6) |
| `pipeline.AttentionItem` | `pipeline/commands.go` | a condition for the user (§19.3); codes only, no text of a document |

### 5.4 Interfaces

| Interface | File | Contract |
|---|---|---|
| `clock.Clock` | `clock/clock.go` | the only source of the current time |
| `extract.Extractor` | `extract/extract.go` | reads one file with the permitted tools; changes nothing |
| `llm.Provider` | `llm/provider.go` | one model server (§10.2) |
| `journal.Journal` | `journal/journal.go` | `Append` assigns number, time and hashes and syncs before it returns |
| `executor.Executor` | `executor/executor.go` | the only code that moves documents: `Move`, `Purge` (the only removal, §12.8) and `Recover` (§12.5). Each writes an intent before and a result after |



---

## 21. Security model

### 21.1 Measures

- OS separation and permissions (§6), verified by `doctor`, the startup checks and `config_tamper` on every scan.
- No shell: allowlisted tools through `internal-exec` with fixed argv, in a file sandbox (§9).
- Prompt injection: no tools, enum output, nonce delimiters, grounding, the approvals gate, human approval of rules.
- API per §18.3; tunnel per §20; journal tamper evidence per §15 and §20.5; secrets per §6.5.
- Data at rest: FileVault on the boot disk; an encrypted APFS archive volume that auto-mounts at boot without a GUI login.

### 21.2 Threats

| Threat | Mitigation |
|---|---|
| Document text steering the LLM | I4, I5, schema, grounding, review and approvals gates |
| Compromised model server or model file | user of its own without access to documents, socket, API or network; read-only model, checked by digest (D34, App. K, C119, C123) |
| Malicious file exploiting a parser | child process, file sandbox (§9.1, C124), rlimits, timeout, no network, tmp copy |
| Inbox tricks (symlinks, hard links, dirs, swapped files) | skip rules, identity check, post-move verification |
| Unmounted volume → writes to the boot disk | `st_dev` + marker before every move |
| Compromised daemon rewriting the policy | ownership (I6), `config_tamper` halt |
| Journal tampering or truncation | hash chain, tail vs index, PC anchors, `verify-log --anchors-file` |
| Network attacker | API on loopback only; SSH key (DPAPI) and pinned host key; restricted tunnel user; no daemon egress |
| Stolen PC key file | DPAPI blob, useless on another PC or account; the token is needed too; both are removed on the Mac |
| A web page or program on the PC | no port on the PC; on the Mac no request without the token, none from a browser (§18.3) |
| Private data on GitHub | I14 guard layers |

### 21.3 Egress firewall

The pf anchor (App. G) allows `tidysafe` only to reach Ollama on loopback and to answer the PC app. It is loaded at boot as `com.apple/tidysafe`, without editing `/etc/pf.conf`, and S16 tells the daemon whether it is active (C93). Go-live verification:

- `sudo -u tidysafe /usr/bin/curl -m 5 https://example.com` must fail;
- the interface must still work through the tunnel.

The same anchor limits the model server (user `tidysafe-llm`, C123) to connections from `127.0.0.1` to `127.0.0.1`, without the ports of SSH, file sharing, screen sharing and the API. S17 tells the daemon whether the server runs as that user.


---

## 24. Milestones

| M | Scope | Definition of done |
|---|---|---|
| M0 | Local repo from the appendices, privacy guard + hooks, `Makefile`; config; startup checks + `doctor`; fs primitives + probe; journal (JCS, chain, lock, torn tail, verify-log incl. anchors); index + projection + reindex; control socket; secrets; CLI skeleton | `doctor` green on the target; JCS fuzz/round-trip; reindex equals live on 10k synthetic events; `check.ps1` and `mac-test.ps1` green (§23.6) |
| M1 | Scan, stability, extraction (incl. HEIC, internal-exec), normalization, IBANs, rule engine, dates, decide, executor in dry_run + memo | 50 synthetic docs → expected decisions; no event growth on re-scan; crash points pass |
| M2 | Naming/collisions, duplicates, `index-archive` (incl. sender keys and imported references), **archive match (§10.8)**, *Correct*, **archive reconciliation and SMB share (§12.7, §22.5)**, review store, UI (dashboard, review, history, file, rules, config), supervised + live, undo, retry, halted, kill switch, **ingest agent + iCloud setup (§22.4)** | handler tests incl. 401/403/409/421/423; I1–I3, I7–I10, I12, I13, I16 green; on the target: a file dropped on the PC reaches the inbox and `_ingested/`, and the dataless flag behavior is verified |
| M3 | LLM client, schema, prompt, grounding, approvals gate, rule drafts, impact analysis, append + commit | injection corpus green; impact < 5 s / 10k; remote refusal |
| M4 | Attention evaluation, `/since` + seen, `/anchor`, tunnel setup (App. H), `/api/summary`, web app manifest, eval tooling, QR-bill (optional), **model selection (§23.8)** | since/seen/anchor tests; eval reports for all candidates; model chosen and pinned |
| M4b | **PC app** (`cmd/tidysafe-pc`, §20): supervisor with the embedded SSH client, local port and offline page, poller and balloons, tray, DPAPI, setup and uninstall; the build | PC app tests green in `check.ps1`; PC checklist §23.9 passed on the user's PC; the C59 scripts removed from the repo |
| M5 | Hardening: pf, install checklist, go-live | §23.7 criteria met; `mode: live` |
| M6 | **Native interface** (C136, C137): maintenance window, API `/v1/…`, window with all pages, a token per PC; web pages, local port and Chrome removed | tests of §23.4 (M6, native interface) green; items 16–27 of §23.9 passed by the user |


---

## 25. Open questions

1. **Folder structure and samples:** answered (C58, from the user's archive): final folders and categories, tax documents by tax year (`tax_year: true`), deductible health costs in their own tax category. The samples are the private evaluation set (§23.8).
2. **Model:** decided (C61): `gemma4:12b` without thinking.
3. **Doctor checks S14 and S15:** decided (C71, M4.7): they check the files directly (sshd drop-in, `authorized_keys`, LaunchAgent file, folders) and ask the daemon for the agent's state; they run no program, so §5.1 stays as it is. The installer keeps its `sshd -T` check.


---

# Appendices

## Appendix A — `.gitignore`

```gitignore
# Builds and logs, and the Windows resources each build makes
/dist/
/sandbox/
*.exe
*.syso

# Output of go test
*.test
*.prof
cover.out
coverage.out

# Settings of the editor: only the shared ones
.vscode/*
!.vscode/settings.json
!.vscode/extensions.json
!.vscode/launch.json

# Only in TidySafe: a build for the Mac and the test programs for it
/tidysafe
/bin/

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
# except the pictures of the program icon
!/assets/icon/TidySafe_light_384px.png
!/assets/icon/TidySafe_light_768px.png
!/assets/icon/TidySafe_light_1536px.png

# Private evaluation sets and reports
evalset/
testset/
eval-report*.json

# Settings of the system and of other editors
.DS_Store
.env
.env.*
.idea/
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

# 1. Forbidden files; the pictures of the program icon are the only PNG files allowed
forbidden='(^|/)(policy|rules|secrets)\.ya?ml$|\.jsonl$|\.db(-wal|-shm)?$|\.(pdf|jpe?g|png|tiff?|heic)$|(^|/)\.tidysafe-root$|(^|/)state/|(^|/)audit/|(^|/)anchors\.log$|(^|/)id_[a-z0-9]+$|_tunnel$'
icon_png='assets/icon/TidySafe_light_(384|768|1536)px\.png'
while IFS= read -r f; do
  [ -n "$f" ] && report "forbidden file is tracked: $f"
done < <(git ls-files | grep -vxE "$icon_png" | grep -E "$forbidden" || true)

# 2. Private key material
if git grep -nI -e '-----BEGIN OPENSSH PRIVATE KEY-----' -e '-----BEGIN [A-Z ]*PRIVATE KEY-----' -- . ":(exclude)$self" ":(exclude)docs/SPEC-core.md" >/dev/null; then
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
