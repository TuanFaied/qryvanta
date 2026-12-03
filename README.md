# Qryvanta

**Understand why a SQL query returned the rows it did.**

Qryvanta is an open-source desktop tool for debugging SQL *logic*: the queries that run without
errors but return too many rows, too few rows, duplicates, or unexpected NULLs. It runs the query,
explains how the result was produced, and backs every finding with evidence.

![Execute with debugging on a sample query: the findings with their evidence, the query structure with measured row counts, and the results](docs/images/debugging-dark.png)

## Why

SQL tools show you the result set and maybe a plan. They don't tell you that an `INNER JOIN`
silently dropped the employees without a department, that `OrderItems` multiplied every order, or
that `WHERE Status = NULL` can never be true. Qryvanta finds exactly those problems, and shows its
evidence.

## What it does

| Area | What you get |
|---|---|
| **Debugging** | *Execute with debugging* runs the query and analyzes it: rules for NULL logic, `AND`/`OR` precedence, `NOT IN` with NULLs, joins that drop or multiply rows, missing join predicates, date ranges that miss the last day, `COUNT` pitfalls, and plan warnings. Each finding says why, with its evidence, and sometimes a suggested correction (never applied for you). |
| **Probes** | Read-only queries that measure what a finding claims ("3 of 12 employees have no department"), listed with their SQL and run only after you approve them. |
| **Structure** | The query's logical steps as a graph, with the rows each step produced, labelled *probe*, *actual* or *estimated*. |
| **Plans** | SQL Server's estimated and actual execution plans as an operator graph, with estimate gaps and warnings. |
| **Comparison** | Exact result diffs, by key or as multisets, with SQL semantics for numbers, dates, strings and NULL. |
| **History and reports** | Every run and debugging session kept locally; reports in JSON (a versioned schema), Markdown and HTML. |
| **Editor** | Monaco with tabs, `GO` batches, schema-aware autocomplete, syntax checking as you type, formatting, and `.sql` files in their encoding. |
| **CLI** | The same engine for scripts and CI: `run`, `diagnose` (with `--fail-on`), `plan`, `compare`, `history`, `report`. |

Read the [user guide](docs/features/README.md).

## Principles

- **Deterministic.** Findings come from rules plus evidence: the parsed query, catalog metadata,
  the execution plan, and read-only probe queries that you approve. No AI, no guessing.
- **Honest.** Estimated and measured values are always labelled, and a value nothing measured
  reads "unavailable", never 0. A finding is *Confirmed* only when the evidence proves it.
- **Safe by default.** [Read-only mode](docs/features/read-only-mode.md) checks every script
  before it runs and rolls back what runs; time, row and size limits; cancellation. Suggested
  corrections are never run for you.
- **Local.** No telemetry. Queries and results never leave your machine except to your own
  database. Passwords are kept in Windows Credential Manager.

## What it is not

- Not a database administration tool, and not a query optimizer: plans are read to find logic
  errors.
- Not an AI assistant: every finding comes from a fixed rule and measured evidence.
- Not a replacement for SSMS: it runs queries well enough to debug them.

## Supported databases

| Database | Status |
|---|---|
| Microsoft SQL Server 2016+ / Azure SQL Database | Supported |
| PostgreSQL, MySQL, SQLite | Possible later ([roadmap](docs/development/roadmap.md#later)) |

Windows 10 or later (x64). The CLI also runs on Linux.

## Install

Download from the [releases page](https://github.com/TuanFaied/qryvanta/releases) (Windows 10 or
later, x64):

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

## Quick start with the sample database

The repository includes a small SQL Server database whose data holds the problems Qryvanta
explains, and [ten buggy queries](tests/sample_queries/README.md) with their corrections. It
needs Docker:

```bash
docker compose run --rm fixtures
```

1. In Qryvanta, choose **New connection**: server `localhost`, port `14333`, database
   `QryvantaSample`, SQL Server authentication, user `qryvanta_reader`, password
   `Sample_R3adOnly!`, and tick **Trust server certificate** (the container's certificate is
   self-signed). **Test connection**, then **Save**.
2. Open `tests/sample_queries/01_employees_without_department.buggy.sql` (Ctrl+O).
3. Turn on **Include actual plan** (Ctrl+M), then **Execute with debugging** (Ctrl+Shift+Enter).
4. The analysis panel reports that the `INNER JOIN` drops employees, proposes a probe to count
   them, and, once you choose **Run 1 probe**, confirms it: 3 of 12 employees are lost. The query
   structure shows where.

## Command line

`qryvanta-cli` shares the desktop app's engine, settings, connections and protections:

```bash
qryvanta-cli connections add --name fixtures --server localhost --port 14333 --database QryvantaSample --user qryvanta_reader --trust-server-certificate --password-stdin
```

```bash
qryvanta-cli diagnose --conn fixtures --file tests/sample_queries/04_not_in_with_null.buggy.sql --probes all
```

```bash
qryvanta-cli run --conn fixtures --file query.sql --format csv
```

Without `--conn`, `diagnose` runs only the static rules, which works as a lint step in CI
(`--fail-on high` sets the exit code). See [the CLI reference](docs/features/cli.md) for every
command, flag and exit code.

## Development

Go · [Wails v3](https://v3.wails.io) · React 19 · TypeScript · Vite · Tailwind CSS v4 · shadcn/ui ·
Monaco · React Flow. T-SQL is parsed by Microsoft's ScriptDom in a small .NET sidecar process,
behind a Go interface. The core engine never imports Wails, and a test enforces it:

```
React UI ──bindings──► internal/desktop (Wails adapter) ──► internal/app ──► core engine
                                                                 ▲
qryvanta-cli ────────────────────────────────────────────────────┘
```

Requirements: Go 1.26+, Node.js 22+, pnpm 12+, the Wails v3 CLI, the .NET 10 SDK (for the T-SQL
parser sidecar), and WebView2 (preinstalled on Windows 11). The
[architecture document](docs/architecture/overview.md) explains how it fits together, and
[Adding a diagnostic rule](docs/development/adding-a-rule.md) walks through writing a rule.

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
