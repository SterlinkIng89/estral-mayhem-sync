# Security Policy

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues, discussions, or pull requests.

Instead, report them privately using GitHub Security Advisories:

- Open a draft advisory at <https://github.com/SterlinkIng89/estral-mayhem-sync/security/advisories/new>.

When reporting, please include:

- A clear description of the vulnerability and its potential impact.
- Steps to reproduce or a minimal proof of concept.
- Affected version(s), commit hash, or release tag.
- Any suggested remediation, if known.

## Scope

Security reports related to any of the following are especially relevant:

- Accidental leakage of LCU credentials, `lockfile` contents, or bearer tokens (including in logs).
- Insecure handling or storage of `%APPDATA%\EstralMayhemSync\config.json` or `state.json`.
- Authentication, pairing, or transport-layer vulnerabilities in the agent.
- Supply-chain or release artifact integrity issues.

## Disclosure Process

1. Your private advisory will be acknowledged and reviewed.
2. Once verified, a fix will be developed and released privately or through a patched tag.
3. Public disclosure will be coordinated after a fix is available.
