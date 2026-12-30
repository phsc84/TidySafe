# tidysafe: quality report

Written by `go tool quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 3 (Proven).** The goal is level 3. Measured 2026-12-25 at `0f8af6c`.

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
| 2 | Test coverage of the program | 75 % | 82.9 % | met |
| 2 | Critical packages with 90 % coverage | all | 13 of 13 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 80.4 % | met |
| 3 | Failures with a test, for each operation that changes files | all | 16 of 16 | met |
| 3 | Serious defects in the last full review | 0 | 0 (2026-12-30) | met |
| 4 | Full reviews in a row without a serious defect | 2 | 1 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 7 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 100.0 % | 93 % | 115 of 115 |
| `internal/executor` | 97.7 % | 88 % | 150 of 261 |
| `internal/fsx` | 90.1 % | 82 % | 67 of 67 |
| `internal/fsx/mutate` | 94.1 % | 87 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 79 % | 33 of 33 |
| `internal/index` | 95.1 % | 83 % | 150 of 516 |
| `internal/ingest` | 94.1 % | 83 % | 150 of 345 |
| `internal/journal` | 95.3 % | 87 % | 150 of 403 |
| `internal/naming` | 95.8 % | 85 % | 150 of 232 |
| `internal/pipeline` | 94.3 % | 77 % | 150 of 3244 |
| `internal/rules` | 99.7 % | 87 % | 150 of 245 |
| `internal/rulesrepo` | 99.2 % | 84 % | 86 of 86 |
| `internal/secrets` | 90.1 % | 88 % | 101 of 101 |

## Above a size limit, without a reason

Measured: 246 files, 2101 functions.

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

- `decide.go:193 decideRule: without hintDate(in, p)`
- `decide.go:266 payment: without p.Date = p.DueDate`
- `decide.go:273 payment: without p.DateSource = DateFromPrint`
- `llm.go:109 decidePrecedent: not (p.Category == "")`
- `llm.go:109 decidePrecedent: not (p.Issuer == "")`
- `llm.go:109 decidePrecedent: p.Category == "" || p.Issuer == "" with &&`
- `llm.go:125 decidePrecedent: without p.Date, p.DateSource = in.Generic.Date.String(), DateFromGeneric`
- `llm.go:127 decidePrecedent: without p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM`

</details>

<details><summary>internal/executor: 18</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:179 New: return nil for the error err`
- `executor.go:225 Executor.Move: err != nil || !info.Regular() with &&`
- `executor.go:342 Executor.Move: without crashAt("after_rename")`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev with &&`
- `executor.go:363 Executor.Move: without crashAt("before_result")`
- `executor.go:402 Executor.Purge: err != nil || !info.Regular() || info.Nlink != 1 with &&`
- `executor.go:419 Executor.Purge: without crashAt("before_result")`
- `names.go:73 RateLimiter.SetMax: without r.max = max (no test gets there)`
- `recover.go:108 Executor.Recover: without data.Src, data.Dst = &in.Src, nil`
- `recover.go:125 Executor.examine: return nil for the error err (no test gets there)`
- `recover.go:140 Executor.examine: not (dst.Identity.Ino == in.Expect.Ino)`
- `recover.go:142 Executor.examine: return nil for the error err (no test gets there)`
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

<details><summary>internal/index: 26</summary>

- `index.go:104 OpenReadOnly: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:154 Index.migrate: return nil for the error err`
- `index.go:77 uriPath: without p = filepath.ToSlash(p)`
- `index.go:91 Open: without db.SetMaxOpenConns(1)`
- `index.go:94 Open: without db.Close()`
- `project.go:170 projector.retry: without p.notable = true`
- `project.go:191 projector.ingestStarted: return nil for the error p.setMeta("ingest_state", "running")`
- `project_archive.go:37 projector.archiveMoved: not (d.Learned.Payment != nil)`
- `project_archive.go:39 projector.archiveMoved: not (err != nil) (no test gets there)`
- `project_archive.go:44 projector.archiveMoved: return nil for the error p.bumpRefs()`
- `project_archive.go:77 projector.archiveAdded: return nil for the error p.exec('UPDATE files SET last_seq = ? WHERE file_id = ?', p.rec.Seq...`
- `project_files.go:193 projector.actionResult: d.Error != nil && d.Error.Code == "blocked" with ||`
- `project_files.go:197 projector.actionResult: not (d.Status[:10] == "recovered_") (no test gets there)`
- `project_files.go:335 projector.purged: return nil for the error p.exec('UPDATE files SET root = NULL, rel_path = NULL, last_seq = ?...`
- `project_files.go:351 projector.ingestResult: without p.notable = true`
- `project_review.go:106 projector.itemResolved: return nil for the error err (no test gets there)`
- `project_review.go:117 projector.filedByUser: without kept = *k`
- `project_review.go:129 projector.filedByUser: return nil for the error p.bumpRefs()`
- `project_review.go:147 projector.countApproval: (prop.Method == "rule" || prop.Method == "archive") && mode == "sup... with ||`
- `project_review.go:147 projector.countApproval: prop.Method == "rule" || prop.Method == "archive" with &&`
- `project_review.go:27 projector.reviewCreated: without p.notable = !d.Virtual`
- `project_review.go:46 rawOrNil: not (err != nil)`
- `project_review.go:55 projector.reviewResolved: without p.notable = true`
- `project_review.go:78 projector.reviewResolved: return nil for the error p.exec('UPDATE files SET status = 'gone', root = NULL, rel_path = N...`
- `rebuild.go:54 Rebuild: return nil for the error fmt.Errorf("index: keep old index: %w", err) (no test gets there)`
- `sync.go:55 Index.renew: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`

</details>

<details><summary>internal/ingest: 25</summary>

- `agent.go:117 Agent.Round: without a.reloadPolicy()`
- `agent.go:127 Agent.Round: without a.say("source", "another ingest agent is running")`
- `agent.go:174 Agent.openSource: without f.Close() (no test gets there)`
- `agent.go:175 Agent.openSource: return nil for the error err (no test gets there)`
- `agent.go:253 Agent.call: without a.say("daemon", "daemon answers")`
- `discard.go:128 Agent.moveToTrash: n <= maxSuffix with <`
- `discard.go:140 Agent.moveToTrash: not (serr != nil)`
- `discard.go:145 Agent.moveToTrash: return nil for the error err (no test gets there)`
- `discard.go:90 Agent.toTrash: return nil for the error err`
- `discard.go:93 Agent.toTrash: without f.Close()`
- `files.go:101 Agent.look: without reported = f.reported`
- `files.go:108 Agent.look: without f.since = now`
- `files.go:113 Agent.look: f.id.Size > int64(a.p.Runtime.MaxFileSizeMB)<<20 with >=`
- `files.go:135 Agent.takeAll: without delete(a.files, name)`
- `files.go:186 Agent.take: without f.since = a.clk.Now()`
- `files.go:197 Agent.take: without f.since = a.clk.Now() (no test gets there)`
- `files.go:198 Agent.take: without a.say("upload", "an upload cannot be read: "+reason(err)) (no test gets there)`
- `files.go:213 Agent.take: return nil for the error err`
- `files.go:216 Agent.take: return nil for the error errors.New("ingest: not accepted")`
- `files.go:324 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:333 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:350 Agent.copyToInbox: not (serr != nil)`
- `files.go:401 Agent.moveDone: return nil for the error err (no test gets there)`
- `files.go:428 Agent.reconcile: without a.needHello = true (no test gets there)`
- `files.go:71 Agent.scan: pending-- for pending++`

</details>

<details><summary>internal/journal: 20</summary>

- `find.go:58 findInFile: return nil for the error fmt.Errorf("journal: %w", err) (no test gets there)`
- `jcs.go:126 checkKey: k[i] > 0x7e with >=`
- `journal.go:131 Journal.Close: without j.f.Close()`
- `journal.go:178 Journal.writeLine: without j.f.Close()`
- `journal.go:179 Journal.writeLine: without j.f = nil`
- `journal.go:195 Journal.writeLine: without crashMidWrite(j.f, line)`
- `journal.go:210 Journal.repairTail: return nil for the error err`
- `journal.go:235 Journal.repairTail: return nil for the error err`
- `journal.go:248 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:299 readTail: len(tail) < n with <=`
- `journal.go:322 syncDir: not (err != nil)`
- `journal.go:326 syncDir: return nil for the error d.Sync()`
- `journal.go:334 writeFileSync: not (err != nil)`
- `journal.go:73 Open: without j.Close()`
- `lock_unix.go:18 lockFile: return nil for the error err`
- `record.go:112 computeHash: return nil for the error err (no test gets there)`
- `record.go:128 encodeLine: return nil for the error err (no test gets there)`
- `record.go:162 parseLine: without dec.DisallowUnknownFields()`
- `record.go:163 parseLine: without dec.UseNumber()`
- `verify.go:116 chain.check: without delete(c.want, r.Seq)`

</details>

<details><summary>internal/naming: 23</summary>

- `override.go:123 yearPattern: i >= 0 with >`
- `override.go:123 yearPattern: seg[i] <= '9' with <`
- `override.go:151 datePattern: i > 1 && name[i-1] == '-' with ||`
- `override.go:151 datePattern: i > 1 with >=`
- `override.go:152 datePattern: end+1 < len(name) with <=`
- `override.go:184 NamePattern: without name = replace(name, p.Payment, "{payment}") (no test gets there)`
- `override.go:185 NamePattern: without name = replace(name, p.Issuer, "{sender}") (no test gets there)`
- `paid.go:37 ParsePaid: len([]rune(p.Sender)) > 40 with >=`
- `paid.go:50 ParsePaid: i > 0 with >=`
- `parse.go:126 compiled: len(compiledRE) >= maxCompiled with >`
- `parse.go:126 compiled: not (len(compiledRE) >= maxCompiled)`
- `parse.go:127 compiled: without clear(compiledRE) (no test gets there)`
- `parse.go:129 compiled: without compiledRE[expr] = re`
- `parse.go:41 ParseName: len(account) > 0 with >=`
- `parse.go:63 ParseName: not (v != m[i]) (no test gets there)`
- `parse.go:90 templateRE: without tpl = norm.NFC.String(tpl)`
- `render.go:155 checkSegment: s == "" || s == "." || s == ".." with &&`
- `render.go:166 ReviewName: len(prefix) > 12 with >=`
- `render.go:175 ReviewName: len(s) > room with >=`
- `render.go:177 ReviewName: without s = strings.TrimRight(string(r[:len(r)-1]), "-") (no test gets there)`
- `render.go:91 Target: len(r) <= 1 with <`
- `render.go:91 Target: len(r) <= 1 || !strings.Contains(p.NameTemplate, "{issuer}") with &&`
- `sanitize.go:42 Sanitize: len(out) > MaxSanitizedRunes with >=`

</details>

<details><summary>internal/pipeline: 35</summary>

- `attention.go:26 Daemon.attentionTick: d.journalBroken || d.indexBroken with &&`
- `attention.go:40 Daemon.attentionTick: d.ingest.notDownloaded > 0 with >=`
- `commands.go:254 Daemon.reindex: without d.indexBroken = true (no test gets there)`
- `commands.go:304 Daemon.reload: without d.ingest.hello = false (no test gets there)`
- `confirm.go:112 Daemon.Confirm: return nil for the error err (no test gets there)`
- `doctoronly.go:140 checkTunnel: return nil for the error err (no test gets there)`
- `documents.go:95 Daemon.Preview: !fileIDRE.MatchString(fileID) || n < 1 with &&`
- `documents.go:95 Daemon.Preview: !fileIDRE.MatchString(fileID) || n < 1 || n > extract.MaxPreviewPages with &&`
- `failures.go:136 Daemon.heldBack: without delete(d.run.failures, e.Name)`
- `features.go:60 Daemon.profile: not (text != "")`
- `filing.go:34 Daemon.logDecision: return nil for the error err`
- `health.go:102 defaultProber.Egress: without c.Close() (no test gets there)`
- `health.go:136 defaultProber.LLMUser: not (err != nil) (no test gets there)`
- `importfile.go:164 Daemon.recordAdded: return nil for the error err`
- `importfile.go:171 Daemon.recordAdded: readable && copyOf == nil with ||`
- `importfile.go:195 Daemon.makeReference: return nil for the error err`
- `importfile.go:292 Daemon.rekeyFile: return nil for the error err (no test gets there)`
- `indexarchive.go:131 Daemon.indexArchive: d.clk.Now().Sub(start) >= d.opts.IndexSlice with >`
- `indexarchive.go:260 Daemon.loadArchive: return nil for the error err`
- `ingest.go:184 Daemon.ingestResult: return nil for the error control.Errorf(control.CodeHalted, "the index is not available; the... (no test gets there)`
- `ingest.go:250 Daemon.ingestTick: without d.ingest.lastSign, d.ingest.hello = now, false`
- `learn.go:51 Daemon.ruleTarget: !ok || !strings.EqualFold(topFolder(c.Dir), topFolder(rel)) || p.Ha... with &&`
- `listener_darwin.go:40 parseListener: n == 24 && kind != kindSocket with ||`
- `listener_darwin.go:48 parseListener: not (order.Uint32(rec[20:])&acceptConn != 0) (no test gets there)`
- `llm.go:226 GroundLLM: err == nil && w.Contains(date) with ||`
- `reconcile.go:233 Daemon.recordSync: return nil for the error err (no test gets there)`
- `reconcile.go:331 Daemon.sameFiles: return nil for the error err (no test gets there)`
- `review.go:177 Daemon.fileFromReview: return nil for the error errs (no test gets there)`
- `reviewvalues.go:88 CheckValues: without v.Dir = dir`
- `rulesedit.go:253 Daemon.saveRules: without s.CommitFailed = err != nil`
- `rulesedit.go:260 Daemon.saveRules: return nil for the error err (no test gets there)`
- `run.go:438 Daemon.read: return nil for the error err (no test gets there)`
- `run.go:89 Daemon.initRun: not (err == nil)`
- `start.go:173 Daemon.begin: without d.publish()`
- `trash.go:160 Daemon.purge: without d.checkMove()`

</details>

<details><summary>internal/rules: 20</summary>

- `eval.go:105 Node.match: n.Field == "text_head" && *hit == "" with ||`
- `eval.go:184 Rule.Dates: out[i].String() < out[j].String() with <=`
- `eval.go:184 Rule.Dates: without sort.Slice(out, func(i, j int) bool { return out[i].String() < out[...`
- `eval.go:47 prepare: name == "filename" || name == "qr_iban" with &&`
- `eval.go:47 prepare: name == "filename" || name == "qr_iban" || name == "qr_creditor" with &&`
- `eval.go:47 prepare: not (name == "qr_creditor")`
- `eval.go:47 prepare: not (name == "qr_iban")`
- `plain.go:52 yamlFields: tag != "" && tag != "-" with ||`
- `rules.go:113 Node.UnmarshalYAML: i+1 < len(v.Content) with <=`
- `rules.go:188 Parse: len(f.Rules) > MaxRules with >=`
- `rules.go:211 Parse: *a.Priority < *b.Priority with <=`
- `rules.go:213 Parse: a.ID < b.ID with <=`
- `rules.go:232 compileRule: *r.Priority > MaxPriority with >=`
- `rules.go:232 compileRule: r.Priority == nil || *r.Priority < 0 with &&`
- `rules.go:248 compileRule: nodes > MaxNodes with >=`
- `rules.go:316 compileCondition: len(n.Value) > MaxAnyItems with >=`
- `rules.go:320 compileCondition: utf8.RuneCountInString(v) > MaxItemChars with >=`
- `rules.go:332 compileCondition: len(n.Value[0]) > MaxRegexBytes with >=`
- `rules.go:364 compileDate: d.Format == "" || err != nil with &&`
- `rules.go:396 Node.describe: len(kids) > 1 with >=`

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
