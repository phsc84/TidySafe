# tidysafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 3 (Proven).** The goal is level 3. Measured 2026-12-30 at `889ee30`.

## Conditions

| Level | Condition | Target | Now | State |
|---|---|---|---|---|
| 1 | Findings of gofmt | 0 | 0 | met |
| 1 | Findings of vet | 0 | 0 | met |
| 1 | Findings of staticcheck | 0 | 0 | met |
| 1 | Findings of govulncheck | 0 | 0 | met |
| 1 | Findings of deadcode | 0 | 0 | met |
| 1 | Findings of tests | 0 | 0 | met |
| 1 | Checks run before every merge | yes | CI on every pull request; the same jobs with `scripts\check.ps1` on the PC | met |
| 2 | Functions with a complexity over 20 | 0 without a reason | 0, and 3 with a reason | met |
| 2 | Functions over 100 lines | 0 without a reason | 0, and 3 with a reason | met |
| 2 | Files over 500 lines | 0 without a reason | 0, and 5 with a reason | met |
| 2 | Test coverage of the program | 75 % | 83.2 % | met |
| 2 | Critical packages with 90 % coverage | all | 13 of 13 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 83.2 % | met |
| 3 | Failures with a test, for each operation that changes files | all | 16 of 16 | met |
| 3 | Serious defects in the last full review | 0 | 0 (2026-12-30) | met |
| 4 | Full reviews in a row without a serious defect | 2 | 1 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 7 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 100.0 % | 93 % | 122 of 122 |
| `internal/executor` | 97.7 % | 88 % | 150 of 261 |
| `internal/fsx` | 90.1 % | 82 % | 67 of 67 |
| `internal/fsx/mutate` | 94.1 % | 87 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 79 % | 33 of 33 |
| `internal/index` | 94.9 % | 81 % | 150 of 521 |
| `internal/ingest` | 94.3 % | 90 % | 150 of 365 |
| `internal/journal` | 95.3 % | 85 % | 150 of 403 |
| `internal/naming` | 96.6 % | 91 % | 150 of 295 |
| `internal/pipeline` | 94.4 % | 81 % | 150 of 3366 |
| `internal/rules` | 99.1 % | 88 % | 150 of 249 |
| `internal/rulesrepo` | 99.2 % | 84 % | 86 of 86 |
| `internal/secrets` | 90.1 % | 88 % | 101 of 101 |

## Above a size limit, without a reason

Measured: 254 files, 2235 functions.

None.

## Failure tests

| Operation | crash | disk full | drive missing | cancel |
|---|---|---|---|---|
| File a document | `internal/executor TestCrashPoints` | `internal/pipeline TestJournalFailureHalts` | `internal/pipeline TestRunArchiveUnavailable` | n/a: a move is one rename |
| Take in an upload | `internal/ingest TestReconcile` | `internal/ingest TestDiskFullWhileCopying` | `internal/ingest TestCannotRead` | `internal/ingest TestKillSwitchStopsReconcile` |
| Empty the bin | `internal/executor TestRecoverPurge` | `internal/pipeline TestJournalFailureHalts` | `internal/pipeline TestPurgeDriveMissing` | n/a: each file is removed in one step |
| Save rules and settings | `cmd/tidysafe TestPolicyPutCrash` | `cmd/tidysafe TestPolicyPutDiskFull` | `cmd/tidysafe TestPolicyPutDriveMissing` | n/a: saving is one step |

## Full reviews

| Date | Review | Serious defects | Items |
|---|---|---|---|
| 2026-12-24 | Refactoring round 1 | 3 | RF-10, RF-11, RF-13 |
| 2026-12-24 | Refactoring round 2 (worker, executor, recovery, ingest agent, journal) | 2 | RF-52, RF-53 |
| 2026-12-24 | Full review of all critical packages (RF-63) | 3 | C158, C159, C160 |
| 2026-12-24 | Second full review of all critical packages (RF-64) | 1 | C165 |
| 2026-12-24 | Third full review of all critical packages (RF-65) | 2 | C169, C170 |
| 2026-12-24 | Fourth full review of all critical packages (RF-66) | 1 | C174 |
| 2026-12-24 | Fifth full review of all critical packages (RF-67) | 3 | C177, C178, C179 |
| 2026-12-24 | Sixth full review of all critical packages (RF-68) | 0 |  |
| 2026-12-29 | Seventh full review of all critical packages (RF-71) | 1 | C204 |
| 2026-12-29 | Eighth full review of all critical packages (RF-72) | 1 | C205 |
| 2026-12-30 | Ninth full review of all critical packages (RF-73) | 1 | C208 |
| 2026-12-30 | Tenth full review of all critical packages (RF-74) | 2 | C210, C211 |
| 2026-12-30 | Eleventh full review of all critical packages (RF-75) | 1 | C212 |
| 2026-12-30 | Twelfth full review of all critical packages (RF-76) | 1 | C216 |
| 2026-12-30 | Thirteenth full review of all critical packages (RF-77) | 1 | C217 |
| 2026-12-30 | Fourteenth full review of all critical packages (RF-78) | 1 | C219 |
| 2026-12-30 | Fifteenth full review of all critical packages (RF-79) | 1 | C220 |
| 2026-12-30 | Sixteenth full review of all critical packages (RF-80) | 1 | C221 |
| 2026-12-30 | Seventeenth full review of all critical packages (RF-81) | 1 | C222 |
| 2026-12-30 | Eighteenth full review of all critical packages (RF-82) | 1 | C223 |
| 2026-12-30 | Nineteenth full review of all critical packages (RF-83) | 0 |  |

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.

<details><summary>internal/decide: 8</summary>

- `decide.go:195 decideRule: without hintDate(in, p)`
- `decide.go:274 payment: without p.Date = p.DueDate`
- `decide.go:281 payment: without p.DateSource = DateFromPrint`
- `llm.go:109 decidePrecedent: not (p.Category == "")`
- `llm.go:109 decidePrecedent: not (p.Issuer == "")`
- `llm.go:109 decidePrecedent: p.Category == "" || p.Issuer == "" with &&`
- `llm.go:125 decidePrecedent: without p.Date, p.DateSource = in.Generic.Date.String(), DateFromGeneric`
- `llm.go:127 decidePrecedent: without p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM`

</details>

<details><summary>internal/executor: 18</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:225 Executor.Move: err != nil || !info.Regular() with &&`
- `executor.go:293 Executor.Move: without tried[nameKey(name)] = true`
- `executor.go:309 Executor.Move: without crashAt("after_intent")`
- `executor.go:342 Executor.Move: without crashAt("after_rename")`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev with &&`
- `executor.go:402 Executor.Purge: err != nil || !info.Regular() || info.Nlink != 1 with &&`
- `executor.go:438 Executor.Precheck: free < x.MinFreeMB with <=`
- `names.go:73 RateLimiter.SetMax: without r.max = max (no test gets there)`
- `recover.go:107 Executor.Recover: not (in.Op == OpPurge)`
- `recover.go:108 Executor.Recover: without data.Src, data.Dst = &in.Src, nil`
- `recover.go:140 Executor.examine: not (dst.Identity.Ino == in.Expect.Ino)`
- `recover.go:157 Executor.examine: return nil for the error x.syncDirOf(in.Src)`
- `recover.go:179 Executor.holds: return nil for the error err (no test gets there)`
- `recover.go:189 Executor.syncDirOf: return nil for the error err (no test gets there)`

</details>

<details><summary>internal/fsx: 12</summary>

- `fsx.go:108 CheckCanonical: return nil for the error fmt.Errorf("fsx: %w", err) (no test gets there)`
- `fsx.go:146 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err)`
- `fsx.go:149 ReadMarker: return nil for the error fmt.Errorf("%w: %s is not a regular file", ErrMarker, path)`
- `fsx.go:153 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err)`
- `fsx.go:158 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err) (no test gets there)`
- `fsx.go:199 CheckSameAPFS: return nil for the error fmt.Errorf("%w: %s is on a volume that ignores ownership (Finder: G... (no test gets there)`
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

<details><summary>internal/index: 29</summary>

- `check.go:35 CheckReadOnly: return nil for the error err (no test gets there)`
- `index.go:104 OpenReadOnly: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:114 Index.Close: return nil for the error ix.db.Close()`
- `index.go:154 Index.migrate: return nil for the error err`
- `index.go:59 withSynchronousOff: without o.synchronous = "OFF"`
- `index.go:63 dsn: without q.Add("_pragma", "busy_timeout(5000)")`
- `project.go:170 projector.retry: without p.notable = true`
- `project.go:190 projector.ingestStarted: without p.notable = true`
- `project.go:191 projector.ingestStarted: return nil for the error p.setMeta("ingest_state", "running")`
- `project.go:195 projector.ingestStopped: without p.notable = true`
- `project.go:292 projector.configLoaded: not (oldPolicy != d.PolicySHA256)`
- `project.go:292 projector.configLoaded: oldPolicy != d.PolicySHA256 || oldRules != d.RulesSHA256 with &&`
- `project_archive.go:102 projector.archiveAdded: return nil for the error p.bumpRefs()`
- `project_archive.go:13 projector.archiveMoved: without p.notable = true`
- `project_archive.go:49 projector.archiveMoved: return nil for the error p.bumpRefs()`
- `project_archive.go:53 projector.archiveRemoved: without p.notable = true`
- `project_files.go:172 projector.decision: return nil for the error err (no test gets there)`
- `project_review.go:117 projector.filedByUser: without kept = *k`
- `project_review.go:129 projector.filedByUser: return nil for the error p.bumpRefs()`
- `project_review.go:147 projector.countApproval: not (prop.Method == "rule")`
- `project_review.go:30 projector.reviewCreated: without fields = rawOrNil(event.Raw(d.Fields))`
- `project_review.go:78 projector.reviewResolved: return nil for the error p.exec('UPDATE files SET status = 'gone', root = NULL, rel_path = N...`
- `project_review.go:98 projector.itemResolved: without version = nil`
- `rebuild.go:36 Index.CatchUp: len(batch) < catchUpBatch with <=`
- `rebuild.go:39 Index.CatchUp: return nil for the error flush()`
- `sync.go:120 Index.SyncWithJournal: return nil for the error err (no test gets there)`
- `sync.go:135 Index.SyncWithJournal: seq != journalSeq || hash != journalHash with &&`
- `sync.go:55 Index.renew: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `sync.go:61 Index.renew: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`

</details>

<details><summary>internal/ingest: 15</summary>

- `agent.go:127 Agent.Round: without a.say("state", "ingest is enabled")`
- `agent.go:148 Agent.Round: sourceOK && !a.mismatch with ||`
- `agent.go:180 Agent.openSource: return nil for the error err (no test gets there)`
- `agent.go:183 Agent.openSource: without f.Close()`
- `discard.go:140 Agent.moveToTrash: not (serr != nil)`
- `discard.go:145 Agent.moveToTrash: return nil for the error err (no test gets there)`
- `discard.go:90 Agent.toTrash: return nil for the error err`
- `discard.go:93 Agent.toTrash: without f.Close()`
- `discard.go:95 Agent.toTrash: return nil for the error err (no test gets there)`
- `files.go:107 Agent.look: without reported = f.reported`
- `files.go:206 Agent.take: without a.say("upload", "an upload cannot be read: "+reason(err)) (no test gets there)`
- `files.go:221 Agent.take: return nil for the error err`
- `files.go:235 Agent.take: without f.since = a.clk.Now()`
- `files.go:256 Agent.take: without a.retryLater(f)`
- `os_unix.go:36 ownGroup: return nil for the error err (no test gets there)`

</details>

<details><summary>internal/journal: 23</summary>

- `find.go:79 HashAt: return nil for the error err`
- `jcs.go:126 checkKey: k[i] > 0x7e with >=`
- `journal.go:130 Journal.Close: not (j.f != nil)`
- `journal.go:132 Journal.Close: without j.f = nil`
- `journal.go:135 Journal.Close: without unlockFile(j.lock)`
- `journal.go:137 Journal.Close: without j.lock = nil`
- `journal.go:177 Journal.writeLine: not (j.f != nil)`
- `journal.go:178 Journal.writeLine: without j.f.Close()`
- `journal.go:210 Journal.repairTail: return nil for the error err`
- `journal.go:235 Journal.repairTail: return nil for the error err`
- `journal.go:251 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:299 readTail: len(tail) < n with <=`
- `journal.go:310 readTail: tail[i].Seq != tail[i-1].Seq+1 || tail[i].PrevHash != tail[i-1].Hash with &&`
- `journal.go:326 syncDir: return nil for the error d.Sync()`
- `journal.go:342 writeFileSync: not (err != nil)`
- `journal.go:343 writeFileSync: return nil for the error err (no test gets there)`
- `lock_unix.go:18 lockFile: return nil for the error err`
- `record.go:112 computeHash: return nil for the error err (no test gets there)`
- `record.go:128 encodeLine: return nil for the error err (no test gets there)`
- `record.go:162 parseLine: without dec.DisallowUnknownFields()`
- `record.go:163 parseLine: without dec.UseNumber()`
- `verify.go:116 chain.check: without delete(c.want, r.Seq)`
- `verify.go:74 Verify: seq > c.res.LastSeq with >=`

</details>

<details><summary>internal/naming: 13</summary>

- `numbers.go:40 showsNumber: len(digits) >= spacedDigits with >`
- `override.go:149 datePattern: end+1 < len(name) && name[end] == '-' with ||`
- `override.go:194 fixedDates: b <= '9' with <`
- `override.go:199 fixedDates: d.Y < 2100 with <=`
- `paid.go:50 ParsePaid: i > 0 with >=`
- `parse.go:126 compiled: len(compiledRE) >= maxCompiled with >`
- `parse.go:126 compiled: not (len(compiledRE) >= maxCompiled)`
- `parse.go:127 compiled: without clear(compiledRE) (no test gets there)`
- `parse.go:90 templateRE: without tpl = norm.NFC.String(tpl)`
- `render.go:169 ReviewName: without s = strings.TrimRight(string(r[:len(r)-1]), "-") (no test gets there)`
- `render.go:85 Target: len(base) <= MaxBaseBytes with <`
- `render.go:90 Target: len(r) <= 1 || !strings.Contains(p.NameTemplate, "{issuer}") with &&`
- `sanitize.go:42 Sanitize: len(out) > MaxSanitizedRunes with >=`

</details>

<details><summary>internal/pipeline: 29</summary>

- `cache.go:85 Daemon.cachedFiles: err != nil && !errors.Is(err, fs.ErrNotExist) with ||`
- `commands.go:253 Daemon.reindex: seq != jseq || hash != jhash with &&`
- `documents.go:170 Daemon.renderPreview: return nil for the error err (no test gets there)`
- `failures.go:261 Daemon.lostDecision: not (prop.Category != "")`
- `failures.go:43 Daemon.fileError: without f.next = d.clk.Now().Add(backoff[len(backoff)-1])`
- `health.go:231 Daemon.applyHealth: not (r.llmInfo.Digest != "") (no test gets there)`
- `health.go:87 defaultProber.DiskFreeMB: v.FreeMB < min with <=`
- `importfile.go:116 Daemon.importFile: return nil for the error err`
- `indexarchive.go:113 Daemon.indexArchive: return nil for the error control.Errorf(control.CodeConflict, "cannot read the archive (%s)"... (no test gets there)`
- `ingest.go:265 Daemon.ingestTick: without d.ingest.lastSign, d.ingest.hello = now, false`
- `ownfolder.go:167 ownScheme: not (seq < f.seq)`
- `ownfolder.go:77 Daemon.dropWrongAccounts: return nil for the error err (no test gets there)`
- `query.go:48 Daemon.rows: without err = errors.Join(err, rows.Err(), rows.Close())`
- `reconcile.go:160 Daemon.syncMoves: len(plan.removed) > 0 with >=`
- `reconcile.go:188 Daemon.syncMoves: return nil for the error err`
- `reconcile.go:199 Daemon.syncPlanOf: budget != 0 && read > 0 with ||`
- `reconcile.go:199 Daemon.syncPlanOf: d.clk.Now().Sub(start) >= budget with > (no test gets there)`
- `reconcile.go:472 Daemon.learnedSchemes: without s.namePattern = naming.FreeDate(s.namePattern)`
- `review.go:210 corrected: v.Dir != "" || v.Name != "" || pr == nil || pr.Category != v.Catego... with &&`
- `review.go:374 Daemon.Undo: status.String != "archived" || root.String != executor.RootArchive with &&`
- `ruledraft.go:163 Daemon.proposeRule: without dr.Issuer = in.Issuer (no test gets there)`
- `rulesedit.go:253 Daemon.saveRules: not (err != nil)`
- `run.go:159 Daemon.runScan: d.halted != nil || d.journalBroken || d.indexBroken with &&`
- `run.go:356 Daemon.handleStable: !in.TooLarge && in.TypeOK with ||`
- `run.go:358 Daemon.handleStable: return nil for the error err`
- `start.go:183 Daemon.begin: return nil for the error err`
- `state.go:93 writeAtomic: without werr = cerr`
- `study.go:160 typeAllowed: not (ft == string(t))`
- `study.go:223 Daemon.classifyWithoutRule: like == nil || like.Category == "" || like.Issuer == "" with &&`

</details>

<details><summary>internal/rules: 18</summary>

- `eval.go:106 Node.match: n.Field == "text_head" && *hit == "" with ||`
- `eval.go:185 Rule.Dates: out[i].String() < out[j].String() with <=`
- `eval.go:192 Rule.ShowsDate: not (r.Date != nil) (no test gets there)`
- `eval.go:192 Rule.ShowsDate: not (r.Date.re != nil) (no test gets there)`
- `eval.go:192 Rule.ShowsDate: r.Date != nil && r.Date.re != nil with || (no test gets there)`
- `eval.go:48 prepare: name == "filename" || name == "qr_iban" with &&`
- `eval.go:48 prepare: name == "filename" || name == "qr_iban" || name == "qr_creditor" with &&`
- `eval.go:48 prepare: not (name == "filename")`
- `eval.go:49 prepare: without raw = collapse(raw)`
- `rules.go:113 Node.UnmarshalYAML: i+1 < len(v.Content) with <=`
- `rules.go:188 Parse: len(f.Rules) > MaxRules with >=`
- `rules.go:211 Parse: *a.Priority < *b.Priority with <=`
- `rules.go:232 compileRule: *r.Priority < 0 with <=`
- `rules.go:232 compileRule: *r.Priority > MaxPriority with >=`
- `rules.go:316 compileCondition: len(n.Value) > MaxAnyItems with >=`
- `rules.go:320 compileCondition: utf8.RuneCountInString(v) > MaxItemChars with >=`
- `rules.go:396 Node.describe: len(kids) > 1 with >=`
- `rules.go:399 Node.describe: len(kids) > 1 with >=`

</details>

<details><summary>internal/rulesrepo: 14</summary>

- `append.go:108 Overwrite: without err = f.Sync()`
- `append.go:111 Overwrite: without err = cerr`
- `append.go:120 Overwrite: not (err == nil)`
- `append.go:121 Overwrite: without d.Sync()`
- `append.go:122 Overwrite: without d.Close()`
- `append.go:138 Commit: without cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "GIT_CONFI...`
- `append.go:148 Commit: return nil for the error ErrHasRemote (no test gets there)`
- `append.go:54 Extend: len(old) > 0 && old[len(old)-1] != '\n' with ||`
- `append.go:54 Extend: len(old) > 0 with >=`
- `append.go:54 Extend: not (len(old) > 0)`
- `append.go:54 Extend: not (old[len(old)-1] != '\n')`
- `append.go:55 Extend: without b.WriteByte('\n')`
- `append.go:70 quote: without enc.SetEscapeHTML(false)`
- `remote.go:83 configHasRemote: return nil for the error sc.Err()`

</details>

<details><summary>internal/secrets: 12</summary>

- `perm_unix.go:18 checkModeOwner: return nil for the error fmt.Errorf("%w: %s: no owner information", ErrInsecure, path) (no test gets there)`
- `perm_unix.go:34 syncDir: return nil for the error fmt.Errorf("secrets: fsync %s: %w", dir, err) (no test gets there)`
- `secrets.go:167 update: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:224 readChecked: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:227 readChecked: return nil for the error fmt.Errorf("%w: %s changed while opening", ErrInsecure, path) (no test gets there)`
- `secrets.go:234 readChecked: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:251 writeAtomic: return nil for the error syncDir(dir)`
- `secrets.go:261 writeTemp: without f.Close() (no test gets there)`
- `secrets.go:262 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:263 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:275 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:276 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`

</details>
