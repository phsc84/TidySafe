# tidysafe: quality report

Written by `go run ./tools/quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 2 (Maintainable).** The goal is level 3. Measured 2026-12-24 at `78e2d3f`.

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
| 2 | Test coverage of the program | 75 % | 78.7 % | met |
| 2 | Critical packages with 90 % coverage | all | 13 of 13 | met |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 74.2 % | **open** |
| 3 | Failures with a test, for each operation that changes files | all | 16 of 16 | met |
| 3 | Serious defects in the last full review | 0 | 3 (2026-12-24) | **open** |
| 4 | Full reviews in a row without a serious defect | 2 | 0 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 1 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 100.0 % | 93 % | 115 of 115 |
| `internal/executor` | 98.0 % | 90 % | 150 of 252 |
| `internal/fsx` | 90.1 % | 82 % | 67 of 67 |
| `internal/fsx/mutate` | 94.1 % | 87 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 79 % | 33 of 33 |
| `internal/index` | 95.9 % | 83 % | 150 of 485 |
| `internal/ingest` | 91.7 % | 76 % | 150 of 345 |
| `internal/journal` | 95.3 % | 89 % | 150 of 403 |
| `internal/naming` | 95.3 % | 85 % | 150 of 229 |
| `internal/pipeline` | 91.2 % | 66 % | 150 of 3168 |
| `internal/rules` | 99.7 % | 87 % | 150 of 245 |
| `internal/rulesrepo` | 99.2 % | 85 % | 86 of 86 |
| `internal/secrets` | 90.1 % | 88 % | 101 of 101 |

## Above a size limit, without a reason

Measured: 299 files, 2547 functions.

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

<details><summary>internal/executor: 15</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:293 Executor.Move: without tried[nameKey(name)] = true`
- `executor.go:309 Executor.Move: without crashAt("after_intent")`
- `executor.go:342 Executor.Move: without crashAt("after_rename")`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev ... with &&`
- `executor.go:435 Executor.Precheck: free < x.MinFreeMB with <=`
- `names.go:56 sameContent: err != nil || !info.Regular() with &&`
- `recover.go:107 Executor.Recover: not (in.Op == OpPurge)`
- `recover.go:108 Executor.Recover: without data.Src, data.Dst = &in.Src, nil`
- `recover.go:142 Executor.examine: return nil for the error err (no test gets there)`
- `recover.go:155 Executor.examine: return nil for the error x.syncDirOf(in.Src)`
- `recover.go:177 Executor.holds: return nil for the error err (no test gets there)`
- `recover.go:187 Executor.syncDirOf: return nil for the error err (no test gets there)`
- `recover.go:189 Executor.syncDirOf: err != nil && !errors.Is(err, fs.ErrNotExist) with ||`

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

<details><summary>internal/index: 25</summary>

- `check.go:27 CheckReadOnly: return nil for the error err (no test gets there)`
- `index.go:102 OpenReadOnly: without db.Close()`
- `index.go:128 Index.migrate: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:72 uriPath: without p = filepath.ToSlash(p)`
- `project.go:170 projector.retry: without p.notable = true`
- `project.go:50 projector.decode: return nil for the error err (no test gets there)`
- `project_archive.go:13 projector.archiveMoved: without p.notable = true`
- `project_archive.go:39 projector.archiveMoved: not (err != nil) (no test gets there)`
- `project_archive.go:44 projector.archiveMoved: return nil for the error p.bumpRefs()`
- `project_files.go:124 projector.classification: return nil for the error err (no test gets there)`
- `project_files.go:190 projector.actionResult: len(d.Status) > 10 with >=`
- `project_files.go:191 projector.actionResult: without p.notable = true (no test gets there)`
- `project_files.go:95 projector.extractionDone: not (method == "")`
- `project_files.go:95 projector.extractionDone: status == "archived" && (method == "" || referenceMethods[method]) with ||`
- `project_review.go:106 projector.itemResolved: return nil for the error err (no test gets there)`
- `project_review.go:117 projector.filedByUser: without kept = *k`
- `project_review.go:128 projector.filedByUser: not (status == "archived")`
- `project_review.go:147 projector.countApproval: not (mode == "supervised")`
- `project_review.go:147 projector.countApproval: not (prop.Method == "archive")`
- `project_review.go:147 projector.countApproval: not (prop.Method == "rule")`
- `project_review.go:30 projector.reviewCreated: without fields = rawOrNil(event.Raw(d.Fields))`
- `project_review.go:42 rawOrNil: len(r) == 0 || string(r) == "null" with &&`
- `project_review.go:46 rawOrNil: not (err != nil)`
- `project_review.go:97 projector.itemResolved: not (d.Version == 0)`
- `rebuild.go:39 Index.CatchUp: return nil for the error flush()`

</details>

<details><summary>internal/ingest: 36</summary>

- `agent.go:108 Agent.Run: without t.Stop()`
- `agent.go:120 Agent.Round: without a.needHello = true`
- `agent.go:134 Agent.Round: without a.say("source", "upload folder accessible")`
- `agent.go:195 Agent.hello: without a.needHello = true`
- `agent.go:206 Agent.hello: without a.say("config", "daemon and agent use different folders; restart th...`
- `agent.go:209 Agent.hello: without a.say("config", "daemon and agent use the same folders")`
- `agent.go:210 Agent.hello: sourceOK && a.inboxOK() with ||`
- `agent.go:228 Agent.heartbeat: without a.needHello = true (no test gets there)`
- `discard.go:101 Agent.toTrash: return nil for the error err`
- `discard.go:109 Agent.donePlace: len(seg) != 3 || seg[0] != a.p.Ingest.DoneSubdir with &&`
- `discard.go:113 Agent.donePlace: name != "" && name != "." with ||`
- `discard.go:58 Agent.discard: without delete(a.discards, it.DonePath)`
- `discard.go:82 Agent.toTrash: return nil for the error err`
- `discard.go:97 Agent.toTrash: hash != it.FileID || err != nil || now.Identity != info.Identity with &&`
- `files.go:111 Agent.look: now.Sub(f.since) < a.p.Ingest.StableAfter.D() with <=`
- `files.go:156 Agent.supported: not (ft == t)`
- `files.go:178 Agent.retryLater: f.attempts-- for f.attempts++`
- `files.go:197 Agent.take: without f.since = a.clk.Now() (no test gets there)`
- `files.go:263 Agent.openUpload: err != nil || info.Dataless with &&`
- `files.go:264 Agent.openUpload: return nil for the error errChanged (no test gets there)`
- `files.go:273 Agent.openUpload: info.Identity != want || info.Dataless with &&`
- `files.go:273 Agent.openUpload: not (err == nil)`
- `files.go:278 Agent.openUpload: without f.Close() (no test gets there)`
- `files.go:291 pdfComplete: return nil for the error err (no test gets there)`
- `files.go:303 hashFile: return nil for the error err (no test gets there)`
- `files.go:318 Agent.copyToInbox: without tf.Close()`
- `files.go:327 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:333 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:360 prefixed: len(p) <= maxNameBytes with <`
- `files.go:369 Agent.removeTemp: !tempRE.MatchString(name) || err != nil with &&`
- `files.go:372 Agent.removeTemp: not (err != nil)`
- `files.go:391 Agent.moveDone: n <= maxSuffix with <`
- `files.go:410 Agent.moveDone: return nil for the error mutate.ErrExist (no test gets there)`
- `files.go:428 Agent.reconcile: without a.needHello = true (no test gets there)`
- `files.go:479 Agent.sameContent: err != nil || !info.Regular() || info.Nlink != 1 with &&`
- `files.go:479 Agent.sameContent: err != nil || !info.Regular() || info.Nlink != 1 || info.Dataless with &&`

</details>

<details><summary>internal/journal: 17</summary>

- `journal.go:187 Journal.writeLine: not (os.IsNotExist(statErr))`
- `journal.go:201 Journal.writeLine: return nil for the error fmt.Errorf("short write: %d of %d bytes", n, len(line)) (no test gets there)`
- `journal.go:210 Journal.repairTail: return nil for the error err`
- `journal.go:235 Journal.repairTail: return nil for the error err`
- `journal.go:240 Journal.repairTail: return nil for the error err`
- `journal.go:248 Journal.repairTail: return nil for the error err (no test gets there)`
- `journal.go:306 readTail: len(tail) > n with >=`
- `journal.go:310 readTail: tail[i].Seq != tail[i-1].Seq+1 || tail[i].PrevHash != tail[i-1].Hash with &&`
- `journal.go:334 writeFileSync: not (err != nil)`
- `journal.go:336 writeFileSync: return nil for the error err (no test gets there)`
- `journal.go:340 writeFileSync: return nil for the error err (no test gets there)`
- `journal.go:342 writeFileSync: not (err != nil)`
- `journal.go:345 writeFileSync: return nil for the error syncDir(filepath.Dir(path))`
- `record.go:161 parseLine: without dec.DisallowUnknownFields()`
- `record.go:162 parseLine: without dec.UseNumber()`
- `record.go:178 parseLine: return nil for the error err (no test gets there)`
- `verify.go:157 ParseAnchorsFile: return nil for the error sc.Err()`

</details>

<details><summary>internal/naming: 23</summary>

- `override.go:122 yearPattern: i >= 0 with >`
- `override.go:122 yearPattern: seg[i] <= '9' with <`
- `override.go:139 datePattern: b <= '9' with <`
- `override.go:150 datePattern: i > 1 with >=`
- `override.go:151 datePattern: end+1 < len(name) && name[end] == '-' with ||`
- `override.go:151 datePattern: end+1 < len(name) with <=`
- `override.go:166 NamePattern: old == "" || strings.Contains(old, "{") with &&`
- `override.go:176 NamePattern: without name = replace(name, p.Payment, "{payment}") (no test gets there)`
- `override.go:177 NamePattern: without name = replace(name, p.Issuer, "{sender}") (no test gets there)`
- `paid.go:37 ParsePaid: len([]rune(p.Sender)) > 40 with >=`
- `paid.go:50 ParsePaid: i > 0 && i == len(parts)-1 with ||`
- `paid.go:50 ParsePaid: i > 0 with >=`
- `parse.go:125 compiled: not (len(compiledRE) >= maxCompiled)`
- `parse.go:128 compiled: without compiledRE[expr] = re`
- `parse.go:40 ParseName: len(account) > 0 with >=`
- `parse.go:62 ParseName: not (v != m[i]) (no test gets there)`
- `parse.go:89 templateRE: without tpl = norm.NFC.String(tpl)`
- `render.go:155 checkSegment: s == "" || s == "." || s == ".." with &&`
- `render.go:166 ReviewName: len(prefix) > 12 with >=`
- `render.go:177 ReviewName: without s = strings.TrimRight(string(r[:len(r)-1]), "-") (no test gets there)`
- `render.go:57 Target: without in["{year}"] = fmt.Sprintf("%04d", p.Year) (no test gets there)`
- `render.go:91 Target: len(r) <= 1 || !strings.Contains(p.NameTemplate, "{issuer}") with &&`
- `sanitize.go:42 Sanitize: len(out) > MaxSanitizedRunes with >=`

</details>

<details><summary>internal/pipeline: 51</summary>

- `archive.go:150 archiveMatcher.keepRecent: group[i].archivedSeq > group[j].archivedSeq with >=`
- `archive.go:163 archiveMatcher.keepRecent: without m.group = kept`
- `attention.go:180 CountRange: return nil for the error rows.Err()`
- `cache.go:59 Daemon.cacheTick: return nil for the error err (no test gets there)`
- `cache.go:64 Daemon.cacheTick: without delete(stored, id)`
- `commands.go:252 Daemon.reindex: return nil for the error control.Errorf(control.CodeInternal, "rebuilt index does not end at... (no test gets there)`
- `confirm.go:176 Daemon.readTracked: ftype == "" || !extract.ExtensionMatches(rel, ftype) with &&`
- `confirm.go:69 Daemon.Confirm: return nil for the error control.Errorf(control.CodeConflict, "the file is not in the archive") (no test gets there)`
- `daemon.go:203 Daemon.Run: without close(d.stopped)`
- `daemon.go:268 Daemon.tick: without d.purgeTick()`
- `doctoronly.go:217 checkMatchBlock: n <= 0 with <`
- `documents.go:107 Daemon.Preview: return nil for the error ErrNoDocument (no test gets there)`
- `documents.go:124 Daemon.renderPreview: return nil for the error ErrNoDocument`
- `documents.go:70 Daemon.OpenDocument: err != nil || !info.Regular() with &&`
- `evalarchive.go:71 Daemon.evalArchive: without res.Next = docs[i-1].id (no test gets there)`
- `failures.go:113 Daemon.ensureDetected: err != nil || found && root.String == executor.RootInbox && rel.Str... with &&`
- `filing.go:138 Daemon.reviewCreated: return nil for the error err (no test gets there)`
- `filing.go:88 Daemon.execute: return nil for the error fmt.Errorf("pipeline: %s: %s %s", req.Op, res.Status, res.Reason) (no test gets there)`
- `importfile.go:164 Daemon.recordAdded: return nil for the error err`
- `indexarchive.go:312 archiveWalk.add: without rel = norm.NFC.String(filepath.ToSlash(rel))`
- `listener_darwin.go:15 listenerUID: not (err != nil) (no test gets there)`
- `listener_darwin.go:44 parseListener: kind == kindInPCB && n >= 20 with || (no test gets there)`
- `llm.go:98 Daemon.proposer: not (err != nil) (no test gets there)`
- `ownfolder.go:114 ownScheme: return nil for the error err (no test gets there)`
- `ownfolder.go:123 ownScheme: return nil for the error err (no test gets there)`
- `precedent.go:171 Daemon.similarDocs: pr.evidence || fm.tokens[t] with &&`
- `precedent.go:247 Daemon.finishPrecedent: without out.DirPattern, out.NamePattern = own.Dir, own.Name (no test gets there)`
- `precedent.go:250 Daemon.finishPrecedent: out.NamePattern == "" && !p.HasPayment(out.Category) with ||`
- `precedent.go:254 Daemon.finishPrecedent: without out.DirPattern = "" (no test gets there)`
- `query.go:62 Daemon.readOK: not (d.ctx == nil)`
- `reconcile.go:103 Daemon.syncArchive: err != nil && ctx.Err() != nil with ||`
- `reconcile.go:322 Daemon.cachedHashes: without d.run.sync.hashes = keep`
- `review.go:151 Daemon.resolve: p == nil || p.Category == "" || p.Issuer == "" with &&`
- `review.go:270 Daemon.checkedIdentity: return nil for the error control.Errorf(control.CodeConflict, "the move failed (%s)", execut... (no test gets there)`
- `review.go:273 Daemon.checkedIdentity: err != nil || !info.Regular() with &&`
- `review.go:340 Daemon.Undo: err == nil && len(target) < 17 with ||`
- `review.go:362 Daemon.Undo: return nil for the error err (no test gets there)`
- `review.go:392 Daemon.Undo: return nil for the error err (no test gets there)`
- `review.go:421 Daemon.noteOf: not (d.cfg.Policy.HasPayment(category))`
- `reviewvalues.go:140 TargetNames: without q.Suffix = suffix`
- `ruledraft.go:325 Daemon.createRule: return nil for the error err (no test gets there)`
- `rulesedit.go:166 ruleLines: i+1 < len(m) with <=`
- `rulesedit.go:259 Daemon.saveRules: not (err != nil)`
- `run.go:183 Daemon.runScan: processed >= p.Runtime.MaxFilesPerRun with >`
- `run.go:186 Daemon.runScan: processed > 0 with >=`
- `run.go:355 Daemon.handleStable: return nil for the error err (no test gets there)`
- `run.go:481 copyAndHash: return nil for the error err (no test gets there)`
- `start.go:52 Options.fillDefaults: without o.Clock = clock.System{} (no test gets there)`
- `state.go:93 writeAtomic: without werr = cerr`
- `study.go:225 Daemon.classifyWithoutRule: not (like.Category == "")`
- `trash.go:85 Daemon.Restore: return nil for the error err (no test gets there)`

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

<details><summary>internal/rulesrepo: 13</summary>

- `append.go:108 Overwrite: without err = f.Sync()`
- `append.go:111 Overwrite: without err = cerr`
- `append.go:120 Overwrite: not (err == nil)`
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
