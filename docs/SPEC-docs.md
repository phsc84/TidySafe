# Specification: documents and plans

| | |
|---|---|
| Status | Living |
| Covers | Which documents a project has, what they are called, how work is planned and recorded |
| Same text in | RestoreSafe, TidySafe and DeskSafe; only section 6 differs. A change is made in all three. |

## 1. Purpose

Whoever knows one of the three projects finds their way in the others: the same kind of information is in a file with the same name, and each fact is in one place only. This holds for people and for coding agents.

## 2. Documents

The name says what kind of document it is.

| Name | Holds | Written for |
|---|---|---|
| `README.md` | What the program does, how to install and use it | Users |
| `CHANGELOG.md` | What users notice, per release; from the first release on | Users |
| `SECURITY.md` | How to report a vulnerability, and what the project covers | Whoever finds one |
| `CLAUDE.md` | Only an import of `docs/CONTRIBUTING.md`, so that coding agents follow the same rules as people | Coding agents |
| `docs/README.md` | The index: every document in `docs/` with what it covers and its status | Everyone |
| `docs/CONTRIBUTING.md` | The rules of the project: branches, commits, checks, rules of the code, releases | Whoever changes something |
| `docs/PLAN.md` | The work in progress and what comes next (section 3); there is one plan | Whoever works on the project |
| `docs/SPEC-<topic>.md` | What the program or a tool must do | Whoever changes something |
| `docs/GUIDE-<topic>.md` | How to do something, step by step | Whoever does it |
| `docs/GUIDE-development.md` | Setting up a machine, the icon, building, manual testing | Whoever changes something |
| `docs/GUIDE-ci.md` | The CI jobs and what of them is the project's own; the general part is in [safekit](https://github.com/phsc84/safekit/blob/main/docs/GUIDE-ci.md) | Whoever changes something |
| `docs/GUIDE-test.md` | The manual checklist: what only a person or real files can check | The tester |
| `docs/quality/` | The measured state ([SPEC-quality.md](SPEC-quality.md)): `REPORT.md` is generated, `evidence.json` kept by hand | Everyone |

Three specifications are in every project: this one, [SPEC-quality.md](SPEC-quality.md) (what is measured, and the goal) and [SPEC-refactoring.md](SPEC-refactoring.md) (how a round works, with the review checklist of the project).

A tool or script for a single task has a README next to its code. Other documents are allowed if none of these fits; the index says why they exist.

## 3. The plan

`docs/PLAN.md` holds the plan for the next release. It has these parts, in this order:

1. **Head:** status with date, the goal (release and quality level), where earlier plans are in git.
2. **Open:** one table with everything that is still to do: ID, what, who (user or developer), state. Whoever wants to know what comes next reads only this.
3. **Changes:** fixes and features with evidence, change and acceptance.
4. **Refactoring:** the current round, as [SPEC-refactoring.md](SPEC-refactoring.md) describes it.
5. **Decisions** of the user, with date.
6. **Done:** one line for each finished piece of work.

A part without content is left out. A plan begun before 2026-12-24 keeps its parts until its release.

**Items** have an ID that is never used twice and never renumbered, because code, commits and tests cite it. `RF-n` is a refactoring item in every project; section 6 names the other kinds. The plan says which ID is the next free one.

**An item goes this way:**

1. It gets its ID and a row under *Open* before the code changes. If the program should do something else than its specification says, the specification changes first or in the same pull request.
2. The commit that finishes it names the ID, marks it done, and updates the specification and, if users notice it, the changelog.
3. A dropped item keeps its ID, with the reason.

After a release the plan is replaced by the next one, with the open items carried over. Git keeps the old one, and the new head says how to read it.

## 4. Where a fact belongs

| Fact | Place |
|---|---|
| What the program does now | the specification; it describes the current state, not how it came about |
| Why it is that way | next to it in the specification, if it still counts |
| What is to be done, and by whom | the plan |
| What users notice in a release | the changelog |
| What was changed in the code, and why | the commit |
| How good it is | `docs/quality/REPORT.md` |

Other places link to the fact instead of repeating it. A finished plan, proposal or test report isn't kept in `docs/`: what still counts goes into the specification, the rest stays in git.

## 5. Form

- English, plain words, short sentences. A term gets explained where it is first used.
- One `#` title. A new document starts with a table of its status and what it covers.
- Dates as `2026-12-24`. Links to other documents are relative.
- Status in the index: *Living* (kept up to date with the code), *Planned* (not built yet), *Generated*, or *Closed* (only kept because the code cites it).
- No private data, also not in examples.

A test checks that the index names every document in `docs/`, and that no link in a document leads to a missing file.

## 6. In this project

- **Kinds of items:** `C-n` for changes, written C158. C1 to C157 are in [CHANGES.md](CHANGES.md), the only document kept as *Closed*. A few open tasks still have the number of their milestone (5.6).
- **The test of the documents:** `TestDocuments` in `internal/archtest`.
- **Citations in the code:** "§12.8" is a section, "I7" an invariant and "D36" a decision of the specification; the index says which file holds which section.
- **`GUIDE-install.md`** is for the user. Messages of the program and the installer name it.
