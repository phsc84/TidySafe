# tidysafe: quality report

Written by `go run ./tools/quality` from the files beside it; do not edit it. [SPEC-quality.md](../SPEC-quality.md) says what the measures and levels mean.

**Level 1 (Clean).** The goal is level 3. Measured 2026-12-24 at `b026839`.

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
| 2 | Functions with a complexity over 20 | 0 without a reason | 55, and 3 with a reason | **open** |
| 2 | Functions over 100 lines | 0 without a reason | 17, and 3 with a reason | **open** |
| 2 | Files over 500 lines | 0 without a reason | 0, and 7 with a reason | met |
| 2 | Test coverage of the program | 75 % | 75.8 % | met |
| 2 | Critical packages with 90 % coverage | all | 2 of 13 | **open** |
| 3 | Deliberate bugs that the tests of the critical packages notice | 80 % | 64.6 % | **open** |
| 3 | Failures with a test, for each operation that changes files | all | 10 of 16 | **open** |
| 3 | Serious defects in the last full review | 0 | 2 (2026-12-24) | **open** |
| 4 | Full reviews in a row without a serious defect | 2 | 0 | **open** |
| 4 | Manual checklist passed | yes | no | **open** |
| 4 | Days of real use without a serious defect | 90 | 1 | **open** |

## Critical packages

Only a package's own tests count. A mutant is a deliberate bug.

| Package | Coverage | Mutants noticed | Tried |
|---|---|---|---|
| `internal/decide` | 88.9 % | 82 % | 60 of 116 |
| `internal/executor` | 84.5 % | 70 % | 60 of 252 |
| `internal/fsx` | 82.4 % | 73 % | 60 of 67 |
| `internal/fsx/mutate` | 69.1 % | 58 % | 45 of 45 |
| `internal/grounding` | 95.7 % | 79 % | 33 of 33 |
| `internal/index` | 75.1 % | 50 % | 60 of 491 |
| `internal/ingest` | 79.2 % | 58 % | 60 of 346 |
| `internal/journal` | 80.3 % | 63 % | 60 of 392 |
| `internal/naming` | 95.3 % | 83 % | 60 of 229 |
| `internal/pipeline` | 86.0 % | 63 % | 60 of 3165 |
| `internal/rules` | 88.9 % | 82 % | 60 of 242 |
| `internal/rulesrepo` | 88.1 % | 67 % | 60 of 86 |
| `internal/secrets` | 84.5 % | 75 % | 60 of 101 |

## Above a size limit, without a reason

Measured: 294 files, 2355 functions.

| Where | Value |
|---|---|
| `internal/archtest/archtest.go checkFile` | 112 complexity |
| `internal/api/logtext.go eventText` | 63 complexity |
| `internal/api/trail.go trail.add` | 53 complexity |
| `internal/api/decided.go trail.decided` | 48 complexity |
| `internal/pcgui/native_input_windows.go native.key` | 41 complexity |
| `cmd/tidysafe/eval.go evalReport.run` | 40 complexity |
| `cmd/tidysafe/eval.go cmdEval` | 36 complexity |
| `internal/api/item.go itemBody.load` | 36 complexity |
| `internal/pcsetup/run.go installRun.run` | 36 complexity |
| `internal/api/item.go Server.loadItemBody` | 35 complexity |
| `internal/pipeline/indexarchive.go Daemon.indexArchive` | 35 complexity |
| `internal/pipeline/daemon.go Start` | 34 complexity |
| `internal/pipeline/reconcile.go planSync` | 34 complexity |
| `internal/index/project.go projector.project` | 33 complexity |
| `cmd/tidysafe-pc/main_windows.go run` | 32 complexity |
| `internal/api/result.go reviewItem.result` | 32 complexity |
| `internal/decide/decide.go Decide` | 32 complexity |
| `internal/llm/classify.go DecodeOutput` | 32 complexity |
| `internal/pipeline/importfile.go Daemon.importFile` | 32 complexity |
| `internal/pipeline/reconcile.go Daemon.syncMoves` | 32 complexity |
| `internal/index/project_files.go projector.actionResult` | 31 complexity |
| `internal/pcgui/input_windows.go builder.field` | 31 complexity |
| `internal/pcgui/grid_windows.go grid.set` | 30 complexity |
| `internal/rules/rules.go Parse` | 30 complexity |
| `internal/pipeline/archive.go Daemon.archiveMatch` | 29 complexity |
| `internal/pcapp/app_view.go App.viewLocked` | 28 complexity |
| `internal/pcgui/widget/pages.go PageView.message` | 28 complexity |
| `internal/ingest/discard.go Agent.toTrash` | 27 complexity |
| `internal/api/files.go fileBody.load` | 26 complexity |
| `internal/pcsetup/setup.go setupRun.once` | 26 complexity |
| `internal/pipeline/commands.go Daemon.Handle` | 26 complexity |
| `internal/pipeline/run.go Daemon.handleStable` | 26 complexity |
| `cmd/tidysafe/main.go run` | 25 complexity |
| `internal/index/project_review.go projector.reviewResolved` | 25 complexity |
| `internal/ingest/files.go Agent.scan` | 25 complexity |
| `internal/llm/margin.go marginPM` | 25 complexity |
| `internal/pcgui/widget/panel.go Panel.message` | 25 complexity |
| `internal/pipeline/confirm.go Daemon.Confirm` | 25 complexity |
| `internal/rules/rules.go compileNode` | 25 complexity |
| `internal/pipeline/run.go Daemon.runScan` | 24 complexity |
| `internal/pcsetup/setup.go setupRun.configure` | 23 complexity |
| `internal/pipeline/cache.go Daemon.cacheTick` | 23 complexity |
| `internal/pipeline/review.go Daemon.fileFromReview` | 23 complexity |
| `internal/pipeline/ruledraft.go Daemon.draftRule` | 23 complexity |
| `internal/pipeline/study.go Daemon.classify` | 23 complexity |
| `internal/decide/llm.go decideLLM` | 22 complexity |
| `internal/journal/verify.go Verify` | 22 complexity |
| `internal/pipeline/features.go Daemon.sendersByText` | 22 complexity |
| `internal/pipeline/study.go Daemon.sameAsBefore` | 22 complexity |
| `cmd/tidysafe/llmcheck.go cmdLLMCheck` | 21 complexity |
| `internal/api/files.go Server.loadFileBody` | 21 complexity |
| `internal/journal/jcs.go encodeValue` | 21 complexity |
| `internal/pcgui/maintenance_pages_windows.go pageUI.Form` | 21 complexity |
| `internal/pcgui/native_layout_windows.go native.renderBody` | 21 complexity |
| `internal/pipeline/indexarchive.go Daemon.walkArchive` | 21 complexity |
| `internal/archtest/archtest.go checkFile` | 175 lines |
| `internal/api/logtext.go eventText` | 166 lines |
| `internal/pcsetup/run.go installRun.run` | 142 lines |
| `internal/api/trail.go trail.add` | 139 lines |
| `internal/api/decided.go trail.decided` | 134 lines |
| `internal/pipeline/daemon.go Start` | 129 lines |
| `internal/api/item.go itemBody.load` | 122 lines |
| `internal/pipeline/archive.go Daemon.archiveMatch` | 120 lines |
| `internal/pcgui/input_windows.go builder.field` | 117 lines |
| `cmd/tidysafe-pc/main_windows.go runApp` | 113 lines |
| `cmd/tidysafe/eval.go evalReport.run` | 111 lines |
| `cmd/tidysafe/eval.go cmdEval` | 107 lines |
| `internal/api/result.go reviewItem.result` | 105 lines |
| `cmd/tidysafe/llmcheck.go cmdLLMCheck` | 102 lines |
| `internal/api/files.go fileBody.load` | 102 lines |
| `cmd/tidysafe-pc/main_windows.go run` | 101 lines |
| `internal/pipeline/reconcile.go planSync` | 101 lines |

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

<details><summary>internal/decide: 11</summary>

- `decide.go:180 Decide: not (in.Payment != nil) (no test gets there)`
- `decide.go:183 Decide: not (in.Generic.Found) (no test gets there)`
- `decide.go:227 Decide: without hintDate(in, p)`
- `decide.go:252 payment: without p.DueDate = in.Due.Date.String() (no test gets there)`
- `decide.go:270 payment: without p.DateSource = DateFromPrint`
- `llm.go:104 decidePrecedent: p.Category == "" || p.Issuer == "" with &&`
- `llm.go:122 decidePrecedent: without p.Date, p.DateSource = in.LLM.Date.String(), DateFromLLM`
- `llm.go:89 Complete: not (l == nil) (no test gets there)`
- `llm.go:89 Complete: not (l.Fail != "") (no test gets there)`
- `llm.go:93 Complete: without p.Category = l.Proposal.Category (no test gets there)`
- `llm.go:95 Complete: not (p.Issuer == "") (no test gets there)`

</details>

<details><summary>internal/executor: 18</summary>

- `executor.go:175 New: return nil for the error fsx.CheckSameAPFS(roots[RootInbox], roots[RootReview], roots[RootDu...`
- `executor.go:225 Executor.Move: err != nil || !info.Regular() with &&`
- `executor.go:268 Executor.Move: return nil for the error aerr (no test gets there)`
- `executor.go:309 Executor.Move: without crashAt("after_intent")`
- `executor.go:333 Executor.Move: return nil for the error err (no test gets there)`
- `executor.go:347 Executor.Move: return nil for the error err (no test gets there)`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() with &&`
- `executor.go:356 Executor.Move: err != nil || !got.Regular() || got.Identity.Dev != req.Expect.Dev with &&`
- `executor.go:363 Executor.Move: without crashAt("before_result")`
- `executor.go:405 Executor.Purge: return nil for the error err (no test gets there)`
- `executor.go:454 FileSHA256: return nil for the error err (no test gets there)`
- `names.go:105 Names: len(out) > 0 with >= (no test gets there)`
- `recover.go:102 Executor.Recover: return nil for the error haltErr (no test gets there)`
- `recover.go:127 Executor.examine: srcThere && src.Regular() && src.Identity.Ino == in.Expect.Ino && s... with ||`
- `recover.go:130 Executor.examine: return nil for the error err (no test gets there)`
- `recover.go:140 Executor.examine: not (dst.Identity.Ino == in.Expect.Ino)`
- `recover.go:180 Executor.holds: return nil for the error err`
- `recover.go:48 PendingIntents: return nil for the error fmt.Errorf("executor: intent seq %d: %w", r.Seq, err) (no test gets there)`

</details>

<details><summary>internal/fsx: 16</summary>

- `fsx.go:108 CheckCanonical: return nil for the error fmt.Errorf("fsx: %w", err) (no test gets there)`
- `fsx.go:121 CheckDirChain: return nil for the error err (no test gets there)`
- `fsx.go:131 CheckDirChain: return nil for the error fmt.Errorf("fsx: %w", err) (no test gets there)`
- `fsx.go:146 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err)`
- `fsx.go:149 ReadMarker: return nil for the error fmt.Errorf("%w: %s is not a regular file", ErrMarker, path)`
- `fsx.go:153 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err) (no test gets there)`
- `fsx.go:158 ReadMarker: return nil for the error fmt.Errorf("%w: %v", ErrMarker, err) (no test gets there)`
- `fsx.go:204 CheckSameAPFS: return nil for the error fmt.Errorf("%w: %s and %s are on different volumes", ErrVolume, pat... (no test gets there)`
- `fsx.go:65 Lstat: return nil for the error err (no test gets there)`
- `fsx.go:73 CheckRel: rel == "" || strings.HasPrefix(rel, "/") with &&`
- `fsx.go:96 CheckCanonical: !filepath.IsAbs(root) || filepath.Clean(root) != root with &&`
- `stat_darwin.go:18 infoOf: return nil for the error fmt.Errorf("fsx: no stat information for %s", fi.Name()) (no test gets there)`
- `stat_darwin.go:29 infoOf: not (st.Flags&sfDataless != 0)`
- `stat_darwin.go:37 VolumeOf: return nil for the error fmt.Errorf("fsx: %w", err)`
- `stat_darwin.go:41 VolumeOf: return nil for the error err (no test gets there)`
- `stat_darwin.go:45 VolumeOf: return nil for the error fmt.Errorf("fsx: statfs %s: %w", path, err) (no test gets there)`

</details>

<details><summary>internal/fsx/mutate: 19</summary>

- `mutate.go:116 Probe: return nil for the error fmt.Errorf("%w: rename onto an existing file returned %v, want EEXI... (no test gets there)`
- `mutate.go:119 Probe: return nil for the error fmt.Errorf("%w: the existing file was replaced", ErrProbe) (no test gets there)`
- `mutate.go:122 Probe: return nil for the error fmt.Errorf("%w: rename to a free name: %v", ErrProbe, err) (no test gets there)`
- `mutate.go:125 Probe: return nil for the error fmt.Errorf("%w: the renamed file has the wrong content", ErrProbe) (no test gets there)`
- `mutate.go:46 Mkdir: return nil for the error fmt.Errorf("mutate: %w", err) (no test gets there)`
- `mutate.go:66 Mkdir: return nil for the error fmt.Errorf("mutate: %w", err) (no test gets there)`
- `mutate.go:69 Mkdir: return nil for the error fmt.Errorf("mutate: mkdir %s: %w", cur, err) (no test gets there)`
- `mutate.go:73 Mkdir: return nil for the error err (no test gets there)`
- `mutate.go:82 RemoveTrashed: err != nil || strings.Contains(name, "/") with && (no test gets there)`
- `mutate.go:82 RemoveTrashed: not (err != nil) (no test gets there)`
- `mutate.go:83 RemoveTrashed: return nil for the error fmt.Errorf("mutate: not a file name in the trash: %q", name) (no test gets there)`
- `mutate.go:86 RemoveTrashed: not (err != nil) (no test gets there)`
- `mutate.go:87 RemoveTrashed: return nil for the error fmt.Errorf("mutate: %w", err) (no test gets there)`
- `mutate.go:90 RemoveTrashed: err != nil || !fi.Mode().IsRegular() with && (no test gets there)`
- `mutate.go:90 RemoveTrashed: not (err != nil) (no test gets there)`
- `mutate.go:91 RemoveTrashed: return nil for the error fmt.Errorf("mutate: not a regular file in the trash: %q", name) (no test gets there)`
- `mutate.go:93 RemoveTrashed: not (err != nil) (no test gets there)`
- `mutate.go:94 RemoveTrashed: return nil for the error fmt.Errorf("mutate: %w", err) (no test gets there)`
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

<details><summary>internal/index: 30</summary>

- `check.go:37 CheckReadOnly: not (seqStr != "") (no test gets there)`
- `check.go:55 CheckReadOnly: not (inJournal != hash) (no test gets there)`
- `index.go:129 Index.migrate: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:164 tailOf: return nil for the error err (no test gets there)`
- `index.go:198 Index.ApplyAll: return nil for the error fmt.Errorf("index: %w", err) (no test gets there)`
- `index.go:215 applyRecord: return nil for the error err (no test gets there)`
- `index.go:229 applyRecord: return nil for the error err (no test gets there)`
- `index.go:83 Open: without db.SetMaxOpenConns(1)`
- `project.go:214 projector.attentionChanged: return nil for the error err (no test gets there)`
- `project.go:221 projector.setAttention: return nil for the error errors.New("attention without kind") (no test gets there)`
- `project.go:26 projector.exec: return nil for the error err (no test gets there)`
- `project.go:267 projector.configLoaded: not (oldRules != d.RulesSHA256)`
- `project.go:50 projector.decode: return nil for the error err (no test gets there)`
- `project.go:53 projector.decode: return nil for the error fmt.Errorf("data: %w", err) (no test gets there)`
- `project.go:61 projector.needFile: return nil for the error errors.New("event needs a file_id") (no test gets there)`
- `project_files.go:138 projector.decision: return nil for the error err (no test gets there)`
- `project_files.go:142 projector.decision: return nil for the error err (no test gets there)`
- `project_files.go:165 projector.decision: return nil for the error err (no test gets there)`
- `project_files.go:241 projector.actionResult: not (oldStatus == "archived")`
- `project_files.go:261 projector.trashed: without actorID = *p.rec.ActorID`
- `project_files.go:269 projector.trashed: return nil for the error err (no test gets there)`
- `project_files.go:282 projector.restored: return nil for the error err (no test gets there)`
- `project_files.go:95 projector.extractionDone: not (method == "")`
- `project_review.go:131 projector.reviewResolved: not (prop.Method == "rule")`
- `project_review.go:25 projector.reviewCreated: return nil for the error errors.New("review_created without review_id") (no test gets there)`
- `project_review.go:29 projector.reviewCreated: not (d.Fields != nil)`
- `project_review.go:34 projector.reviewCreated: return nil for the error err (no test gets there)`
- `rebuild.go:54 Rebuild: return nil for the error fmt.Errorf("index: keep old index: %w", err) (no test gets there)`
- `sync.go:33 MismatchError.Error: without s += ": " + e.Err.Error() (no test gets there)`
- `sync.go:89 Index.SyncWithJournal: not (err != nil)`

</details>

<details><summary>internal/ingest: 25</summary>

- `agent.go:149 Agent.reloadPolicy: not (st == a.stamp)`
- `agent.go:171 Agent.openSource: return nil for the error err (no test gets there)`
- `agent.go:175 Agent.openSource: return nil for the error err (no test gets there)`
- `agent.go:178 Agent.openSource: without f.Close()`
- `agent.go:209 Agent.hello: without a.say("config", "daemon and agent use the same folders")`
- `discard.go:123 Agent.toTrash: return nil for the error err`
- `discard.go:125 Agent.toTrash: not (serr != nil)`
- `discard.go:130 Agent.toTrash: return nil for the error err (no test gets there)`
- `discard.go:70 Agent.toTrash: len(seg) != 3 || seg[0] != a.p.Ingest.DoneSubdir with &&`
- `discard.go:70 Agent.toTrash: len(seg) != 3 || seg[0] != a.p.Ingest.DoneSubdir || !monthRE.MatchS... with &&`
- `discard.go:70 Agent.toTrash: len(seg) != 3 || seg[0] != a.p.Ingest.DoneSubdir || !monthRE.MatchS... with &&`
- `discard.go:85 Agent.toTrash: return nil for the error err (no test gets there)`
- `files.go:106 Agent.scan: i >= in.MaxFilesPerScan with >`
- `files.go:193 Agent.take: return nil for the error errors.New("ingest: not accepted") (no test gets there)`
- `files.go:204 Agent.take: without f.since = a.clk.Now()`
- `files.go:240 Agent.openUpload: err != nil || info.Dataless || info.Identity != want with &&`
- `files.go:250 Agent.openUpload: not (err == nil)`
- `files.go:251 Agent.openUpload: without err = errChanged (no test gets there)`
- `files.go:256 Agent.openUpload: return nil for the error err (no test gets there)`
- `files.go:314 Agent.copyToInbox: return nil for the error err (no test gets there)`
- `files.go:349 Agent.removeTemp: not (err != nil)`
- `files.go:364 Agent.moveDone: return nil for the error errChanged`
- `files.go:387 Agent.moveDone: return nil for the error mutate.ErrExist (no test gets there)`
- `files.go:70 Agent.scan: without reported = f.reported`
- `os_unix.go:22 lockDir: return nil for the error err`

</details>

<details><summary>internal/journal: 22</summary>

- `find.go:39 findInFile: return nil for the error fmt.Errorf("journal: %w", err) (no test gets there)`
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
- `record.go:167 parseLine: return nil for the error errors.New("invalid header fields") (no test gets there)`
- `record.go:170 parseLine: return nil for the error fmt.Errorf("invalid ts: %w", err) (no test gets there)`
- `replay.go:27 Replay: not (r.PrevHash != GenesisHash) (no test gets there)`
- `replay.go:27 Replay: not (r.Seq == 1) (no test gets there)`
- `replay.go:28 Replay: return nil for the error fmt.Errorf("%w: seq 1 does not start at genesis", ErrCorrupt) (no test gets there)`
- `replay.go:38 Replay: not (err != nil) (no test gets there)`
- `replay.go:52 NewRecord: len(prevHash) != 64 || strings.Trim(prevHash, "0123456789abcdef") !... with &&`
- `replay.go:53 NewRecord: return nil for the error fmt.Errorf("journal: invalid prev_hash %q", prevHash) (no test gets there)`
- `verify.go:133 ParseAnchorsFile: return nil for the error fmt.Errorf("anchors line %d: want '<time> <seq> <hash>'", n) (no test gets there)`
- `verify.go:69 Verify: return nil for the error &VerifyError{BadSeq: r.Seq, Reason: "record is in the wrong monthly... (no test gets there)`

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

- `checks.go:149 RunChecks: return nil for the error errSkip (no test gets there)`
- `checks.go:304 toolOK: return nil for the error fmt.Errorf("tool %s is not a regular file", path) (no test gets there)`
- `checks.go:307 toolOK: return nil for the error fmt.Errorf("tool %s is not executable: %w", path, err) (no test gets there)`
- `commands.go:233 Daemon.reindex: without d.ix, d.apply = reopened, reopened.Apply (no test gets there)`
- `daemon.go:311 Daemon.Run: without d.runJob(jb) (no test gets there)`
- `doctoronly.go:227 includesDropIns: not (f == "/"+sshdIncludeDir+"/*.conf") (no test gets there)`
- `documents.go:174 Daemon.renderPreview: return nil for the error err (no test gets there)`
- `failures.go:152 Daemon.retry: not (d.run != nil)`
- `filing.go:47 accountLabel: not (ok)`
- `health.go:125 defaultProber.LLMUser: not (err != nil) (no test gets there)`
- `ingest.go:164 Daemon.ingestKnown: !d.row('SELECT root, rel_path FROM files WHERE file_id = ? AND stat... with &&`
- `learn.go:51 Daemon.ruleTarget: !ok || !strings.EqualFold(topFolder(c.Dir), topFolder(rel)) with &&`
- `listener_darwin.go:36 parseListener: at+n > len(b) with >= (no test gets there)`
- `llm.go:187 Daemon.classifyLLM: without found.DirPattern, found.NamePattern, found.SchemeRef = new(pr.DirPa...`
- `precedent.go:132 Daemon.similarDocs: return nil for the error err`
- `reconcile.go:296 Daemon.syncMoves: w.failed > 0 || len(w.unstable) > 0 with &&`
- `review.go:425 Daemon.nextReviewID: return nil for the error err (no test gets there)`
- `rulesedit.go:147 CheckRulesText: without pr.Text = m[2]`
- `state.go:90 writeAtomic: without werr = f.Sync()`
- `state.go:92 writeAtomic: not (werr == nil)`
- `study.go:66 Daemon.sameAsBefore: not (err != nil) (no test gets there)`
- `target.go:47 folderDate: without date.Y = y`

</details>

<details><summary>internal/rules: 11</summary>

- `eval.go:184 Rule.Dates: without sort.Slice(out, func(i, j int) bool { return out[i].String() < out[...`
- `eval.go:47 prepare: not (name == "filename")`
- `eval.go:47 prepare: not (name == "qr_creditor")`
- `plain.go:52 yamlFields: tag != "" && tag != "-" with ||`
- `rules.go:116 Node.UnmarshalYAML: return nil for the error fmt.Errorf("line %d: duplicate key %q", v.Content[i].Line, k) (no test gets there)`
- `rules.go:176 Parse: return nil for the error &ValidationError{Problems: []string{"the rules file is empty"}} (no test gets there)`
- `rules.go:207 Parse: *r.Priority < 0 with <=`
- `rules.go:299 compileNode: len(n.Value) > MaxAnyItems with >=`
- `rules.go:382 Node.describe: not (len(kids) > 1) (no test gets there)`
- `rules.go:385 Node.describe: len(kids) > 1 with >= (no test gets there)`
- `rules.go:389 Node.describe: not (n.Not != nil) (no test gets there)`

</details>

<details><summary>internal/rulesrepo: 20</summary>

- `append.go:104 Overwrite: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`
- `append.go:108 Overwrite: without err = f.Sync()`
- `append.go:110 Overwrite: not (err == nil)`
- `append.go:111 Overwrite: without err = cerr`
- `append.go:117 Overwrite: without os.Remove(tmp) (no test gets there)`
- `append.go:118 Overwrite: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`
- `append.go:121 Overwrite: without d.Sync()`
- `append.go:138 Commit: without cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "GIT_CONFI...`
- `append.go:146 Commit: return nil for the error err (no test gets there)`
- `append.go:54 Extend: len(old) > 0 with >=`
- `append.go:54 Extend: not (old[len(old)-1] != '\n')`
- `append.go:70 quote: without enc.SetEscapeHTML(false)`
- `append.go:92 Overwrite: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`
- `append.go:98 Overwrite: err != nil || !fi.Mode().IsRegular() with &&`
- `append.go:99 Overwrite: return nil for the error errors.New("rulesrepo: the rules file is not a regular file") (no test gets there)`
- `remote.go:120 CheckNotInRepoWithRemote: return nil for the error err (no test gets there)`
- `remote.go:43 gitDir: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`
- `remote.go:50 gitDir: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`
- `remote.go:54 gitDir: return nil for the error fmt.Errorf("rulesrepo: %s is not a gitdir file", p) (no test gets there)`
- `remote.go:70 configHasRemote: return nil for the error fmt.Errorf("rulesrepo: %w", err) (no test gets there)`

</details>

<details><summary>internal/secrets: 15</summary>

- `perm_unix.go:18 checkModeOwner: return nil for the error fmt.Errorf("%w: %s: no owner information", ErrInsecure, path) (no test gets there)`
- `perm_unix.go:30 syncDir: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:167 update: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:191 EnsureSenderKey: return nil for the error fmt.Errorf("secrets: random: %w", err) (no test gets there)`
- `secrets.go:200 EnsureSenderKey: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:219 readChecked: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:224 readChecked: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:245 writeAtomic: return nil for the error err (no test gets there)`
- `secrets.go:248 writeAtomic: without os.Remove(tmp) (no test gets there)`
- `secrets.go:249 writeAtomic: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:251 writeAtomic: return nil for the error syncDir(dir)`
- `secrets.go:262 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:263 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`
- `secrets.go:275 writeTemp: without os.Remove(name) (no test gets there)`
- `secrets.go:276 writeTemp: return nil for the error fmt.Errorf("secrets: %w", err) (no test gets there)`

</details>
