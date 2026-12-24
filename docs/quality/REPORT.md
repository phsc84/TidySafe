# tidysafe: quality report

Written by `go run ./tools/quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 2 (Maintainable).** The goal is level 3. Measured 2026-12-24 at `146ce70`.

## Conditions

| Level | Condition | Target | Now | State |
|---|---|---|---|---|
| 1 | Findings of gofmt | 0 | 0 | met |
| 1 | Findings of vet | 0 | 0 | met |
| 1 | Findings of staticcheck | 0 | 0 | met |
| 1 | Findings of govulncheck | 0 | 0 | met |
| 1 | Findings of deadcode | 0 | 0 | met |
| 1 | Findings of tests | 0 | 0 | met |
| 1 | Checks run before every merge | yes | `scripts\check.ps1` before every merge (no CI service, D17) | met |
| 2 | Functions with a complexity over 20 | 0 without a reason | 0, and 3 with a reason | met |
| 2 | Functions over 100 lines | 0 without a reason | 0, and 3 with a reason | met |
| 2 | Files over 500 lines | 0 without a reason | 0, and 5 with a reason | met |
| 2 | Test coverage of the program | 75 % | 78.6 % | met |
| 2 | Critical packages with 90 % coverage | all | 13 of 13 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 71.5 % | **open** |
| 3 | Failures with a test, for each operation that changes files | all | 10 of 16 | **open** |
| 3 | Serious defects in the last full review | 0 | 2 (2026-12-24) | **open** |
| 4 | Full reviews in a row without a serious defect | 2 | 0 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 1 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 100.0 % | 93 % | 60 of 115 |
| `internal/executor` | 98.0 % | 88 % | 60 of 252 |
| `internal/fsx` | 90.1 % | 82 % | 60 of 67 |
| `internal/fsx/mutate` | 94.1 % | 87 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 79 % | 33 of 33 |
| `internal/index` | 95.9 % | 82 % | 60 of 478 |
| `internal/ingest` | 91.5 % | 70 % | 60 of 345 |
| `internal/journal` | 95.9 % | 82 % | 60 of 388 |
| `internal/naming` | 95.3 % | 83 % | 60 of 229 |
| `internal/pipeline` | 91.1 % | 63 % | 60 of 3145 |
| `internal/rules` | 99.7 % | 87 % | 60 of 245 |
| `internal/rulesrepo` | 99.2 % | 85 % | 60 of 86 |
| `internal/secrets` | 90.1 % | 87 % | 60 of 101 |

## Above a size limit, without a reason

Measured: 298 files, 2541 functions.

None.

## Failure tests

| Operation | crash | disk full | drive missing | cancel |
|---|---|---|---|---|
| File a document | `internal/executor TestCrashPoints` | `internal/pipeline TestJournalFailureHalts` | `internal/pipeline TestRunArchiveUnavailable` | n/a: a move is one rename |
| Take in an upload | `internal/ingest TestReconcile` | **open** | **open** | `internal/ingest TestKillSwitchStopsReconcile` |
| Empty the bin | `internal/executor TestRecoverPurge` | `internal/pipeline TestJournalFailureHalts` | **open** | n/a: each file is removed in one step |
| Save rules and settings | **open** | **open** | **open** | n/a: saving is one step |

## Full reviews

| Date | Review | Serious defects | Items |
|---|---|---|---|
| 2026-12-24 | Refactoring round 1 | 3 | RF-10, RF-11, RF-13 |
| 2026-12-24 | Refactoring round 2 (worker, executor, recovery, ingest agent, journal) | 2 | RF-52, RF-53 |

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.

<details><summary>internal/decide: 4</summary>

- `decide.go:192 decideRule: without hintDate(in, p)`
- `decide.go:272 payment: without p.DateSource = DateFromPrint`
- `llm.go:109 decidePrecedent: p.Category == "" || p.Issuer == "" with &&`
- `llm.go:127 decidePrecedent: without p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM`

</details>

<details><summary>internal/executor: 7</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:225 Executor.Move: err != nil || !info.Regular() with &&`
- `executor.go:309 Executor.Move: without crashAt("after_intent")`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev with &&`
- `executor.go:363 Executor.Move: without crashAt("before_result")`
- `recover.go:140 Executor.examine: not (dst.Identity.Ino == in.Expect.Ino)`

</details>

<details><summary>internal/fsx: 11</summary>

- `fsx.go:108 CheckCanonical: return nil for the error fmt.Errorf("fsx: %w", err) (no test gets there)`
- `fsx.go:146 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err)`
- `fsx.go:149 ReadMarker: return nil for the error fmt.Errorf("%w: %s is not a regular file", ErrMarker, path)`
- `fsx.go:153 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err)`
- `fsx.go:158 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err) (no test gets there)`
- `fsx.go:73 CheckRel: rel == "" || strings.HasPrefix(rel, "/") with &&`
- `fsx.go:96 CheckCanonical: !filepath.IsAbs(root) || filepath.Clean(root) != root with &&`
- `stat_darwin.go:18 infoOf: return nil for the error fmt.Errorf("fsx: no stat information for %s", fi.Name()) (no test gets there)`
- `stat_darwin.go:37 VolumeOf: return nil for the error fmt.Errorf("fsx: %w", err)`
- `stat_darwin.go:41 VolumeOf: return nil for the error err (no test gets there)`
- `stat_darwin.go:45 VolumeOf: return nil for the error fmt.Errorf("fsx: statfs %s: %w", path, err) (no test gets there)`

</details>

<details><summary>internal/fsx/mutate: 6</summary>

- `mutate.go:116 Probe: return nil for the error fmt.Errorf("%w: rename onto an existing file returned %v, want EEXI... (no test gets there)`
- `mutate.go:119 Probe: return nil for the error fmt.Errorf("%w: the existing file was replaced", ErrProbe) (no test gets there)`
- `mutate.go:122 Probe: return nil for the error fmt.Errorf("%w: rename to a free name: %v", ErrProbe, err) (no test gets there)`
- `mutate.go:125 Probe: return nil for the error fmt.Errorf("%w: the renamed file has the wrong content", ErrProbe) (no test gets there)`
- `mutate.go:73 Mkdir: return nil for the error err (no test gets there)`
- `rename_darwin.go:33 SyncDir: return nil for the error fmt.Errorf("mutate: fsync %s: %w", dir, err) (no test gets there)`

</details>

<details><summary>internal/grounding: 7</summary>

- `grounding.go:38 Issuer: utf8.RuneCountInString(i) < minIssuerRunes with <=`
- `grounding.go:53 hasWords: from < len(hay) with <=`
- `grounding.go:55 hasWords: j < 0 with <=`
- `grounding.go:84 Amount: without whole = strings.TrimLeft(whole, "0")`
- `grounding.go:86 Amount: without whole = "0" (no test gets there)`
- `grounding.go:93 Amount: i > 0 && (len(whole)-i)%3 == 0 with ||`
- `grounding.go:93 Amount: i > 0 with >=`

</details>

<details><summary>internal/index: 11</summary>

- `index.go:86 Open: without db.SetMaxOpenConns(1)`
- `project.go:292 projector.configLoaded: not (oldRules != d.RulesSHA256)`
- `project.go:50 projector.decode: return nil for the error err (no test gets there)`
- `project_files.go:165 projector.decision: return nil for the error err (no test gets there)`
- `project_files.go:228 projector.moved: return nil for the error p.exec('UPDATE files SET last_seq = ? WHERE file_id = ?', p.rec.Seq...`
- `project_files.go:272 projector.trashed: without actorID = *p.rec.ActorID`
- `project_review.go:117 projector.filedByUser: without kept = *k`
- `project_review.go:29 projector.reviewCreated: not (d.Fields != nil)`
- `project_review.go:87 projector.reviewResolved: !d.Corrected && proposalJSON.Valid with ||`
- `rebuild.go:54 Rebuild: return nil for the error fmt.Errorf("index: keep old index: %w", err) (no test gets there)`
- `sync.go:89 Index.SyncWithJournal: not (err != nil)`

</details>

<details><summary>internal/ingest: 18</summary>

- `agent.go:175 Agent.openSource: return nil for the error err (no test gets there)`
- `agent.go:178 Agent.openSource: without f.Close()`
- `agent.go:209 Agent.hello: without a.say("config", "daemon and agent use the same folders")`
- `discard.go:128 Agent.moveToTrash: n <= maxSuffix with <`
- `discard.go:140 Agent.moveToTrash: not (serr != nil)`
- `discard.go:82 Agent.toTrash: return nil for the error err`
- `discard.go:90 Agent.toTrash: return nil for the error err`
- `files.go:111 Agent.look: now.Sub(f.since) < a.p.Ingest.StableAfter.D() with <=`
- `files.go:216 Agent.take: return nil for the error errors.New("ingest: not accepted")`
- `files.go:227 Agent.take: without f.since = a.clk.Now()`
- `files.go:263 Agent.openUpload: err != nil || info.Dataless || info.Identity != want with &&`
- `files.go:273 Agent.openUpload: not (err == nil)`
- `files.go:274 Agent.openUpload: without err = errChanged (no test gets there)`
- `files.go:279 Agent.openUpload: return nil for the error err (no test gets there)`
- `files.go:337 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:372 Agent.removeTemp: not (err != nil)`
- `files.go:410 Agent.moveDone: return nil for the error mutate.ErrExist (no test gets there)`
- `os_unix.go:22 lockDir: return nil for the error err`

</details>

<details><summary>internal/journal: 11</summary>

- `find.go:58 findInFile: return nil for the error fmt.Errorf("journal: %w", err) (no test gets there)`
- `find.go:64 findInFile: next.Seq != rec.Seq+1 || next.PrevHash != rec.Hash with &&`
- `find.go:79 HashAt: return nil for the error err`
- `journal.go:116 Journal.Close: without j.lock.Close()`
- `journal.go:226 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:229 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:300 syncDir: not (err != nil)`
- `journal.go:323 writeFileSync: return nil for the error syncDir(filepath.Dir(path))`
- `record.go:127 encodeLine: return nil for the error err (no test gets there)`
- `record.go:161 parseLine: without dec.DisallowUnknownFields()`
- `record.go:162 parseLine: without dec.UseNumber()`

</details>

<details><summary>internal/naming: 10</summary>

- `override.go:122 yearPattern: seg[i] <= '9' with <`
- `override.go:139 datePattern: b <= '9' with <`
- `override.go:150 datePattern: i > 1 && name[i-1] == '-' with ||`
- `override.go:176 NamePattern: without name = replace(name, p.Payment, "{payment}") (no test gets there)`
- `override.go:177 NamePattern: without name = replace(name, p.Issuer, "{sender}") (no test gets there)`
- `parse.go:125 compiled: not (len(compiledRE) >= maxCompiled)`
- `parse.go:128 compiled: without compiledRE[expr] = re`
- `render.go:86 Target: len(base) <= MaxBaseBytes with <`
- `render.go:91 Target: len(r) <= 1 with <`
- `render.go:91 Target: len(r) <= 1 || !strings.Contains(p.NameTemplate, "{issuer}") with &&`

</details>

<details><summary>internal/pipeline: 22</summary>

- `archive.go:163 archiveMatcher.keepRecent: without m.group = kept`
- `checks.go:149 RunChecks: return nil for the error errSkip (no test gets there)`
- `commands.go:242 Daemon.reindex: without d.ix, d.apply = reopened, reopened.Apply`
- `daemon.go:175 Daemon.Run: without d.runJob(jb) (no test gets there)`
- `doctoronly.go:227 includesDropIns: not (f == "/"+sshdIncludeDir+"/*.conf") (no test gets there)`
- `documents.go:174 Daemon.renderPreview: return nil for the error err (no test gets there)`
- `failures.go:152 Daemon.retry: not (d.run != nil)`
- `filing.go:47 accountLabel: not (ok)`
- `indexarchive.go:175 Daemon.importJobOf: job.target == nil && !d.byRules(f.rel) && !d.unread(k.fileID, f.rel) with ||`
- `indexarchive.go:309 archiveWalk.add: w.failed-- for w.failed++ (no test gets there)`
- `ingest.go:164 Daemon.ingestKnown: !d.row('SELECT root, rel_path FROM files WHERE file_id = ? AND stat... with &&`
- `learn.go:51 Daemon.ruleTarget: !ok || !strings.EqualFold(topFolder(c.Dir), topFolder(rel)) with &&`
- `listener_darwin.go:36 parseListener: at+n > len(b) with >= (no test gets there)`
- `llm.go:186 Daemon.classifyLLM: without found.DirPattern, found.NamePattern, found.SchemeRef = new(pr.DirPa...`
- `reconcile.go:157 Daemon.syncMoves: w.failed > 0 || len(w.unstable) > 0 with &&`
- `reconcile.go:222 Daemon.recordSync: return nil for the error err`
- `review.go:433 Daemon.nextReviewID: return nil for the error err (no test gets there)`
- `rulesedit.go:147 CheckRulesText: without pr.Text = m[2]`
- `state.go:90 writeAtomic: without werr = f.Sync()`
- `state.go:92 writeAtomic: not (werr == nil)`
- `study.go:65 Daemon.sameAsBefore: not (err != nil) (no test gets there)`
- `target.go:47 folderDate: without date.Y = y`

</details>

<details><summary>internal/rules: 8</summary>

- `eval.go:47 prepare: not (name == "filename")`
- `eval.go:47 prepare: not (name == "qr_creditor")`
- `plain.go:52 yamlFields: tag != "" && tag != "-" with ||`
- `rules.go:232 compileRule: *r.Priority < 0 with <=`
- `rules.go:232 compileRule: *r.Priority > MaxPriority with >=`
- `rules.go:248 compileRule: nodes > MaxNodes with >=`
- `rules.go:320 compileCondition: utf8.RuneCountInString(v) > MaxItemChars with >=`
- `rules.go:399 Node.describe: len(kids) > 1 with >=`

</details>

<details><summary>internal/rulesrepo: 9</summary>

- `append.go:108 Overwrite: without err = f.Sync()`
- `append.go:110 Overwrite: not (err == nil)`
- `append.go:111 Overwrite: without err = cerr`
- `append.go:117 Overwrite: without os.Remove(tmp)`
- `append.go:121 Overwrite: without d.Sync()`
- `append.go:138 Commit: without cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "GIT_CONFI...`
- `append.go:54 Extend: len(old) > 0 with >=`
- `append.go:54 Extend: not (old[len(old)-1] != '\n')`
- `append.go:70 quote: without enc.SetEscapeHTML(false)`

</details>

<details><summary>internal/secrets: 8</summary>

- `perm_unix.go:18 checkModeOwner: return nil for the error fmt.Errorf("%w: %s: no owner information", ErrInsecure, path) (no test gets there)`
- `secrets.go:167 update: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:224 readChecked: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:251 writeAtomic: return nil for the error syncDir(dir)`
- `secrets.go:262 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:263 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:275 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:276 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`

</details>
