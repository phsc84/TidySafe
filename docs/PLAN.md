# Plan: TidySafe 1.0

| | |
|---|---|
| Status | 2026-12-24: everything for 1.0 is built; refactoring round 4 in progress; the user's test is open |
| Goal | Release 1.0, at level 3 of [SPEC-quality.md](SPEC-quality.md) |
| Rules | [SPEC-docs.md](SPEC-docs.md): one plan, and what goes into it |
| Earlier plans | `git show 1092efa:docs/IMPLEMENTATION-PLAN.md`; refactoring rounds 1 to 3: `git show <commit>:docs/PLAN-refactoring.md` with `843b4ec`, `ea183eb` and `1092efa`; tasks of the milestones: `git show badc773:docs/IMPLEMENTATION-PLAN.md` |

## 1. Open

| ID | What | Who | State |
|---|---|---|---|
| RF-69 | The checks and the quality measurement come from the shared module [safekit](https://github.com/phsc84/safekit), and run on GitHub too (D17) | developer | done 2026-12-25 |
| RF-70 | The window toolkit (`pcgui/win32`, `pcgui/widget`) comes from safekit too, instead of a copy, and since safekit 0.3.0 the text editor of the maintenance window (`TextEditor`), which RestoreSafe uses too; then a complete measurement again | developer | done 2026-12-25: level 3 again |
| RF-72 | Another full review of the critical packages, because RF-71 found a serious defect | developer | done 2026-12-29: one serious defect (C205) |
| RF-73 | Another full review of the critical packages: RF-72 found a serious defect (C205), and level 3 asks for a last review without one | developer | done 2026-12-30: one serious defect (C208) |
| RF-74 | Another full review of the critical packages, because RF-73 found a serious defect | developer | done 2026-12-30: two serious defects (C210, C211) |
| RF-75 | Another full review of the critical packages, because RF-74 found serious defects | developer | done 2026-12-30: one serious defect (C212) |
| RF-76 | Another full review of the critical packages, because RF-75 found a serious defect | developer | done 2026-12-30: one serious defect (C216) |
| RF-77 | Another full review of the critical packages, because RF-76 found a serious defect | developer | done 2026-12-30: one serious defect (C217) |
| RF-78 | Another full review of the critical packages, because RF-77 found a serious defect | developer | done 2026-12-30: one serious defect (C219) |
| RF-79 | Another full review of the critical packages, because RF-78 found a serious defect | developer | done 2026-12-30: one serious defect (C220) |
| RF-80 | Another full review of the critical packages, because RF-79 found a serious defect | developer | done 2026-12-30: one serious defect (C221) |
| RF-81 | Another full review of the critical packages, because RF-80 found a serious defect | developer | done 2026-12-30: one serious defect (C222) |
| RF-82 | Another full review of the critical packages, because RF-81 found a serious defect | developer | done 2026-12-30: one serious defect (C223) |
| RF-83 | Another full review of the critical packages, because RF-82 found a serious defect | developer | done 2026-12-30: no serious defect |
| RF-84 | safekit 1.0.0 | developer | done 2026-12-30 |
| RF-85 | safekit 1.1.0, with the cover of C238 | developer | done 2027-01-01 |
| RF-86 | safekit 1.2.0 | developer | done 2027-01-01 |
| RF-87 | Another full review of the critical packages, because six of them changed since RF-83 (C224–C244) | developer | done 2027-01-01: one serious defect (C246) |
| RF-88 | Another full review of the critical packages, because RF-87 found a serious defect | developer | done 2027-01-01: one serious defect (C247) |
| RF-89 | Another full review of the critical packages, because RF-88 found a serious defect | developer | done 2027-01-01: three serious defects (C248, C249, C250) |
| RF-90 | Another full review of the critical packages, because RF-89 found serious defects | developer | done 2027-01-01: one serious defect (C251) |
| RF-91 | Another full review of the critical packages, because RF-90 found a serious defect | developer | done 2027-01-01: two serious defects (C252, C253) |
| RF-92 | Another full review of the critical packages, because RF-91 found serious defects | developer | done 2027-01-01: two serious defects (C254, C255) |
| C256 | An old document that comes late is asked about if things were different at its time | developer | done 2027-01-01 |
| RF-93 | Another full review of the critical packages, because RF-92 found serious defects | developer | done 2027-01-01: one serious defect (C256) |
| C257 | A sender in two spellings is one sender for the payment method and for *Confirm*, too | developer | done 2027-01-01 |
| RF-94 | Another full review of the critical packages, because RF-93 found a serious defect | developer | done 2027-01-01: one serious defect (C257) |
| RF-95 | Another full review of the critical packages, because RF-94 found a serious defect; then a complete measurement | developer | done 2027-01-01: no serious defect |
| RF-96 | The test for the speed of the pages is not misled by other work on the computer | developer | done 2027-01-01 |
| C245 | The preview shows where account, date and sender were found (section 2) | developer | done 2027-01-01 |
| RF-97 | safekit 1.3.0 | developer | done 2027-01-01 |
| C258 | A folder of several categories does not decide the category | developer | done 2027-01-01 |
| C259 | Of equally similar documents, the newest is the model | developer | done 2027-01-01 |
| C260 | A name that comes back every year is proposed | developer | done 2027-01-01 |
| C261 | The page of a waiting document shows all similar documents | developer | done 2027-01-01 |
| C262 | Enter confirms the overview of an installation, too | developer | done 2027-01-01 |
| C263 | The self-test checks sender, date, payment method and name, with the language model if wanted | developer | done 2027-01-01 |
| C264 | Contracts, cards and insured persons are told apart by their number | developer | done 2027-01-01 |
| C265 | Documents without a category count against an archive match, and the user's own address is no sender | developer | done 2027-01-01 |
| C266 | Policies are dated by the day on which they begin | developer | done 2027-01-01 |
| C267 | The suffix of a contract's invoices is proposed | developer | done 2027-01-01 |
| C268 | `+` and the apostrophe are allowed in senders, folders and names | developer | done 2027-01-01 |
| C269 | `policy.yaml` is sorted into sections | developer | done 2027-01-02 |
| T | The user tests everything since M5b once: the checklist in [GUIDE-test.md](GUIDE-test.md) (M5b, M5c, M6, C138–C152, C188, C189, C191, C192, C199, C201, C202, C224–C245, C258–C262, C264–C268), with removing TidySafe last. *Update the Mac…* is done, and the counts of `eval --archive` are the same as before the refactoring (2026-12-24) | user | open |
| 5.6 | Release 1.0, after the test; then at least 2 weeks in `supervised` (§23.7) | developer, with the user's OK | open |
| 5.7 | `mode: live`, set by the user when the criteria of §23.7 are met | user | open |
| 5c.6 | Smaller findings of the review: doctor checks that the archive volume is encrypted (§21.1); the PC app warns if no anchor check succeeded for 24 h; counts for the next notification are lost when the PC app is closed | developer | open: each needs a spec change first |

Before a task is done (§23.6, D28): `scripts\check.ps1`; if it touches the daemon, also `scripts\mac-test.ps1`, before a release with `-Race` and with `-Tags integration,faultinject`.

Next free IDs: C270, RF-98.

## 2. Changes

The changes C1 to C157 are in [CHANGES.md](CHANGES.md). C158 to C162 are what the full review RF-63 found, C163 to C168 what RF-64 and the tests written for RF-61 found, C169 to C173 what RF-65 found, C174 to C176 what RF-66 found, C177 to C182 what RF-67 found, C183 to C185 what RF-68 found; all are done (2026-12-24). C204 is what RF-71 found, C205 and C206 what RF-72 found (2026-12-29). Each is fixed, with a test that fails on the old code. C207 is a wish of the user (2026-12-30). C208 and C209 are what RF-73 found, C210 and C211 what RF-74 found, C212 what RF-75 found (2026-12-30). C213 is what the self-test on the archive showed, C214 and C215 are wishes of the user, C216 is what RF-76 found, C217 and C218 what RF-77 found, C219 what RF-78 found, C220 what RF-79 found, C221 what RF-80 found, C222 what RF-81 found, C223 what RF-82 found (2026-12-30). C246 is what RF-87 found, C247 what RF-88 found, C248 to C250 what RF-89 found, C251 what RF-90 found, C252 and C253 what RF-91 found, C254 and C255 what RF-92 found, C256 what RF-93 found, C257 what RF-94 found (2027-01-01).

**C158 (serious) A document is called a duplicate only if the other one is there.** Evidence: whoever deleted a document from the archive and scanned it again before the next reconciliation (up to an hour) got the new one put into `duplicates/`, as a copy of a file that no longer existed; nothing said so.
Change: `pipeline` looks whether the other file is at its place with the same content. If not, the document waits for the reconciliation, which starts at once (reason `archive_changed`), and then goes the usual way. SPEC-pipeline §10.6.
Acceptance: `TestDuplicateOnlyIfTheOtherIsThere`, `TestDuplicateOfDeletedDuplicate`.

**C159 (serious) A clock set back over the end of a month does not break the journal.** Evidence: the next record went into the file of the older month, which is read first; at the next start the chain was broken, and TidySafe stayed halted.
Change: records never go into an older file than the one before; `verify-log` accepts them there. SPEC-pipeline §15.3, §15.4.
Acceptance: `TestClockSetBackOverAMonth`, `TestVerifyWrongMonth`.

**C160 (serious) A clock that is ahead does not empty the bin.** Evidence: a Mac that starts with a clock a month or more ahead removed documents from the bin for good before the 30 days the window promises.
Change: a document is removed only if it is still due an hour after the worker first saw that. A clock that stays wrong for longer is not noticed. SPEC-pipeline §12.8.
Acceptance: `TestPurgeWaitsForTheClock`.

**C161 (low) A proposal the user corrected teaches nothing.** Evidence: a crash between the move of a resolved document and the record with the user's values left the values of the proposal at an archived document, which is a reference for later ones.
Change: the move clears them; the record right after it sets the user's. SPEC-pipeline §16.3.
Acceptance: `TestResolveWithoutItsValuesTeachesNothing`.

**C162 (low) Nothing is written into a closed journal.** Evidence: an append after `Close` opened the file again, although another process may hold the lock by then.
Change: `Close` ends all writing. SPEC-pipeline §15.3.
Acceptance: `TestNoAppendAfterClose`.

**C163 (low) The self-test gives no counts if the index fails midway.** Evidence: the documents were then judged as if TidySafe knew nothing, and the counts looked like a result.
Change: the self-test ends with "the index is not available".
Acceptance: `TestRequestsWithoutIndex`.

**C164 (low) A category whose folder has a year is recognized by its folder.** Evidence: a similar document in the folder of a category decided the category only if that folder has no `{year}` or `{month}`, so most categories stayed open in the review.
Change: `naming.DirMatches` accepts the learned patterns, too. SPEC-pipeline §10.9, step 4, as written there.
Acceptance: `TestCategoryOfSimilar`.

**C165 (serious) A clock that was behind does not empty the bin too early.** Evidence: a document deleted while the clock was more than 30 days behind was removed for good as soon as the clock was right again, instead of after 30 days.
Change: what was deleted after a record of the last 30 days is from the last 30 days, whatever its own time says. SPEC-pipeline §12.8.
Acceptance: `TestPurgeAfterAClockBehind`.

**C166 (low) A clock that was ahead does not block moves.** Evidence: moves with a time in the future counted for the rate limit until that time had come.
Change: they count for at most an hour from now. SPEC-pipeline §12.4.
Acceptance: `TestNames` (executor), `TestRecentMoves`.

**C167 (low) A learned name keeps its placeholders whole.** Evidence: a sender called "date" or "a" was looked for inside `{date}`, too; the broken pattern did not render, so the name fell back to the template of the category.
Change: only the text between the placeholders is searched. SPEC-pipeline §11.1.
Acceptance: `TestSchemePatterns`.

**C168 (low) A disk that goes away while the review folder is compared closes no item.** Evidence: the volume was checked only before; if it went away right after, all open items were recorded as "vanished".
Change: volume and folder are checked again before anything is recorded. SPEC-pipeline §14.1.
Acceptance: `TestReviewDiskGoesAway`.

**C169 (serious) A second copy changes nothing about the document that is filed.** Evidence: when the same document arrived again, the decision "duplicate" cleared date, sender text and way of paying of the filed one in the index. It then counted as the sender's oldest document, so the next ones could be filed as before a correction of the user.
Change: the decision only notes that something happened. An index made by an older version is filled again from the journal at the first start, which repairs what is there. SPEC-pipeline §16.3.
Acceptance: `TestCopiesOfAnArchivedDocument`, `TestImportProjection`, `TestSyncRenewsAnOldIndex`.

**C170 (serious) A document left unfiled and then taken out of the review folder is gone.** Evidence: TidySafe still counted it as there; the same document, scanned again, was put into `duplicates/` as a copy of nothing, and nothing said so. The same kind as C158.
Change: unfiled items are closed as "vanished", too. SPEC-pipeline §14.1.
Acceptance: `TestUnfiledTakenOut`.

**C171 (medium) A third copy has a place.** Evidence: `duplicates/` offered one name, so a third copy under the same name failed four times and went to review, where it took over what the index knew about the filed document.
Change: `_2`, `_3` … in `duplicates/` and `review/`; a copy that can't be put away at all is tried again and never takes the place of the document. SPEC-pipeline §11.
Acceptance: `TestCopiesOfAnArchivedDocument`, `TestCopyThatCannotBePutAway`.

**C172 (low) A disk that goes away while the bin is emptied removes nothing from the list.** Evidence: a file missing for that reason was recorded as removed.
Change: the volume is checked again when a file is missing. SPEC-pipeline §12.8.
Acceptance: `TestPurgeDiskGoesAway`.

**C173 (low) A document in the archive is known although its twin in review was deleted.** Evidence: whoever filed a document by hand while it waited in review, and then deleted the waiting one, had a filed document that *Documents* didn't show, and the same document again was treated as new.
Change: such a file is added at the next pass. SPEC-pipeline §12.7.
Acceptance: `TestCopyOutlivesTheDocumentInReview`.

**C174 (serious) A second copy with another extension leaves the filed document alone.** Evidence: when a document that is in the archive arrived again as, for example, `x.txt`, or was larger than the limit by then, the copy went to review. The index has one row for each content, so the document in the archive lost its place, date, sender and way of paying there, and *Documents* no longer showed it. If the first one was waiting in review, there were two items for it.
Change: the decision looks for a known document before it looks at size and type. SPEC-pipeline §10.6.
Acceptance: `TestCopyThatIsNotWanted`, `TestFirstRowWins`.

**C175 (low) If the disk goes away during the recovery, nothing is recorded.** Evidence: the volume was checked once, before the unfinished moves were examined. If it went away right after that, an unfinished removal from the bin counted as carried out, and a move as missing.
Change: the volume is checked again when a file is found nowhere. SPEC-pipeline §12.5.
Acceptance: `TestRecoverPurge`.

**C176 (low) A notice ends when its cause has gone while TidySafe was not running.** Evidence: a notice such as "The language model is not available" or "The settings were not accepted" that was raised before a restart stayed on the dashboard for good, although everything was right again.
Change: the first check after the start ends such a notice, too. SPEC-pipeline §12.6.
Acceptance: `TestAttentionEndsAfterARestart`.

**C177 (serious) A copy of a document in review counts as one only if that document is still there.** Evidence: `review/` was compared once, at the beginning of a scan, and a scan can take minutes. Whoever deleted or replaced the waiting document in that time got the new one put into `duplicates/`, as a copy of nothing; nothing said so. The same kind as C158, whose correction left this case out.
Change: the waiting file is compared, too; if it is not there, the new one waits for the next scan. A document that is missing a second time waits for the reconciliation again. SPEC-pipeline §10.6.
Acceptance: `TestTwinInReviewGoesDuringAScan`, `TestMissingASecondTime`.

**C178 (serious) A changed setting counts from the next scan on.** Evidence: the settings for reading documents (OCR, languages, pages, time limit), `stable_after`, `max_moves_per_hour`, `min_free_disk_mb`, `scan_interval` and the address the health check asks were read at the start only. *Edit settings…* accepted a change and said nothing, and TidySafe went on with the old value until its next restart.
Change: they are handed over with every reload. SPEC-mac §7.4.
Acceptance: `TestSettingsCountAtOnce`, `TestReloadAppliesSettings`.

**C179 (serious) An invoice of a new account is not filed without asking.** Evidence: in a category that has a folder for each account and is named by the payment, a document recognized from the archive skipped the question for the folder. In `live` it would have been filed in the folder of the category, and nobody told.
Change: the question comes for these documents, too. SPEC-pipeline §10, row 16a.
Acceptance: `TestArchiveRows`.

**C180 (low) A blocked document does not hold up the next one of the same name.** Evidence: a scanner that always writes `scan.pdf`: after one document was blocked, the next ones under this name were never looked at. The notice for the first one stayed for good.
Change: only the file that failed is held back, also after a restart; when another one takes its place, the notice ends. SPEC-pipeline §12.6.
Acceptance: `TestNextFileOfABlockedName`.

**C181 (low) The notice of the kill switch ends if it was removed while TidySafe was not running.** Evidence: it stayed on the dashboard. The same kind as C176.
Change: the first check after the start ends it. SPEC-pipeline §12.6.
Acceptance: `TestKillSwitchRemovedWhileStopped`.

**C182 (low) The hourly limit knows the moves from before a start that was halted.** Evidence: they were loaded only at a start that was not halted, so after `resume` the full number of moves was allowed again.
Change: loaded as soon as the index can be read. SPEC-pipeline §12.4.
Acceptance: `TestRateLimitAfterAHaltedStart`.

**C183 (low) A category that a rule files into cannot leave the settings.** Evidence: SPEC-mac promised it, and *Edit settings…* checks it, but a reload of a file edited on the Mac did not: every document of that rule failed, and the next start was refused (S12). The other way round, a rule for a new category that was saved before the settings stayed refused although both files were right by then.
Change: the reload refuses such a policy and names the rule. When the categories change, the rules file is read again; when the rules change, a refused policy is. SPEC-mac §7.5.
Acceptance: `TestCategoryOfARuleStays`, `TestCategoryRenamed`.

**C184 (low) Archived documents of a removed category teach nothing.** Evidence: the archive match still proposed that category, which has no folder any more: the next documents of the sender failed until TidySafe halted.
Change: such documents are no references; a new one of the sender comes to review. SPEC-pipeline §10.8.
Acceptance: `TestCategoryOfTheArchiveGoes`.

**C185 (low) One document has one review item.** Evidence: whoever edited a waiting document in `review/` and scanned the original again (C177) got a second item for it. After one of them was filed, the other could never be closed.
Change: the first item is closed as `vanished`. The edited file stays in `review/`. SPEC-pipeline §14.1.
Acceptance: `TestTwinInReviewGoesDuringAScan`.

**C186 (serious, rare) Windows writes only where a variable still is.** Evidence: found by the race detector on GitHub (RF-69), which the PC cannot run. The two functions that call Windows in `internal/pcapp/win` took pointers as integers without telling Go. If the stack grew during the call, Go moved the variable and Windows wrote to its old place: the shortcut or a notification failed, or other memory was overwritten.
Change: both functions carry `//go:uintptrescapes`; the test of this rule, which looked only at the window, looks at the whole module.
Acceptance: the test finds 31 calls before and none after; the race detector passes on Windows. Done 2026-12-25.

**C187 (low) A release carries the licences of the code of others.** Evidence: the BSD, MIT and Apache licences of the Go modules ask for their texts next to a program that is passed on; TidySafe had neither the texts nor a list, DeskSafe has both.
Change: `THIRD_PARTY_LICENSES` and `tools/licences`, as in DeskSafe; `scripts\build.ps1` writes `dist\licenses`. SPEC-core §4.5, SPEC-pc §20.8.
Acceptance: `TestListed` compares the list with the modules in both programs; `TestTexts` refuses a module without a licence. Done 2026-12-25.

**C188 Line numbers and colors in the editor** (asked for by the user 2026-12-25). Evidence: the text had neither, *Find* did not say how many places there are, and the text went on after the mouse wheel had stopped, because Windows shows an animation for every notch.
Change: `TextEditor` of safekit 0.4.0, with the colors for YAML. SPEC-pc §20.3.1.
Acceptance: the tests of `TextEditor` in safekit; the user looks at *Edit settings…* and *Edit rules…*.

**C189 The editor shows what is not saved, and saving does not close it** (asked for by the user 2026-12-26). Evidence: nothing said that there were changes that were not saved, or which; *Save* closed the editor, so each further change needed the password again; *Cancel* offered only to throw changes away. In safekit 0.4.0 the last two line numbers lay over each other when the text ended with a line end.
Change: *Unsaved changes* and marks beside changed lines (`TextEditor` of safekit 0.5.0); *Save* stays, *Close* asks. *Find* highlights all places until it is cleared and has buttons; messages have a room of fixed height. After a save the app reads the version again, because the Mac writes the rules with its own line ends. SPEC-pc §20.3.1.
Acceptance: `TestEditSavesAgain`, `TestEditorSavesAndCloses`; the user saves twice in *Edit rules…* and *Edit settings…*.

**C190 `go.mod` names the exact Go version** (asked for by the user 2026-12-26). Evidence: with `go 1.27` any 1.27 version could build a release, also an old one with known security holes in its standard library, without a warning; RestoreSafe names the exact version.
Change: `go 1.27.5`; an older Go downloads that version by itself. The line is raised with every new Go version. DeskSafe has the same change. SPEC-core §4.4.
Acceptance: `go tool ci fast`.

**C191 A program icon in the family of RestoreSafe and DeskSafe** (asked for by the user 2026-12-26). Evidence: the three programs looked unrelated.
Change: a folder with a check mark in the style of RestoreSafe's icon, in `assets/icon/`, with seven sizes. The tray icons stay blue, because their color shows the state. The privacy guard allows the three pictures of the icon by name, no other PNG file. SPEC-pc App. I.4, SPEC-core §4.3.
Acceptance: `TestIcons`; the privacy guard still refuses any other PNG file; the user sees the new icon in the Start menu after the update.

**C192 Built like RestoreSafe and DeskSafe** (asked for by the user 2026-12-26). Evidence: each of the three programs had its own build, and the version in the properties of `tidysafe-pc.exe` was typed by hand and stayed at 0.12.0.
Change: the same scripts and the same Windows resources in all three; the number is set in `winres/winres.json` only. Test builds are in `sandbox\`, releases in `dist\`. A version is `1.0.0` or `1.0.0+dev.<time>.<commit>`, and the number counts before the time (changes C66, C134). safekit 0.6.0 replaces `go-winres`. SPEC-core §4.4, SPEC-pc §20.8, App. I.4.
Acceptance: `TestCompare`, `TestFileVersion`, `TestUpdatePageVersions`; the user updates PC and Mac from `sandbox\tidysafe-pc.exe`.

**C193 (low) No page image is requested for a page that was left.** Evidence: `TestPicture` failed now and then: when a place for loading got free just as the page was left, chance decided whether the Mac was still asked for the image. The answer was thrown away, so nothing wrong was shown.
Change: `picture` looks again whether the page was left once it has a place.
Acceptance: `TestPicture`, 500 times in a row.

**C194 The same dot folders as RestoreSafe and DeskSafe** (asked for by the user 2026-12-26). Evidence: they differed, and GitHub allowed a merge into `main` with red checks.
Change: the same `.github`, `.vscode` and `.editorconfig` in all three; CI checks every push to a branch, and `main` requires green checks (`.github/rulesets`, `scripts/apply-rulesets.ps1`). The privacy guard before each commit stays. SPEC-core §4.2.
Acceptance: GitHub lists the four jobs as required checks of `main`.

**C195 GitHub starts the built PC program** (asked for by the user 2026-12-26). Evidence: the tests cover the parts of the window, but nothing started the finished `tidysafe-pc.exe` before a merge, as RestoreSafe and DeskSafe do.
Change: the job `gui` builds as `build-dev.ps1` does and runs `scripts/check-start.ps1`; `main` requires it. SPEC-test §23.6.
Acceptance: the job is green on GitHub, and the check refuses to run while TidySafe is open.

**C196 The same guides as RestoreSafe and DeskSafe** (asked for by the user 2026-12-26). Evidence: TidySafe had no guide for development and none for CI, and its CONTRIBUTING had other sections than RestoreSafe's.
Change: GUIDE-development and GUIDE-ci; the general part of the latter is in safekit. CONTRIBUTING has the same seven sections in all three.
Acceptance: `TestDocuments`.

**C197 The last differences to RestoreSafe and DeskSafe without a reason** (asked for by the user 2026-12-26). Evidence: a copy of the licence tool in each project; staticcheck left out some of its checks; its version was in `project.json`, where Dependabot doesn't see it; logs of the checks were in `bin\ci`; SECURITY.md named a way to report that was turned off at GitHub.
Change: `go tool licences` of safekit 0.7.0 replaces `tools/licences`; all checks of staticcheck but ST1005, with 43 comments put into the usual form; the tools are pinned in `go.mod`; every benchmark runs once in CI; logs in `sandbox\ci`; private reports are turned on. The coverage floors stay on the Mac. SPEC-core §4.5, GUIDE-ci.
Acceptance: green jobs; the licence texts of a release are the same as before.

**C198 (low) Windows shows a new program icon after an update** (found by the user 2026-12-27). Evidence: after the update with the icon of C191, the desktop still showed the old icon, also after a restart of the PC, although the installed program had the new one.
Change: setup tells Windows to read the icons of the program and its shortcuts again, each time it writes the shortcuts. SPEC-pc §20.3 step 9, App. I.5.
Acceptance: the setup test checks that it happens for the program and both shortcuts; whether Explorer follows shows at the next change of the icon.

**C199 Three tray icons in the look of the program icon** (asked for by the user 2026-12-27). Evidence: the tray had another icon than the desktop, and nobody can tell seven state icons apart.
Change: the folder of the program icon with a green dot (connected), an amber dot (attention, connecting) or a red cross (critical, offline, daemon down, error); the tooltip names the state as before. PC and Mac with different versions are amber, no longer the same as connected. The balloon shows the icon without a mark. This replaces the blue icons that C191 kept. SPEC-pc §20.4.4, App. I.4.
Acceptance: `TestIconNames`, `TestAppMacVersions`, `TestIcons`; the user looks at the tray.

**C200 You can create folders at the top of the disk** (found by the user 2026-12-27). Evidence: Windows refused a new folder directly on the network drive of the archive disk. The installer switches on file ownership and gives every folder on the disk to the admin user, but not the top folder of the disk, which belongs to `root`.
Change: the installer gives the top folder, and only the folder itself, to the admin user if it has another owner; the overview before the installation counts it too. SPEC-mac §22.5, GUIDE-install A5.
Acceptance: `TestOwnDiskTop`; the user could create a folder again after the same change by hand.

**C201 A chosen sender or date is shown in full** (found by the user 2026-12-29). Evidence: after a choice from the list or the calendar, *Sender* showed only "nsam-EUR" and *Paid on* "026-11-09", although the fields had room; the value itself was complete. The page is built anew after a choice, and the caret was set in the new field before it had its width, so Windows scrolled the text.
Change: the window gives the new controls their places first, then the focus and the caret. SPEC-gui §18.5.
Acceptance: `TestWindowChosenValueIsShown`, which fails on the old code; the user chooses a sender and a date.

**C202 "Needs your attention" ends together with the document** (found by the user 2026-12-29). Evidence: *Waiting for you* was empty, but *Documents are waiting for your review: 1* stayed for minutes. The item was evaluated only after a scan, every 60 s, and the Dashboard loads itself again only every 60 s.
Change: the items are also evaluated after each action in the window that changes a waiting document, before its answer. SPEC-gui §19.3.
Acceptance: `TestAttentionEndsWithTheAction`, which fails on the old code; the user files the last waiting document and the message is gone at once.

**C203 (low) A cleaned name stays the same when it is cleaned again** (found by the fuzz job on GitHub 2026-12-29). Evidence: `norm.NFC` leaves the last character of a text as it is if a byte that is not UTF-8 stands before it, so such a sender got a name that was not NFC, and cleaning it again gave another one.
Change: the sanitizer replaces invalid UTF-8 first. SPEC-pipeline §11, step 1.
Acceptance: `TestSanitize` and the input the fuzzer found, now a seed of `FuzzSanitize`; both fail on the old code.

**C204 (serious) A corrected date in a file name is not given to the next documents.** Evidence: whoever corrected the date in the name of an archived document (`2026-10-01_…` to `2026-10-02_…`) taught TidySafe the fixed date as part of the sender's name scheme. If it was the sender's latest document, the next one, of 5 November, was called `2026-10-02_…_2`; in `live` nobody was told. Not for invoices named by payment, whose new name was read already.
Change: another date in a name stands for that of the next document; schemes learned earlier are read so too. A corrected date also becomes the document's date in the index. SPEC-pipeline §11.1, §12.7.
Acceptance: `TestSyncCorrectedDate` and `TestFreeDate`; the first fails on the old code.

**C205 (serious) A period in a learned name or folder is not given to the next documents.** Evidence: C204 covered only dates written `YYYY-MM-DD` or `YYYY-MM`. Whoever called a document `Lohnausweis_2025`, `Rechnung 01.10.2026`, `Strom Oktober 2026` or `Strom_Q3_2026`, or put it into `2026/Oktober` or, a month late, into `2026/09`, taught that period as part of the sender's scheme. The next document, of November, got the same name with `_2` or went into the folder for October; in `live` nobody was told.
Change: a name that shows a period outside its placeholders is not learned, and the window says so after filing; a month in a folder becomes `{month}`, or the scheme ends above it. Schemes learned earlier are read so too. SPEC-pipeline §11.1.
Acceptance: `TestSyncPeriodStays`, `TestFreeDatePeriods`, `TestDirPatternMonths`; the first fails on the old code.

**C206 A payment date in the future is not taken from a new file name.** Evidence: an invoice renamed to `Laden_2062-10-01_Hausbank` got that date in the index and stayed the sender's latest document for decades, so later corrections taught nothing. *Confirm*, the import and corrected dates (C204) had the check already. No document was filed wrongly or lost.
Change: the document keeps its date; sender and payment method are learned. SPEC-pipeline §12.7.
Acceptance: `TestRenamedInvoiceInTheFuture`; it fails on the old code.

**C207 *Open folder* asks only for an archive on a server.** Done 2026-12-30. Evidence: the first *Open folder* asked whether folders below `M:\…` may be opened. The question protects against a manipulated Mac that makes Windows log in to a foreign server; a drive letter cannot do that.
Change: with a drive letter the folder opens at once; for `\\server\…` the question stays. Every path is still checked. SPEC-gui §18.7, SPEC-pc App. I.1.
Acceptance: `TestOpenFolder`; it fails on the old code.

**C208 (serious) A document of a new account does not get the folder of another account.** Evidence: in a category with a folder for each account or client, a document that no rule and no archive match decided got the folder of the most similar archived one, which can belong to another account. Nothing said that this account has no folder yet, and one click filed the document there. From then on that folder counted as the account's own: in `live`, its next statement was filed there and nobody was told. This needs an archive that TidySafe has read but not learned from, or a bank that sends several kinds of documents.
Change: without a known folder of its own account or client, a document cannot be filed until the user has entered one; the folders of similar documents are only offered. Items that are waiting already are read so too. SPEC-pipeline §10.8, §10.9.
Acceptance: `TestNoFolderOfAnotherAccount`, `TestSchemeOfSimilar`, `TestReviewFolderOfAccount`; they fail on the old code.

**C209 The name of another sender is not proposed.** Evidence: if at least two similar documents of a known sender had its name in their file names, that name was proposed for the document of a new sender. The user saw it before filing.
Change: the sender in such a name becomes that of the document at hand. SPEC-pipeline §10.9.
Acceptance: `TestNameOfSimilar`; it fails on the old code.

**C210 (serious) A word in a document is a sender's name only if it names the sender.** Evidence: TidySafe remembers under which name a sender stands in its documents. For a document filed by a rule it took the word the rule looks for, e.g. `Depotauszug`; for a corrected sender it kept the name of the sender proposed before. In `live`, the next `Depotauszug` of another bank, or the next document of the sender proposed before, was filed under the wrong sender and nobody was told.
Change: such a text counts only if it is a spelling of the sender's label; otherwise the label, if it stands in the document. This is checked when TidySafe reads its references, so documents filed before are covered. A sender whose label does not stand in its documents is recognized by IBAN, company number or web address only. SPEC-pipeline §10.8.
Acceptance: `TestRuleWordIsNotTheSender`, `TestCorrectedSenderKeepsItsOwnName`; they fail on the old code.

**C211 (serious) The IBAN of a sender in somebody else's letter does not decide.** Evidence: a document with exactly one foreign IBAN was taken for one of the sender with that IBAN, whatever else it said. In `live`, a bank's confirmation of a payment to a known company was filed as an invoice of that company and nobody was told. For the match by text this was already prevented (C117), for the IBAN not.
Change: if the text points to another sender, or lacks the name or web address that all documents of the IBAN's sender have, the IBAN does not decide. A reminder that shows only the IBAN and no name is therefore asked about. SPEC-pipeline §10.8.
Acceptance: `TestForeignIBANIsNotTheSender`, `TestKnownSenderNamesForeignIBAN`; they fail on the old code.

**C212 (serious) A statement belongs to the account it is of, not to one it only mentions.** Evidence: the own account of a statement was the only own IBAN in its text. The statement of a new account that is not in the settings yet can show a transfer to a known one. In `live` it was filed into the folder of the known account, under its name, and nobody was told. Once the user had filed it elsewhere, the next statement of the known account followed it there.
Change: an own IBAN counts only if no other IBAN stands before it, for folder, file name and proposed rules; otherwise TidySafe asks for the folder. Documents read before are put right at the next start. SPEC-pipeline §10.8.
Acceptance: `TestStatementOfUnlistedAccount`, `TestOwnIBAN`; the first one fails on the old code.

**C213 (serious) Two folders for one client: TidySafe asks.** Evidence: the self-test (§23.7) files 4 tax certificates into another folder than the user. 3 of them are from the year in which the user changed the folders; nobody can know that beforehand. The 4th: a certificate and its appendix with the same date were in two folders, and the next certificate went into the folder that was used more often, without a question.
Change: if the latest documents of an account or client are in different folders, the document goes to review. Once the user has filed it, the folder is clear again. SPEC-pipeline §10.8.
Acceptance: `TestLatestInDifferentFolders`; it fails on the old code.

**C214 From *Who decided what, and why* back to the form.** Evidence: the page of a waiting document said *Documents* above its title, and its button *Open it to decide* was not recognized as the way back.
Change: above the title stands *Dashboard › File this document*, and the button has the same name. SPEC-gui §18.6.5.
Acceptance: `TestBackToFiling`.

**C215 Take over values from the similar document.** Evidence: for a document TidySafe only knows a similar one of, the user typed sender, payment method and suffix again, although they stand in the name of the similar one.
Change: a card shows these values, each with *Take over*, and *Take over all*. The date is not among them. Nothing is taken over by itself: a similar form is no evidence for the sender (SPEC-pipeline §10.9). SPEC-gui §18.6.3.
Acceptance: `TestSimilarValues`, `TestTakeOver`, `TestWindowPagesWaiting`.

**C216 (serious) Two folders for one sender: TidySafe asks.** Evidence: C213 asked the question for accounts and clients only. For every other sender, the folder of the latest document was taken without a question. A sender with two contracts, each with its own folder, got a document filed into the wrong one in `live` each time it followed one of the other contract, however often the user moved them, and nobody was told.
Change: if the latest documents are in different folders, or went to and fro between two, the document goes to review with both folders to choose from. A sender that moved to a new folder once is not asked about. The same rule now holds for accounts and clients. SPEC-pipeline §10.6, §10.8.
Acceptance: `TestTwoFoldersOfOneSender` (its cases with a question fail on the old code), `TestOtherFolders`, `TestModelAutoFile`.

**C217 (serious) Two names for one sender: TidySafe uses the neutral one.** Evidence: C216 asked its question for the folder only. The name was still that of the latest document. A sender with two contracts in one folder, told apart by a word in the name, got the word of the wrong contract in the name of the next document, without a question in `live`, however often the user renamed them, and nobody was told.
Change: if the names of the latest documents went to and fro, or differ on one day, the document gets the template of its category: date, sender and kind. One renamed document still teaches its name. The same holds for accounts and clients, where the more usual name of a day counts. SPEC-pipeline §10.8.
Acceptance: `TestTwoNamesOfOneSender` and `TestNamesOfOneClient` (their cases with the neutral name fail on the old code).

**C218 A document whose folder is open is decided on its own.** Evidence: in `supervised`, a document with `folder_open` could be selected on the Dashboard and approved together with others, into the folder of the latest one. The list says *Folder open*, but the folders to choose from stand only in the form.
Change: it cannot be selected there. SPEC-pipeline §10.8.
Acceptance: `TestWaiting`.

**C219 (serious) The number of an invoice stays with its document.** Evidence: a user who added the invoice number to a name (`… Rechnung 4711`) taught it to TidySafe, and every later invoice of the sender got the same number in its name, in `live` without a question. The specification allowed this, because a contract number cannot be told from a running one by the name alone. The texts of the documents tell. About 80 names in the user's archive have this form.
Change: a number of at least three digits is only used for the next document if that one shows it, too, or if the document the name comes from does not show it either (the user's own filing number). Else the template of the category names the document. SPEC-pipeline §11.1.
Acceptance: `TestNumberInLearnedName`, `TestNamesOfOneClient` (their cases with an invoice number fail on the old code), `TestForeignNumber`.

**C220 (serious) The date of something else is not the document's.** Evidence: the generic extractor takes the date with the best keyword, and `vom`, `per`, `datum` and `date` also stand in front of other dates. A letter of a known sender with `Musterdorf, 3. Februar 2026` and `Ihr Schreiben vom 12.01.2025` was filed in `live` under 2025-01-12, one with `zahlbar per 02.03.2026` under the day of the payment, without a question.
Change: such dates do not count, and a letterhead that says something else makes the date ambiguous; the user is asked. SPEC-pipeline §10.4. A cached text that can only be read in part counts as missing, not as the whole text.
Acceptance: `TestForeignDates`, `TestDateOfSomethingElse` (fail on the old code).

**C221 (serious) Approve selected files a document where the list showed it, or not at all.** Evidence: the list on the Dashboard does not refresh while documents are selected. If the folder scheme of an account, a learned scheme or the policy changed meanwhile, the document went to the new place, and the message only said that it was filed. Two selected documents with the same name both showed it, and the second one got `_2`; for two invoices of the same sender, day and method that is the case in which the user is asked for a suffix (C48).
Change: the PC sends the place of each selected document, as *File now* does (C137). If it differs, nothing is moved, the rest waits, and the window opens that document. The list shows the first name that is free; an invoice whose name is taken cannot be selected. SPEC-pipeline §12.3, §14.1, SPEC-gui §18.3.3.
Acceptance: `TestBulkApprovePlace`, `TestBulkApprove`, `TestWaiting`, `TestApprove` (their new cases fail on the old code).

**C222 (serious) A date that cannot be read is not replaced by a weaker one.** Evidence: the extractor skipped a date in another form (`Invoice date: 03/11/2026`, `November 3, 2026`, `3. Nov. 26`), one outside the window and one misread by OCR, and took the date behind the next weaker keyword, such as the end of a period. In `live` such an invoice was filed under that day without a question. A rule whose `date` found something it could not use did the same.
Change: if a stronger keyword stands before a date that cannot be read, the date is ambiguous and the user is asked; so it is for the printed due date (C44), and for a rule that finds a date it cannot use. SPEC-pipeline §10.1, §10.4.
Acceptance: `TestUnreadDates`, `TestRuleDateNotUsable`, `TestDateOfSomethingElse` (their new cases fail on the old code).

**C223 (serious) The user is told of uploads that are not taken over.** Evidence: a document in a format TidySafe does not take (`.docx`), one that is too large, incomplete or not readable, and a folder with documents stayed in the iCloud folder for good. Only the technical log said so, for folders and unreadable files not even that. An agent that could not read the upload folder, or worked with other folders than the daemon, went on answering, so that nothing was taken over and no attention item came. Whoever had uploaded a document believed it was filed.
Change: the agent counts what has been left for an hour and says when it cannot work; the attention items `uploads_left` and `ingest_blocked` show it on the Dashboard and as a notification, and doctor names the second. The log names every entry. SPEC-mac §17.1, §22.4.3, SPEC-gui §19.3.
Acceptance: `TestUploadsLeft`, `TestQueuedIsNotLeft`, `TestBlockedAgent`, `TestUploadsNotTakenOver`.

**C224 A field says when a paste did not fit.** Evidence: text fields have a limit (the sender 40 characters, a filter 100), and Windows cuts a longer paste there without a message. The user could file under a sender whose end is missing, or filter for a text they did not mean.
Change: a message below the field, or below the line of filters, until there is room again. SPEC-gui §18.4.
Acceptance: `TestWindowCutPaste`.

C225 to C228 are a wish of the user (2026-12-30): a new upload showed up in the notification, in *New since your last visit* and in *Waiting for you* one after the other, up to minutes apart.

**C225 A document appears with its result.** Evidence: the notification came when the upload was in the inbox ("activity") and used up the one allowed in 10 minutes, so "1 to review" came 10 minutes later (`app.log`, 2026-12-30, 10:21 and 10:32). *New* listed the document while it was still being read.
Change: *New* lists an upload once it has a result or the run has ended; an upload alone shows no notification, and the first results wait up to 2 minutes for the rest of the batch. SPEC-gui §18.6.1, SPEC-pc §20.7.4.
Acceptance: `TestNewWhileReading`, `TestAppUploadsWithoutResult`.

**C226 A file of the ingest agent is read at once.** Evidence: it waited 60 to 120 s in the inbox for `stable_after`, although the agent had checked its copy.
Change: the result of the agent starts a scan, and its file counts as stable. SPEC-pipeline §8.1, §8.2.
Acceptance: `TestTrackerTrust`, `TestDeliveredIsReadAtOnce`.

**C227 The PC asks every 10 seconds.** Evidence: it asked every 2 minutes, and the open window reloaded every 60 s.
Change: default 10 s, minimum 5; the old default in an existing `config.json` counts as the new one. SPEC-pc §20.7.4, App. I.1.
Acceptance: `TestConfigOldPollInterval`, `TestAppPollsSlowlyWhenRefused`, `TestAppPollFailureLoggedOnce`.

**C228 Uploads wait 20 seconds instead of 60.** Change: `ingest.stable_after` 20 s and `ingest.scan_interval` 10 s by default. A policy that names the old values keeps them. SPEC-mac §22.4.2.
Acceptance: `TestIngestDefaults`.

**C229 The card *New since your last visit* says only what the user needs.** Evidence (user, 2026-12-31): a wide gap stood between title and time when nothing was new, because the empty number kept its room; "Events 9894 to 9895 · e4be1b7f" meant nothing to the user, and named the last event already seen as the first new one; the time was there twice.
Change: no room for a number that is not there, no line about events, and "Nothing new." without the time. The anchor check of the PC app stays as it is. SPEC-gui §18.6.1.
Acceptance: `TestNewCard`, `TestWindowCardWithoutNumber`.

**C230 One pair of settings for new files.** Evidence (user, 2026-12-31): `scan_interval` and `stable_after` were there twice, below `runtime` for the inbox and below `ingest` for uploads, and the settings page described both with the same words. The user entered the faster values of C228 below `runtime`, so uploads went on waiting 60 to 90 s.
Change: only `runtime.scan_interval` (10 s) and `runtime.stable_after` (20 s) are left and count for both; the installer takes the pair below `ingest` out of an existing file. The settings page has one line, *New files*. SPEC-mac §7.1, §22.4.2.
Acceptance: `TestIngestDefaults`, `TestConstraints`, `TestDropRetired`, `TestStableAfterExactly`.

**C231 The folder for documents moved back is a setting.** Evidence (user, 2026-12-31): *Move back to Downloads* saved in the Downloads folder of Windows, which OneDrive had taken over; the user works with iCloud Drive, and that can change again.
Change: *Settings → This PC* shows the folder and changes it (`move_back_folder` in `config.json`); without a choice it stays the Downloads folder of Windows. The messages name the real folder. The button keeps its name. SPEC-gui §18.6.6, §18.7, SPEC-pc App. I.1.
Acceptance: `TestMoveBackFolder` (`pcapp` and `pcgui`), `TestMoveBackToChosenFolder`.

**C232 All settings of the PC in one place.** Evidence (user, 2026-12-31): the settings of the Mac, one setting of the PC below them, two in the tray menu and the rest only in `config.json` were confusing.
Change: *Settings* has the views *TidySafe on the Mac* and *This PC*; the second shows everything in `config.json` and changes what is safe to change, at once and without the Mac. *Edit settings…* is now *Edit Mac settings…*. The Mac keeps its own settings: they need its password (I6) and count for every PC. Settings that could not be read are never saved over. SPEC-gui §18.6.6, SPEC-pc App. I.1.
Acceptance: `TestPCSettings`, `TestSettingsOfThisPC`, `TestSettingsNotRead`, `TestIntervals`, `TestWindowPagesLog`.

**C233 Long pages scroll without flicker.** Evidence (user, 2026-12-31): *Settings* flickered heavily while scrolling, because every step moved each control and then painted all of them anew.
Change: safekit 1.0.1 moves the page as a whole and paints only the strip that comes into view; the layout paints everything anew only when a control was not at its place yet. The columns of a table fit again at once after the window became narrower, not only at the next scrolling.
Acceptance: `TestWindowScrollsWithoutFlicker`.

**C234 (serious) Reading the archive does not hold up uploads.** Evidence (user, 2026-12-31): an upload appeared after 3 min 20 s. iCloud had it on the Mac at 17:05:09; the agent took it at 17:07:04, the worker read it at 17:08:04. One document of the archive takes more than a minute to read. The results of the health checks, every 60 s, went through the queue of the user, so the reading gave way to them (C153) and began again from the start: once a minute, from 13:50 on, without ever ending. The agent and its uploads got their turn only in between.
Change: health results have their own queue and break nothing off; the agent is served while a document of the archive is read; an upload that has arrived breaks the reading off. A document that takes longer than `extraction.timeout` now ends as not readable, once per start. SPEC-core §5.2, SPEC-pipeline §12.7.
Acceptance: `TestReadingLetsUploadsPass`, `TestBesidePanics`.

**C235 A document keeps its time.** Evidence (user, 2026-12-31): a document moved back had the current time as its modification time. The copy of the agent in the inbox had lost it already, so documents in the archive have the time of the upload, too.
Change: the agent gives its copy the time of the upload, the Mac sends it with the document, and the PC gives it to the saved file (*Move back to Downloads* and *Save original…*). SPEC-mac §22.4.3, SPEC-pipeline §8.2, SPEC-gui §18.7.
Acceptance: `TestUploadKeepsItsTime`, `TestSaveFile`, `TestClientLimits`, `TestV1Files`, `TestMoveBack`.

**C236 Check for uploads.** A wish of the user (2026-12-31), if a document cannot appear within 10 s: the language model alone needs up to 20 s.
Change: a button on the Dashboard; the Mac looks into the upload folder at once and takes a file after 2 s instead of 20 to 30 s, and the page loads every 2 s until the document is there. SPEC-gui §18.3.3, §18.6.1, SPEC-mac §17.1, §22.4.3.
Acceptance: `TestCheckForUploads`, `TestLookForUploads`, `TestIngestWait`, `TestPause`, `TestHurry`.

**C237 The YAML of the settings is read by version 4 of the module.** Evidence (user, 2026-12-31): TidySafe still used `go.yaml.in/yaml/v3`, which gets no more bug fixes; RestoreSafe and MountSafe use v4.
Change: v4 4.0.0 for policy, rules, secrets and the labels of `eval`. About 30,000 changed versions of the three files were read by both: every value is the same, and the secrets file is written the same. Mistakes now name the line where they are; v3 said line 2 for most wrong indentations. `internal/yamltext` turns the errors into texts for the daemon and both editors. A `<<` as a value, which v4 takes as no value, is refused in the policy as before.
Acceptance: `TestProblems`, `TestCheckLines`, `TestPlainYAML`, `TestCheckRulesText`.

**C238 A click does not make the page flicker.** Evidence (user, 2026-12-31): when a click changes what is on a page, all its controls are made anew, and each was painted in front of the user; filmed from the screen, a new *Settings* went through up to 19 pictures.
Change: before anything on the page is made anew or moves, a picture of the window covers it; it goes when the new page is complete. The controls are made and painted as before. The user decided against making only the changed part anew. SPEC-gui §18.4.
Acceptance: `TestWindowSwapsThePageAtOnce`, `TestCover`.

**C239 Pages are made anew in half the time.** Evidence (user, 2027-01-01): since C238 the old page stays until the new one is complete, which took about 1 s for *Settings*. Two thirds of it were the layout, which measured the same texts again at every level of the cards, and moved controls that were shown already.
Change: the fonts of safekit 1.1.0 remember the sizes of texts, and a field of several lines its number of lines. The page is laid out while it is hidden. *Settings* takes about 0.45 s, *Waiting* 0.2 s instead of 0.4 s. Still the whole page is made anew. Left out for little gain and more risk: one layout pass instead of two (two pages came out wrong), and remembered heights of whole cards. The cover of C238 is now `widget.Cover` of safekit, which DeskSafe uses too.
Acceptance: `TestWindowShowsWhatWasLaidOutHidden`, `TestLineCounter`, `TestWindowSwapsThePageAtOnce`; in safekit `TestRememberedSizesAreRight`, `TestCover…`.

**C240 The two views of *Settings* are named alike.** Evidence (user, 2027-01-01): the buttons *TidySafe on the Mac* and *This PC* and the two descriptions followed no common form, and the description stood above the buttons although it changes with them.
Change: the buttons are *Mac* and *PC*. The description stands below them, in the same form for both: whose settings they are, and what a change needs. It is there before the Mac has answered, too. SPEC-gui §18.6.6.
Acceptance: `TestSettingsHead`; the user looks at both views.

**C241 The way to the PC settings, and where they are.** A wish of the user (2027-01-01): the tray menu had an entry for the settings of the Mac only, and nothing in the window named the file of the PC settings.
Change: *Edit PC settings…* in the tray menu opens the window on *Settings → PC*. That view ends with *File on this PC*, the path of `config.json` with *Copy*, as the view *Mac* does with its file. SPEC-gui §18.6.6, SPEC-pc §20.4.6, §20.7.2.
Acceptance: `TestOpensOnPCSettings`, `TestWindowBeginsWithPCSettings`, `TestTrayMenuCommands`, `TestSettingsHead`; the user chooses the entry with the window open and closed.

**C242 The path of the file stands at the top.** A wish of the user (2027-01-01): *File on the Mac* and *File on this PC* stood at the end of *Settings*.
Change: both stand below the description at the top, with *Copy*; on *Rules* too, where the path was in the first card. SPEC-gui §18.6.6.
Acceptance: `TestSettingsHead`, `TestOpensOnPCSettings`; the user looks at the three pages.

**C243 A look at the Log counts as seen.** Evidence (user, 2027-01-01): the Dashboard says that there are changes in the Log; the link leads there, but nothing shows which entries are new, and the line stays until *Mark as seen*.
Change: the new entries are bold during the visit. Once all of them were shown, the line on the Dashboard is gone; the new documents stay until *Mark as seen*. The Log has a cursor of its own for this, kept in the journal as `log_seen`. SPEC-gui §18.3.3, §18.6.1, §18.6.6, §19.1, SPEC-pipeline §15.5, §16.
Acceptance: `TestLogSeen` (`internal/api`, `pcgui`), `TestSeenAndAnchor`, `TestAttentionSeenStats`; the user follows the link.

**C244 A document moved back into iCloud Drive keeps its time.** Evidence (user, 2027-01-01): despite C235 a document moved back had the current time. The Mac had sent the right one and the PC had set it, but iCloud Drive for Windows raises the modification time of a new file to its creation time if that is later, about 0.6 s after it appears (measured with files of 20 bytes to 5 MB). C235 was tested in ordinary folders only.
Change: the saved file gets the time of the document as its creation time too. SPEC-gui §18.7. Not in our hands: a file that is *copied* into the upload folder on the PC is new to Windows, so iCloud changes its time before the Mac sees it; a file that is moved there keeps it.
Acceptance: `TestSavedFileIsNotYounger`; the user moves a document back into iCloud Drive.

**C245 The preview shows where account, date and sender were found.** A wish of the user (2027-01-01), above all for bank documents: is it the right account, and the right date? Today the user has to look for both in the page image, and the form does not name the account.
Change:
- The page of a waiting document frames the places of the account, the date and the sender in the page images, in one color per field, with the same color beside the field. The account gets a line of its own in the form: its label and its IBAN, masked like everywhere else.
- **Account:** the IBAN that `extract.OwnIBAN` chose. If it chose none, the line says why: no IBAN of an own account, several of them, or another IBAN before it (C212); the IBANs in question are framed then. A rule or a similar document never stands in for a place in the text.
- **Date:** the place the proposed date was taken from, otherwise every place where it is printed. **Sender:** the first place of the words that identified it (`issuer_text`), else of its name.
- A value without a place on the pages shown says so; nothing is framed by guess. Only the first 5 pages have images.
- The positions of the words come from `pdftotext -bbox` and, for scans, from the TSV output of `tesseract`, in the sandbox like the other tools. They are read for the preview only: extraction, decisions and the journal stay as they are. They are kept in the cache beside the page images and go with them. The page does not wait for them. SPEC-pipeline §9.2 (with the measurements), SPEC-gui §18.6.3, SPEC-mac §6.3.
Acceptance: the tests of SPEC-test §23.4 "Where the values were found"; counts of `eval --archive` unchanged; the user looks at statements of several accounts.

**C258 A folder of several categories does not decide the category.** Evidence: the user has five categories for tax documents in one folder for each year. A tax assessment, like five earlier ones that are only tracked, was proposed as a salary certificate: the one document in the folder whose category TidySafe knew was one. The text had two signal terms of the right category, and the model, which would have known it too, was asked only for the sender.
Change: if several categories share the folder, a signal term in the document tells them apart, also against the category of a similar document; otherwise the category stays open for the model or the user. Terms of categories with other folders do not count, because a word like *Rechnung* is in many documents. SPEC-pipeline §10.9.
Acceptance: `TestCategoryInSharedFolder`, `TestPrecedentEveryYear`.

**C259 Of equally similar documents, the newest is the model.** Evidence: the earlier assessments had 910 to 936 ‰ in common with the new one, the next document 226 ‰. Such small differences come from the scan, but the most similar one, three years old, decided folder and name, and the page showed only this one.
Change: in the folder of the most similar one, those at most 50 ‰ below it count as equally similar, and the newest comes first. It does not decide the folder: measured on the archive (1,013 documents since 2023 with a similar older one), the folder of the most similar one was right for 944, that of the newest within 50 ‰ for 930. SPEC-pipeline §10.9.
Acceptance: `TestNearest`, `TestPrecedentEveryYear`.

**C260 A name that comes back every year is proposed.** Evidence: a document that comes once a year has the same name in the folder of every year. TidySafe proposed the name by the template, because it took over only names with a date.
Change: a name without a date counts if the proposed folder has the year and the newest two folders with equally similar documents have one each, with the same name. Measured on the same documents: 4 of 6 such names were right, the other 2 were renumbered by the user that year. With any two folders it was 7 of 17, often the name for another person of the family. SPEC-pipeline §10.9.
Acceptance: `TestNameOfSimilar`, `TestPrecedentEveryYear`.

**C261 The page of a waiting document shows all similar documents.** Evidence: the page named one similar document and not its folder. The user concluded that TidySafe had not found the others, and with the same name every year, the name alone does not say which one it is.
Change: *What TidySafe knows* lists up to five, each with its folder and a link. SPEC-gui §18.6.3.
Acceptance: `TestAlsoSimilar`.

**C262 Enter confirms the overview of an installation, too.** Evidence: the user (2027-01-01) could confirm every step of *Update the Mac…* with Enter except the overview. C82 kept Enter from doing anything there, against a stray Enter.
Change: *Install* is the default button and has the focus. An Enter that is held down from the page before does not count. Installing an older version and removing TidySafe still need a move to the button. SPEC-pc §20.3.1.
Acceptance: `TestOverviewEnter`, `TestOverviewStrayEnter`, `TestUninstallAll`.

**C263 The self-test checks more than the folder.** Evidence (2027-01-01): of 868 documents since 2024, the self-test found the right folder for 691 and a wrong one for 33. It could not say whether sender, payment method and name were right: the folder of an invoice is only the year. It did not ask the language model, and it did not say which documents failed, so that the reasons had to be guessed from the folders.
Change: `eval --archive` also compares sender, date, payment method and file name, asks the model with `--llm`, takes every N-th document with `--sample N`, and names the failed documents with `--list`. It still moves and journals nothing. SPEC-test §23.7, SPEC-mac §17.1, §17.2.
Acceptance: `TestEvalArchive`, `TestEvalValues`, `TestEvalArchiveModel`, `TestEvalArchiveReport`, `TestEvalArchiveUsage`.

**C264 Contracts are told apart.** Evidence (C263, 2027-01-01): of 868 documents since 2024, 212 had no sender proposed and 250 no payment method, mostly those of senders with several contracts: two phone contracts, a card for each currency, six insurance contracts. The sender's latest document decided, or nothing did. Each of these documents prints the number of its contract.
Change: `contracts` in the settings lists the numbers. A document with one of them is filed like the earlier ones with the same number, and nothing is taken from those of another contract. The archive stays as it is. SPEC-pipeline §10.8, §10.9, SPEC-mac §7.1; index migration 0004.
Acceptance: `TestContracts`, `TestContractKey`, `TestNearest`, `TestNameOfSimilar`, `TestMigrateSenderKeys`, `TestConstraints`.

**C265 Documents without a category count.** Evidence: the self-test proposed policies and benefit statements of a health insurance as invoices, because only its invoices were references. The model read the user's own street as the sender of card statements.
Change: a clearly more similar document in another main folder, or documents of the sender there while none of the group is similar, leave the category open. A name at the beginning of the documents of four or more senders is none. SPEC-pipeline §10.5, §10.8.
Acceptance: `TestDocumentsElsewhere`, `TestOwnAddressIsNoSender`.

**C266 Policies are dated by their beginning.** Evidence: 17 insurance documents got the date of the letter; the user names them by the day from which they are valid. For the next year, that day is outside the date window.
Change: the start date is learned from the documents it is filed like, and may lie 400 days ahead. SPEC-pipeline §10.4.
Acceptance: `TestStart`, `TestStartDateIsLearned`, `TestStartDateAfterTheWindow`.

**C267 The suffix of a contract's invoices is proposed.** Requested by the user (2027-01-01), who names invoices `sender_date_method_suffix`: for an insurance contract, the sender part has the number, and the suffix says what it insures. A suffix was never learned, so it had to be typed for each invoice.
Change: if the latest three invoices of a contract have the same suffix, it is proposed, and used when the invoice is filed without a question. Without a contract nothing changes, because a suffix there describes one document. SPEC-pipeline §11.1.
Acceptance: `TestSuffixOfContract`, `TestSuffixIsFiled`.

**C268 `+` and the apostrophe are allowed in senders, folders and names.** Asked for by the user (2027-01-01). Evidence: an invoice of a sender such as `M+W-Muster` or `L'Exemple` in the archive was not read, because its name has a character that TidySafe does not allow in a sender. So it taught nothing, and in review such a sender could not be entered.
Change: `+`, `'` and `’` are allowed wherever `&` is. Both systems allow them in file names, no command is built from a name, and senders are compared without punctuation. SPEC-pipeline §11.1, SPEC-mac §7.3.
Acceptance: `TestParsePaid`, `TestTargetPaid`, `TestCheckDirOverride`, `TestCheckNameOverride`, `TestConditionsInWords`, `TestExtend`, `TestSenderWithApostrophe`.

**C269 `policy.yaml` is sorted into sections.** Asked for by the user (2027-01-02). Evidence: what the owner changes often (contracts, payment methods) stood between settings that nobody touches after the installation. The copy of the example in SPEC-mac Appendix C still had `ingest.scan_interval` and `ingest.stable_after`, which the program refuses since C230.
Change: the example, the appendix and the tables in SPEC-mac §7.1 and GUIDE-install follow six sections. No key and no value changes, and the program does not depend on the order. Settings already in use stay as they are.
Acceptance: `TestPolicyAppendix`; all tests that change the example.

**C246 (serious) Half the text of a protected PDF is never taken for the whole one.** Evidence: a PDF that is only protected against changes was read even if `pdftotext` ended with an error, so that OCR can read one whose text may not be copied (C44). This ignored every error: after a timeout, a crash, or a reading that was broken off because the user waits (C234), the beginning of the text counted as all of it. It was kept in the cache, TidySafe learned from it, and a new document was filed by it; nothing said so.
Change: only the refusal to copy (exit 3 of `pdftotext`) leads to OCR, and what was written until then is not used. Anything else is a failure as for every other PDF: a new document goes to review, and one of the archive is read again later. SPEC-pipeline §9.2.
Acceptance: `TestProtectedPDFHalfRead`.

**C247 (serious) A lost text does not vouch for a sender.** Evidence: TidySafe compares a new document with the cached texts of the sender's documents, so that somebody else's letter is not filed as one of the sender (C117, C211). If such a text was missing or damaged, its document counted as one that does not name the sender, and the comparison found nothing wrong: in `live`, the letter of a bank about a payment to a known company was filed as an invoice of that company, and nobody was told. The cache can be rebuilt, so it is not in the backup; and it goes 30 days after a document has left the archive, also if the document comes back. Nothing read the text of a reference again, although §10.9 says that every archived document is read.
Change: a reference without a text says nothing. While the text of a reference is lost, the archive is not asked for the sender, and the user decides; the reconciliation reads the text again, before anything else, and so does `index-archive`. SPEC-pipeline §10.8, §10.9.
Acceptance: `TestLostTextIsReadAgain`, `TestLostTextThatCannotBeRead`, `TestLostTextTriedAgain`, `TestReferenceWithoutText`, `TestContradictsWithoutText`.

**C248 (serious) The words after an IBAN are not part of it.** Evidence: the search for IBANs takes groups of four characters and ran into the next words. It cut them off only for Switzerland, Liechtenstein, Germany and Austria; an IBAN of Belgium, Luxembourg, Lithuania, Spain or another country was lost if a word like "Konto" or "BIC" followed, and a second IBAN directly after one of Austria, too. TidySafe then did not see the other IBAN in front of an own one (C212): the statement of an account it does not know counted as one of the own account, in its folder and with its name, and nobody was told.
Change: the lengths of the whole IBAN registry; the search goes on directly after an IBAN. Keys of own accounts that are wrong because of this go at the next start (C212); the sender keys of documents read before are renewed by the first scan after a start (C253). SPEC-pipeline §9.5.
Acceptance: `TestIBANsBeforeWords`.

**C249 (serious) Two anchors for one record are a finding.** Evidence: the PC notes the last record of the journal and, after a mismatch, the new one. If somebody had rewritten the last record, `anchors.log` had two lines with the same number and different hashes. `verify-log --anchors-file`, which the message on the PC asks for, kept only the later one and said OK.
Change: `verify-log` fails then, with the number of the record. SPEC-pipeline §15.4.
Acceptance: `TestAnchors`.

**C250 (serious) A folder in another spelling is the same folder.** Evidence: macOS finds the folder `rechnungen` for `Rechnungen`. TidySafe recorded the spelling of the policy, and the reconciliation found the document under that of the disk: it counted as moved by the user. So a document that only TidySafe had filed, in `live` also one that only the model had decided, became one the user has confirmed, from which the next ones are filed, and the Dashboard told of a move that nobody had made.
Change: the executor records the place as its folders are spelled on the disk. SPEC-pipeline §12.3.
Acceptance: `TestFolderSpelling`, `TestSyncFolderSpelling`.

**C251 (serious) A text ends with a whole word.** Evidence: a sender without an IBAN is recognized by its name in the first 2,000 characters. They were counted off exactly, so a longer name at their end lost its last letters: "Gartenbau Musterhausen" became the known sender "Gartenbau Muster". In `live`, the document was filed under that name without a question; in `supervised`, it was proposed.
Change: a word that the limit would cut is left out, in `text_head` and at the largest size of a text. SPEC-pipeline §9.4.
Acceptance: `TestTextEndsWithAWholeWord`, `TestCutNameIsNotTheSender`.

**C252 (serious) Documents of a removed category still show what their sender sends.** Evidence: since C184, they were left out completely. A sender with letters in two categories looked like one with a single kind once the user had removed or renamed one of the two in the settings. In `live`, its next letter of the other kind was filed as the kind that was left, without a question; in `supervised`, it was proposed.
Change: no new document is filed like them, as before, but with one of them among the sender's documents there is no archive match. The sender stays known. SPEC-pipeline §10.8.
Acceptance: `TestSenderOfARemovedCategory`, `TestSenderOnlyInRemovedCategory`.

**C253 (serious) A change of accounts or clients holds for the documents that are there.** Evidence: a document got its keys when it was read. A certificate that shows two clients, of which the settings had one, counted for that one, also after the user had added the other, until somebody ran `index-archive --rekey` by hand. The next certificate of the first client was then filed in the folder of the second, without a question. The same held for keys that an older version had read in another way (C248); only those of own accounts were checked, at every start (C212).
Change: the first scan after a start, and after a change of `accounts` or `clients`, compares the keys of all documents with their cached texts, before it decides anything. It takes a few seconds for a thousand documents and makes way for the user. SPEC-pipeline §8.1, §10.8.
Acceptance: `TestClientAddedLater`, `TestCheckKeysMakesWay`, `TestStatementOfUnlistedAccount`.

**C254 (serious) A folder with the number of another contract is asked about.** Evidence: the user keeps the letters of an insurer in a folder with the number of the contract. The first letter of a second contract has another number, and TidySafe filed it in the folder of the first one without a question, by a rule or the archive match, in a category with a folder for each client too. For a number in the *name*, TidySafe has looked since C219.
Change: a number in the learned folder that the documents there show and the new one does not makes the folder unclear: the document goes to review (`folder_open`, `new_account`), with the right folder filled in if the sender has one. A number that is in none of the texts is the user's own and says nothing, and neither does one that a document the user has put there does not show. SPEC-pipeline §10.8.
Acceptance: `TestNumberInLearnedFolder`, `TestFolderWithTheRightNumber`, `TestNumberInFolderNotLearned`, `TestNumberInFolderOfAClient`.

**C255 (serious) The model files nothing that something speaks against.** Evidence: with `auto_file` switched on (it is off by default), TidySafe filed the proposal of the model without a question although it knew of a reason to doubt it: the model had read another date than the one used, or another sender than the one the archive knew, or the document had a signal term of another category.
Change: each of the three closes the gate, and the user is asked. SPEC-pipeline §10.7.
Acceptance: `TestModelAutoFileDoubts`, rows 26 of `TestRows`.

**C256 (serious) An old document that comes late is asked about if things were different at its time.** Evidence: the latest documents of a sender say where its next one belongs, and TidySafe took every document for the next one. In `live`, an old letter that the user scans years later was filed without a question in the folder of today, although the letters of its year are in another one; as a letter of today's kind, if the sender sent another kind then; and an old invoice got today's payment method in its name.
Change: for a document that is older than the latest ones, those next to it in time have a say, too, for the kind, the sender, the folder, the name and the payment; if they differ, the user is asked. Newer documents are decided as before. SPEC-pipeline §10.8.
Acceptance: `TestOldDocumentFolder`, `TestOldDocumentOfAClient`, `TestOldDocumentCategory`, `TestOldInvoicePayment`, `TestFolderOfItsTime`.

**C257 (serious) A sender in two spellings is one sender for the payment method and for *Confirm*, too.** Evidence: *Muster* and *Muster AG* are one sender since C118, but two places compared the names letter by letter. The latest three invoices that decide the payment method left out those with the other spelling: if the user had corrected one of them, the next invoice got the old method in its name without a question. And *Confirm* without the scheme did not find the folder of the sender under the other spelling; the confirmed document then was the latest one, and the next documents went to the folder of the category.
Change: both look for the sender in any spelling, and so does the proposal in the window. SPEC-pipeline §10.8, §12.7.
Acceptance: `TestPaymentInAnotherSpelling`, `TestConfirmInAnotherSpelling`.

## 3. Refactoring: round 4, towards level 3

| | |
|---|---|
| Status | In progress since 2026-12-24 |
| Follows | [SPEC-refactoring.md](SPEC-refactoring.md) (method, constraints, checklist), with the measurement of [SPEC-quality.md](SPEC-quality.md) |
| Baseline | `main` at `1092efa` (C1–C156), the result of round 3 |
| Scope | what the quality report shows as open for level 3. Not touched: texts, the journal's format, the order of steps in a move |

### 3.1 Purpose

Level 3 asks for proof: tests that notice when the code is wrong, a test for each failure that can hit an operation, and a full review that finds no serious defect.

### 3.2 Baseline

| Measure | Start | Result |
|---|---|---|
| Deliberate bugs the tests of the critical packages notice | 71.5 % | 82.2 % (2027-01-01), 83.2 % (2026-12-30) |
| Failures without a test | 6 | 0 |
| Serious defects in the last full review | 2 (both fixed) | 0 (RF-95); RF-94 had 1 (C257, fixed), RF-93 had 1 (C256, fixed), RF-92 had 2 (C254, C255, both fixed), RF-91 had 2 (C252, C253, both fixed), RF-90 had 1 (C251, fixed), RF-89 had 3 (C248, C249, C250, all fixed), RF-88 had 1 (C247, fixed), RF-87 had 1 (C246, fixed); 0 in RF-83; RF-82 had 1 (C223, fixed), RF-81 had 1 (C222, fixed), RF-80 had 1 (C221, fixed), RF-79 had 1 (C220, fixed), RF-78 had 1 (C219, fixed), RF-77 had 1 (C217, fixed), RF-76 had 1 (C216, fixed), RF-75 had 1 (C212, fixed), RF-74 had 2 (C210, C211, both fixed), RF-73 had 1 (C208, fixed), RF-72 had 1 (C205, fixed), RF-71 had 1 (C204, fixed); 0 in RF-68 (before that RF-63 had 3, RF-64 had 1, RF-65 had 2, RF-66 had 1, RF-67 had 3, all fixed) |
| Level | 2 | 3, first measured 2026-12-25 at `671f48d`, again 2026-12-30 at `c38ed16` and, with safekit 1.0.0, at `889ee30`; again 2027-01-01 at `d8d707e` after RF-87 to RF-96 (the part on the Mac at `35f69a7`, which has the same program code) |

### 3.3 Items

**RF-61 (P2) The tests notice when the code is wrong.** Done 2026-12-25: 80.4 %, with 150 deliberate bugs per package. Evidence: 71.5 % of the deliberate bugs; the lowest are `pipeline` (63 %), `ingest` (70 %) and `grounding` (79 %).
Change: tests that check the result of each decision, first where the report shows bugs that no test reaches.
Acceptance: at least 80 % over all critical packages.

**RF-62 (P2) Each failure has a test.** Done 2026-12-24: a disk that is full after so many bytes is made with a limit of the kernel (`internal/testutil/fulldisk`), so the real code writes, fails or crashes in the middle of a file. None of the new tests found a defect. Evidence: the report names six: full disk and missing drive during an upload, a missing drive while the bin is emptied, and a crash, a full disk and a missing drive while rules and settings are saved.
Change: a test for each, against the real operation.
Acceptance: no open cell in the table "Failure tests" of the report.

**RF-63 (P1) Full review of the critical packages.** Done 2026-12-24: all 13 packages read; three serious defects (C158, C159, C160) and two smaller ones (C161, C162), all fixed. Evidence: the last one found two serious defects.
Change: all 13 packages read with the checklist of SPEC-refactoring section 4; each finding becomes an item with a test that fails on the old code.
Acceptance: the review is entered in `quality/evidence.json` with its count.

**RF-64 (P1) Second full review.** Done 2026-12-24: all 13 packages read; one serious defect (C165) and three smaller ones (C166 to C168), all fixed. Evidence: RF-63 found three serious defects, so level 3 needs another review that finds none (SPEC-quality).
Change: all 13 packages read again with the checklist, and with the two questions that found most of RF-63: what if the clock is wrong, and what if the user has changed the archive since the index was written?
Acceptance: as for RF-63, with no serious defect; otherwise another one follows.

**RF-65 (P1) Third full review.** Done 2026-12-24: all 13 packages read; two serious defects (C169, C170) and three smaller ones (C171 to C173), all fixed. Evidence: RF-64 found one serious defect.
Change: all 13 packages read again with the checklist; first the corrections C158 to C168 themselves, and every other place that compares a time from the journal or a file with the clock.
Acceptance: as for RF-64.

**RF-66 (P1) Fourth full review.** Done 2026-12-24: all 13 packages read; one serious defect (C174) and two smaller ones (C175, C176), all fixed. Evidence: RF-65 found two serious defects.
Change: all 13 packages read again with the checklist; first the corrections C169 to C173 themselves, then for every event: what does it change about a document that has a second copy, or whose file is not where the index has it?
Acceptance: as for RF-64.

**RF-67 (P1) Fifth full review.** Done 2026-12-24: all 13 packages read; three serious defects (C177, C178, C179) and three smaller ones (C180 to C182), all fixed. Evidence: RF-66 found one serious defect.
Change: all 13 packages read again with the checklist; first the corrections C174 to C176 themselves, then every place where the first match in a list of cases decides (is the order right for a document that is already known?), and everything that is kept in memory only (what is different after a restart?).
Acceptance: as for RF-64.

**RF-68 (P1) Sixth full review.** Done 2026-12-24: all 13 packages read, and SPEC-pipeline compared with them; no serious defect, three smaller ones (C183 to C185), all fixed. Evidence: RF-67 found three serious defects.
Change: all 13 packages read again with the checklist; first the corrections C177 to C182 themselves, then two questions: what is checked once and relied on later (what can the user, another program or the clock change in between?), and which promise of the specification or of a text in the window does no code keep?
Acceptance: as for RF-64.

**RF-71 (P1) Seventh full review.** Done 2026-12-29: all 13 packages read, and the changes since RF-68; one serious defect (C204), fixed. Asked for by the user. Because it found one, the last full review is no longer without a serious defect: level 3 needs another one.
Change: all 13 packages read again; the question that found it: what does a correction by the user teach about the sender's next document?
Acceptance: as for RF-64.

**RF-72 (P1) Eighth full review.** Done 2026-12-29: all 13 packages read; one serious defect (C205) and a smaller one (C206), both fixed. Asked for by the user. Level 3 needs another one.
Change: all 13 packages read again; first the correction C204 itself, then the question that found both: which other forms of the same mistake does a fix not cover?
Acceptance: as for RF-64.

**RF-73 (P1) Ninth full review.** Done 2026-12-30: all 13 packages read; one serious defect (C208) and a smaller one (C209), both fixed. Asked for by the user. Level 3 needs another one (RF-74).
Change: all 13 packages read again; first the changes of RF-72, then the question that found both: what else moves from one document to the next, and whose is it?
Acceptance: as for RF-64.

**RF-74 (P1) Tenth full review.** Done 2026-12-30: all 13 packages read; two serious defects (C210, C211), both fixed. Asked for by the user. Level 3 needs another one (RF-75).
Change: all 13 packages read again; first the changes of RF-73, then the question that found both: by what does TidySafe take a document for one of a known sender, and can somebody else's document have that too?
Acceptance: as for RF-64.

**RF-75 (P1) Eleventh full review.** Done 2026-12-30: all 13 packages read; one serious defect (C212), fixed. Asked for by the user. Level 3 needs another one (RF-76).
Change: all 13 packages read again; first the changes of RF-74, then the question that found it: what does TidySafe take for the user's own, and can it stand in a document of something else?
Acceptance: as for RF-64.

**RF-76 (P1) Twelfth full review.** Done 2026-12-30: all 13 packages read; one serious defect (C216), fixed. C213, of the same kind, is not counted here: the self-test on the archive had shown it before. Asked for by the user. Level 3 needs another one (RF-77).
Change: all 13 packages read; `index`, `journal`, `ingest` and `secrets` have not changed since RF-75 and were read for it. The question that found the defect: where else does the latest document decide alone, although the ones before it say something else?
Acceptance: as for RF-64.

**RF-77 (P1) Thirteenth full review.** Done 2026-12-30: all 13 packages read; one serious defect (C217) and a smaller one (C218), both fixed. Asked for by the user. Level 3 needs another one (RF-78).
Change: `run.go`, `filing.go`, `start.go`, `view.go`, `evalarchive.go`, `doctoronly.go`, `index`, `grounding`, `ingest`, `journal` and `secrets` read again; the other packages were read in full for RF-76 on the same day and have changed only through C216, whose changes were read first. The question that found the defect: what else does the latest document hand on besides its folder?
Acceptance: as for RF-64.

**RF-78 (P1) Fourteenth full review.** Done 2026-12-30: all 13 packages read; one serious defect (C219), fixed. Asked for by the user. Level 3 needs another one (RF-79).
Change: `decide`, `executor`, `fsx`, `mutate`, `naming`, `rules`, `rulesrepo` and `pipeline` read again; `grounding`, `index`, `ingest`, `journal` and `secrets` have not changed since they were read for RF-77 on the same day. The question that found the defect: which value goes from one document to the next, and can it be true of the first one only?
Acceptance: as for RF-64.

**RF-79 (P1) Fifteenth full review.** Done 2026-12-30: all 13 packages read, and `dates` and `extract`, on which they depend; one serious defect (C220), fixed. Asked for by the user. Level 3 needs another one (RF-80).
Change: the question that found the defect: what does a decision do if a fact is wrong or missing? The packages that touch files answer an unknown fact with a halt, a pause or a question. Looked at and left as it is: a year inside a folder name (`Haus 2025`) stays fixed unless it is the year of the document, because it can be part of the name (§11.1).
Acceptance: as for RF-64.

**RF-80 (P1) Sixteenth full review.** Done 2026-12-30: all 13 packages read, and the actions of `api`; one serious defect (C221), fixed. Asked for by the user. Level 3 needs another one (RF-81).
Change: the question that found the defect: what if two things happen at once, and does the user get what they saw? One worker does everything that changes something, and each command names the version the user saw; only the place was missing in one of them. Looked at and left as it is: the proposal of a waiting document stays as it was when a correction of another document teaches something new, because the user sees it before approving.
Acceptance: as for RF-64.

**RF-81 (P1) Seventeenth full review.** Done 2026-12-30: all 13 packages read, and `dates` and `extract`, on which they depend; one serious defect (C222), fixed. Asked for by the user. Level 3 needs another one (RF-82).
Change: the question that found the defect: what happens at the edges of a value, such as limits of numbers, time zones, upper and lower case, forms of Unicode, sizes and forms of dates? Looked at and left as it is: a rule that finds several dates, of which only one is in the window, takes that one.
Acceptance: as for RF-64.

**RF-82 (P1) Eighteenth full review.** Done 2026-12-30: all 13 packages read, and the texts of `api` and the PC app that say what happened; one serious defect (C223), fixed. Asked for by the user. Level 3 needs another one (RF-83).
Change: the question that found the defect: is what the user sees and is told the same as what happened? Looked at and left as it is: a file of the archive that cannot be read is only in the log of the Mac, because it stays where the user put it.
Acceptance: as for RF-64.

**RF-83 (P1) Nineteenth full review.** Done 2026-12-30: all 13 packages read, and what the agent and the PC app remember; no serious defect. Asked for by the user.
Change: the question of this round: what does TidySafe remember, and does it notice when what that rests on has changed (settings, rules, version, key, file)? Looked at and left as it is, because nothing is lost or filed wrongly: the version of the index projection was not raised with C180, so a blocked file that was gone before stays in the count until `tidysafe retry`; if `sender.key` is lost, a new one is made without a message, and TidySafe asks about senders it knew by their IBAN until `index-archive --rekey`.
Acceptance: as for RF-64.

**RF-84 (P2) safekit 1.0.0.** Done 2026-12-30. Evidence: TidySafe used 0.7.0. The new `guitest.PointerArguments` found a small defect in the menu of the tray icon: the address of a text was kept as a number before Windows got it, and a number does not keep the text in memory. The coverage would have counted as unknown, because `cmd/tidysafe-pc/main_other.go` was in no profile.
Change: the pointer stays a pointer until the call. `main_other.go` is gone: it was a message for systems the PC app is not built for. SPEC-quality has the text of safekit 1.0.0.
Acceptance: `TestPointerArguments`; a measurement on the PC and the Mac without files that are in no profile.

**RF-85 (P2) safekit 1.1.0.** Done 2027-01-01. The cover of C238 moved there (`widget.Cover`, with its tests), and the sizes of texts are remembered there (C239).

**RF-86 (P2) safekit 1.2.0.** Done 2027-01-01. A cover was not shown when no other window stood in front of the one it covers (C238); fixed there.

**RF-87 (P1) Twentieth full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; one serious defect (C246), fixed. Asked for by the user, because the critical packages changed since RF-83. Level 3 needs another one (RF-88).
Change: the question that found the defect: what does a step leave behind that was broken off, took too long or gave way to another one? Looked at and left as it is: after *Check for uploads* an image counts as complete after 2 s without a change (C236), and only a PDF shows whether it is; iCloud puts a file into the folder as a whole, and the original stays in `_ingested`.
Acceptance: as for RF-64.

**RF-88 (P1) Twenty-first full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; one serious defect (C247), fixed. Asked for by the user. Level 3 needs another one (RF-89).
Change: the question that found the defect: where does a failure count as an ordinary answer, such as an empty value, or "not there" instead of "could not look"? Two smaller places are corrected, too: S14 said *ok* if it could not read another file of the SSH settings, and S10 if it could not read where a git worktree belongs. Looked at and left as it is: the trial of a new rule on the archive leaves out documents without a text (§14.3); S16 takes any error but a refused connection for a dropped packet (C93); an original in `_ingested` that cannot be looked at is reported as changed and stays.
Acceptance: as for RF-64.

**RF-89 (P1) Twenty-second full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; three serious defects (C248, C249, C250), fixed. Asked for by the user. Level 3 needs another one (RF-90).
Change: the question that found the defects: when are two things taken for the same, or for different ones, although they are not (names, paths, contents, senders, numbers, times)? Looked at and left as it is: an amount like `1 234.50` also shows `234.50`, because a quantity can stand in front of a price; a file of the archive counts as unchanged if its inode and its size are the same (§12.7); an own client number of five digits can also be an amount (§10.8).
Acceptance: as for RF-64.

**RF-90 (P1) Twenty-third full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; one serious defect (C251), fixed. Asked for by the user. Level 3 needs another one (RF-91).
Change: the question that found the defect: what lies beyond a limit (the first N, at most N, up to a size, a time or a count), and who is told when it is reached? Looked at and left as it is: the model also gets a text that is cut at a character, but its answer has to stand in the whole text as whole words (§10.5); the agent is told of at most 100 originals to discard at a time, so 100 that iCloud has not brought would hold up the others, which stay in `_ingested`; the year a document is about is looked for in its first 4,000 characters (§11).
Acceptance: as for RF-64.

**RF-91 (P1) Twenty-fourth full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; two serious defects (C252, C253), fixed. Asked for by the user. Level 3 needs another one (RF-92).
Change: the question that found the defects: what does a changed setting, or data from an older version, mean for what is there already? Looked at and left as it is: after a change of `done_subdir` or `source`, the originals in the old folder stay there, and deleting a document reports its original as missing; the ID of a deleted rule can be used again, which only mixes their statistics; a file of the archive that becomes importable through a change of the settings is tried again after the next start or with `index-archive`.
Acceptance: as for RF-64.

**RF-92 (P1) Twenty-fifth full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; two serious defects (C254, C255), fixed. Asked for by the user. Level 3 needs another one (RF-93).
Change: the question that found the defects: what speaks against a decision that TidySafe could see, and does it look? Looked at and left as it is: a similar document (§10.9) can propose a folder with the number of something else, but it only proposes, and the user sees the place; the payment method of an invoice comes from the latest three of the sender, also if the text names another one (§10.8).
Acceptance: as for RF-64.

**RF-93 (P1) Twenty-sixth full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; one serious defect (C256), fixed. Asked for by the user. Level 3 needs another one (RF-94).
Change: the question that found the defect: what does a step do the second time, and what if things come in another order than expected? Looked at and left as it is: a document that the user took out of the inbox while it waited, and puts back later, is filed as a new one; of two copies of a document in the bin, only the one deleted last can be restored; the count of the latest moves leaves out those completed after a crash.
Acceptance: as for RF-64.

**RF-94 (P1) Twenty-seventh full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; one serious defect (C257), fixed. Asked for by the user. Level 3 needs another one (RF-95).
Change: the question that found the defect: who reads a value that another place has written, and do both mean the same by it? Looked at and left as it is: approvals of a sender are counted by the exact name and stay after an undo, which asks more often or follows what the user approved; an invoice that is moved to a category without payment keeps its payment method in the index, where nothing uses it; a document moved into a folder without a category keeps its category.
Acceptance: as for RF-64.

**RF-95 (P1) Twenty-eighth full review.** Done 2027-01-01: all 13 packages read, and `dates`, `extract` and `scan`, on which they depend; no serious defect. Asked for by the user.
Change: the question of this round: which way to the same goal goes around a check that the other ways have? Compared were the ways a document is filed (rule, archive, model, *File now*, *Approve selected*, undo, *Confirm*, a move by the user), the ways it becomes a reference, the ways a move is completed (at once, after a crash), and the ways an upload, a setting and the index come in. Looked at and left as it is: a document whose date is only a hint can be selected for *Approve selected*, because the list shows the reason, the folder and the name, and exactly that is approved; a learned folder that is no longer valid gives way to that of the category, as the specification says.
Acceptance: as for RF-64.

**RF-96 (P2) The test for the speed of the pages is not misled by other work on the computer.** Done 2027-01-01. Evidence: in the complete measurement at `35f69a7`, `TestPagesScale` failed once: *Summary* took 12 times as long with five times the documents, and 10 times is the limit. Measured six times on its own, it took 4.8 times as long, and 15 times with fifteen times the documents, so the page is not the cause. The test timed first the small archive and then the large one, and other work in between counted for only one of them.
Change: both sizes are timed in turns, and up to ten times while the limit is exceeded. The limit is the same. `pcgui/session.go` is below the size limit again, so its exception is gone.
Acceptance: the test passes, and without the index `idx_events_file` it still fails.

**RF-97 (P2) safekit 1.3.0.** Done 2027-01-01. The page view frames parts of a page, and the palette has three colors for the frames (C245): drawn over the image, they stay sharp at every zoom and need no second copy of the pages in memory (SPEC-gui §18.10).

### 3.4 Carried over

- **Not explained:** in one measurement, `TestUndoAndCorrect` failed once right after the deliberate bugs had run, because a tool could not read its document. It passed 960 times under load and in the next measurement. If it happens again, the message names the tool (RF-60).
- **Not explained:** in the complete measurement of 2026-12-30, the tests of `pipeline` were killed before the first deliberate bug, probably after one of them had hung for ten minutes; the report does not name it. Half an hour later, the same tests passed before and after the deliberate bugs, and in `mac-test.ps1` shortly before. If it happens again, `quality run` should name the test (safekit).
- *Documents* sorted or filtered by result takes 0.9 s at 2,500 documents, because the state of every document is needed (round 1). Worth an item if the user notices it.

## 4. Done

| Milestone | What | Finished |
|---|---|---|
| M0 | Foundations: configuration, secrets, file primitives, journal, index, control socket, startup checks, `doctor` | 2026-12-08 |
| M1 | Scan, extraction with OCR, rules, dates, decisions, names, executor with crash recovery, dry run | 2026-12-11 |
| M2 | Filing, learning from the archive, review, ingest through iCloud, installer for the Mac | 2026-12-14 |
| M3 | Language model, grounding, rules from review | 2026-12-14 |
| M4 | Attention, seen cursor, anchors, summary, `eval`, choice of the model. QR-bill dropped (C95) | 2026-12-19 |
| M4b | PC app: tunnel, tray, notifications, setup and uninstall | 2026-12-19 |
| M5, 5.1–5.5 | Hardening: packet filter, egress check, own certificate, go-live checks on the target, backups | 2026-12-20 |
| M5b | Usability: Dashboard first, Documents, Log, settings and updates from the PC (C103–C113) | coded 2026-12-20 |
| M5c, except 5c.6 | Review of 2026-12-22: C115–C134, among them the model server as its own user and the sandbox for the reading tools | coded 2026-12-22 |
| M6 | Native interface instead of web pages (C136, C137); removing TidySafe completely (C146) | coded 2026-12-24 |
| Refactoring | Rounds 1 to 3: safety of unfinished moves, privacy, speed, structure, tests of the failures; level 2 (C147–C151, C156) | 2026-12-24 |
| Level 3 | Six full reviews and tests that notice deliberate bugs (C158–C185, RF-61 to RF-68; section 3) | 2026-12-25 |
