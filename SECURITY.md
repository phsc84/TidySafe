# Security

TidySafe handles personal documents. Its security model is described in
[docs/SPEC-core.md](docs/SPEC-core.md) (§2 safety invariants, §21 security model).

## Reporting a vulnerability

Please report suspected vulnerabilities privately through GitHub's
"Report a vulnerability" (Security tab of this repository), not in a public issue.
Include the version (`tidysafe version`), the affected component and steps to reproduce.

## Scope

- In scope: the `tidysafe` binary, the PC scripts in `deploy/pc`, the deploy templates.
- Out of scope: Ollama or other model servers, macOS, Windows, OpenSSH, iCloud.

Never attach real documents, journals, rules or keys to a report.
