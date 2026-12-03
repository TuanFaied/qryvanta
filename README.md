# Qryvanta

**Understand why a SQL query returned the rows it did.**

Qryvanta is an open-source desktop tool for debugging SQL *logic*: the queries that run without
errors but return too many rows, too few rows, duplicates, or unexpected NULLs. It shows the
result, explains how it was produced, and backs every finding with evidence.

> **Status: early development (Phase 1 of 10).** The application shell, configuration, logging and
> CLI work today. Database connectivity is the next milestone. See the [roadmap](docs/development/roadmap.md).

<!-- Screenshots will be added once the editor and diagnostics are usable (Phase 5). -->

## Why

SQL tools show you the result set and maybe a plan. They don't tell you that an `INNER JOIN`
silently dropped 212 employees without a department, that `OrderItems` multiplied every order
by 4.2, or that `WHERE Status = NULL` can never be true. Qryvanta is built to find exactly those problems.

## Principles

- **Deterministic.** Findings come from rules plus evidence: the parsed query, catalog metadata,
  the execution plan, and read-only probe queries that you approve. No AI, no guessing.
- **Honest.** Estimated and measured values are always labelled. A finding is "Confirmed" only when
  the evidence proves it, and is otherwise reported as "Potential".
- **Safe by default.** Read-only execution, time/row/size limits, and cancellation. Generated
  query changes are never run automatically.
- **Local.** No telemetry. Queries and results never leave your machine except to your own database.
  Passwords are kept in the OS credential store.

## Planned features

| Area | Highlights |
|---|---|
| Connections | SQL Server and Windows authentication, credentials in Windows Credential Manager, schema explorer |
| Editor | Monaco, tabs, formatting, schema-aware completion, selection execution |
| Diagnostics | JOIN fan-out and row loss, NULL comparisons, AND/OR precedence, `NOT IN` with NULLs, COUNT vs COUNT DISTINCT, missing join predicates |
| Plans | Estimated and actual SQL Server plans, visual operator graph |
| Comparison | Key, column or full-row result diffs with correct NULL and duplicate handling |
| Reports | Session history, JSON / Markdown / HTML reports |
| CLI | The same engine from the command line, for scripts and CI |

## Supported databases

| Database | Status |
|---|---|
| Microsoft SQL Server 2016+ / Azure SQL | Planned for v1 |
| PostgreSQL, MySQL, SQLite | Planned after v1 |

## Technology

Go · [Wails v3](https://v3.wails.io) · React 19 · TypeScript · Vite · Tailwind CSS v4 · shadcn/ui.
T-SQL parsing uses Microsoft's ScriptDom in a small .NET sidecar process, behind a Go interface
that a pure-Go parser can replace later.

## Architecture

```
React UI ──bindings──► internal/desktop (Wails adapter) ──► internal/app ──► core engine
                                                                 ▲
qryvanta-cli ────────────────────────────────────────────────────┘
```

The core engine (config, logging, connections, executor, parser, analyzer, plans, reports) never
imports Wails, and a test enforces this. Read the full [architecture document](docs/architecture/overview.md).

## Install

There are no releases yet; build from source as described below. Each release will offer these
Windows downloads (x64, Windows 10 or later):

| File | For |
|---|---|
| `qryvanta-<version>-windows-x64-setup.exe` | **Most people.** Installs for you only, in `%LOCALAPPDATA%\Programs\Qryvanta`, without administrator rights. |
| `qryvanta-<version>-windows-x64-setup-all-users.exe` | Installing for every user of the computer, in `C:\Program Files\Qryvanta` (asks for administrator rights). |
| `qryvanta-<version>-windows-x64-portable.zip` | Running without installing: unzip anywhere and start `qryvanta.exe`. |
| `qryvanta-cli-<version>-windows-x64.zip`, `qryvanta-cli-<version>-linux-x64.tar.gz` | The command-line tool only. |

- **What the installer adds:**
  - the app;
  - the T-SQL parser it uses to check scripts;
  - `qryvanta-cli`;
  - a Start menu entry.

  It can also add a desktop shortcut and put the CLI on `PATH`. It installs Microsoft's WebView2 runtime if it is missing (Windows 11 has it).
- **Upgrading:** run the new installer over the old one. Your settings, connections, saved
  passwords and history are kept.
- **Uninstalling:** use *Settings > Apps*. Your data stays unless you tick *Delete my Qryvanta data too*.
  That option deletes:
  - your settings and connections, and their saved passwords;
  - the query history with its SQL text;
  - the logs and the window layout.

  `qryvanta-cli data paths` shows where all of this is.
- **Unsigned builds:** until a code-signing certificate is set up, the downloads are not signed,
  and Windows SmartScreen may say "Windows protected your PC". First check the download: its
  SHA-256 must match `SHA256SUMS.txt` on the release page, or verify it with
  `gh attestation verify <file> --repo TuanFaied/qryvanta`. Then choose *More info > Run anyway*.
  The release notes say whether a release is signed.

## Command line

`qryvanta-cli` shares the desktop app's engine and protections, for scripts and CI:

```bash
qryvanta-cli connections add --name fixtures --server localhost --port 14333 --user qryvanta_reader --password-stdin
```

```bash
qryvanta-cli run --conn fixtures --file query.sql --format json
```

Read-only mode applies unless `--allow-writes` is given: each script is checked before it runs,
and anything other than queries and temporary-table writes is refused. Results go to stdout and
messages to stderr. Exit codes: 0 success, 1 query error, 2 usage error, 3 timed out or cancelled,
4 refused by read-only mode. See
[setup.md](docs/development/setup.md#running-queries-from-the-cli) for every flag.

To capture SQL Server's execution plans, use `plan`. `--estimated` compiles the query without
running it, and `--actual` runs it and prints only the plans. The output is showplan XML that SSMS
opens, or JSON. See [setup.md](docs/development/setup.md#execution-plans).

```bash
qryvanta-cli plan --conn fixtures --file query.sql --estimated > query.sqlplan
```

To find bugs in a query without running it, use `diagnose`. It runs the same steps as "Execute
with debugging" in the desktop app:

```bash
qryvanta-cli diagnose --conn fixtures --file query.sql
```

- Without `--conn`, only the static rules run, which works as a lint step.
- With a connection, the metadata rules also run, and probes are proposed.
- `--probes ask` (the default on a terminal) shows each probe's SQL and asks before running it.
- `--format json` prints the findings with their evidence.
- Exit codes: 0 no findings at or above `--fail-on` (default `high`), 1 such findings, 2 usage
  error, 3 timed out or cancelled, 4 the diagnosis could not run. See
  [setup.md](docs/development/setup.md#diagnosing-queries-from-the-cli).

Debugging sessions and runs are kept in a local history. Export one as a report, in JSON (a
versioned schema for tools), Markdown (for tickets and pull requests) or HTML (one self-contained,
printable file). See [docs/reports](docs/reports/README.md).

```bash
qryvanta-cli history list
```

```bash
qryvanta-cli report <session-id> --out session.md
```

```bash
qryvanta-cli diagnose --conn fixtures --file query.sql --report diagnosis.html
```

## Development

Requirements: Go 1.26+, Node.js 22+, pnpm 10+, the Wails v3 CLI, the .NET 10 SDK (for the T-SQL
parser sidecar), and WebView2 (preinstalled on Windows 11).

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
```

```bash
wails3 dev
```

```bash
wails3 build
```

```bash
go test ./...
```

```bash
pnpm -C frontend test
```

See [docs/development/setup.md](docs/development/setup.md) for details.

## Roadmap

See [docs/development/roadmap.md](docs/development/roadmap.md).

## Contributing

Contributions are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) first. To report
vulnerabilities, see [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE)
