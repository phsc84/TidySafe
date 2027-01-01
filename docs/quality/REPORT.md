# tidysafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 3 (Proven).** The goal is level 3. Measured 2027-01-01 at `d8d707e`.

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
| 2 | Files over 500 lines | 0 without a reason | 0, and 3 with a reason | met |
| 2 | Test coverage of the program | 75 % | 84.2 % | met |
| 2 | Critical packages with 90 % coverage | all | 13 of 13 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 82.2 % | met |
| 3 | Failures with a test, for each operation that changes files | all | 16 of 16 | met |
| 3 | Serious defects in the last full review | 0 | 0 (2027-01-01) | met |
| 4 | Full reviews in a row without a serious defect | 2 | 1 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 9 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 100.0 % | 93 % | 129 of 129 |
| `internal/executor` | 97.9 % | 85 % | 150 of 277 |
| `internal/fsx` | 90.1 % | 82 % | 67 of 67 |
| `internal/fsx/mutate` | 94.1 % | 87 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 78 % | 36 of 36 |
| `internal/index` | 94.9 % | 81 % | 150 of 524 |
| `internal/ingest` | 94.4 % | 89 % | 150 of 381 |
| `internal/journal` | 95.4 % | 89 % | 150 of 406 |
| `internal/naming` | 96.6 % | 91 % | 150 of 295 |
| `internal/pipeline` | 94.7 % | 79 % | 150 of 3534 |
| `internal/rules` | 99.1 % | 88 % | 150 of 250 |
| `internal/rulesrepo` | 99.2 % | 84 % | 88 of 88 |
| `internal/secrets` | 90.1 % | 88 % | 101 of 101 |

## Above a size limit, without a reason

Measured: 265 files, 2319 functions.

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
| 2027-01-01 | Twentieth full review of all critical packages (RF-87) | 1 | C246 |
| 2027-01-01 | Twenty-first full review of all critical packages (RF-88) | 1 | C247 |
| 2027-01-01 | Twenty-second full review of all critical packages (RF-89) | 3 | C248, C249, C250 |
| 2027-01-01 | Twenty-third full review of all critical packages (RF-90) | 1 | C251 |
| 2027-01-01 | Twenty-fourth full review of all critical packages (RF-91) | 2 | C252, C253 |
| 2027-01-01 | Twenty-fifth full review of all critical packages (RF-92) | 2 | C254, C255 |
| 2027-01-01 | Twenty-sixth full review of all critical packages (RF-93) | 1 | C256 |
| 2027-01-01 | Twenty-seventh full review of all critical packages (RF-94) | 1 | C257 |
| 2027-01-01 | Twenty-eighth full review of all critical packages (RF-95) | 0 |  |

## Mutants no test noticed

After each of these changes all tests of the package still passed. Some change nothing that matters; the others show what a test is missing.

<details><summary>internal/decide: 9</summary>

- `decide.go:195 decideRule: without hintDate(in, p)`
- `decide.go:274 payment: without p.Date = p.DueDate`
- `decide.go:281 payment: without p.DateSource = DateFromPrint`
- `llm.go:114 decidePrecedent: not (p.Category == "")`
- `llm.go:114 decidePrecedent: not (p.Issuer == "")`
- `llm.go:114 decidePrecedent: p.Category == "" || p.Issuer == "" with &&`
- `llm.go:130 decidePrecedent: without p.Date, p.DateSource = in.Generic.Date.String(), DateFromGeneric`
- `llm.go:132 decidePrecedent: without p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM`
- `llm.go:73 otherDate: in.Payment == nil && in.Generic.Found with ||`

</details>

<details><summary>internal/executor: 23</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:240 Executor.Move: err != nil || !info.Regular() with &&`
- `executor.go:297 Executor.Move: without tried[nameKey(name)] = true`
- `executor.go:313 Executor.Move: without crashAt("after_intent")`
- `executor.go:346 Executor.Move: without crashAt("after_rename")`
- `executor.go:360 Executor.Move: err != nil || !got.Regular() with &&`
- `executor.go:360 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:360 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:360 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev with &&`
- `executor.go:406 Executor.Purge: err != nil || !info.Regular() with &&`
- `executor.go:414 Executor.Purge: without crashAt("after_intent")`
- `executor.go:423 Executor.Purge: without crashAt("before_result")`
- `executor.go:442 Executor.Precheck: free < x.MinFreeMB with <=`
- `names.go:105 RateLimiter.SetMax: without r.max = max (no test gets there)`
- `names.go:67 asOnDisk: without name = seg`
- `names.go:70 asOnDisk: nameKey(n) == nameKey(seg) && sameFolder(filepath.Join(parent, seg)... with ||`
- `recover.go:107 Executor.Recover: not (in.Op == OpPurge)`
- `recover.go:140 Executor.examine: not (dst.Identity.Ino == in.Expect.Ino)`
- `recover.go:142 Executor.examine: return nil for the error err (no test gets there)`
- `recover.go:157 Executor.examine: return nil for the error x.syncDirOf(in.Src)`
- `recover.go:179 Executor.holds: return nil for the error err (no test gets there)`
- `recover.go:189 Executor.syncDirOf: return nil for the error err (no test gets there)`
- `recover.go:191 Executor.syncDirOf: err != nil && !errors.Is(err, fs.ErrNotExist) with ||`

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

<details><summary>internal/grounding: 8</summary>

- `grounding.go:25 stopwords: l != "" && !strings.HasPrefix(l, "#") with ||`
- `grounding.go:38 Issuer: utf8.RuneCountInString(i) < minIssuerRunes with <=`
- `grounding.go:53 hasWords: from < len(hay) with <=`
- `grounding.go:55 hasWords: j < 0 with <=`
- `grounding.go:84 Amount: without whole = strings.TrimLeft(whole, "0")`
- `grounding.go:86 Amount: without whole = "0" (no test gets there)`
- `grounding.go:93 Amount: i > 0 && (len(whole)-i)%3 == 0 with ||`
- `grounding.go:93 Amount: i > 0 with >=`

</details>

<details><summary>internal/index: 28</summary>

- `check.go:35 CheckReadOnly: return nil for the error err (no test gets there)`
- `index.go:107 OpenReadOnly: without db.Close()`
- `index.go:114 Index.Close: return nil for the error ix.db.Close()`
- `index.go:133 Index.migrate: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:153 Index.migrate: err != nil || seq > 0 with &&`
- `index.go:91 Open: without db.SetMaxOpenConns(1)`
- `project.go:227 projector.modeChanged: without p.notable = true`
- `project.go:245 projector.attentionChanged: without p.notable = true`
- `project.go:267 projector.haltState: without p.notable = true`
- `project.go:301 projector.configLoaded: not (oldRules != d.RulesSHA256)`
- `project.go:99 projector.apply: return nil for the error err (no test gets there)`
- `project_archive.go:34 projector.archiveMoved: not (err != nil)`
- `project_archive.go:35 projector.archiveMoved: return nil for the error err (no test gets there)`
- `project_archive.go:39 projector.archiveMoved: return nil for the error err (no test gets there)`
- `project_files.go:172 projector.decision: return nil for the error err (no test gets there)`
- `project_files.go:197 projector.actionResult: len(d.Status) > 10 with >=`
- `project_files.go:197 projector.actionResult: not (d.Status[:10] == "recovered_") (no test gets there)`
- `project_files.go:198 projector.actionResult: without p.notable = true (no test gets there)`
- `project_files.go:239 projector.moved: return nil for the error p.exec('UPDATE files SET last_seq = ? WHERE file_id = ?', p.rec.Seq...`
- `project_files.go:63 projector.fileDetected: return nil for the error p.exec('UPDATE files SET last_seq = ? WHERE file_id = ?', p.rec.Seq...`
- `project_review.go:129 projector.filedByUser: return nil for the error p.bumpRefs()`
- `project_review.go:27 projector.reviewCreated: without p.notable = !d.Virtual`
- `project_review.go:30 projector.reviewCreated: without fields = rawOrNil(event.Raw(d.Fields))`
- `project_review.go:42 rawOrNil: len(r) == 0 || string(r) == "null" with &&`
- `rebuild.go:29 Index.CatchUp: return nil for the error err (no test gets there)`
- `sync.go:120 Index.SyncWithJournal: return nil for the error err (no test gets there)`
- `sync.go:132 Index.SyncWithJournal: not (err != nil)`
- `sync.go:133 Index.SyncWithJournal: return nil for the error err (no test gets there)`

</details>

<details><summary>internal/ingest: 16</summary>

- `agent.go:181 Agent.openSource: without f.Close()`
- `copy.go:29 Agent.copyToInbox: without tf.Close()`
- `copy.go:44 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `copy.go:48 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `copy.go:60 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `copy.go:62 Agent.copyToInbox: not (serr != nil)`
- `discard.go:140 Agent.moveToTrash: not (serr != nil)`
- `discard.go:145 Agent.moveToTrash: return nil for the error err (no test gets there)`
- `files.go:105 Agent.look: without reported = f.reported`
- `files.go:134 Agent.takeAll: i >= a.p.Ingest.MaxFilesPerScan || a.needHello || ctx.Err() != nil with &&`
- `files.go:204 Agent.take: without a.say("upload", "an upload cannot be read: "+reason(err)) (no test gets there)`
- `files.go:219 Agent.take: return nil for the error err`
- `files.go:284 Agent.openUpload: without f.Close()`
- `files.go:364 Agent.reconcile: a.stopped() || ctx.Err() != nil with &&`
- `os_unix.go:36 ownGroup: return nil for the error err (no test gets there)`
- `pause.go:37 Agent.pause: time.Since(start) < part/2 with <=`

</details>

<details><summary>internal/journal: 16</summary>

- `journal.go:130 Journal.Close: not (j.f != nil)`
- `journal.go:137 Journal.Close: without j.lock = nil`
- `journal.go:163 Journal.Append: return nil for the error err (no test gets there)`
- `journal.go:178 Journal.writeLine: without j.f.Close()`
- `journal.go:195 Journal.writeLine: without crashMidWrite(j.f, line)`
- `journal.go:210 Journal.repairTail: return nil for the error err`
- `journal.go:235 Journal.repairTail: return nil for the error err`
- `journal.go:244 Journal.repairTail: return nil for the error err`
- `journal.go:251 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:269 monthFiles: without sort.Strings(out)`
- `journal.go:299 readTail: len(tail) < n with <=`
- `journal.go:334 writeFileSync: not (err != nil)`
- `journal.go:338 writeFileSync: not (err != nil)`
- `journal.go:340 writeFileSync: return nil for the error err (no test gets there)`
- `journal.go:68 Open: without lf.Close()`
- `record.go:68 build: ok && ev.Event == "" with ||`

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

<details><summary>internal/pipeline: 32</summary>

- `archive.go:192 archiveMatcher.latestFirst: a.archivedSeq > b.archivedSeq with >=`
- `attention.go:42 Daemon.attentionTick: now.Sub(d.ingest.notDownloadedSince) > in.NotDownloadedAfter.D() with >=`
- `cache.go:85 Daemon.cachedFiles: err != nil && !errors.Is(err, fs.ErrNotExist) with ||`
- `daemon.go:154 Daemon.Run: not (!d.opts.NoHealthLoop)`
- `failures.go:181 Daemon.retry: without delete(d.run.deferred, k) (no test gets there)`
- `failures.go:221 Daemon.addMissingItems: err != nil || !info.Regular() with &&`
- `failures.go:88 Daemon.escalate: not (err != nil)`
- `features.go:96 Daemon.sendersByText: without sort.Strings(features)`
- `filing.go:134 Daemon.reviewCreated: return nil for the error err`
- `health.go:102 defaultProber.Egress: without c.Close() (no test gets there)`
- `importfile.go:154 Daemon.archivedText: return nil for the error d.rekeyFile(ctx, f, fileID, &IndexArchiveResult{})`
- `importfile.go:211 Daemon.sizeOK: f.info.Identity.Size <= int64(d.cfg.Policy.Runtime.MaxFileSizeMB)<<20 with <`
- `importfile.go:267 Daemon.rekeyFile: return nil for the error err (no test gets there)`
- `importfile.go:295 Daemon.rekeyFile: return nil for the error err`
- `indexarchive.go:185 Daemon.runImport: return nil for the error err (no test gets there)`
- `indexarchive.go:302 Daemon.walkArchive: return nil for the error fs.SkipDir`
- `ingest.go:206 Daemon.ingestResult: return nil for the error err (no test gets there)`
- `ingest.go:282 Daemon.ingestTick: without d.ingest.lastSign, d.ingest.hello = now, false`
- `listener_darwin.go:16 listenerUID: return nil for the error err (no test gets there)`
- `listener_darwin.go:48 parseListener: not (order.Uint32(rec[20:])&acceptConn != 0) (no test gets there)`
- `losttext.go:37 Daemon.lostTexts: return nil for the error err`
- `reconcile.go:145 Daemon.syncMoves: float64(plan.missing) > d.cfg.Policy.ArchiveSync.MaxMissingRatio*fl... with >=`
- `recovery.go:53 Daemon.seedRate: d.run == nil || d.run.seeded || d.indexBroken || d.journalBroken with &&`
- `rulesedit.go:247 Daemon.saveRules: without s.CommitFailed = err != nil`
- `run.go:294 Daemon.processFile: without delete(d.run.failures, e.Name)`
- `run.go:489 copyAndHash: return nil for the error err (no test gets there)`
- `start.go:130 Daemon.begin: not (res.Replayed > 0)`
- `start.go:76 Daemon.prepareState: err == nil && fi.IsDir() with ||`
- `start.go:96 Daemon.prepareState: without d.senderKey = key`
- `study.go:256 Daemon.classifyWithoutRule: like == nil || like.Category == "" || like.Issuer == "" with &&`
- `study.go:273 Daemon.hintDate: in.Rules.Conflict || in.Payment != nil || in.Generic.Found || in.Ge... with &&`
- `study.go:65 Daemon.sameAsBefore: not (err != nil) (no test gets there)`

</details>

<details><summary>internal/rules: 18</summary>

- `eval.go:185 Rule.Dates: out[i].String() < out[j].String() with <=`
- `eval.go:185 Rule.Dates: without sort.Slice(out, func(i, j int) bool { return out[i].String() < out[...`
- `eval.go:192 Rule.ShowsDate: r.Date != nil && r.Date.re != nil && slices.ContainsFunc(r.Date.re.... with || (no test gets there)`
- `eval.go:192 Rule.ShowsDate: r.Date != nil && r.Date.re != nil with || (no test gets there)`
- `eval.go:48 prepare: name == "filename" || name == "qr_iban" with &&`
- `eval.go:48 prepare: name == "filename" || name == "qr_iban" || name == "qr_creditor" with &&`
- `eval.go:48 prepare: not (name == "filename")`
- `eval.go:48 prepare: not (name == "qr_creditor")`
- `eval.go:48 prepare: not (name == "qr_iban")`
- `eval.go:49 prepare: without raw = collapse(raw)`
- `plain.go:52 yamlFields: tag != "" && tag != "-" with ||`
- `rules.go:115 Node.UnmarshalYAML: i+1 < len(v.Content) with <=`
- `rules.go:238 compileRule: *r.Priority < 0 with <=`
- `rules.go:238 compileRule: *r.Priority > MaxPriority with >=`
- `rules.go:238 compileRule: r.Priority == nil || *r.Priority < 0 with &&`
- `rules.go:254 compileRule: nodes > MaxNodes with >=`
- `rules.go:355 compileDate: len(d.Regex) > MaxRegexBytes with >=`
- `rules.go:370 compileDate: d.Format == "" || err != nil with &&`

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
