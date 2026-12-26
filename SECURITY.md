# Security

TidySafe handles personal documents. Its security model is described in
[docs/SPEC-core.md](docs/SPEC-core.md) (§2 safety invariants, §21 security model).

## Reporting a vulnerability

Please report suspected vulnerabilities privately through GitHub's
"Report a vulnerability" (Security tab of this repository), not in a public issue.
Include the version (in the properties of `tidysafe-pc.exe`), the affected part and steps to reproduce.

## Scope

- In scope: `tidysafe-pc.exe`, the program `tidysafe` for the Mac, its installer and the files in `deploy`,
  the release files.
- Out of scope: Ollama or other model servers, macOS, Windows, OpenSSH, iCloud.

Never attach real documents, journals, rules or keys to a report.
