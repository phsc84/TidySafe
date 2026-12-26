# Documentation

What the names mean, how work is planned and where a fact belongs: [SPEC-docs.md](SPEC-docs.md).

| Document | Covers | Status |
|---|---|---|
| [PLAN.md](PLAN.md) | The work on 1.0: what is open, changes (C items), the refactoring round (RF items) | Living |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Rules of the project: branches, commits, pull requests, checks, definition of done, invariants and conventions, releases | Living |
| [GUIDE-development.md](GUIDE-development.md) | Setting up a machine, the icon, building, manual tests | Living |
| [GUIDE-ci.md](GUIDE-ci.md) | The CI jobs: what each checks, what is TidySafe's own; the general part is in safekit | Living |
| [GUIDE-install.md](GUIDE-install.md) | Installing, updating and removing TidySafe on the Mac and the PC, for the user | Living |
| [GUIDE-test.md](GUIDE-test.md) | The manual checklist (§23.9) | Living |
| [SPEC-core.md](SPEC-core.md) | §0–5 overview, decisions, invariants, architecture, repository, package design; §21 security model; §24 milestones; §25 open questions; App. A `.gitignore`, B privacy guard | Living |
| [SPEC-mac.md](SPEC-mac.md) | §6 deployment and privileges; §7 configuration; §17 control socket and CLI; §22 operations and iCloud ingest; App. C policy, D rules, F launchd, G pf, H sshd, J.1 install checklist, K model server | Living |
| [SPEC-pipeline.md](SPEC-pipeline.md) | §8 pipeline; §9 extraction; §10 classification and LLM; §11 naming; §12 executor; §13 modes; §14 review and rules; §15 journal; §16 index; App. E system prompt | Living |
| [SPEC-gui.md](SPEC-gui.md) | §18 native user interface and its API; §19 since and attention; App. J.2 wireframes | Living |
| [SPEC-pc.md](SPEC-pc.md) | §20 PC side: the `tidysafe-pc` app (tunnel, app window, notifications, setup; 20.8 shared with DeskSafe); App. I PC files | Living |
| [SPEC-test.md](SPEC-test.md) | §23 testing, evaluation, model selection | Living |
| [SPEC-docs.md](SPEC-docs.md) | Which documents there are, what they are called, how work is planned; the same in RestoreSafe, TidySafe and DeskSafe | Living |
| [SPEC-quality.md](SPEC-quality.md) | How quality and maturity are measured, and the goal for 1.0 | Living |
| [SPEC-refactoring.md](SPEC-refactoring.md) | How a refactoring round works, with the review checklist | Living |
| [quality/REPORT.md](quality/REPORT.md) | The level reached and what is open; written by `go tool quality` | Generated |
| [CHANGES.md](CHANGES.md) | Changes C1 to C157, cited in the code and the specification | Closed |

Section (§) and appendix numbers are global across the files.
