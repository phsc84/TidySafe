# TidySafe — implementation plan

Working plan for the coding agent and the developer. The specification (`docs/SPEC*.md`) is normative; this file only orders the work. A new task gets a row under *Open*; when a milestone is finished, it becomes one line under *Done*. What was built and why is in [CHANGES.md](CHANGES.md); the tasks of the finished milestones with their notes are in git (`git show badc773:docs/IMPLEMENTATION-PLAN.md`).

## Open

| # | Task | Spec | Status |
|---|---|---|---|
| T | The user tests everything since M5b once: checklist §23.9 (M5b, M5c, M6, C138–C152), with removing TidySafe last. *Update the Mac…* is done, and the counts of `eval --archive` are the same as before the refactoring (2026-12-24) | §23.9 | waits for the user |
| 5.6 | Release 1.0, after the test; then at least 2 weeks in `supervised` | §23.7 | open |
| 5.7 | `mode: live`, set by the user when the criteria of §23.7 are met | §23.7 | open |
| 5c.6 | Smaller findings of the review: doctor checks that the archive volume is encrypted (§21.1); the PC app warns if no anchor check succeeded for 24 h; counts for the next notification are lost when the PC app is closed | — | open: each needs a spec change first |

**Before each task is done** (SPEC §23.6, D28): `scripts\check.ps1`; if it touches the daemon, also `scripts\mac-test.ps1`, before a release with `-Race` and with `-Tags integration,faultinject`.

## Done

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
| Refactoring | [PLAN-refactoring.md](PLAN-refactoring.md): two rounds: safety of unfinished moves, privacy, speed, structure (C147–C151) | 2026-12-24 |

## Open inputs from the user

- None but the test (T). SPEC §25 has no open question.
