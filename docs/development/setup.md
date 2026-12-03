# Development setup

## Requirements

| Tool | Version | Notes |
|---|---|---|
| Go | 1.26+ | Wails v3.1 requires Go 1.26. `go` downloads the toolchain automatically if needed. |
| Node.js | 22+ | |
| pnpm | 10+ | The default package manager (`PACKAGE_MANAGER=npm` also works). |
| Wails CLI | v3.1.0 | `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0` |
| WebView2 | any current | Preinstalled on Windows 11 |
| Docker | optional | Needed from Phase 2 for the SQL Server integration database |
| .NET SDK | 10.0.403 (`global.json`) | For the parser sidecar; `wails3 build` builds it. `winget install Microsoft.DotNet.SDK.10`. Users of the app do not need .NET. |

Check your environment with:

```bash
wails3 doctor
```

## Common tasks

All tasks are defined in `Taskfile.yml` and run through `wails3 task <name>` (or `task <name>`
if you have go-task installed).

| Command | What it does |
|---|---|
| `wails3 dev` | Runs the desktop app with hot reload (Vite on port 9245) |
| `wails3 build` | Production desktop build → `bin/qryvanta.exe`, plus the parser sidecar |
| `wails3 task build:cli` | CLI build → `bin/qryvanta-cli.exe` |
| `wails3 task common:build:sidecar` | Parser sidecar only → `bin/qryvanta-tsqlparser.exe` |
| `wails3 task test` | `go vet`, Go tests, and frontend tests |
| `wails3 task lint` | golangci-lint (`.golangci.yml`) and the frontend's typecheck and ESLint, as CI runs them |
| `wails3 task build:cli VERSION=1.2.0` | Any build task takes `VERSION`, which is stamped into the binaries (release builds use the tag's version) |
| `wails3 task common:test:sidecar` | The sidecar's .NET unit tests |
| `wails3 task common:generate:bindings` | Regenerates TypeScript bindings after changing a bound Go service |
| `wails3 package` | The Windows installer (needs NSIS): builds the app and the CLI, then `bin/qryvanta-<version>-windows-x64-setup.exe`. See "Windows installer" |

## Testing the UI without touching your settings

Set `QRYVANTA_CONFIG` to a scratch file before starting the app. Settings and saved connections
then go there instead of `%AppData%\Qryvanta`. Saved passwords still go to Windows Credential
Manager, so prefer Windows-authentication profiles, or delete test connections from the app
(that removes their credentials too).

To drive the real app from a browser (for example with browser automation), build it in Wails
server mode. The frontend and the Go services are then served over HTTP on localhost:

```powershell
pnpm -C frontend build; go build -tags server -o bin/qryvanta-server.exe ./cmd/qryvanta
```

```powershell
$env:QRYVANTA_CONFIG = "$env:TEMP\qryvanta-test\config.json"; $env:WAILS_SERVER_PORT = '18080'; .\bin\qryvanta-server.exe
```

Then open `http://localhost:18080`. Server mode is a development aid only: it listens on
localhost without authentication and must not be shipped.

## App icon

The icon is generated, not drawn by hand. `tools/appicon` renders it from the same geometry as
the logo mark in the app header (`frontend/src/components/brand/Logo.tsx`), so the two always
match. It is a separate Go module, so its image library is not a dependency of Qryvanta.

```bash
cd tools/appicon && go run . -o ../../build/appicon.png -dmg ../../build/darwin -preview "$TMPDIR/icon"
```

```bash
wails3 task common:generate:icons
```

```bash
wails3 generate icons -input build/darwin/dmg-file-icon.png -macfilename build/darwin/dmg-file-icon.icns -windowsfilename "$TMPDIR/unused.ico"
```

- The first command writes `build/appicon.png`, the macOS disk-image background and volume icon,
  and 16–256 px previews for checking legibility at small sizes.
- The second regenerates `build/windows/icon.ico` and `build/darwin/icons.icns`.
- The third turns the disk-image volume icon PNG into `.icns`.
- On macOS, the second command also compiles `build/appicon.icon` (Icon Composer, which uses
  `Assets/qryvanta_glyph.svg`) into `build/darwin/Assets.car`. That file is not committed, because
  it can only be built on macOS. Without it, macOS uses `icons.icns`.

## Project layout

See [the architecture document](../architecture/overview.md#3-repository-layout).

## T-SQL parser sidecar

`sidecar/tsqlparser` is a .NET 10 program that parses T-SQL with Microsoft's ScriptDom
(architecture decision D2). The Go side talks to it over stdin and stdout; you rarely run it
by hand, but it is useful for checking what the parser sees:

```bash
wails3 task common:build:sidecar
```

```bash
printf '%s\n' '{"id":"1","op":"parse","sql":"SELECT 1\nGO\nSELECT FROM"}' | bin/qryvanta-tsqlparser.exe
```

The first line of output is a `hello` message (protocol and versions); then one response per
request. The protocol is documented in `sidecar/tsqlparser/Protocol.cs`.

- `dotnet publish -r <rid>` makes a self-contained, trimmed single file (about 13 MB), so users
  do not need .NET installed.
- Package versions are pinned in `packages.lock.json`; CI restores in locked mode. After
  changing a package reference, run `dotnet restore sidecar/Sidecar.slnx --force-evaluate`.
- **The .NET SDK is pinned in `global.json`**, and CI installs exactly that version. The
  trimming package (`Microsoft.NET.ILLink.Tasks`) comes with the SDK, and its version follows
  the SDK's, so a different SDK patch would no longer match the lock file. Use the SDK in
  `global.json`. With `rollForward: patch`, a newer patch is used locally only when that exact
  version isn't installed, and restore then rewrites the lock file.
  - Don't change it to `latestPatch`: `actions/setup-dotnet` would then install the newest
    10.0.4xx instead of the pinned version.
  To move to a newer SDK, change `global.json`, then run
  `dotnet restore sidecar/Sidecar.slnx --force-evaluate`, and commit both files together.
- Tests: `dotnet test sidecar/Sidecar.slnx` (or `wails3 task common:test:sidecar`).

The app and CLI look for the sidecar next to their own executable, so `bin/` builds work as
they are. When running from source (`go run`, `wails3 dev`, tests), point
`QRYVANTA_PARSER_PATH` at a built sidecar. Without one, the status bar shows "Parser
unavailable", and read-only mode (the default) refuses to run anything, because it checks every
statement with the parser first. Queries run without it only when read-only mode is off.

```bash
qryvanta-cli parse --file tests/sample_queries/02_one_to_many_fanout.correct.sql
```

`parse` prints each `GO` batch and every syntax error with its line and column. It exits with
code 1 when there are errors, so it can serve as a syntax check in scripts (`--json` gives the
full result). `--model` adds the QueryModel, which is the quickest way to see what the parser
understood:

```bash
qryvanta-cli parse --file tests/sample_queries/10_missing_join_predicate.buggy.sql --model
```

The Go client's tests use a fake sidecar (the test binary itself), so they need nothing
installed. The tests against the real sidecar use the `parser` build tag:

```powershell
$env:QRYVANTA_PARSER_PATH = "$PWD\bin\qryvanta-tsqlparser.exe"
```

```bash
go test -tags parser ./internal/parser/...
```

### Parser golden tests

`tests/parser` pins the parser's full output (batches, diagnostics and QueryModel) for every
case. CI runs it against the published sidecar.
- `cases/<name>.sql`: hand-written cases. Each starts with a one-line `-- ` comment saying what
  it checks. The expected output is `cases/<name>.json`.
- `../sample_queries/*.sql`: every sample query, with the expected output in `samples/`.

Run it against your build of the sidecar:

```powershell
$env:QRYVANTA_PARSER_PATH = "$PWD\bin\qryvanta-tsqlparser.exe"
```

```bash
go test -tags parser ./tests/parser/
```

A failure names the case and the JSON path of the first difference, for example
`$.batches[0].statements[0].query.left.left.from`.
- **Adding a case:** create `cases/<name>.sql`, run the suite with `-update`, then read the
  generated `.json` before committing it. The expected output is only as good as that review.
- **Changing the parser or the model on purpose:** run with `-update`, and review the `.json`
  diff in the PR. Only the cases you meant to change should change.

```bash
go test -tags parser ./tests/parser/ -update
```

### Query structure golden tests

`tests/querygraph` pins the query structure graph (`internal/querygraph`) of every sample query
and every parser case, in `expected/samples/` and `expected/cases/`. It builds the graphs from the
parser suite's expected `.json`, so it runs with plain `go test` and needs no sidecar. After a
parser golden update, or an intended change to the graph, rewrite the expected files and review
the diff:

```bash
go test ./tests/querygraph/ -update
```

## Fixture database (Docker)

`docker-compose.yml` runs SQL Server 2022 Developer edition on `127.0.0.1:14333` and loads
`QryvantaSample`, a small database whose data contains the problems Qryvanta diagnoses (see
[tests/sample_queries](../../tests/sample_queries/README.md)).

```bash
docker compose run --rm fixtures
```

That command starts SQL Server, waits until it is healthy, recreates `QryvantaSample` and the
`qryvanta_reader` login, and exits. SQL Server keeps running in the background. Run it again
at any time to reset the data. To stop the server and delete its data:

```bash
docker compose down -v
```

| Login | Password (default) | Rights |
|---|---|---|
| `sa` | `Qryvanta_Dev_2026!` | Administrator (used only by the loader) |
| `qryvanta_reader` | `Sample_R3adOnly!` | `db_datareader` and `SHOWPLAN` on `QryvantaSample`. Writes fail with error 229. |

These defaults are for a server that listens on localhost only. Override them with
`QRYVANTA_SA_PASSWORD`, `QRYVANTA_READER_PASSWORD` and `QRYVANTA_SQL_PORT`, for example in a
`.env` file next to `docker-compose.yml`, which git ignores. The SQL Server image is
linux/amd64; on Apple silicon it runs under emulation.

## Integration tests against SQL Server

Integration tests use the `integration` build tag and are skipped unless a server is configured.
Use the Docker fixture database above, or any SQL Server 2016+ (including a local SQL Server
Express: shared memory and named pipes are supported, so TCP does not need to be enabled).
`tests/integration` needs `QryvantaSample`. The connection tests in `internal/dialect/mssql`
work against any server.

| Variable | Meaning |
|---|---|
| `QRYVANTA_TEST_MSSQL_SERVER` | `host`, `host\instance` or IP. If unset, the tests are skipped. |
| `QRYVANTA_TEST_MSSQL_PORT` | Optional TCP port |
| `QRYVANTA_TEST_MSSQL_USER` / `QRYVANTA_TEST_MSSQL_PASSWORD` | SQL login. If no user is set, Windows authentication is used. |
| `QRYVANTA_TEST_MSSQL_TRUST` | `true` to accept a self-signed certificate (local development only) |

PowerShell example for the Docker fixture database (this is what CI runs, on Linux):

```powershell
$env:QRYVANTA_TEST_MSSQL_SERVER = 'localhost'; $env:QRYVANTA_TEST_MSSQL_PORT = '14333'; $env:QRYVANTA_TEST_MSSQL_USER = 'qryvanta_reader'; $env:QRYVANTA_TEST_MSSQL_PASSWORD = 'Sample_R3adOnly!'; $env:QRYVANTA_TEST_MSSQL_TRUST = 'true'
```

```bash
go test -tags integration ./internal/dialect/mssql/ ./tests/integration/ ./cmd/qryvanta-cli/
```

The CLI integration tests also need `QRYVANTA_PARSER_PATH` (see the parser section), because
read-only mode checks every script with the parser, and skip without it. CI publishes the sidecar
for them.

For a local Express instance with Windows authentication, set only
`QRYVANTA_TEST_MSSQL_SERVER = 'localhost\SQLEXPRESS'` and `QRYVANTA_TEST_MSSQL_TRUST = 'true'`.

The tests do not change data. There are two exceptions:
- an `UPDATE` sent as `qryvanta_reader`, which checks that the server rejects it
- the read-only session guard tests, which write as `sa` (`QRYVANTA_TEST_MSSQL_ADMIN_PASSWORD`).
  Their writes are rolled back, or restored by the test.

**Lost connections.** With `QRYVANTA_TEST_MSSQL_ADMIN_PASSWORD` set, the lost-connection tests
kill the reader's sessions as `sa` (part-way through a query, and while idle in the pool). With
`QRYVANTA_TEST_RESTART_SQLSERVER=1` (CI sets it), one test also kills the fixture SQL Server
container with `docker compose kill sqlserver` part-way through a query and starts it again; it
waits until `QryvantaSample` is back before the next test runs. Leave it unset when the server is
not the Docker fixture.

## Soak test

`tests/soak` (build tag `soak`) runs the core for a few hundred queries, cancellations, parses,
analyses and parser crashes against the fixture database. It checks that goroutines, sidecar
processes, pooled connections and memory stay bounded and that shutdown releases them, and prints
the numbers recorded in [performance.md](performance.md). It needs the same variables as the
integration tests plus `QRYVANTA_PARSER_PATH`:

```bash
go test -tags soak -count=1 -v ./tests/soak/
```

`QRYVANTA_SOAK_RUNS` sets the number of iterations (default 300, about 30 seconds).

## Trying connections from the CLI

```bash
qryvanta-cli connections add --name "Local Express" --server 'localhost\SQLEXPRESS' --auth windows --trust-server-certificate
```

```bash
qryvanta-cli connections test "Local Express"
```

For SQL authentication, pipe the password on stdin so it never appears in shell history:
`... --auth sql --user reader --password-stdin`.

The CLI always uses your real configuration and Windows Credential Manager. Pass
`--config <path>` (before the command) to keep test connections in another file;
`QRYVANTA_CONFIG` only affects the desktop app.

## Running queries from the CLI

`qryvanta-cli run` uses the desktop app's engine: the same limits, the same read-only session
guard, and the same write-access check.

```bash
qryvanta-cli run --conn "Local Express" --query "SELECT TOP (5) name FROM sys.objects"
```

```bash
qryvanta-cli run --conn fixtures --file tests/sample_queries/01_employees_without_department.correct.sql --format json
```

```bash
cat report.sql | qryvanta-cli run --conn fixtures --database QryvantaSample --format csv > report.csv
```

| Flag | Meaning |
|---|---|
| `--conn NAME\|ID` | Saved connection. It can be omitted when only one connection is saved. |
| `--database DB` | Database to run in. The default is the connection's database. |
| `--query SQL` / `--file PATH` / stdin | The batch. Files can be UTF-8 (with or without BOM), UTF-16 or Windows-1252. |
| `--format table\|json\|csv` | `table` (default) caps columns at 40 characters. `json` includes result sets, messages, timings, the guard and truncation. `csv` takes a single result set, and writes NULL as an empty field. |
| `--max-rows N`, `--timeout S` | Override the configured limits for this run. |
| `--allow-writes` | Turns read-only mode off for this run, and prints a warning. |

- Results go to stdout. Messages, errors (`Msg 207, Level 16, State 1, Line 3`), row counts and
  warnings go to stderr, so output can be piped safely.
- If the login can modify data, a warning saying so is printed to stderr.
- Scripts with `GO` run batch by batch on one session, as in SSMS (`GO n` repeats a batch). The
  parser sidecar is needed to split them; without it, a script with `GO` lines is refused. An
  error in one batch does not stop the next. Error lines are script lines, and with several
  batches the table output heads each batch's results with `-- Batch k`. In `json`, each
  result set and message has a `batch`, and `batches` lists every execution.
- In read-only mode, every script is checked with the parser before it runs (architecture D5).
  A refused script prints each statement that is not allowed, with its line, column and reason,
  sends nothing to the server, and exits with `4`. In `json`, `refusals` lists them. Without the
  parser sidecar, read-only mode runs nothing; `--allow-writes` runs without the check.
- Exit codes: `0` success, `1` query error or failed batch, `2` usage error, `3` timed out or
  cancelled, `4` refused by read-only mode. Ctrl+C cancels the query on the server.

## Execution plans

The desktop app captures SQL Server's showplan XML:

- **Show estimated plan** (Ctrl+L, or the header button) compiles the query without running it
  (`SET SHOWPLAN_XML ON`). Nothing executes, so no session guard is needed, but read-only mode
  still checks the script first.
- **Include actual plan** (Ctrl+M, a toggle) makes every Execute capture the actual plans too
  (`SET STATISTICS XML ON`). The query runs as usual, under read-only mode and the limits.
- **Where plans appear:** never in the result grid. They are listed in the **Execution plan**
  tab by batch and statement, with their size, and **Copy XML** copies one. Save it as a
  `.sqlplan` file to open it in SSMS.
- **Incomplete plans:** a run that times out, is cancelled or reaches the row limit keeps the
  plans received so far, marked incomplete. A single plan larger than 32 MB is not kept, and
  the tab says so.
- **Memory:** plans are kept in memory for the last 20 runs.

From the command line:

```bash
qryvanta-cli plan --conn fixtures --file query.sql --estimated > query.sqlplan
```

```bash
qryvanta-cli plan --conn fixtures --file script.sql --actual --out plans/
```

| Flag | Meaning |
|---|---|
| `--estimated` / `--actual` | Which plans (one of the two is required). `--actual` runs the query and prints only the plans, never its results. |
| `--format xml\|json` | `xml` (default) writes the showplan XML. `json` lists every plan with its batch, statement, size and XML, and whether the set is complete. |
| `--out DIR` | Writes each plan to `DIR/plan-<batch>-<run>-<statement>.sqlplan` and prints the file names. With several plans and `xml`, use it: SSMS opens one document per file. |
| `--conn`, `--database`, `--file`, `--query`, `--timeout` | As for `run`. |

Exit codes are those of `run`: `0`, `1` query error, `2` usage error, `3` timed out or
cancelled, `4` refused by read-only mode.

## Diagnosing queries from the CLI

`qryvanta-cli diagnose` runs the diagnostic engine's flow, the same as "Execute with debugging"
in the desktop app. It does not run the query itself, except with `--plan actual`:

1. Parse the query and check the read-only policy.
2. Run the static rules.
3. With `--conn`: run the metadata rules (keys, types, nullability).
4. With `--conn`: read an execution plan and run the plan rules.
5. Propose probes.
6. Run the approved probes.

```bash
qryvanta-cli diagnose --conn fixtures --file tests/sample_queries/01_employees_without_department.buggy.sql
```

```bash
qryvanta-cli diagnose --file query.sql --format json --fail-on medium
```

| Flag | Meaning |
|---|---|
| `--conn NAME\|ID` | Saved connection for the metadata rules and probes. Without it, only the static rules run. |
| `--database DB` | Database for the metadata. The default is the connection's database. |
| `--query SQL` / `--file PATH` / stdin | The query. |
| `--plan estimated\|actual\|none` | The plan the plan rules read. `estimated` (the default with `--conn`) compiles the query without running it. `actual` runs it under read-only mode and the limits, for measured rows, and discards its results. `none` skips plans (the default without `--conn`). The JSON document's `plan` says which plan was used. |
| `--format text\|json` | `text` (default) prints each step to stderr as it finishes, then the findings and the row counts that were measured to stdout. `json` prints one document: `steps`, `findings` (the engine's finding schema, with evidence and corrections), `dismissed`, `probes` with their SQL and results, `metadata`, `refusals`, and `rowCounts`. `rowCounts` lists each query statement's logical steps, each with `out` (`rows`, or `null` when unavailable, its `source` (probe, actual or estimated) and `detail`) and `changes` (rows dropped, fan-out factor or rows missed, with the findings they explain). |
| `--probes none\|ask\|all` | `ask` lists every probe with its SQL and asks `Run N probe(s)? [y/N]`. It is the default when stdin is a terminal, the SQL comes from `--file` or `--query`, and the format is `text`. `all` runs every probe within the budget (Settings: maximum probe queries per run). `none` runs none, and is the default otherwise. |
| `--fail-on SEVERITY` | The lowest severity that makes the exit code 1: `critical`, `high` (default), `medium`, `low` or `informational`. |
| `--timeout S` | Stop the diagnosis after S seconds (exit 3). |

- Exit codes:
  - `0`: no findings at or above `--fail-on`;
  - `1`: such findings;
  - `2`: usage error;
  - `3`: timed out or cancelled (Ctrl+C);
  - `4`: the diagnosis could not run (parser unavailable, connection failed).
- Probes run under the read-only session guard with the probe timeout, two at a time, as in the
  desktop app.

## History from the CLI

`run`, `plan` and `diagnose` record into the same history as the desktop app (architecture D7).
`--no-history` skips one command. Read it with:

```bash
qryvanta-cli history list --search Orders --from 2026-12-01
```

```bash
qryvanta-cli history show <id> --format json
```

```bash
qryvanta-cli history delete <id>
```

- **list:** shows the newest sessions first. It filters by `--search` (SQL text, title or note),
  `--conn` (name or ID), `--outcome`, `--kind run|debug`, `--from` and `--to` (days, included),
  and is capped by `--limit` (50).
- **show:** prints a session as it was recorded: its SQL; its runs (outcome, rows, policy, result
  sets, messages); and its diagnosis (findings with their evidence, probe results).
- **delete:** removes one session.
- **`diagnose --format json`:** has `session`, the ID it was recorded as.
- **Exit codes:**
  - `0`: success;
  - `1`: a session is not found, or the history is off or unavailable;
  - `2`: usage error.

## Reports from the CLI

`report` writes a recorded session as a report (see [docs/reports](../reports/README.md)):

```bash
qryvanta-cli report <id> --format md
```

```bash
qryvanta-cli report <id> --out session.html
```

`diagnose --report FILE` writes the report of the diagnosis it ran, also with `--no-history`:

```bash
qryvanta-cli diagnose --conn fixtures --file query.sql --report diagnosis.json
```

- **Formats:**
  - `json`: the versioned report schema;
  - `md`: for tickets and pull requests;
  - `html`: one self-contained, printable file.
- **Choosing the format:** `report` takes `--format`, else `--out`'s extension, else `json`.
  `diagnose --report` uses the file's extension (`.json`, `.md` or `.html`).
- **Output:** without `--out`, the report goes to stdout. Files are written atomically.
- **Exit codes** as for `history`.

## Comparing results from the CLI

`qryvanta-cli compare` runs two queries on one connection, under read-only mode and the limits
as usual, and compares their first result sets exactly (architecture D6a):

```bash
qryvanta-cli compare --conn fixtures --left tests/sample_queries/01_employees_without_department.buggy.sql --right tests/sample_queries/01_employees_without_department.correct.sql --key EmployeeID
```

| Flag | Meaning |
|---|---|
| `--key COL,...` | Match rows by these columns. The output lists added, removed and changed rows, with the changed columns. Duplicate keys are reported, not compared. |
| `--columns COL,...` | Compare only these columns. Without `--key` they are compared as multisets; with it, only they are checked for changes. |
| (neither) | Whole rows are compared as multisets: duplicates count ("3× left, 1× right"). |
| `--map LEFT=RIGHT,...` | Pair columns whose names differ. Others match by name, ignoring case. |
| `--case-insensitive` | Compare strings ignoring case. By default strings compare exactly; collations are not guessed. |
| `--format text\|json` | `text` lists up to 50 differences; `json` prints the full diff model. |

- Values compare by type: `1.0` equals `1.00`, dates compare as instants, and NULL equals NULL
  (the output notes it).
- A truncated result makes the comparison incomplete, never equal.
- Exit codes:
  - `0`: equal;
  - `1`: different or incomplete;
  - `2`: usage error;
  - `4`: a query failed, or the columns cannot be compared (missing, or incompatible types).

## Windows installer

`build/windows/nsis/project.nsi` makes the installer (#86). It installs `qryvanta.exe`, the parser
sidecar next to it, `qryvanta-cli.exe` and `LICENSE.txt`, and a Start menu entry. Two options are
off by default: a desktop shortcut, and *Add the CLI to PATH*. It installs the WebView2 runtime
when missing. Users can review the license, the components and the folder.

Install NSIS 3 (`winget install NSIS.NSIS`, or `choco install nsis`), then:

```powershell
wails3 package
```

```powershell
wails3 task windows:nsis VERSION=1.2.0-rc.1 INSTALL_SCOPE=machine
```

The first builds the app and the CLI, then the per-user installer. The second packages what is
already in `bin/` (CI and the release workflow use it after signing).

- **Install scope** is chosen when the installer is built:
  - `INSTALL_SCOPE=user` (the default) installs into `%LOCALAPPDATA%\Programs\Qryvanta` with no
    administrator rights, registered under HKCU;
  - `machine` installs into `C:\Program Files\Qryvanta` for all users, asks for administrator
    rights, and is registered under HKLM.

  Releases ship both (`…-setup.exe`, `…-setup-all-users.exe`).
- **Upgrades** install into the folder the previous version used (`InstallLocation` in the
  uninstall key) and replace only program files. User data lives elsewhere and is never touched:
  - `%AppData%\Qryvanta`: config, connections, history;
  - `%LocalAppData%\Qryvanta\logs`;
  - `%AppData%\qryvanta.exe`: the WebView2 profile;
  - Windows Credential Manager: saved passwords.

  Options not chosen again (desktop shortcut, PATH) are removed. The installer asks to close
  Qryvanta while it runs.
- **PATH** is changed by `build/windows/nsis/path.ps1`. It edits the registry value as it is
  (unexpanded `REG_EXPAND_SZ`), because NSIS strings cannot hold a long PATH and .NET's API would
  expand `%VARIABLES%` for good. The uninstaller removes the entry again.
- **Uninstall** deletes only the files the installer put there, then the folder if it is empty. It
  asks whether to delete the user's data too, and lists what that includes. If yes, it runs
  `qryvanta-cli data remove --yes`, which deletes the saved passwords (from the profile IDs), the
  config folder's own files, the logs and the WebView2 profile.
  - That covers the user running the uninstaller only; other users of an all-users install keep
    theirs.
  - Silent: `uninstall.exe /S` keeps the data; `uninstall.exe /S /REMOVEUSERDATA` deletes it.
- **Signing:** `QRYVANTA_SIGN=1` signs the uninstaller and the installer during `makensis` with
  `build/windows/sign.ps1`. It reads a `.pfx` from `QRYVANTA_SIGN_PFX` and its password from
  `QRYVANTA_SIGN_PASSWORD`. The release workflow signs when the `WINDOWS_SIGN_PFX_BASE64` and
  `WINDOWS_SIGN_PASSWORD` secrets are set (CONTRIBUTING.md, "Releasing").
- **CI** compiles both installers on every pull request (desktop job), so a broken script fails
  there and not at release time.

## Dependency audit

CI's *Dependency audit* job fails on known vulnerabilities in Go modules, the Go standard library
and npm packages (threat model T-DEP-1). To run it locally:

```bash
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
GOOS=windows govulncheck -format json ./... > govulncheck.json
go run ./tools/auditcheck -allowlist .github/audit-allowlist.txt -format govulncheck govulncheck.json
(cd frontend && pnpm audit --json > ../pnpm-audit.json)
go run ./tools/auditcheck -allowlist .github/audit-allowlist.txt -format pnpm pnpm-audit.json
```

- **Go:** a vulnerability fails only when Qryvanta's code calls it. One in the standard library is
  fixed by raising `toolchain` in `go.mod` to the patched release; Go downloads it automatically.
- **npm:** every advisory fails. Update the package, or add an override in
  `frontend/pnpm-workspace.yaml` when a dependency pins a vulnerable version.
- **Accepting a risk:** when there is no fix and the vulnerability does not affect Qryvanta, add
  `ID EXPIRES REASON` to `.github/audit-allowlist.txt`, with an expiry date at most 90 days
  ahead. CI fails again after it expires.

## Notes

- `frontend/dist/.gitkeep` is committed so that `go build` and `go test ./...` work on a fresh clone
  (Go's `//go:embed` needs at least one file). The Vite build recreates it.
- `frontend/bindings` is generated but committed, so the frontend type-checks without the Wails CLI.
  Regenerate it whenever a bound service in `internal/desktop` changes.
- User data locations on Windows:
  - Config: `%AppData%\Qryvanta\config.json`
  - Connection profiles: `%AppData%\Qryvanta\connections.json` (no passwords)
  - Window size and maximised state: `%AppData%\Qryvanta\window.json`
  - Passwords: Windows Credential Manager, generic credentials named `Qryvanta:connection:<id>`
  - Logs: `%LocalAppData%\Qryvanta\logs\qryvanta.log` (rotated at 5 MiB, 3 backups)
