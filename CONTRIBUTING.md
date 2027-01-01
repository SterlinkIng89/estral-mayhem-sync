# Contributing

Thank you for contributing to `estral-mayhem-sync`.

## Language

All issues, pull requests, commit messages, code comments, and documentation must be written in **English**.

## Workflow

- **Pull requests only**: Direct pushes to `main` are not allowed. Create a feature or fix branch and open a pull request against `main`.
- **Approval required**: Every pull request requires at least **one approval** before merging.
- **Scoped changes**: Keep pull requests focused on a single issue or change. Do not commit secrets, tokens, or real credentials.
- **API contract**: When changing client/server payloads or endpoints, keep [docs/API.md](docs/API.md) up to date.

## Branch Naming

- Features: `feat/issue-<id>-<short-description>`
- Bug fixes: `fix/issue-<id>-<short-description>`
- Improvements: `improve/issue-<id>-<short-description>`

## Before Opening a Pull Request

Run the following checks locally from the repository root:

```powershell
go vet ./...
go test ./...
```

Ensure the Windows binary builds cleanly without CGO:

```powershell
$env:CGO_ENABLED = "0"
go build ./...
```

CI also runs `go test -race ./...` on `windows-latest` with `CGO_ENABLED=1`.

## Code Conventions

- Use direct, explicit imports. Do not add barrel files.
- Name Go files after their primary export or responsibility.
- Write focused tests alongside the package you modify (`*_test.go`).
- Never log secrets, pairing tokens, or League client `lockfile` passwords.

## Security Issues

Do not open a public issue for security vulnerabilities. Follow [SECURITY.md](SECURITY.md) to report them privately.
