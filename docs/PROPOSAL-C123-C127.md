# TidySafe — Spec proposal C123–C127

Follows the review of 2026-12-22, based on C1–C122. Tracked in `IMPLEMENTATION-PLAN.md`, M5c.
Status: **proposal, not implemented**. Everything about macOS here was written without a Mac and has to be tried on the target; each item starts with the check that decides whether it works.

| # | Title | Why | Effort |
|---|---|---|---|
| C123 | The model server gets its own user | Ollama runs as the admin user and could do everything the admin can | installer, pf, doctor |
| C124 | Reading tools in a file sandbox | a malicious PDF could read and change everything the daemon can | runner, one profile |
| C125 | Precedents: every archived document teaches | most existing files are only counted, not learned from | pipeline |
| C126 | Measured confidence | the model's own confidence is useless (C56) | llm, eval |
| C127 | Self-test on the existing archive | measures "filed like before" | eval |

---

## C123 — The model server runs as `tidysafe-llm`

**Today.** `install.sh` starts Ollama with `brew services` as the admin user. That user owns all documents, is in `control.allowed_uids` (so its processes can send `resolve` and `undo`, which move files), may write `policy.yaml` and `~/tidysafe-install/install.sh` (run with sudo later), and has unrestricted network access.

**Decision to add (D34).** The model server is an untrusted compute service. It receives text over loopback and returns text. It cannot read documents, cannot reach the control socket, and cannot use the network.

### Check first (10 minutes, decides everything)

A LaunchDaemon without a GUI session must still get the GPU. Start it as below, then:

1. `ollama ps` must show `100% GPU`.
2. `tidysafe eval` on the test set must be about as fast as before (p95 19 s, C61).
3. The server must start with a model folder it cannot write.

If 1 or 2 fails, stop and keep the LaunchAgent. Then use C123b.

### Principal and files

| Path | Owner:group | Mode |
|---|---|---|
| user and group `tidysafe-llm` (hidden, shell `/usr/bin/false`, **not** in `tidysafe` or `staff`) | | |
| `/usr/local/var/tidysafe-llm/` | root:tidysafe-llm | 0750 |
| `/usr/local/var/tidysafe-llm/models/` (files 0640) | root:tidysafe-llm | 0750 |
| `/usr/local/var/tidysafe-llm/home/` | tidysafe-llm:tidysafe-llm | 0700 |
| `/usr/local/var/tidysafe-llm/log/` | tidysafe-llm:tidysafe-llm | 0700 |

The server cannot change its own model: `/api/pull`, `/api/create` and `/api/delete` fail for lack of write access.

### `deploy/launchd/tidysafe-llm.plist` → `/Library/LaunchDaemons/local.tidysafe.llm.plist`

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>             <string>local.tidysafe.llm</string>
  <key>UserName</key>          <string>tidysafe-llm</string>
  <key>GroupName</key>         <string>tidysafe-llm</string>
  <key>InitGroups</key>        <false/>
  <key>ProgramArguments</key>
  <array>
    <string>/opt/homebrew/opt/ollama/bin/ollama</string>
    <string>serve</string>
  </array>
  <key>WorkingDirectory</key>  <string>/usr/local/var/tidysafe-llm/home</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key>                      <string>/usr/local/var/tidysafe-llm/home</string>
    <key>OLLAMA_HOST</key>               <string>127.0.0.1:11434</string>
    <key>OLLAMA_MODELS</key>             <string>/usr/local/var/tidysafe-llm/models</string>
    <key>OLLAMA_NO_CLOUD</key>           <string>1</string>
    <key>OLLAMA_NOPRUNE</key>            <string>1</string>
    <key>OLLAMA_NUM_PARALLEL</key>       <string>1</string>
    <key>OLLAMA_MAX_LOADED_MODELS</key>  <string>1</string>
  </dict>
  <key>RunAtLoad</key>         <true/>
  <key>KeepAlive</key>         <true/>
  <key>ThrottleInterval</key>  <integer>30</integer>
  <key>Umask</key>             <integer>63</integer>
  <key>StandardOutPath</key>   <string>/dev/null</string>
  <key>StandardErrorPath</key> <string>/usr/local/var/tidysafe-llm/log/ollama.err</string>
</dict>
</plist>
```

`OLLAMA_DEBUG` stays off: a debug log may contain document text.

### Additions to `deploy/pf/tidysafe.anchor`

```pf
# The model server (user tidysafe-llm) answers on loopback and talks to its own runner process there
# (a random port). It must not reach the UI, SSH, file or screen sharing, must not pose as the UI
# while the daemon is down, and has no network.
block drop out quick on lo0 proto tcp from any to any port { 22 445 5900 8484 } user tidysafe-llm
block drop out quick on lo0 proto tcp from any port 8484 to any user tidysafe-llm
pass  out quick on lo0 proto tcp from 127.0.0.1 to 127.0.0.1 user tidysafe-llm flags any no state
block drop out quick proto { tcp udp } from any to any user tidysafe-llm
```

The installer replaces the port of `ui.bind` in the new lines too (`sed` today matches only `port 8484 to`), and `pf_ok` checks the new rules. If the server uses `::1`, add `inet6`.

### Installer

1. Create user and group (as for `tidysafe-tunnel`).
2. `brew services stop ollama` as the admin user, so that port 11434 is free.
3. Fetch the model with a short-lived server of the admin user: `OLLAMA_HOST=127.0.0.1:11435`, `OLLAMA_MODELS=<staging folder>`, `ollama pull`, stop. Copy to `models/` with the owner and modes above. On the first run, copy the existing `~/.ollama/models` instead of downloading 8 GB again.
4. Write the model's digest into `classification.llm.model_digest` if it is empty (enforced since C119).
5. Install the plist, start it, wait for `/api/version`.
6. Refuse a server version older than a minimum kept in the installer (known defects in the model loader).

### Checks (installer, doctor, `golive-check.sh`)

| As user `tidysafe-llm` | Expected |
|---|---|
| `ls <each archive folder>`, `ls <inbox>`, `ls /Users/tidysafe/state`, `ls ~ADMIN` | refused |
| write into `models/` | refused |
| connect to the control socket | refused |
| `curl -m 5 https://example.com`, `curl -m 5 http://127.0.0.1:8484/healthz` | time out |
| `/api/chat` with the model, asked by `tidysafe` | answers |

If an archive folder is readable for everybody by its own rights, the installer must remove that (`chmod o-rwx`), after asking.

New doctor check **S17**: the process on port 11434 belongs to `tidysafe-llm`; attention `llm_not_isolated` (warning) otherwise.

### C123b — if the GPU is not available to a LaunchDaemon

Keep the LaunchAgent, start `ollama serve` through `sandbox-exec` with a profile that denies reading `~/Library/Mobile Documents`, `~/Documents`, `~/Desktop`, `~/.ssh`, `~/tidysafe-install`, `/usr/local/etc/tidysafe`, the archive disk and the control socket, denies writing outside `~/.ollama`, and denies all network except loopback. This is weaker: it is the same user, and `sandbox-exec` is deprecated by Apple.

---

## C124 — Reading tools in a file sandbox

**Today.** `pdfinfo`, `pdftotext`, `pdftoppm`, `tesseract` and `sips` parse untrusted files as the user `tidysafe`. `internal-exec` limits CPU time, file size and open files; pf blocks the network. File access is not limited: code executed through a parser defect can read `secrets.yaml` and `sender.key`, rewrite the journal and, in `supervised` and `live`, change every archived document. This is the more likely way in than the model, because the parsers see the raw file.

**Change.** `internal-exec` starts the tool as `/usr/bin/sandbox-exec -p <profile> -D WORK=<per-file tmp folder> <tool> …`. Same argv otherwise.

```scheme
(version 1)
(deny default)
(import "bsd.sb")
(allow process-exec (subpath "/opt/homebrew") (literal "/usr/bin/sips"))
(allow file-read* (subpath "/opt/homebrew") (subpath "/usr/lib") (subpath "/usr/share")
                  (subpath "/System") (subpath "/Library/Fonts") (subpath (param "WORK")))
(allow file-write* (subpath (param "WORK")) (literal "/dev/null"))
(deny network*)
```

**Check first.** Run the extraction tests on the Mac with this profile; `sips` may need more (`mach-lookup`). If only `sips` fails, run it without the profile and note it: HEIC files are rare.

**Tests.** A "tool" that reads `state/secrets.yaml`, writes into the archive or connects to 127.0.0.1 fails; the 50 acceptance documents give the same text as without the sandbox.

---

## C125 — Precedents: every archived document teaches

**Today.** An archived file becomes a reference only if its folder and name follow a template, a learned scheme, or a rule confirms it. All others are hashed and otherwise ignored. Checked with a test: three electricity bills `Wohnen/Strom/2025/Stromrechnung <month>.pdf` → `imported: 0`; the next bill of the same sender → `no_rule`, no folder proposed.

**Change.** New step between archive match and LLM. It only ever **proposes**; the document always goes to review with reason `like_archived`. After approval it is an ordinary reference, and the archive match files the next one.

1. **Read all tracked files.** Files without `method` are extracted like imports (low priority, 20 s slices, text cached), `extraction_done` with sender keys. No `classification`.
2. **Compare** the new document with all archived texts:
   - *Letterhead evidence:* same sender IBAN key, company number or web domain; the contradiction check of C117 applies.
   - *Form similarity:* words of `text_head` without digits, case-folded; weight = inverse document frequency over the archive; cosine similarity. Recurring documents of one sender differ mainly in digits.
   - Candidate = evidence **and** similarity ≥ `min_similarity`, or similarity ≥ `min_similarity_alone`. Both values come from C127, not from this text.
3. **Folder.** Folders of the candidates as patterns (`naming.DirPattern`, C115). If at least 2 candidates share one pattern and no candidate of the last 2 years has another, propose it. If there are several, list them as choices in the review form.
4. **Category** = the one whose `dir`, or whose references, lie in that folder; otherwise the LLM's.
5. **File name** as before. If the names of the candidates share a pattern (date, issuer, fixed words), offer it as the learned name scheme.

**Also use it for senders with several categories** (§10.8 step 4, today always review or a rule): compare only with this sender's references. If the most similar 3 are of one category and the best of another category is clearly less similar, take that category. This replaces most hand-written bank rules.

**Journal.** `classification` with `method: precedent`, `ref_file_ids` (at most 3), `similarity_pm`, `dir_pattern`. Integers only (§15.2).

**Give the LLM the choice.** If step 3 finds several folders, add to the user message: "Similar archived documents were filed as: 1. <category>, 2. <category>". Category IDs only, no paths or names.

---

## C126 — Measured confidence instead of claimed confidence

The model claims at least 0.90 in every case, wrong ones included (C56). `/api/chat` can return `logprobs` and `top_logprobs`. Take the probability of the first token that tells the categories apart, and the distance to the second-best category, as `margin_pm`. Journal it, do not show it. `eval` prints right and wrong answers per margin range; `auto_file` may use it only if §23.8 gate 1 passes with it.

**Check first:** whether the server returns `logprobs` together with `format: <schema>` for the chosen model.

Two more, both in review only:

- **Ask the model for the date** when the archive match or a rule found everything except the date (rows 11, 16). The grounded answer is pre-filled with `date_source: llm`; the document still goes to review.
- **Letterhead date** `Place, 3. November 2026` as the weakest keyword, only in `text_head`, only without any other dated keyword, and only within the last 400 days. The limit matters: `Name, 05.06.2013` on a medical bill is a date of birth.

---

## C127 — Self-test on the existing archive

`tidysafe eval --archive [--from YEAR]`: go through the archive by document date. For each document, use only older ones as references and predict folder and category. Nothing is moved or journaled.

| Output | Meaning |
|---|---|
| same folder except the year | the goal: "filed like before" |
| other folder | must be 0 for documents that would be filed without review |
| review, with the right folder proposed | acceptable |
| review, without a folder | the gap C125 closes |

Counts by sender rank and category only; no names, as for C61. Run it before and after C125 and choose the two thresholds with it. **Gate for `live`:** no document filed into another folder.
