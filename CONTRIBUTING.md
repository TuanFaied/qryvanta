# Contributing to Qryvanta

Thanks for your interest in Qryvanta! The project is in early development, so the best way to
help right now is to open an issue describing a SQL logic bug you hit in real life. Those cases
become diagnostic rules and test fixtures.

## Before you start

- Read the [architecture document](docs/architecture/overview.md), especially the dependency
  rules (section 4) and the evidence model (D3).
- For anything larger than a small fix, open an issue first so we can agree on the approach.

## Development

Setup instructions are in [docs/development/setup.md](docs/development/setup.md).
Before opening a pull request:

```bash
go vet ./...
```

```bash
go test ./...
```

```bash
golangci-lint run ./...
```

```bash
pnpm -C frontend typecheck
```

```bash
pnpm -C frontend lint
```

```bash
pnpm -C frontend test
```

`wails3 task lint` runs both linters. Install golangci-lint v2 (CI uses v2.15.0):

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
```

### Linting

- **Go:** [.golangci.yml](.golangci.yml) enables a small, deliberate set: `govet`, `staticcheck`,
  `errcheck`, `ineffassign`, `gosec` (the security-relevant checks) and `revive` (naming and doc
  comments), plus `gofmt`. Lint covers the `integration`, `parser` and `soak` test code too.
- **Frontend:** [frontend/eslint.config.js](frontend/eslint.config.js) uses ESLint's and
  typescript-eslint's recommended rules and the rules of hooks.
- **Fix findings; do not suppress them in bulk.** When a finding is wrong for one line, suppress it
  on that line and say why: `//nolint:gosec // G202: the name is quoted by QuoteIdent` or
  `// eslint-disable-next-line react-hooks/exhaustive-deps -- runs once per tab`. A rule that does not
  fit the project is excluded in the config, with the reason next to it.

## Guidelines

- **Core stays UI-free.** Only `internal/desktop` and `cmd/` may import Wails. `internal/archtest` enforces this.
- **No fabricated data.** Never invent execution statistics, row counts or plan values. Show
  "unavailable" instead.
- **Findings need evidence.** A rule may classify a finding as *Confirmed* only when the evidence proves it.
- **Secrets never reach logs, errors, exports or JavaScript.** Use `internal/security` helpers.
- **Tests with every change.** Diagnostic rules need a fixture query that triggers them and one
  that must not trigger them; see [Adding a diagnostic rule](docs/development/adding-a-rule.md).
- Keep dependencies minimal and Go code idiomatic (`gofmt`, wrapped errors, `context.Context` first).
- Keep TypeScript strict. Components call the backend only through `frontend/src/services`.
- Update the documentation in the same pull request when behavior or architecture changes.

## Workflow

1. Every change starts from an issue. Use the issue templates.
2. Create a branch from `main` named after the issue:

   ```
   <type>/<issue-number>-<short-kebab-description>
   ```

   | Type | Use for |
   |---|---|
   | `feat` | New functionality |
   | `fix` | Bug fixes |
   | `docs` | Documentation only |
   | `refactor` | Code changes that do not change behavior |
   | `test` | Tests only |
   | `chore` | Build, dependencies, tooling |
   | `ci` | GitHub Actions and release automation |

   Examples: `feat/3-connection-profiles`, `fix/12-settings-timeout-validation`, `docs/7-threat-model`.
3. Open a pull request against `main` using the template, and link the issue with `Closes #<n>`.
4. CI must pass: Go and frontend lint, Go vet/test, frontend typecheck/test/build, the parser
   sidecar, the Wails desktop build, the dependency audit and the integration tests.
5. Pull requests are squash-merged, so the PR title becomes the commit on `main`.

## Commit messages and PR titles

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat(connection): add connection profile store
fix(settings): reject zero query timeout
docs: describe probe approval flow
```

Scopes match package or feature names: `config`, `logging`, `connection`, `executor`, `parser`,
`analyzer`, `plan`, `ui`, `cli`, `ci`, and so on.

## Releasing

Releases are built by [.github/workflows/release.yml](.github/workflows/release.yml) from a tag.
Versions follow [SemVer](https://semver.org/): `v1.2.0` for a release, `v1.2.0-rc.1` for a
pre-release.

1. **Prepare the CHANGELOG** in a pull request: rename `## [Unreleased]` to
   `## [1.2.0] - YYYY-MM-DD` (today's date), add an empty `## [Unreleased]` above it, and merge.
   A pre-release needs no section of its own; its notes are the Unreleased section.
2. **Tag the merged commit on `main`** and push the tag:

   ```bash
   git tag -a v1.2.0 -m "Qryvanta 1.2.0"
   ```

   ```bash
   git push origin v1.2.0
   ```

3. **The workflow** then:
   - runs the full CI (lint, tests, sidecar, desktop build, audit, integration);
   - stamps the version into `internal/version` (Go linker flags), the parser sidecar
     (`-p:Version`), the Windows version resource (`build/windows/info.json`) and the installer
     config (`build/config.yml`), with `tools/release stamp`;
   - builds the desktop app with its sidecar, and the CLI for Windows and Linux (each with its
     sidecar), and checks that each reports the version;
   - signs the Windows executables, the uninstaller and the installers when a certificate is
     configured (below);
   - packages them, writes `SHA256SUMS.txt`, and records build provenance
     (`actions/attest-build-provenance`). The artifacts are:
     - `qryvanta-<version>-windows-x64-setup.exe` (per-user installer);
     - `…-setup-all-users.exe` (per-machine installer);
     - `qryvanta-<version>-windows-x64-portable.zip`;
     - `qryvanta-cli-<version>-windows-x64.zip`;
     - `qryvanta-cli-<version>-linux-x64.tar.gz`;
   - creates a **draft** GitHub release titled "Qryvanta 1.2.0", with the CHANGELOG section as its
     notes (`tools/release notes`), marked as a pre-release when the version has a suffix. An
     unsigned build gets a note on SmartScreen and how to check the download.

   A release version without a CHANGELOG section fails before anything is built.
4. **Check the draft:** download an artifact, check it against `SHA256SUMS.txt` and with
   `gh attestation verify <file> --repo TuanFaied/qryvanta`, run it, and read the notes. Then
   publish the draft by hand. A bad draft is deleted, and its tag too, before trying again.

**Code signing** is optional. Add two repository secrets (*Settings > Secrets and variables >
Actions*), and the next release is signed:

- `WINDOWS_SIGN_PFX_BASE64`: the Authenticode certificate as a base64-encoded `.pfx`
  (`[Convert]::ToBase64String([IO.File]::ReadAllBytes("cert.pfx"))`);
- `WINDOWS_SIGN_PASSWORD`: its password.

`build/windows/sign.ps1` signs with SHA-256 and an RFC 3161 timestamp. The certificate file
exists on the runner only while the Windows job runs. Without the secrets, the build is unsigned.

**Dry run:** *Actions > Release > Run workflow* with a version such as `0.0.0-dryrun.1` builds and
uploads the same artifacts to the run, without a release or attestations. A test tag such as
`v0.0.0-test.1` makes a real draft; delete the draft and the tag afterwards.

## Labels

| Prefix | Meaning |
|---|---|
| `type:` | bug, feature, task, diagnostic-rule, docs, chore |
| `area:` | core, connectivity, execution, parser, diagnostics, plans, ui, cli, security, ci, deps |
| `phase:` | Roadmap phase the work belongs to |
| `status:` | triage, blocked |
| `good first issue`, `help wanted` | Contributor-friendly issues |

## License

By contributing, you agree that your contributions are licensed under the Apache License 2.0.
