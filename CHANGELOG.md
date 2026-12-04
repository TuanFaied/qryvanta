# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.0.0] - 2026-12-03

The first release: a desktop app and CLI for Microsoft SQL Server that explain why a query
returned the rows it did, with evidence for every finding. See the [user guide](docs/features/README.md).

### Added

- A user guide in [docs/features](docs/features/README.md) (#87):
  - connecting and choosing a read-only login;
  - read-only mode and exactly what it guarantees;
  - writing and running queries;
  - Execute with debugging, probes and their approval;
  - plans and the query structure;
  - comparing results, history and reports;
  - every setting, the CLI reference, and the rule reference.

  Also new: a README with screenshots and a quick start on the sample database, and
  [Adding a diagnostic rule](docs/development/adding-a-rule.md) for contributors.

- Windows installer (#86): `qryvanta-<version>-windows-x64-setup.exe` installs for the current
  user without administrator rights, and `…-setup-all-users.exe` installs for everyone.
  - **Installs:** the app, the T-SQL parser sidecar and `qryvanta-cli`, a Start menu entry, an
    optional desktop shortcut, optionally the CLI on `PATH`, and the WebView2 runtime when it is
    missing.
  - **Upgrades:** they keep settings, connections, saved passwords and history.
  - **Uninstalling:** your data is deleted only when you tick *Delete my Qryvanta data too*, and
    the dialog lists what that includes.
  - **Releases:** they add a portable zip, and are code-signed when a certificate is configured;
    otherwise the release notes explain the SmartScreen warning.
- `qryvanta-cli data paths` shows where Qryvanta keeps your data, and `qryvanta-cli data remove
  --yes` deletes it, including the saved passwords in Windows Credential Manager.

- Release workflow (`.github/workflows/release.yml`): a `v*` tag runs the full CI, stamps the
  tag's version into the Go binaries, the parser sidecar and the Windows resources, builds the
  desktop app and the CLI for Windows and Linux, writes `SHA256SUMS.txt` and build provenance, and
  creates a draft release with the CHANGELOG section as its notes. CONTRIBUTING.md describes the
  release steps.
- Lint in CI: golangci-lint (`.golangci.yml`) and ESLint (`frontend/eslint.config.js`), with
  `wails3 task lint` to run both locally.
- `qryvanta-cli --version`, and an About section in Settings with the version, commit and build.

- Soak test (`go test -tags soak ./tests/soak/`, run in CI): hundreds of queries, cancellations,
  parses, analyses and parser crashes, checking that goroutines, processes, pooled connections and
  memory stay bounded and that shutdown releases them. Measured startup time and memory are in
  [docs/development/performance.md](docs/development/performance.md), with the failure behaviour.
- An error in one panel no longer blanks the window: each panel and large dialog shows "… stopped
  working" with *Reload panel*, and the rest keeps working.

- Threat model: [docs/security/threat-model.md](docs/security/threat-model.md) (architecture D10)
  lists the assets, trust boundaries and each threat with its mitigation and tests, or why the
  risk is accepted, and separates hard guarantees from best effort.
- Dependency audit in CI: `govulncheck` and `pnpm audit` fail the build on known
  vulnerabilities, except those accepted in `.github/audit-allowlist.txt` with a reason and an
  expiry date (`tools/auditcheck`).

- Session reports in JSON, Markdown and HTML (architecture D7, [docs/reports](docs/reports/README.md)):
  - **JSON:** the public contract, report schema 1.0, published as
    `docs/reports/session-report.schema.json`. Additive changes will bump the minor version;
    breaking changes the major version, listed here.
  - **Markdown:** for tickets and pull requests, findings first with their evidence.
  - **HTML:** one self-contained, printable file with no scripts and no external requests.
  - **Contents:** the query; the server, database and the login's write access; the policy and
    limits; findings with evidence; probes with their SQL and full results; plan summaries with
    estimated and actual values labelled; the row-count overlay; and comparisons. Result rows only
    when result samples were stored, and the report says so. Never credentials.
  - **Desktop:** Export report… in a History session.
  - **CLI:** `qryvanta-cli report <id> [--format json|md|html] [--out FILE]`, and
    `qryvanta-cli diagnose --report FILE`.
  - Sessions now also record the server and the login's write access, and the result
    comparisons made from their runs.

- Debugging sessions and query history (architecture D7):
  - **Runs:** every run is recorded, from the desktop app and from the CLI's `run` and `plan`. A
    run keeps its SQL, connection, database, policy and limits, outcome, timings, row counts,
    result-set shapes, messages and plans.
  - **Debugging sessions:** every Execute with debugging (and `diagnose`) is recorded as one, with
    its run, its findings and evidence, the probes' results, its plans and the query structure
    with its row counts. Approved probes update it.
  - **The History panel** (next to the explorer):
    - search by SQL text, connection, outcome and date;
    - open a session read-only, exactly as recorded, with nothing recomputed;
    - give it a title and a note;
    - rerun its SQL in a new tab;
    - delete single entries.
    - When history is off or unavailable, queries still run and the panel says why it is empty.
  - **CLI:** `qryvanta-cli history list|show <id>|delete <id>` (`--format text|json`), sharing the
    desktop app's history. `--no-history` skips one `run`, `plan` or `diagnose`.

- A local history database (architecture D7): `history.db` next to `config.json`. It uses SQLite
  through `modernc.org/sqlite`, so the build still needs no cgo.
  - **Schema:** versioned migrations embedded in the binary, each applied in a transaction at
    startup. A database from a newer version is refused, never downgraded. WAL mode.
  - **Never fatal:** a damaged, locked or newer file never stops the app. The status bar shows
    "History off", and Settings > History can move the file aside (it is kept) and start anew.
  - **Retention:** keep N days (30) and at most M sessions (500), pruned at startup and daily.
    Clear history deletes everything and compacts the file.
  - **Privacy:**
    - no result rows unless result samples are on (off by default, capped at 50 rows);
    - a new Store SQL text setting keeps no SQL text at all when off;
    - passwords and connection strings are never stored.
  - **CI:** builds with `CGO_ENABLED=0` for Windows and Linux.

- The result comparison viewer (architecture D9):
  - **Compare with…** on a result compares it with another tab's latest result. The dialog can
    run that tab first, or run both, in read-only mode.
  - **Matching:** by key, by selected columns, or by full rows.
  - **Key suggestion:** a key of a table both queries read, suggested from metadata and confirmed
    by the user.
  - **Columns:** those with different names can be mapped.
  - **The Comparison tab:** both results side by side, scrolling together.
    - Rows are coloured added, removed, changed or duplicate key, and changed cells are
      highlighted.
    - Multiset rows show their counts ("3× left, 1× right").
    - A summary, a differences-only filter, and Copy differences (TSV).
    - A truncated result shows that the comparison is incomplete.
  - **Backend:** `compare.Options.Align` pairs every row of both sides for the viewer.

- Result comparison (architecture D6a):
  - **`internal/compare`** compares two result sets exactly and deterministically, in O(rows)
    memory.
  - **Modes:**
    - by key: added, removed and changed rows with the changed columns; duplicate keys are
      reported, never resolved;
    - selected columns;
    - full-row multisets, where duplicates count.
  - **Values compare by SQL type:** `1.0` = `1.00`, dates as instants, strings exactly or
    case-insensitively by choice, binary by bytes, and NULL equal to NULL (said so).
  - **Columns** match by name or by mapping. Incompatible types are an error naming the columns.
  - **Truncated results** make the comparison incomplete, never equal.
  - **`qryvanta-cli compare --conn X --left a.sql --right b.sql [--key ...] [--columns ...]`:**
    exit 0 when equal, 1 when different.
  - **Tests:** each sample scenario's buggy against corrected result gives its documented
    difference.

- Row counts on the query structure (architecture D9):
  - **What each step shows:** the rows it produced and where the count comes from. Sources, in
    order of trust:
    - probe results;
    - actual plan rows, where an operator maps to the step unambiguously;
    - estimates from the estimated plan, always marked as such.
  - **Unavailable:** steps nothing measured read "rows unavailable", never 0.
  - **Edges** carry the rows flowing along them.
  - **Joins** show the rows they drop ("−3 dbo.Employees rows") or their fan-out ("×1.50 (up to
    3 per value)"), linked to the findings they explain.
  - **Live:** counts update as each approved probe finishes.
  - **CLI:** `qryvanta-cli diagnose --format json` includes `rowCounts` per step, with its source.
    The text output lists the steps that were measured.

- The query structure view (architecture D9):
  - **Where:** the analysis panel's "Query structure" section draws each query of the analyzed
    SQL as a graph of its logical steps: sources, joins, WHERE, grouping, HAVING, windows, the
    select list, DISTINCT, ORDER BY, TOP and the output.
  - **Logical order:** steps follow clause order (how SQL defines the result), not the order the
    server runs operators in. The view says so.
  - **Subgraphs:** CTEs, derived tables and subqueries can be collapsed. Correlated subqueries are
    marked.
  - **Unsupported constructs** appear as opaque steps with their text, never dropped.
  - **Editor sync:** selecting a step selects its clause in the editor, and moving the cursor
    selects the step.
  - **Findings** are badged on the steps they refer to.
  - **Backend:** `internal/querygraph` builds the graph from the QueryModel.
    `tests/querygraph` pins its JSON for every sample query and parser case.

- Plan-based findings (architecture D6):
  - **New rules:**
    - `QRY-PLAN-001`: estimated and actual rows far apart (10× and at least 100 rows), reported
      where the gap starts. Actual plans only.
    - `QRY-PLAN-002`: implicit conversions (`CONVERT_IMPLICIT`) in a plan warning or a seek or
      join predicate.
    - `QRY-PLAN-003`: spills to tempdb. Actual plans only.
    - `QRY-PLAN-004`: a join without a join predicate.
  - **Confirmations:** plans confirm `QRY-JOIN-001` (No Join Predicate) and `QRY-JOIN-004` (an
    implicit conversion at the join). Actual plans also confirm `QRY-JOIN-003`, when the join
    returned more rows than its outer input.
  - **Evidence:** each piece names the operator's node ID and says whether its value was estimated
    or measured. An estimated plan never gives a finding that needs measured rows.
  - **Execute with debugging** has a new "Execution plan" step. It reads an estimated plan, or the
    run's actual plan when *Include actual plan* is on.
  - **`qryvanta-cli diagnose --plan estimated|actual|none`:** estimated is the default with
    `--conn`.
  - **Scenario 10** (missing join predicate) is now *Confirmed* by its plan. Corrected queries
    never get plan evidence.

- The execution plan view:
  - The Execution plan tab draws each plan as a graph: right to left (or left to right), arrows
    as thick as their rows, cost shares, and warning and estimate-gap badges.
  - An operator's estimated and actual values appear side by side; missing values read
    "unavailable", never 0.
  - Predicates, output columns and warnings are listed, and a predicate that maps to one
    condition selects it in the editor.
  - A statement picker groups statements by batch. Actions: Copy XML, Save .sqlplan, zoom, fit,
    minimap.

- A showplan XML parser (`internal/plan`):
  - **What it produces:** statements and a tree of operators, with:
    - estimated rows, executions, costs and row size;
    - actual rows, executions and times summed over threads (actual plans only);
    - the objects and indexes each operator touches;
    - its predicates (seek, residual, join, hash keys) with their columns;
    - output columns and warnings: implicit conversions, no join predicate, spills, memory
      grants, missing indexes.
  - **Absent values are absent (`null`), never zero.**
  - **Versions:** SQL Server 2016 to 2022 and Azure SQL schema versions are supported; others are
    reported as unsupported.
  - **Bounded:** parsing is streaming and limited in size and depth.
  - **Linking:** plan statements are linked to their statements in the script by text or
    position.

- Execution plans (architecture D6):
  - **Show estimated plan** (Ctrl+L) compiles the query without running it (`SHOWPLAN_XML`).
  - **Include actual plan** (Ctrl+M) makes Execute capture each statement's actual plan
    (`STATISTICS XML`), under read-only mode and the limits.
  - Plans never reach the result grid. The Execution plan tab lists them by batch and
    statement, and copies their XML for SSMS.
  - The session's plan setting is always turned off afterwards; the connection is discarded if
    that fails.
  - Runs that stop early keep the plans so far, marked incomplete.
  - Plans over 32 MB are reported as too large.
- `qryvanta-cli plan --estimated|--actual [--format xml|json] [--out DIR]` writes the plans as
  showplan XML, JSON or `.sqlplan` files. With `--actual`, the query's results are never printed.

- Execute with debugging (Ctrl+Shift+Enter, or the header button):
  - The query runs as with Execute.
  - The analysis panel fills step by step: parse and policy, static rules, metadata rules,
    proposed probes, then the approved probes. Each step shows running, done, skipped (and
    why), failed, or waiting for approval.
  - Stop cancels the query and the diagnosis. The findings of the finished steps stay.
- `qryvanta-cli diagnose [--conn X] [--file query.sql]` runs the same flow without running the
  query:
  - `--format text|json`;
  - `--probes none|ask|all` (`ask` shows each probe's SQL first; `all` respects the budget);
  - `--fail-on` severity;
  - exit codes 0 clean, 1 findings, 2 usage, 3 timed out or cancelled, 4 could not run.
  - Without `--conn`, only the static rules run.
- The scenario suite: `tests/sample_queries/manifest.json` lists the finding each scenario must
  produce (rule ID and classification). The integration tests check that every buggy query
  produces it, with probes, and its corrected query does not. Scenarios 03 (duplicates by
  spelling) and 09 (aggregation grain) are not detected yet, and say why.

- Probes: read-only queries that measure what a finding claims (architecture D4).
  - **Proposed:** the analysis proposes them for a connected tab, from four fixed templates:
    - rows per join value (fan-out);
    - rows a join drops;
    - NULLs in a NOT IN subquery's column;
    - rows a BETWEEN end misses.
  - **Safe SQL:** identifiers are quoted from the catalog and values are parameters, and every
    probe passes the read-only allowlist.
  - **Approval:** the analysis panel lists each probe with its SQL, and nothing runs until you
    approve ("Run N probes").
  - **Running:** probes run under the read-only guard with the probe timeout, two at a time, and
    can be cancelled. Probes over the budget (Settings) are listed but not run.
  - **Results:** a measured problem (for example "3 of 12 rows have no match") confirms the
    finding. A measurement that shows none dismisses it and says why.
- Query parameters in the executor: generated queries pass values as `@name` parameters.

- Metadata for the analysis. With a connected tab, Analyze reads the catalog entries of the
  tables the query uses: column types, nullability, keys and foreign keys. They are cached per
  connection, and Refresh clears them. Tables that cannot be read are listed, and never fail the
  analysis.
- Metadata rules:
  - `QRY-JOIN-003`: a join on non-key columns, or one table joined one-to-many to two tables,
    which can multiply rows.
  - `QRY-JOIN-004`: join columns of different types (string and number, varchar and nvarchar,
    date and datetime).
  - `QRY-JOIN-005`: an INNER JOIN on a nullable column, which drops the rows where it is NULL.
  - `QRY-JOIN-006`: a join that uses a foreign key's column on one side and another column on the
    other. It suggests the foreign key column.
- Metadata confirms or dismisses static findings:
  - `BETWEEN` on a datetime column is confirmed, and on a `date` column dismissed.
  - `NOT IN` against a NOT NULL column is dismissed.
  - `COUNT(col)` on a NOT NULL column is dismissed.

- Static diagnostic rules for predicates, date filters and counting:
  - `QRY-PRED-001`: contradictory conditions on one column (`x = 1 AND x = 2`, `x > 5 AND x < 3`,
    `x IS NULL AND x = 1`). These are confirmed: the AND is never true. Only comparisons with
    numbers and IS [NOT] NULL are analyzed; anything else is skipped.
  - `QRY-PRED-002`: a condition another one already implies (`x > 5 AND x > 3`), or the same
    condition twice.
  - `QRY-DATE-001`: a date function or conversion on a column in a filter (`YEAR(d) = 2024`),
    which cannot use an index. It suggests the equivalent range where there is one.
  - `QRY-DATE-002`: `BETWEEN … AND '2026-01-31'`, which misses the last day's times on a
    datetime column. It suggests a half-open range.
  - `QRY-COUNT-001`: `COUNT(column)` skips NULLs, unless the query already guarantees a value.
  - `QRY-COUNT-002`: `COUNT(t.column)` without DISTINCT when other aggregates use another table of
    the join. It suggests `COUNT(DISTINCT …)`.

- Static diagnostic rules for wrong-result bugs. They find issues in CTEs, subqueries and every
  branch of a set operation, and never in comments or strings:
  - `QRY-NULL-002`: `NOT IN` with a subquery that can return NULL (no rows at all). It suggests
    `NOT EXISTS` when the rewrite is safe. A NULL literal in a `NOT IN` list is confirmed.
  - `QRY-LOGIC-001`: AND and OR mixed without parentheses. The explanation shows how SQL Server
    groups the condition.
  - `QRY-JOIN-001`: a comma join without a linking WHERE condition, or an ON that does not refer
    to both sides (a cartesian product).
  - `QRY-JOIN-002`: a WHERE condition on the optional side of a LEFT or RIGHT JOIN that rejects
    NULLs and turns it into an inner join. It suggests moving the condition into ON.

- The analysis panel lists diagnostic findings. Analyze runs on the selection or the whole tab,
  with no connection, and executes nothing:
  - Findings are grouped by severity and show their classification (confirmed, potential,
    optimization), rule ID, position, explanation and evidence.
  - A suggested correction is shown as a diff and never applied.
  - Clicking a finding selects it in the editor.
  - An unavailable parser, "no findings", syntax errors that were skipped, and rules that failed
    are each shown as such.
- The diagnostic engine (`internal/diagnostics`, `internal/analyzer`):
  - Findings are validated in code: a confirmed finding needs evidence, and every position must
    be inside the analyzed SQL.
  - Rules have stable IDs, documented in `docs/features/rules.md`.
  - A failing or crashing rule is reported and does not stop the others.
- First rule: `QRY-NULL-001` reports `x = NULL` and `x <> NULL`, which are never true, and
  suggests `IS NULL` / `IS NOT NULL`.
- Read-only mode checks every script before it runs (execution policy layer 1):
  - Queries are allowed, and so are writes to temporary tables (`#name`) and table variables.
    Writes to tables (also through `OUTPUT INTO`, CTEs and aliases), DDL, `EXEC` and dynamic SQL,
    transaction statements, `USE`, cursors, `OPENROWSET`/`OPENQUERY`, and SET options that change
    transactions are refused, and nothing is sent to the server.
  - Each refused statement is listed in the Messages tab with its line and reason, and clicking
    it selects it in the editor. "Turn off read-only mode…" opens Settings.
  - `qryvanta-cli run` prints the refusals and exits with code 4; the JSON output has
    `refusals`.
  - A script with syntax errors is refused, and so is every script while the parser is
    unavailable.
- The parser's QueryModel describes what each statement can affect (`effects`: objects written,
  procedures or dynamic SQL executed, remote rowsets read), collected from the full syntax tree,
  and names the options of SET statements (`options`) and the kind of WAITFOR.
- Autocomplete understands the query being written, from the parser's query model:
  - Columns of CTEs (also before FROM uses them: `WITH t AS (...) SELECT t.`), derived tables,
    VALUES lists and table-valued functions, with `SELECT *` expanded.
  - Aliases resolve through nested and correlated subqueries and set operations; the
    innermost query's names come first and shadow outer ones.
  - The statement's CTEs are offered where a table goes.
  - Half-typed text is parsed with a placeholder at the cursor. When it still does not parse,
    or the parser is unavailable, the previous heuristic is used. One 400 ms budget covers
    the whole request.
- T-SQL parser sidecar (`sidecar/tsqlparser`, .NET 10 with Microsoft ScriptDom):
  - It reads requests as newline-delimited JSON on stdin and writes responses to stdout.
  - It splits scripts into batches on `GO` (including `GO n`, and ignoring `GO` inside strings
    and comments), and reports syntax errors with their script line and column.
  - It is published as a self-contained single file (about 13 MB) next to `qryvanta.exe` by
    `wails3 build`, so users don't need .NET installed.
- Go client for the parser (`internal/parser`):
  - One long-lived sidecar process, started on first use, with one request at a time.
  - A timeout or crash restarts it. A cancelled request does not, so typing never restarts the
    parser.
  - After repeated start failures it reports "unavailable" for 30 s instead of retrying on
    every request.
  - Results carry byte offsets as well as editor (UTF-16) offsets.
- QueryModel: the parser can describe each statement as a structured, versioned model.
  - It covers statement kinds (including what is nested inside IF/WHILE/TRY), CTEs, queries
    and set operations, and FROM trees with every join type. Comma joins are explicit joins
    without a predicate.
  - WHERE/HAVING become expression trees that keep AND/OR precedence and record explicit
    parentheses. Aggregates and window functions are flagged.
  - Every part carries its source position.
  - `qryvanta-cli parse --model` prints it.
- `GO` batches in the desktop app and `qryvanta-cli run`:
  - Scripts are split with the parser and run batch by batch on one session, so temp tables,
    `SET` options and `USE` carry over. `GO n` repeats a batch.
  - An error does not stop later batches, as in SSMS. A timeout or cancellation stops the script.
  - Error lines are mapped to the script and the editor. With several batches, messages are
    grouped by batch and result headings name it.
  - In read-only mode one protective transaction spans the script. If a batch's COMMIT ends it,
    a new one starts before the next batch.
  - Without the parser, a script with `GO` lines is refused instead of failing on the server.
- Syntax errors in the editor: the active tab is parsed 300 ms after typing stops, errors show as
  squiggles with hover text and a problems count in the status bar, and running SQL with errors
  asks first.
- Parser golden tests (`tests/parser`):
  - 59 hand-written cases plus all 20 sample queries, each with its expected batches,
    diagnostics and query model.
  - CI runs them against the published sidecar. A failure names the JSON path of the first
    difference, and `-update` regenerates the expected files for review.
- The status bar warns "Parser unavailable", with the reason, when the parser cannot run.
  Queries still run without it.
- `qryvanta-cli parse` prints a script's `GO` batches and syntax errors (with `--json` and
  `--compat`), and exits 1 when there are errors.
- Connection profiles (`internal/connection`): validation, `connections.json` store, passwords in
  Windows Credential Manager, and a manager that keeps profiles and credentials consistent.
- `qryvanta-cli connections list [--json]`.
- SQL Server driver (`internal/dialect/mssql`, go-mssqldb): SQL Server and Windows authentication,
  strict/mandatory/optional encryption with certificate validation, and TCP, named pipes and
  shared memory, so local SQL Server Express works out of the box.
- Connection pool (`connection.Pool`): connection test, connect/disconnect, per-profile limits,
  timeouts, cancellation, and sanitized errors that keep the SQL Server error number.
- `qryvanta-cli connections add|test|remove`, with passwords read only through `--password-stdin`.
- Integration tests (`-tags integration`) configured through `QRYVANTA_TEST_MSSQL_*` variables.
- `docker-compose.yml` with SQL Server 2022 Developer edition and a one-shot loader for the
  `QryvantaSample` fixture database, plus a read-only `qryvanta_reader` login.
- Ten sample queries (`tests/sample_queries`), each buggy and corrected, with the expected
  results in `manifest.json`, checked by `tests/integration` and a Linux CI job.
- Connection management in the desktop app:
  - A connection dialog to create, edit and test connections, with cancellable tests and
    specific guidance for login, certificate, timeout and network failures.
  - Delete with confirmation.
  - An explorer list with search, a context menu and keyboard actions (Enter, F2, Del).
  - A header connection selector, and connection details in the status bar.
  - Passwords are write-only from the UI: the frontend can set, replace or remove one but never
    receives it.
- `QRYVANTA_CONFIG` points the desktop app at another config (and connections) file for
  development and manual testing.
- Schema explorer:
  - A lazily loaded tree of databases (system databases in their own folder), tables, views,
    stored procedures, functions and columns.
  - Columns show their T-SQL type, nullability, identity, primary key and foreign-key target.
  - Search across loaded objects and keyboard expansion.
  - Context menus to copy a name or a `SELECT TOP (100)` statement, refresh a node, or make a
    database the current one.
  - Errors are shown on the node that failed, with a retry.
- Current-database selection: a header selector lists the databases the login can open. It
  defaults to the login's database, and the status bar shows it.
- `internal/schema` (database, object and column model, `Reader` interface) with a SQL Server
  implementation that reads other databases through safely quoted three-part names.
- The fixture database gains a view, a procedure and a function, and `qryvanta_reader` gets
  `VIEW DEFINITION`, so every object kind appears in the explorer.
- `qryvanta-cli run` runs a batch from `--query`, `--file` or stdin with the desktop app's
  engine, limits and read-only session guard.
  - Output formats: a readable table, JSON (result sets, messages, timings, guard, truncation)
    or CSV.
  - `--max-rows` and `--timeout` override the limits for one run.
  - `--allow-writes` turns read-only mode off for one run, with a warning.
  - Messages go to stderr, along with a warning when the login can modify data.
  - Exit codes: 0, 1 query error, 2 usage, 3 timeout or cancel. Ctrl+C cancels on the server.
- Schema-aware autocomplete in the editor:
  - After FROM or JOIN it suggests the current database's tables, views and functions.
  - After `alias.` it suggests that table's columns, with their type and PK/FK.
  - Elsewhere it suggests columns of the tables in the statement, keywords and functions.
  - Names that need it are inserted in brackets.
  - Metadata comes from the explorer's cache and is loaded on demand. Completion never waits
    more than 400 ms on the server.
- Running queries from the editor:
  - Execute (Ctrl+Enter or the header button) runs the selection, or the whole tab, on the
    tab's connection and database. Stop (Esc or the header button) cancels it on the server.
  - Results stream in while the query runs, into a virtualized grid per result set.
    - Column types show on hover, and NULL is shown distinctly.
    - Columns can be resized.
    - Cells, rows, ranges or everything can be copied as TSV, with or without headers.
    - A banner explains when a row or size limit stopped reading.
  - The Messages tab lists messages and errors in order (`Msg 207, Level 16, State 1, Line 3`).
    Clicking an error moves the editor to its line, even when only a selection was run.
  - Row counts, timeouts, cancellation, the read-only rollback, and a batch's own COMMIT
    ending protection are reported.
  - Status shows a running indicator, elapsed time and row counts, and running tabs are marked.
  - With read-only mode off, the first run on a connection whose login may modify data asks for
    confirmation.
  - Result rows are kept in memory only, and never logged or stored.
- SQL editor (Monaco, bundled locally and loaded with the first tab):
  - Tabs that can be created, renamed (double-click or F2) and closed (Ctrl+W, middle click).
    They show unsaved changes, and each tab remembers its connection and database.
  - T-SQL highlighting, find and replace, folding, bracket matching and multiple cursors. The
    editor follows the app theme and font size.
  - Format Document (Shift+Alt+F, or the toolbar) with sql-formatter's T-SQL dialect. It formats
    the selection or the whole document. New settings choose keyword case, indent size and tabs.
  - Open and save `.sql` files (Ctrl+O, Ctrl+S, Ctrl+Shift+S) through native dialogs. Files keep
    their encoding (UTF-8, UTF-8 with BOM, UTF-16, Windows-1252), and new files are UTF-8 with BOM.
  - Closing a tab or the window with unsaved changes asks first.
- Read-only session guard:
  - In read-only mode, every batch runs inside a transaction that is always rolled back (also
    after errors, timeouts and cancellation), with a configurable lock wait limit (default 5 s).
  - A `COMMIT` or `ROLLBACK` inside the batch that ends the protection is detected and reported.
  - Turning read-only mode off in Settings asks for confirmation, and the policy always comes
    from the settings.
- Query executor (`internal/executor`, `mssql.Executor`, `app.Core.Execute`), not yet wired
  into the UI or CLI:
  - Streams result sets and messages in server order.
  - Enforces the timeout, row and size limits, with server-side cancellation.
  - Runs in the chosen database without leaking that context to other pooled sessions.
  - Converts values without losing precision.
- Content-Security-Policy for the desktop webview:
  - The policy blocks inline and external scripts, eval, and connections other than the app's
    own backend.
  - It is sent as a header with `X-Content-Type-Options` and `Referrer-Policy`, and written into
    the production `index.html`.
  - Development builds use a relaxed policy for Vite hot reload.
- Login write-access check:
  - Qryvanta reports whether the current login could modify data in the current database:
    *read-only login*, *may modify via procedures*, *login can modify data*, or *unknown*.
  - Reasons are listed most significant first, for example sysadmin, `db_owner`, or an
    INSERT grant on a table.
  - Shown in the status bar (rechecked when the database changes), in the connection
    dialog's test result, and in `qryvanta-cli connections test`.
- Architecture document, roadmap, and Phase 1 plan.
- Wails v3 desktop application and `qryvanta-cli`, sharing one Go core.
- Configuration with validation and atomic saves. An invalid file is moved aside at desktop startup.
- Structured JSON logging with secret redaction and size-based rotation.
- Application shell: header, explorer, workspace, output panel, analysis panel, and status bar.
  Panels are resizable and collapsible, with dark and light themes.
- Settings dialog backed by the real configuration, with per-field validation errors.
- Architecture test that keeps the core free of Wails.
- GitHub issue forms (bug, feature, SQL logic case, task), PR template, CODEOWNERS, Dependabot,
  Code of Conduct, and a CI workflow (Go, frontend, and the Wails desktop build on Windows).

### Changed

- Placeholders for features that do not exist were removed before 1.0 (#87): the Diagnostics and
  Statistics output tabs, and the JOIN analysis, Filter analysis and Execution sections of the
  analysis panel. They are listed under "Later" on the roadmap. The welcome page and Settings no
  longer mention unfinished work, and Settings lists consumed identity and sequence values among
  what read-only mode cannot undo.

- Lint findings fixed across the code (#85), without behaviour changes: doc comments, simpler
  conditions, `qryvanta-cli plan --out` writes plan files atomically, and two tests that could not
  fail now can (a regular expression with a stray control character, and a "negative zero" that
  was positive).

- Error handling and resource usage (#84):
  - **Lost connections:** a query whose connection is lost (server restart, killed session,
    network reset) fails with "The connection to the server was lost. Run the query again to
    reconnect.", and the next run reconnects. Pooled connections the server ended while idle are
    replaced before a run, so the first run after an outage no longer fails with "Read: EOF";
    metadata reads retry the same way.
  - **A server that stops answering:** when the cleanup after a run gets no answer, the
    connection is discarded and the run says so. The Messages tab no longer says a read-only
    transaction was rolled back when the session ended first.
  - **Parser sidecar:** a sidecar that crashed or was killed between requests is replaced
    without failing the next request (read-only mode used to refuse that query).
  - **History:** a history file locked by another process at startup is tried again every 30
    seconds, so history comes back without a restart. Locked and damaged files have clearer
    messages in the History panel.
  - **Shutdown:** closing the app cancels running queries, probes and metadata reads, waits at
    most 5 seconds for them, then closes history, connections (bounded too), the parser and the
    log. It no longer waits for a running query to finish.
  - **Wording:** run errors are sentences ("Could not start the read-only session guard: …"),
    a connect timeout says "The server did not answer within the connect timeout.", and metadata
    failures say what failed.

- Security review (#83):
  - **Read-only mode refuses an outdated parser sidecar.** The query model is now version 2. A
    sidecar built before statement effects (#44) reported version 1 without the effects
    read-only mode checks, so it let writes through to the session guard. Such a sidecar is now
    refused (read-only mode runs nothing and says why), and so is any `INSERT`, `UPDATE`,
    `DELETE`, `MERGE` or `TRUNCATE` whose target the parser does not report.
  - **A saved password is sent only where it was saved for.** Changing the server, port, login
    or encryption of a saved connection (or turning on *Trust server certificate*) now asks for
    the password again, in Save and in Test, instead of sending the stored one to the new
    settings.
  - **Server messages are bounded:** a run keeps at most 5,000 messages, each at most 8,000
    characters. Past that, a notice says the rest are not shown; the run continues and errors
    are still counted (`Summary.messagesDropped`).
  - **Opened `.sql` files:** only regular files are read, and the read stops at 16 MB even if
    the file grows while it is read.
  - **Go toolchain 1.26.11** (`toolchain` in `go.mod`): Go 1.26.0 has known vulnerabilities in
    the standard library, including `encoding/xml`, `html/template` and `crypto/tls`.
  - **`dompurify` 3.5.1** (a `monaco-editor` dependency) instead of 3.4.15. Older versions
    have advisories, among them a high-severity `SAFE_FOR_TEMPLATES` bypass
    (GHSA-hrxw-jjj6-2g2j, fixed in 3.5.0).

- In read-only mode (the default), queries no longer run without the T-SQL parser: when the
  sidecar is missing, read-only mode refuses with the reason. Turn read-only mode off to run
  without the check.
- The .NET SDK used to build the parser sidecar is pinned in `global.json`, and CI installs
  exactly that version. A newer SDK patch on the CI runners had changed the trimming package's
  version and broken the locked restore.

- Quieter logs:
  - Wails runtime messages are recorded only at Warn and above (Info as well while Qryvanta's
    log level is Debug), tagged `component=wails`.
  - The asset server no longer logs every file request.
- Qryvanta has its own application icon (Windows `.ico`, macOS `.icns`, Icon Composer source) and
  macOS disk-image artwork in place of the Wails defaults. They are generated by `tools/appicon`
  from the same geometry as the in-app logo.
- The status bar's execution-policy label reads "Read-only mode", so it is not confused with the
  login check's "Read-only login".
- Profiles with read-only application intent must name a database (a SQL Server requirement).
- The explorer and analysis panels keep their pixel width when the window is resized, and start
  at 260 px and 300 px, so they no longer collapse on narrow windows.

### Fixed

- After the probes of a debugging run ran, its "Propose probes" step still said "waiting for
  approval"; it now says how many were proposed and approved (#87).
- *Delete my Qryvanta data* (uninstaller, `qryvanta-cli data remove`) now also deletes
  `window.json`, the window size file added in #116.

- A server that is down or refuses connections is no longer reported as "the connection to the
  server was lost" when connecting: only a session that existed can be lost (found while testing
  the installer, #86).
- The desktop window no longer opens taller than the screen (#116). At 1920×1080 with 125% scaling,
  for example, its title bar was above the screen, so the window could not be moved, resized,
  minimised, maximised or closed with the mouse. It now opens sized to fit the primary screen and
  centred. Its minimum size (now 960×560) is lowered on small screens, and it starts maximised when
  even that does not fit. It also remembers its size and maximised state between runs
  (`window.json` next to the config).

- The integration test for the lock timeout updated a row to its own value, which READ COMMITTED
  readers can skip, so it sometimes passed without waiting on a lock. It now changes the value.
- The query model now groups set operations as SQL Server does. `a UNION b INTERSECT c` means
  `a UNION (b INTERSECT c)`; the parser library nests them left to right, and the model used to
  inherit that.

- The Settings dialog no longer overflows its frame on short windows. It now scrolls inside the
  dialog, with the footer kept visible.
- `--password-stdin` ignores the UTF-8 byte-order mark that Windows PowerShell 5.1 puts in front
  of piped text. Before this fix, passwords piped from PowerShell were stored with three
  invisible extra bytes and the login failed.

[Unreleased]: https://github.com/TuanFaied/qryvanta/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/TuanFaied/qryvanta/releases/tag/v1.0.0
