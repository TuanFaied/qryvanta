# Roadmap

There is no fixed date. A phase is finished only when its features work against a real
SQL Server, its tests pass, and the desktop app and CLI both build.

Legend: ✅ done · 🚧 in progress · ⬜ not started

## Phase 1: Foundation ✅

- Architecture document, roadmap, and repository structure
- Wails v3 desktop app (`cmd/qryvanta`) and CLI (`cmd/qryvanta-cli`) sharing one core
- Configuration (load, validate, atomic save) and structured logging with secret redaction
- React + TypeScript + Tailwind v4 + shadcn/ui frontend
- Typed frontend ↔ backend bindings
- Application shell: header, explorer, workspace, bottom panel, analysis panel; resizable
  and collapsible; dark and light themes; settings dialog backed by the real config
- Architecture test that keeps the core free of Wails

Details: [phase-1-plan.md](phase-1-plan.md)

## Phase 2: Database connectivity ✅

- ✅ Connection profile model, file store, and credential storage in Windows Credential Manager (#5)
- ✅ SQL Server driver (go-mssqldb): connection test, connect/disconnect, per-profile pool (#6)
- ✅ SQL Server authentication and Windows integrated authentication; TCP, named pipes, shared memory (#6)
- ✅ Connection management UI: dialog with test, delete confirmation, explorer list, header selector (#8)
- ✅ Database selection; schema explorer (databases, tables, views, procedures, functions, columns with keys) (#9)
- ✅ Permission check: report whether the login can write, in the connection test, CLI and status bar (#10)
- ✅ Docker Compose with SQL Server 2022, the **fixture database** (10 problem scenarios), a read-only login, and a Linux CI integration job (#7)
- ✅ CLI: `qryvanta-cli connections list` (#5); `connections add|test|remove` (#6)

## Phase 3: SQL editor and execution ✅

- ✅ Monaco editor: tabs that remember their connection and database, T-SQL highlighting,
  formatting (sql-formatter, T-SQL dialect), find/replace, open/save `.sql` files, unsaved-change
  prompts, execution shortcuts registered (#29)
- ✅ Execute from the editor (selection or whole tab) and Stop, with streamed results (#30)
- ✅ Executor: timeout, max rows, max bytes, cancellation, streamed results, messages, errors (#27)
- ✅ Execution policy layers 2 and 4 (session guard with always-rolled-back transaction and lock
  timeout; limits) (#28). Layer 1 (statement allowlist) needs the parser and arrives in Phase 4;
  text matching is not used in the meantime (see architecture D5).
- ✅ TanStack Table result grid (virtualized, copy as TSV), Messages tab with go-to-line (#30)
- ✅ Schema-aware autocomplete: objects after FROM/JOIN, columns after `alias.`, keywords and
  functions elsewhere; heuristic until the Phase 4 parser (#31)
- ✅ CLI: `qryvanta-cli run --conn X --file query.sql --format table|json|csv`, with exit codes
  and Ctrl+C cancellation (#32)

## Phase 4: SQL parsing ✅

- ✅ `sidecar/tsqlparser` (.NET 10, ScriptDom 180), published as a self-contained single file:
  protocol, `GO` batches and syntax diagnostics (#39)
- ✅ Go client (`internal/parser`): one process, request IDs, timeout restart, crash restart,
  cool-down when unavailable, status bar warning, `qryvanta-cli parse` (#40)
- ✅ `QueryModel`: statements, sources, joins and predicates, WHERE/HAVING expression trees, GROUP BY,
  ORDER BY, CTEs, subqueries, set operations, aggregates, window functions, source positions (#41)
- ✅ `GO` batches in the desktop app and the CLI (same session, `GO n`, script line numbers,
  grouped messages), and parser diagnostics as editor markers with a problems count (#43)
- ✅ Execution policy layer 1: read-only statement allowlist on the parse tree, with refusals
  shown in the Messages tab and the CLI (#44)
- ✅ Golden test suite: 79 cases, including every sample query (#42)
- ✅ Autocomplete from the query model: CTEs, derived tables, VALUES lists and table-valued
  functions, aliases through nested subqueries and set operations, with the heuristic as a
  fallback (#45)

## Phase 5: Diagnostic engine ✅

- ✅ Finding / Evidence / Severity / Classification model with validation, the rule registry and
  engine, and findings in the analysis panel (D3, #66)
- ✅ Static rules: `= NULL`/`<> NULL`, AND/OR precedence, `NOT IN` with a nullable subquery,
  JOIN without a predicate / cartesian product, LEFT JOIN cancelled by a WHERE on the right table (#67)
- ✅ Static rules: contradictory or redundant predicates (where provable), non-sargable date filters,
  `BETWEEN` on datetime end boundaries, COUNT(col) versus COUNT(*) versus COUNT(DISTINCT) (#68)
- ✅ Metadata rules: join on non-key columns (fan-out risk), join type mismatch, nullable join keys,
  joins that do not follow the foreign key; metadata confirms or dismisses static findings (#69)
- ✅ Probes (D4): fan-out per join, unmatched rows per INNER JOIN, rows missed by a BETWEEN end,
  NULLs in a NOT IN subquery; approval list, budget and cancellation (#70)
- ✅ The debugging flow (`app.Core.Diagnose`): Execute with debugging in the desktop app (step statuses,
  cancellable), `qryvanta-cli diagnose --conn X --file query.sql` (text/json, `--probes none|ask|all`,
  `--fail-on`), and the scenario suite over all 10 sample queries (#71)
- Not detected yet: scenario 03 (duplicate rows that differ only in spelling) and 09 (averaging at
  the wrong grain). Neither is visible in the query or the catalog. See `undetected` in
  `tests/sample_queries/manifest.json`.

## Phase 6: Execution plans ✅

- ✅ Estimated (`SHOWPLAN_XML`) and actual (`STATISTICS XML`) plans: captured apart from the results,
  session restored, size limit, desktop commands and `qryvanta-cli plan` (#72)
- ✅ Showplan XML parser into an operator graph (operators, estimated and actual rows, costs, warnings),
  linked to the script's statements (#73)
- ✅ React Flow plan view; estimated and actual values always labelled (#74)
- ✅ Plan-based findings: large estimate/actual gaps, implicit conversions, spills and missing join
  predicates (`QRY-PLAN-001`–`004`). Plans confirm `QRY-JOIN-001`, `QRY-JOIN-004` and, with actual
  rows, `QRY-JOIN-003`. Execute with debugging and `qryvanta-cli diagnose --plan` (#75)

## Phase 7: Debugging visualization and comparison ✅

- ✅ Query structure graph (sources → joins → filters → aggregation → output) in logical clause
  order, with collapsible CTE and subquery subgraphs, two-way editor selection and finding badges
  (#76)
- ✅ Row-count overlay from probes, actual plans and estimates (in that order of trust), marked
  "unavailable" where not measurable; dropped rows and fan-out at joins, live as probes finish, and
  in `diagnose --format json` (#77)
- ✅ Result comparison (`internal/compare`): key-based, selected columns, or full row (multiset).
  Added, removed, changed, and duplicate-count differences, with values compared by SQL type and
  NULLs handled explicitly; `qryvanta-cli compare` (#78)
- ✅ Side-by-side comparison viewer: "Compare with…" another tab's result (or run it, or run
  both), key suggestion from metadata, column mapping, aligned grids with synchronized scrolling,
  added/removed/changed rows and cells, duplicate counts, differences-only filter, truncation
  warning and copy as TSV (#79)

## Phase 8: Sessions, history, reports ✅

- ✅ SQLite history store (`internal/storage`): embedded migrations, WAL, retention, Clear
  history, privacy settings (no SQL text, no result rows by default), damaged files moved aside
  (#80)
- ✅ Sessions and query history: runs and debugging sessions recorded by the desktop app and the
  CLI, a History panel (search, open read-only as recorded, rerun, delete), `qryvanta-cli history
  list|show|delete` (#81)
- ✅ Session reports: JSON (versioned schema in `docs/reports`, the public contract), Markdown and
  HTML; Export report in the History panel, `qryvanta-cli report <session>` and `diagnose --report`
  (#82)

## Phase 9: Security and quality ✅

- ✅ Content-Security-Policy for the desktop webview (#12)
- ✅ Threat model (`docs/security/threat-model.md`) and security review: bounded server messages,
  stored passwords bound to their server and login, dependency audit (`govulncheck`, `pnpm audit`)
  in CI (#83)
- ✅ Full integration suite in CI with SQL Server in Docker (#7)
- ✅ Error handling and resource usage pass: lost connections reported and recovered, bounded
  shutdown, sidecar and history recovery, an error boundary per panel, a soak test, and measured
  numbers in `docs/development/performance.md` (#84)

## Phase 10: Open-source release ✅

- ✅ CODE_OF_CONDUCT, issue and PR templates
- ✅ GitHub Actions: lint (golangci-lint, ESLint) as required checks, and a release workflow on `v*`
  tags (full CI, stamped versions, Windows and Linux artifacts, checksums, provenance, a draft
  release with the CHANGELOG notes) (#85)
- ✅ Windows installer (NSIS): per-user by default, all-users option, the app with its parser
  sidecar and the CLI, optional desktop shortcut and PATH, WebView2 when missing, upgrades that
  keep user data, an uninstaller that deletes user data only when asked; a portable zip; code
  signing in the release workflow when a certificate is configured (#86)
- ✅ Documentation pass: a user guide (`docs/features`), the README, the architecture brought up to
  date, guarantees stated the same everywhere, screenshots; placeholder panels removed (#87)
- ✅ v1.0.0: CHANGELOG section, report schema 1.0 frozen, tagged, the draft release checked and published (#87)

## Later

- PostgreSQL, MySQL, SQLite dialects
- Join analysis, filter analysis and execution statistics (I/O, timings) panels: placeholders in
  the UI were removed for 1.0 until they are built
- Per-connection limits (timeout, rows, size), tighter than the global settings
- Window position restored across monitors (the size and maximised state are remembered)
- Pure-Go T-SQL parser replacing the sidecar
- Optional AI module consuming the analysis bundle
