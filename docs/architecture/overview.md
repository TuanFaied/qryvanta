# Qryvanta Architecture

Status: living document. Update it whenever a decision below changes.

## 1. Purpose

Qryvanta is a desktop SQL execution debugging tool. It helps developers understand
*why* a query that runs successfully returns the wrong rows: where rows were dropped,
where they were multiplied, and which predicates or NULLs caused it.

It is deterministic. Every finding is produced by a rule, backed by evidence that came from
the query text, the database's metadata, an execution plan, or a probe query the user
approved. Nothing is guessed, and no execution statistics are ever invented.

Initial dialect: Microsoft SQL Server (T-SQL).

### Non-goals for v1

- A general-purpose database administration tool (no table designers, no data editing).
- Running write statements. v1 is read-only debugging.
- AI features of any kind. The design leaves room for an optional AI module later (section 10).

## 2. System overview

```
┌────────────────────────────── Desktop process (Qryvanta.exe) ──────────────────────────────┐
│                                                                                            │
│  React + TypeScript UI  (frontend/)                                                        │
│     │  generated, typed bindings (frontend/bindings)                                       │
│     ▼                                                                                      │
│  Desktop adapter  (internal/desktop)      ◄── the only package that imports Wails          │
│     │  plain Go calls                                                                      │
│     ▼                                                                                      │
│  Composition root (internal/app)          builds the core from config                      │
│     │                                                                                      │
│     ▼                                                                                      │
│  Core engine (no UI, no Wails)                                                             │
│   config · logging · security · connection · executor · parser · analyzer · diagnostics   │
│   plan · compare · session · report · storage                                              │
│     │                 │                     │                    │                         │
└─────┼─────────────────┼─────────────────────┼────────────────────┼─────────────────────────┘
      ▼                 ▼                     ▼                    ▼
  SQL Server       T-SQL parser sidecar    SQLite (local        OS credential store
  (go-mssqldb)     (.NET, ScriptDom,       metadata, history)   (Windows Credential
                    stdin/stdout JSON)                           Manager via go-keyring)

┌──────── CLI process (qryvanta-cli) ────────┐
│  cmd/qryvanta-cli → internal/app → core    │   same core, no Wails, JSON/Markdown output
└────────────────────────────────────────────┘
```

The core is used by two front ends from day one: the desktop app and the CLI. Using it from
two places is what keeps it honestly independent of Wails. Later front ends (a VS Code
extension, a web app) are expected to drive the CLI or a small local API, using the JSON
report as the contract.

## 3. Repository layout

The layout follows the original spec, with the changes listed in section 3.1.

```
cmd/
  qryvanta/            Desktop entry point (Wails application)
  qryvanta-cli/        Command-line entry point
internal/
  app/                 Composition root: wires config, logging and the core services; lifetime
  desktop/             Wails adapter: services for the frontend (DTOs only), window sizing
  config/              Load, validate, and atomically save user configuration
  logging/             slog setup, file logging, secret redaction
  security/            Redaction helpers and the read-only statement allowlist (D5)
  version/             Build version information
  fsutil/              Atomic file writes shared by config, connections and exports
  connection/          Connection profiles, keyring credentials, pooling, write-access checks
  dialect/mssql/       SQL Server driver, metadata reader, executor and session guard
  schema/              Product-neutral metadata model and the schema.Reader interface
  executor/            Query execution model: requests, limits, streamed results, messages
  parser/              Parser interface, QueryModel and scope; parser/sidecar is the ScriptDom client
  analyzer/            Rule interface, registry, engine and the diagnostic rules
  diagnostics/         Finding, Evidence, Severity, Classification and their validation
  instrumentation/     Probe query templates and the interpretation of their results
  plan/                Showplan XML parsing into an operator graph, linked to the script
  querygraph/          The query's logical structure (sources, joins, filters, grouping)
  rowcount/            Measured and estimated row counts on the structure graph
  compare/             Deterministic result comparison
  session/             Runs and debugging sessions, recorded in the history
  storage/             SQLite persistence, migrations and retention
  report/              JSON / Markdown / HTML session reports
  sqlfile/             Reading and writing .sql files in their encoding
  archtest/            Enforces the dependency rules (section 4)
sidecar/
  tsqlparser/          .NET ScriptDom parser host (and its tests)
frontend/              React + Vite + Tailwind + shadcn/ui
docs/                  Architecture, user guide (features), reports, security, development
tests/
  integration/         End-to-end tests against the fixture database (build tag `integration`)
  soak/                Resource and leak checks under load (build tag `soak`)
  parser/, plans/, querygraph/
                       Golden tests for the parser, plan parsing and query structure
  fixtures/mssql/      QryvantaSample: schema, problem data, read-only login, loader script
  sample_queries/      10 buggy queries with corrected versions and expected results
tools/                 Release helper, dependency-audit checker, app icon renderer
docker-compose.yml     SQL Server 2022 Developer + one-shot fixture loader
build/                 Wails build assets (icons, manifests, NSIS installer, signing)
```

There are no empty placeholder packages: a package exists once there is code that needs it.

### 3.1 Changes from the original spec, and why

| Spec | Here | Reason |
|---|---|---|
| `internal/api` | `internal/desktop` | The package is a Wails adapter, not a general API. The name says which front end it serves. |
| `pkg/interfaces` | none | In Go, interfaces belong to the package that consumes them. A shared "interfaces" package creates import cycles and false abstraction. |
| `pkg/models` | none | Nothing outside this module imports Go types. The stable public contract is the **JSON report schema** ([docs/reports](../reports/README.md)). A `pkg/` package is added only when there is a real external Go consumer. |
| `internal/result` | inside `executor` | The result set types are owned by the executor that produces them. |
| — | `internal/compare` | Result comparison is a separate, pure, heavily tested algorithm. |
| — | `internal/logging`, `internal/version` | Logging needs redaction logic that deserves its own package. |
| — | `sidecar/tsqlparser` | The .NET parser host (decision D2). |

## 4. Dependency rules

1. Core packages (everything in `internal/` except `desktop`) **must not** import Wails or
   anything under `frontend/`. A test (`internal/archtest`) fails the build if they do.
2. `internal/desktop` may import the core. The core never imports `desktop`.
3. `internal/app` is the only place that constructs concrete implementations
   (SQL Server dialect, sidecar parser, SQLite store, keyring). Everything else receives
   them through small interfaces defined by the consumer.
4. The frontend contains no SQL execution logic, no credential handling, and no diagnostic
   rules. It renders what the core returns.
5. Stored credentials never cross into JavaScript. The frontend refers to a connection by ID.
   A password moves in one direction only: the connection dialog may send a new one
   (`desktop.ConnectionInput`, with a keep, set or clear action), but no bound method ever
   returns one. Responses carry `hasPassword` instead, and a test checks that no response
   contains a password field.

## 5. Key decisions

### D1. Wails v3

Wails v3 reached GA on 2026-10-26 (v3.0.0). v3.1.0 is used. v3 offers a service model for
bindings, multiple windows, and typed event bindings. Since the project has no deadline,
starting on v3 avoids a v2 → v3 migration later.
Risk: v3 is new as a stable release. Mitigation: the desktop adapter is thin, so the core is
unaffected by framework churn.

### D2. T-SQL parsing: .NET ScriptDom sidecar behind a Go interface

No pure-Go T-SQL parser is reliable enough for diagnostics we put our name on.
Microsoft's `Microsoft.SqlServer.TransactSql.ScriptDom` (MIT-licensed) is the parser SQL
Server tooling itself uses.

- `parser.Parser` is a Go interface: `Parse(ctx, sql) (*QueryModel, []ParseDiagnostic, error)`.
- The v1 implementation launches `sidecar/tsqlparser` (a self-contained, single-file .NET
  executable shipped next to the app) and talks to it over stdin/stdout with
  newline-delimited JSON. One long-lived process, request IDs, a timeout per request,
  restart on crash.
- The sidecar converts ScriptDom's AST into Qryvanta's own `QueryModel` JSON (tables, joins,
  predicates, grouping, CTEs, set operations, aggregates, windows). The Go side never sees
  ScriptDom types, so a future pure-Go parser can replace the sidecar behind the same interface.
- If the sidecar is missing or fails, query execution still works. Structural diagnostics
  report "parser unavailable" and are not guessed.

Regular expressions are never used as the parser.

**The sidecar (#39).** `sidecar/tsqlparser`:
- **Build:** .NET 10 (LTS until November 2028) and ScriptDom 180.x, published as a
  self-contained, trimmed single file of about 13 MB. Users need no .NET installation.
  - ScriptDom is kept whole during trimming, because its ANTLR token factory finds token
    classes by name.
  - The trimmed build gave identical output to the untrimmed one on the sample queries and
    other statement kinds. CI smoke-tests the published file.
- **Protocol 1:** UTF-8, one JSON object per line.
  - The sidecar first writes `hello` (protocol version, sidecar and ScriptDom versions,
    supported compatibility levels, size limit).
  - For each request `{id, op, sql?, compatLevel?}` it writes exactly one response, in order:
    `{id, ok, compatLevel, batches, diagnostics}` or `{id, ok: false, error: {code, message}}`.
  - Ops are `parse` and `ping`. Error codes are `bad_request`, `unknown_op`, `too_large`,
    `unsupported_compat_level` and `internal`. A request the sidecar cannot read is answered
    with `id: null`, and it keeps serving.
  - Offsets and lengths are UTF-16 code units, as in .NET and JavaScript strings (the Go client
    converts them). Lines and columns are 1-based.
  - Only protocol messages go to stdout; logs go to stderr.
- **Limits:** SQL up to 16 Mi characters; request lines up to 2 × that. Clients must not escape
  non-ASCII or HTML characters.
- **Compatibility levels:** 80–180, default 170 (SQL Server 2025).
- **Batches:** split on `GO` lines using ScriptDom's token stream, so a `GO` inside a string or
  comment is not a separator, and splitting works even when the script has syntax errors.
  - `GO n` is reported as `repeat: n`.
  - Empty batches (whitespace or comments only) are skipped.
- **Per-batch parsing:** each batch is parsed on its own, as SQL Server receives it. Diagnostic
  positions are mapped back to the whole script. Parsing per batch matters:
  - `GO n` is not T-SQL, and would otherwise be reported as a syntax error.
  - A procedure call without `EXEC` is valid only as the first statement of a batch.

**The QueryModel (#41).** A `parse` request with `model: true` gets, for each batch without
syntax errors, its `statements`. A batch with errors has none, because a broken tree is never
guessed at. The C# DTOs (`sidecar/tsqlparser/Model.cs`) and the Go types
(`internal/parser/model.go`) mirror each other.
- **Statements** carry a kind (select, insert, update, delete, merge, truncate, ddl, exec,
  declare, set, setOption, if, while, block, try, transaction, use, print, waitfor, return,
  other) and the ScriptDom class name.
  - CTEs, with recursion detected.
  - The SELECT query, the `INTO` target, and the DML target, FROM and WHERE.
  - IF/WHILE conditions, and nested bodies for IF, WHILE, BEGIN…END and TRY/CATCH, so a check
    can find an `EXEC` inside an `IF`.
- **Queries:**
  - `select` (DISTINCT, TOP, select list, FROM, WHERE, GROUP BY, HAVING) or `setOp` (UNION
    [ALL], EXCEPT, INTERSECT).
  - ORDER BY and OFFSET/FETCH belong to the whole query.
  - **Set operations follow SQL Server's precedence.** ScriptDom nests them strictly left to
    right, so `a UNION b INTERSECT c` would read as `(a UNION b) INTERSECT c`. The builder
    flattens each unparenthesized chain and rebuilds it with INTERSECT first, then UNION, UNION
    ALL and EXCEPT left to right, giving `a UNION (b INTERSECT c)`. The golden tests found this.
- **Sources:**
  - Kinds: table (flagged when it names a CTE in scope), derived table, join, table-valued
    function, table variable, VALUES.
  - Join types: inner, left, right, full, cross, crossApply, outerApply, and **comma**. An
    old-style comma list becomes left-deep `comma` joins with no `on`, so a missing join
    predicate is directly visible.
- **Expressions** are full trees: AND/OR/NOT, comparisons (including ANY/ALL), IN (list or
  subquery), BETWEEN, LIKE, IS [NOT] NULL, EXISTS, columns (identifier parts), literals,
  variables, functions (aggregates flagged; `OVER` with partition, order and frame),
  subqueries, arithmetic, CAST/CONVERT and CASE.
- **Rules:**
  - Every node has a script-absolute UTF-16 span (`parser.SpanText` slices the script in Go).
  - Parentheses are not nodes; the wrapped node gets `parenthesized`. So `a OR b AND c` reads
    as `OR(a, AND(b, c))`, and a consumer still knows whether the author wrote the grouping.
  - Identifiers are unquoted, and column references are left unresolved: binding names to
    metadata is done in Go, by the analyzer's catalog (D3, `analyzer.Catalog`).
  - Anything not modelled is kind `unsupported` with its ScriptDom class, never dropped.
    Expressions nested more than 256 deep are cut off as `unsupported` (`TooDeep`) instead of
    risking the stack.
  - Empty lists, absent values and false flags are omitted from the JSON.
- **Versioning:** `modelVersion` (2) changes when a field's meaning changes, a field is removed,
  or a field is added that consumers rely on being present: an older sidecar omits it, and its
  absence would read as "none". Other new fields and kinds don't change it, and consumers ignore
  what they don't know. The Go client refuses a model version it doesn't know rather than
  misreading it, so read-only mode then refuses every script.
  - **Version 2** (#83) marks statement `effects` and SET option names (#44). The read-only check
    depends on them, and a version 1 sidecar omitted them, which looked like a script with no
    writes (threat model T-SC-2).

**The Go client (#40).** `internal/parser` defines `Parser` (`Parse`, `Check`, `Close`) and the
result types. `internal/parser/sidecar` implements it:
- **Lifecycle:** one long-lived process, started on first use, and closed by `app.Core.Close`.
  If the app is killed, the sidecar sees end of input and exits too.
- **Location:** next to the executable (`wails3 build` puts it there), or at
  `QRYVANTA_PARSER_PATH` for development. On Windows it runs with `CREATE_NO_WINDOW`, so the GUI
  app never flashes a console.
- **Ordering:** requests are serialized through a semaphore that respects the caller's context.
  Responses must carry the request's ID.
- **Failure handling:**
  - **Timeout (5 s) or misbehaviour** (wrong ID, invalid JSON, a crash): the process is killed
    and the next request starts a new one.
  - **A process that died while idle** (it crashed, or was killed) is noticed only when the next
    request is written or the output closes. Parsing has no side effects, so that request is sent
    once more to a new process (#84); a request that itself crashes the parser fails on the
    second try.
  - **The caller gives up** (context cancelled): the process is kept. Its response is read and
    discarded in the background before the next request goes through, because the editor
    cancels parses constantly and a restart costs about 0.5 s.
  - **Error responses** (`too_large`, `unsupported_compat_level`, …) are returned as
    `ProtocolError` and do not restart anything.
  - **Repeated start failures** (missing file, no hello, wrong protocol): after three in a row,
    `Parse` fails fast with `parser.ErrUnavailable` for 30 s, then tries again.
- **Positions:** the client adds byte offsets (`ByteOffset`, `ByteLength`) next to the
  sidecar's UTF-16 offsets, so Go code can slice the script and the editor can use the UTF-16
  ones.
- **Logging:** the client logs lifecycle events, and the sidecar's stderr at debug level, never
  SQL text.
- **Visible state:** the desktop status bar shows "Parser unavailable", with the reason, when
  `Check` fails, and `qryvanta-cli parse` prints batches and syntax errors.

### D3. Evidence model

A **finding** has: rule ID, title, explanation, severity
(Critical/High/Medium/Low/Informational), classification
(Confirmed issue / Potential issue / Optimization suggestion), source location in the SQL,
a list of **evidence** items, and an optional suggested correction (text only, never
applied automatically).

Evidence types, from cheapest to most expensive:

1. **Static**: comes from the parsed query alone (`col = NULL`, `a OR b AND c`, a JOIN with no predicate).
2. **Metadata**: comes from catalog views (nullability, keys, unique indexes, data types of join columns).
3. **Plan**: comes from an estimated or actual showplan (operator row counts, warnings, implicit conversions).
4. **Probe**: comes from a generated read-only query (for example, matches per join key).

A finding may be **Confirmed** only when its evidence proves it (for example, `= NULL` is always
a confirmed issue, and a measured fan-out of 4.2× is confirmed row multiplication).
Otherwise it is **Potential**. This rule is enforced in code: a confirmed finding with
no evidence fails validation.

**Implementation (#66).**

- **Types:** `internal/diagnostics` defines the types:
  - `Finding{RuleID, Title, Explanation, Severity, Classification, Span, Evidence, Correction}`.
  - `Severity`: `critical`, `high`, `medium`, `low`, `informational`.
  - `Classification`: `confirmed`, `potential`, `optimization`.
  - `Evidence{Kind, Summary}` with exactly one payload for its kind: `StaticEvidence{Span, Text}`,
    `MetadataEvidence{Object, Column, Property, Value}`,
    `PlanEvidence{NodeID, Operator, Property, Value, Actual}` or `ProbeEvidence{SQL, Result}`.
  - `Correction{Description, Span, Replacement}`.
  - Spans are UTF-16 offsets into the analyzed SQL, like the parser's.
- **Validation:** `diagnostics.Validate` rejects:
  - a confirmed finding without evidence,
  - a span (of the finding, its static evidence or its correction) that is empty or not inside
    the SQL,
  - unknown severities, classifications or evidence kinds,
  - evidence without its payload.
- **Rules:** `internal/analyzer` defines `Rule` (`Info()`: ID, title, default severity, evidence
  kinds; `Check(*Input)`) and a `Registry` that requires IDs of the form `QRY-<AREA>-<NNN>` and
  unique. The rules are listed in [docs/features/rules.md](../features/rules.md), and a test fails
  when a built-in rule is missing there.
- **The engine:** `Engine.Analyze`:
  - It runs every rule and fills a finding's rule ID and default severity from its rule.
  - It validates each finding, and also rejects evidence of a kind the rule does not declare.
  - It drops invalid findings and turns them, errors and panics into `RuleFailure`s; the other
    rules still run.
  - It orders findings by offset (the enclosing one first), then severity, rule ID and title.
- **Callers:** `app.Core.Analyze` parses with the model (batches with syntax errors are not
  analyzed) and logs rule failures. `desktop.AnalysisService.Analyze` serves the analysis panel.
  It reports an unavailable parser separately from "no findings".
- **The panel:**
  - Analyze runs on what Execute would run: the selection or the whole tab.
  - Findings are grouped by severity, with their classification, evidence and the correction as
    a diff.
  - Clicking a finding selects its span in the editor.
  - A correction is never applied (D4).

**Metadata evidence (#69).**

- **Reading the catalog:** with a connected tab, `app.Core.Analyze` reads the catalog entry of
  every table and view the script names before the rules run.
  - Reads go through `schema.Reader.Table` (`dialect/mssql`): columns with base type,
    nullability and collation; unique column sets (primary key, unique constraints, unique
    indexes without a filter); and foreign keys.
  - Names resolve as SQL Server resolves them: through `OBJECT_ID` from the tab's database, so a
    one-part name uses the login's default schema, then `dbo`. A three-part name reads its own
    database.
  - CTEs, temporary tables and table variables are skipped. Linked-server names are reported as
    not checked.
  - Rules never query the server. They read an `analyzer.Catalog` built beforehand.
- **Cache:** results are cached per connection, database and name. Found and not-found results
  are kept; timeouts and errors are retried. The explorer's Refresh and Disconnect clear a
  connection's entries.
- **Safety:** catalog reads are read-only, bounded by a 15-second timeout, and are not probes
  (D4).
- **Failures:** an object that cannot be read (missing, no permission, linked server, no
  database selected) never fails the analysis. The result lists it under `metadata.unresolved`,
  and rules skip any join that needs it.
- **What metadata changes:**

  | Rule | With metadata |
  |---|---|
  | `QRY-DATE-002` BETWEEN with a date end | Confirmed on `datetime`, `datetime2`, `smalldatetime` and `datetimeoffset` columns; dismissed on `date` |
  | `QRY-NULL-002` NOT IN with a subquery | Dismissed when the selected column is NOT NULL; stays potential, naming the nullable column, otherwise |
  | `QRY-COUNT-001` COUNT(column) | Dismissed when the column is NOT NULL (and not on the optional side of an outer join); stays potential, naming the nullable column, otherwise |
  | `QRY-JOIN-003`–`006` | Run only with metadata |

  Plans (#75, see D6) and probes (#70) confirm the rest: no join predicate, implicit conversions,
  fan-out.

### D4. Probes versus modifications

These are two different things with two different rules.

- A **modification** changes the user's query (a suggested fix). It is shown as a diff and
  **never executed** unless the user explicitly runs it themselves.
- A **probe** is a generated, read-only diagnostic query (`COUNT`, `COUNT(DISTINCT)`,
  `GROUP BY key HAVING COUNT(*) > 1`, and so on) whose only job is to collect evidence. Probes:
  - are produced only from a fixed set of templates in `internal/instrumentation`,
  - always run under the execution policy and the same limits as user queries, with their own
    shorter timeout,
  - are listed in full (SQL text included) before they run,
  - run only after the user approves the list, once per debugging run ("Run 3 probes"),
  - are recorded in the session and report with their SQL and results.

There is a "probe budget" (maximum probes per run, and a probe timeout) so a debugging run cannot
turn into a heavy workload.

**Implementation (#70).**

- **Where probes come from:** rules do not write SQL. They describe a `diagnostics.Measurement`
  with names from the resolved catalog (#69). `internal/instrumentation` turns it into a probe
  from one of four templates:

  | Template | Measures | Confirms |
  |---|---|---|
  | `fanOut` | rows per value of the join columns: values, repeated values, max and average rows per value | `QRY-JOIN-003` (both shapes) |
  | `unmatched` | rows of a table with no match in the other on the join columns, and how many have NULL there | `QRY-JOIN-005`, `QRY-JOIN-006` |
  | `nulls` | NULLs in a column | `QRY-NULL-002` (subquery over one table, no filter) |
  | `rangeEnd` | rows after a BETWEEN end and before the next day | `QRY-DATE-002` (datetime columns) |

  - Identifiers are quoted from the catalog names (three-part, `QUOTENAME` rules).
  - Values from the query (the BETWEEN end) are `@p1`/`@p2` parameters, never spliced into the SQL.
  - One probe serves every finding that needs the same measurement.
- **Planning:** `app.Core.Analyze` plans the probes of a connected analysis.
  - Every probe is parsed and checked against the read-only allowlist (D5 layer 1); a template
    that fails it is dropped and logged as a bug.
  - Probes after the budget are marked over budget.
  - The plan stays in the core: the UI receives the probes to show, and approves them by ID.
- **Running:** `Core.RunProbes(analysisID, probeIDs)` runs only probes that analysis planned, and
  refuses unknown or over-budget IDs.
  - It uses the executor (same runner) with the session guard (D5 layer 2), the probe timeout,
    and at most 10 rows.
  - At most 2 probes run at once, and cancelling cancels them all.
  - The results stay with the analysis, and the debugging session records them (D7).
- **Effect on findings:** a result that shows the problem adds probe evidence and makes its
  findings *Confirmed*. A result that shows none dismisses them, with the measurement as the
  reason; a dismissal waits until every probe of the finding ran. A failed or cancelled probe
  changes nothing.
- **Budget:** "Maximum probe queries per run" (default 10; 0 disables probes) and "Probe query
  timeout" (default 15 seconds) are in Settings. There is no budget on estimated cost: each probe
  has the probe timeout, returns at most 10 rows, and runs under the read-only guard.
- **Approval:** the analysis panel lists every probe with what it would prove, its SQL and its
  parameters. "Run N probes" is the approval for that analysis only: analyze again to run again.

### D5. Execution policy (read-only by default)

Checking only the statement type is not enough: functions, `EXEC`, linked servers,
and `SELECT ... INTO` can all have side effects. The policy has several layers, and the
documentation states clearly which guarantees are hard and which are best effort.

1. **Statement allowlist** (implemented, hard): `security.ReadOnlyRefusals` decides from the
   parsed script (QueryModel) whether read-only mode may run it. `app.Core.Execute` applies it
   before anything is sent to the server, for the desktop app and the CLI alike, so no caller can
   skip it. A refused script ends with outcome `refused` and one `Refusal` per statement
   (position, statement kind, plain-language reason).
   - **Allowed:** `SELECT` (CTEs, set operations, `FOR XML/JSON`); `DECLARE` of variables and
     table variables, `SET @var`; `IF`, `WHILE`, `BEGIN...END`, `TRY...CATCH`, `PRINT`,
     `RAISERROR`, `THROW`, `RETURN`, `BREAK`, `CONTINUE`, `GOTO`; `WAITFOR DELAY/TIME`; SET options
     that change how queries are evaluated or reported (`NOCOUNT`, `ANSI_*` except
     `ANSI_DEFAULTS`, `QUOTED_IDENTIFIER`, `STATISTICS`, `DATEFORMAT`, `LANGUAGE`, isolation
     level, `ROWCOUNT`, ...).
   - **Temporary objects are allowed.** `INSERT`/`UPDATE`/`DELETE`/`MERGE`/`TRUNCATE` and
     `SELECT ... INTO` whose every target is a local temporary table (`#name`) or a table
     variable, and `CREATE TABLE`, `CREATE INDEX` and `DROP TABLE` on `#tables`. They live in the
     session's tempdb space and are rolled back with the guard, and debugging scripts need them
     (the `CREATE TABLE #t` / `GO` / `SELECT ... FROM #t` pattern). Global `##tables` are shared,
     so they are refused.
   - **Several statements in one batch are allowed** when each one is. The session guard
     (layer 2) still applies to all of them, so refusing them would only make scripts harder to
     run without adding protection.
   - **Refused:** writes to any other table, also when hidden in `OUTPUT ... INTO`, a CTE used
     as a DML target, or an alias; all other DDL; `EXEC` (procedures, `sp_executesql`, dynamic
     SQL, `INSERT ... EXEC`); transaction statements, which would end or nest the guard's
     transaction; `USE`, because the write-access check and the toolbar refer to the chosen
     database; cursors; `DBCC`, `BULK INSERT`, `GRANT` and every other statement not listed;
     `OPENROWSET`, `OPENQUERY` and `OPENDATASOURCE`; `WAITFOR` on a Service Broker queue; SET
     options that change transactions (`IMPLICIT_TRANSACTIONS`, `XACT_ABORT`, `ANSI_DEFAULTS`,
     ...), `LOCK_TIMEOUT` (it would replace the guard's), `SHOWPLAN_*`, `IDENTITY_INSERT` and
     `CONTEXT_INFO`.
   - **How it sees everything:** the sidecar adds `effects` to each statement (objects written,
     procedures or dynamic SQL executed, remote rowsets read), collected by a visitor over the
     full ScriptDom tree rather than from the QueryModel, so a write in a construct the model
     does not describe is still found. Keywords in comments and strings are never statements.
   - **Refuse rather than guess:** a script with syntax errors, a parse without a model or with
     a model of another version, a statement the model marks unsupported, an unknown effect
     kind, and an `INSERT`, `UPDATE`, `DELETE`, `MERGE` or `TRUNCATE` whose target the model
     does not report (#83) are all refused. When the
     parser is unavailable, read-only mode runs nothing and says why; turning read-only mode off
     runs scripts without the check. Matching keywords in the SQL text is never used instead.
   - **Residual risks (layer 2 still applies):** scalar and table-valued functions can call
     `xp_` procedures or CLR code with side effects; four-part names read through linked servers,
     whose queries run outside the transaction; `NEXT VALUE FOR` consumes sequence values, which
     a rollback does not return.
   - There is no "run once without the check" button: the policy is not a caller choice (see
     the session guard below). The Messages tab offers "Turn off read-only mode…", which opens
     Settings and its confirmation, and the CLI suggests `--allow-writes`.
2. **Session guard** (implemented, best effort): `mssql.Executor` runs each read-only batch on a
   dedicated connection with `SET IMPLICIT_TRANSACTIONS OFF`, `SET LOCK_TIMEOUT`
   (`execution.lockTimeoutSeconds`, default 5 s), and `BEGIN TRANSACTION`. After the batch,
   including after errors, timeouts, cancellation and truncation, the transaction is rolled back
   and the lock timeout reset. If that fails, the connection is discarded instead of being
   returned to the pool.
   - **`XACT_ABORT` stays at the server default (OFF) on purpose.** With it ON, any runtime
     error would abort the rest of the batch, so read-only mode would behave differently from
     SSMS and from writes-allowed mode. The rollback already undoes everything.
   - **What it cannot prevent:** a `COMMIT` or `ROLLBACK` inside the batch ends the protective
     transaction early, and later statements run unprotected. After the batch the executor
     checks `@@TRANCOUNT` and reports this as `Summary.Guard.EndedByBatch`, and the app logs a
     warning. The statement allowlist (layer 1) now refuses transaction statements and `EXEC`
     before they run, so this check remains as a second line of defence.
   - **Scripts with `GO`:** one protective transaction spans all the batches of a script, so
     a temp table or `SET` option from one batch is visible to the next, as in SSMS (a
     transaction per batch would roll back `CREATE TABLE #t` before the batch that reads it).
     After each batch the executor checks `@@TRANCOUNT`. If the batch ended the transaction,
     `EndedByBatch` is reported and a new protective transaction starts before the next batch,
     so only the rest of that one batch ran unprotected.
   - **What it does not undo:** effects outside the transaction, such as linked servers, `xp_`
     procedures, CLR, Database Mail, consumed identity and sequence values, and statements that
     refuse to run in a user transaction (which fail instead).
   - **Not a caller choice:** `app.Core.Execute` always takes the policy from the settings.
     Turning read-only mode off in Settings requires a confirmation.
3. **Least-privilege guidance** (strongest): a read-only login is the only true guarantee, and
   the documentation says so. Qryvanta reports what the current login could change:
   - `connection.AccessChecker` (implemented by `mssql.Access`) runs a read-only permission
     query inside the target database through `EXEC [db].sys.sp_executesql`, so the pooled
     session's database never changes. It looks at, in order:
     - server role and permission (`sysadmin`, `CONTROL SERVER`)
     - the `db_owner`, `db_datawriter` and `db_ddladmin` roles
     - database permissions (`fn_my_permissions`: INSERT/UPDATE/DELETE/ALTER/CONTROL/CREATE …)
     - table-level grants (`HAS_PERMS_BY_NAME`)
     - EXECUTE on the database or on procedures
   - The result is `can_write` (any direct permission), `may_write` (only the ability to
     execute code that could write), `read_only`, or `unknown`. A failed check never fails the
     connection, because a login without permission to read its own permissions is still usable.
   - The result appears in the connection test (dialog and CLI) and in the status bar for the
     current database, and is rechecked whenever that database changes. Sessions record it, and
     session reports include it (D7, #82).
   - It is guidance, not a guarantee. Permissions can change, and some paths (ownership
     chaining, signed modules, linked servers) are not visible to the login.
4. **Limits**: timeout, maximum rows, maximum result bytes, cancellation through `context.Context`.

### D6. Execution plans

- Estimated: `SET SHOWPLAN_XML ON` (the query is not executed).
- Actual: `SET STATISTICS XML ON` (the query **is** executed, under the full policy). Actual
  plans give actual rows per physical operator. This is real, measured evidence for
  "where were rows dropped", without rewriting the query.
- The UI always labels values as *estimated* or *actual*. A missing value is shown as
  unavailable, never filled in.
- Physical operator order is not logical clause order. Mapping operators back to clauses is
  done only where the plan's predicate and object references make it unambiguous.

**Capturing plans (#72).** `executor.Request.Plan` asks the runner for plans:

- **Estimated:** `SET SHOWPLAN_XML ON` alone in its batch, then the script's batches, which are
  compiled and not run. Nothing executes, so there is no session guard. The script still passes
  the read-only allowlist (D5 layer 1) in `app.Core.Execute`.
- **Actual:** `SET STATISTICS XML ON` inside the session guard, under the usual limits. The plan
  of each statement follows its results.
- **Keeping plans apart from results:** the runner recognises plan documents by their single
  column, `Microsoft SQL Server 2005 XML Showplan`, and sends them to `executor.PlanSink`
  (batch, run of the batch, statement), never to `Sink.ResultSet`. So the grid, the CLI's
  results and the row limits never see them.
- **Restoring the session:** the setting is turned off on every return path, with its own
  5-second deadline. If that fails, the connection is discarded instead of returned to the
  pool, so the next run cannot receive plans.
- **Limits:** one plan may be up to `Limits.MaxPlanBytes` (default 32 MB); a larger one is
  counted as too large and not kept. `Summary.Plan` reports the count, the too-large count, and
  whether the set is complete. It is incomplete when the run was truncated, timed out, was
  cancelled or failed: the plans received so far are kept.
- **Logging:** plan XML is never logged.
- **Desktop:** `QueryService.Execute(..., plan)` keeps a run's plans in memory (the last 20
  runs). It announces each plan as a `plan` event without its XML, and `PlanXML` returns the
  XML on request.
- **CLI:** `qryvanta-cli plan --estimated|--actual` writes the XML, or JSON, or `.sqlplan` files.
- **The plan view (#74):** the Execution plan tab draws each statement with React Flow.
  - **Layout:** a tree with the root on the left and data flowing right to left (toggle: left to
    right).
  - **Operators:** name, object and cost share, with a warning badge, and a ×factor badge when
    the gap between estimated and actual rows reaches the shared threshold (`plan.GapFactor` 10
    and `plan.GapMinRows` 100, also used by the plan rules).
  - **Arrows:** thickness follows actual rows in actual plans, otherwise estimated rows for all
    executions, and the legend says which.
  - **Details:** estimated and actual values side by side. A value the plan lacks reads
    "unavailable", never 0; "—" marks values SQL Server never estimates or measures.
  - **Predicates:** clicking an operator whose predicates map to exactly one condition
    (`plan.MapPredicates`) selects it in the editor; otherwise nothing is selected.
  - **Navigation:** statements are picked by batch. Actions: Copy XML, Save .sqlplan, zoom, fit,
    and a minimap from 15 operators.
  - **Large plans:** nodes draw only their name below 0.45 zoom, and only visible elements render
    above 400 operators.

**The operator graph (#73).** `internal/plan` turns showplan XML into a product-neutral model, and
nothing else reads the XML.

- **Shape:** `Plan{Version, Build, Actual, Statements}`. Each `Statement` has its text, type,
  estimates, DOP and measured times, its warnings, and a tree of `Operator`s.
- **Each operator** has:
  - physical and logical operation, node ID, parallelism and execution mode;
  - `Estimated` values: rows, rows read, executions (1 + rebinds + rewinds), row size, CPU, I/O,
    subtree cost;
  - `Actual` values summed over threads: rows, rows read, executions, elapsed and CPU ms,
    logical reads, thread count;
  - the objects and indexes it touches, and its predicates (`seek`, `residual`, `join`,
    `hashBuild`, `hashProbe`) as SQL Server writes them, with their columns;
  - output columns and warnings.
- **Absent is not zero:** every value is a pointer and absent values are `null`. An estimated
  plan's operators have no `actual` at all. In actual plans, SQL Server reports no counters for
  some operators (Compute Scalar, typically), and their `actual` stays `null` too.
- **Warnings:** implicit conversions affecting cardinality or seeks, no join predicate, spills to
  tempdb (`SpillToTempDb`, sort/hash/exchange spill details), memory grant warnings, missing
  indexes (with their impact and column groups), columns without statistics, unmatched filtered
  indexes. Unknown warning elements are kept as `other` with their element name.
- **Versions:** schema versions 1.5 and later of major version 1 are supported: SQL Server 2016
  (1.5), 2017 (1.6), 2019 (1.539), 2022 (1.564) and Azure SQL. Any other version is
  `ErrUnsupportedVersion`, not a guess. Unknown elements and attributes are ignored.
- **Bounded:** parsing streams tokens with `encoding/xml`. It is bounded by the plan size limit
  (32 MB, `ErrTooLarge`) and 2000 levels of nesting. A fuzz test (`FuzzParse`) guards against
  panics.
- **Statement mapping:** `plan.Link` connects plan statements to the top-level statements of the
  parsed batch. It matches by normalised text (whitespace, a trailing semicolon and leading
  comments ignored) when exactly one statement matches. Otherwise it matches by position when
  both have the same number of statements, which covers auto-parameterized plans (literals
  become `@1`). Anything else stays unlinked.

**Plan evidence (#75).** The debugging flow reads a plan of the query, and plan rules turn it into
findings with plan evidence (D3). The evidence names the operator's node ID and says whether the
value was estimated or measured.

- **Which plan:** an estimated plan by default, so nothing runs. With *Include actual plan* on,
  Execute with debugging uses the actual plans of the run it starts. It waits for that run, and
  falls back to an estimated plan when the run gave none for exactly that SQL. The CLI takes
  `--plan estimated|actual|none`.
- **Linking:** before the rules run, `analyzer.Input.LinkPlans` links plan statements to the
  script (`plan.Link`) and maps predicates to conditions (`plan.MapPredicates`). A finding points
  at the condition when an operator's predicates map to exactly one, otherwise at the statement.
- **Rules:**
  - `QRY-PLAN-001`: estimate gaps, using the view's threshold. It is reported only where the gap
    starts, and only from actual plans.
  - `QRY-PLAN-002`: `CONVERT_IMPLICIT` in a `PlanAffectingConvert` warning, or in a seek or join
    predicate. An explicit `CAST` or `CONVERT` in the query is not reported.
  - `QRY-PLAN-003`: spills (actual plans only).
  - `QRY-PLAN-004`: the "No Join Predicate" warning.
- **Confirmations:** `analyzer.ConfirmWithPlans` makes these findings *Confirmed* and drops the
  plan finding that would repeat them:
  - `QRY-JOIN-001`, by a "No Join Predicate" warning in its statement;
  - `QRY-JOIN-004`, by an implicit conversion mapped to its condition;
  - `QRY-JOIN-003` (actual plans only), by a join operator mapped to its condition that returned
    more rows than its outer input.
- **An estimated plan never gives a finding that needs measured rows.**

### D6a. Result comparison

`internal/compare` compares two result sets exactly, for example a buggy query's result against
the corrected one's. It is pure (no I/O) and deterministic: the same inputs give the same diff
whatever the order of their rows. Memory is O(rows): rows are reduced to canonical values and
hashed, never compared pairwise.

- **Modes:**
  - **Key** (`Options.Keys`): rows are matched by key and reported as added, removed or changed,
    with the changed columns. A key on several rows of one side is reported as a duplicate key
    and its rows are not compared. No row is picked over another.
  - **Columns** (`Options.Columns` without keys): only those columns are compared, as multisets.
  - **Multiset** (neither): whole rows are compared as multisets, so duplicates count. A
    difference reads "3× on the left, 1× on the right".
- **Values compare by SQL semantics,** by the column's type, not its display text:
  - exact numerics as decimals (`1.0` = `1.00`; `INT` against `DECIMAL` too);
  - a column that is `FLOAT` or `REAL` on either side compares as floats;
  - `DATE` and the datetime types as instants at their precision;
  - `DATETIMEOFFSET` by instant, so two offsets of one moment are equal;
  - `TIME` as a time of day;
  - strings exactly or case-insensitively, chosen explicitly. Accents and trailing spaces
    always count, and collations are not guessed;
  - binary by bytes, GUIDs ignoring case, `BIT` as a boolean;
  - NULL equal to NULL. The result's notes say so, since in SQL `NULL = NULL` is unknown.

  Columns of incompatible kinds (a number against a string, a date against an offset) are a
  `ColumnError` that names them.
- **Columns** match by name, ignoring case, or by `Options.Mapping` for names that differ. A
  column on one side only is listed and not compared, and the results are then not equal. A
  missing key or chosen column is an error.
- **Bounded and honest:** the inputs are the in-memory results, up to the row limit.
  - A truncated side makes the comparison incomplete (`Complete: false`, with the reason).
  - So do binary values longer than the results keep (512 bytes), which compare by their first
    bytes and length only.
  - An incomplete comparison is never "equal".
- **Output:** a stable diff model (`compare.Result`), ordered by value, for the viewer (#79),
  the CLI and reports. `qryvanta-cli compare` runs two queries under read-only mode and the
  limits and compares their first result sets.
- **Tests:**
  - table-driven tests for every mode and value rule;
  - property tests: a result against itself is equal, swapping the sides inverts the diff, and
    row order never changes it;
  - an integration test in which each sample scenario's buggy result against its corrected one
    gives the difference the manifest documents (`comparison`).

### D7. Local storage and credentials

- Config: JSON at `%AppData%\Qryvanta\config.json` (the OS user config directory), written atomically.
- Window: `window.json` next to it keeps the main window's size and maximised state between runs
  (#116). `desktop.InitialWindowSize` sizes the first window from it, or from the preferred
  1440×900. It shrinks the window to 90% of the primary screen's work area, read before Wails runs
  with `desktop.PrimaryWorkArea`. The window is centred, its minimum (960×560) is lowered on a
  smaller screen, and it is maximised when even the minimum does not fit. A window taller than the
  work area would open with its title bar above the screen, where it could not be moved, resized
  or closed.
- History: `history.db` next to `config.json` (#80, `internal/storage`). See *The history
  database* below.
- Connection profiles: `connections.json` next to `config.json`, written atomically. Profiles
  have no password field.
- Secrets: Windows Credential Manager through `github.com/zalando/go-keyring`, as generic
  credentials named `Qryvanta:connection:<profile id>`. Passwords are never logged, and
  connection strings are never logged in full.
- **Removing a user's data (#86):** `app.FindUserData` and `app.RemoveUserData` (`qryvanta-cli data
  paths|remove`) know everything Qryvanta keeps for the OS user. They delete the saved passwords
  of every profile first, then the config folder's own files, the logs and the WebView2 profile.
  A folder is removed only once it is empty, and with a non-default `--config` only that
  config's files go. The Windows uninstaller runs it only when the user ticks *Delete my
  Qryvanta data too*; installs and upgrades never touch user data.
- `connection.Manager` keeps the two consistent. A failed save rolls back the credential
  change, and deleting a profile removes its credential first, so a secret is never orphaned.
  Windows-authentication profiles never store a password.
- **A stored password is bound to where it was saved for** (#83): the server, port, login and
  encryption (`Profile.SamePasswordTarget`; turning on *Trust server certificate* counts as a
  change). Saving or testing a profile whose settings changed, with the password left as it
  was, fails on the password field ("must be entered again") instead of sending the stored
  password to the new settings (`Manager.Update`, `Manager.PasswordFor`).

**The history database (#80).** `internal/storage` keeps debugging sessions and their runs in
SQLite, through `modernc.org/sqlite`. It is pure Go, so the build stays `CGO_ENABLED=0`, and CI
checks that for Windows and Linux.

- **File:** `%AppData%\Qryvanta\history.db`, next to `config.json` (and its `-wal` and `-shm`
  files). WAL mode, foreign keys on, a 5-second busy timeout.
- **Schema:**
  - Versioned by `PRAGMA user_version`, with migrations embedded in the binary
    (`internal/storage/migrations/NNNN_name.sql`).
  - At startup each pending migration runs in its own transaction, so a failed migration leaves
    the previous version intact.
  - A file written by a newer Qryvanta is refused, never downgraded.
- **What is stored**, per run: SQL text, connection profile ID and name, database, start and end
  times, elapsed time, row count, outcome and error. Also findings (rule, severity,
  classification, title and the finding's details), probes (their SQL, summary and single
  aggregate row), and plan XML when captured.
  - **No result rows**, unless *Store result samples* is on. That setting is off by default; each
    sample is capped by *Result sample size* (50 rows by default) and at 256 KB.
  - **Store SQL text** (on by default) can be turned off. Then no SQL is kept at all: not the
    query, not the probe SQL, not the plan XML (it contains the statements), and not the finding
    details (their evidence quotes the SQL).
  - Passwords and connection strings have no column. A test checks the schema for them.
- **Retention:** *Keep history for* (30 days) and *Keep at most* (500 sessions). Pruning runs at
  startup, once a day, and when the limits are lowered. Deleting a session deletes everything it
  holds.
  - **Clear history** deletes everything, then runs `VACUUM` and truncates the WAL, so deleted
    SQL text does not stay in free pages.
- **Never fatal:** a damaged, locked or newer file never stops the app. History is off, the status
  bar says "History off" with the reason, and Settings > History offers to move the file aside.
  It is renamed to `history.db.broken-<time>`, never deleted, and a new history starts.
  - **A locked file** (another process held it at startup) is tried again every 30 seconds, when
    the status is read or a run is recorded, so history comes back without a restart (#84).
- **Access:** writes go through one mutex, and reads run in parallel (WAL). Every query is
  parameterized.
- **Who uses it:** the desktop app, and the CLI's `run`, `plan`, `diagnose` and `history`
  commands. Other CLI commands, and any command given `--no-history`, leave it closed
  (`Options.DisableHistory`).

**Sessions and history (#81).** `internal/session` records into the history database and reads
sessions back exactly as recorded.

- **Run:** one execution, recorded by `Core.Run`. It keeps the SQL, connection (ID and name),
  database, execution policy and limits, outcome, timings, row counts, the result sets' columns
  and row counts (never rows), server messages, and the plans it captured. The desktop app's
  Execute, and the CLI's `run` and `plan`, go through it. Internal executions (a diagnosis's plan
  capture, probes) use `Core.Execute` and are not runs.
- **Debugging session:** one Execute with debugging. `Core.Diagnose` records it when given
  `DiagnoseOptions.SessionID`; Analyze passes none and records nothing.
  - **Same session as the run:** the desktop app passes the ID of the run it started, so the run
    and the diagnosis are one session, whichever finishes first. `SaveSession` merges them, and
    a session once "debug" stays "debug".
  - **What it holds:** the diagnosis as recorded (findings with their evidence and corrections,
    probes, probe results, dismissals, steps, plans), and the query structure with its row-count
    overlay. Approved probes update it when they finish.
  - **Recorded even when stopped:** a diagnosis that stops early is recorded with what it reached.
- **Storage:** schema 2 adds the session kind, title, note, SQL and finding count, plus the
  run's policy, messages and result-set shapes and the plans' batches. Session artifacts
  (`diagnosis`, `structure`) are JSON documents, replaced as a whole.
- **Privacy:** with *Store SQL text* off, the diagnosis is recorded without the SQL its evidence,
  corrections and probes quote, and without plans or the query structure (they quote it too).
- **Desktop:**
  - **History panel:** in the left side panel, next to the explorer, with search by SQL text
    (and title or note), connection, outcome and date.
  - **Open:** shows a session read-only: its SQL and runs, findings with evidence and probe
    results, its plans in the plan view, and its query structure with the recorded row counts.
    Nothing is recomputed or sent to a server; the plan view only parses the recorded XML.
  - **Title and note:** a session can be given both.
  - **Rerun:** opens the SQL in a new tab on its connection and database, and runs it there.
  - **Delete:** removes one session.
  - **History unavailable:** queries still run, and the panel says why the list is empty.
- **CLI:** `qryvanta-cli history list|show <id>|delete <id>` with `--format text|json`. The CLI and
  the desktop app share one history.

**Session reports (#82).** `internal/report` renders a session as recorded (`session.Detail`)
as a report. [docs/reports](../reports/README.md) describes the contents.

- **Formats:**
  - **JSON:** the public contract (3.1). Its schema is published as
    `docs/reports/session-report.schema.json` and versioned by `schemaVersion` (`major.minor`):
    additive changes bump the minor version, breaking changes the major one, listed in the
    CHANGELOG. The tests validate every golden report, and the integration test's real session,
    against it.
  - **Markdown:** findings first with their evidence below each, then probes, query, runs, plans,
    row counts and comparisons. Session text is escaped, and SQL is fenced with a fence longer
    than any backtick run inside it.
  - **HTML:** `html/template` (every value escaped), one file with inline CSS, no scripts, and a
    Content-Security-Policy `default-src 'none'` so it loads nothing.
- **What sessions now record for it:**
  - **Connection:** the server as it reported itself when the profile connected
    (`Pool.Server`), and the login's write access (D5) in the session's database. The check is
    cached for 5 minutes per connection and database, so runs do not check permissions every
    time. The login, credentials and connection string are never recorded.
  - **Comparisons:** the comparison viewer records each comparison with the left run's session
    (`CompareService.Compare` gets the runs' IDs): options, column pairs, counts and notes. The
    differing rows are result values, so they are kept only with result samples on, capped
    like samples. A session keeps its last 20 comparisons.
- **Labelled values:** plan operators keep `estimated` and `actual` apart, plan evidence says
  `actual`, and row counts carry their `source`. Result rows appear only when the history kept
  samples, and the report says whether it did.
- **No secrets:** reports are built only from what sessions record. Server and driver message
  text is passed through `security.RedactString`; a test checks that no report field's name
  looks like a secret.
- **Desktop:** **Export report…** in the session dialog: a format, then a save dialog
  (`HistoryService.ExportReport`).
- **CLI:**
  - `qryvanta-cli report <id> [--format json|md|html] [--out FILE]`;
  - `qryvanta-cli diagnose --report FILE` writes the report of the diagnosis it just ran. It is
    built from the diagnosis in memory (`Core.DiagnosisDetail`), so it also works with
    `--no-history`.

### D7a. Connecting to SQL Server

- `connection.Driver` is a small interface defined by its consumer, `connection.Pool`. It
  has two methods: `Open` and `ServerInfo`. `internal/dialect/mssql` implements it with
  `github.com/microsoft/go-mssqldb`. Later dialects add their own packages under
  `internal/dialect/`, and the interface grows only when a feature needs it. Metadata got its
  own consumer-side interface instead (`schema.Reader`, see D7b); plans are captured through the
  executor (`executor.PlanMode`, D6).
- The DSN is built with `net/url`, which escapes every component, and parsed by the driver's
  own `msdsn.Parse`. Values are never concatenated into a connection string. The unit tests
  check what the driver parses, including passwords containing `@:/?#&;=%'"`.
- Encryption is `mandatory` by default, with `strict` (TDS 8) and `optional` also available.
  There is no option that disables encryption, because the login packet carries the password.
  The server certificate is validated unless the profile sets *Trust server certificate*, and
  certificate errors explain that choice to the user.
- Windows authentication sends no user name, so go-mssqldb uses SSPI as the current OS user.
  TCP is tried first, then named pipes and shared memory, so default local SQL Server Express
  installs (TCP disabled) work.
- `connection.Pool` keeps one `*sql.DB` per connected profile (4 open, 2 idle, 5-minute
  idle timeout). Every open is bounded by the connect timeout (profile setting, else the
  application setting) and by the caller's context. A connection test opens a temporary
  handle, runs a server-info query that needs no extra permissions, and closes it.
- Errors leaving the pool are sanitized: the password and `key=value` secrets are scrubbed,
  SQL Server errors keep their number, state and class (`connection.ServerError`), and
  `context.Canceled`/`DeadlineExceeded` stay detectable with `errors.Is`.

### D7b. Reading metadata

- `internal/schema` holds a product-neutral model (`Database`, `Object`, `Column`) and the
  `schema.Reader` interface: `Databases`, `Objects(database)`, `Columns(database, schema, object)`.
  The explorer and the analyzer's metadata rules depend only on this package.
  `mssql.Metadata` is the SQL Server implementation, chosen in `internal/app`.
- Readers work through an already open `*sql.DB` from `connection.Pool`. They never connect
  on their own, and they read only catalog views, so the results respect the login's metadata
  visibility. A `db_datareader`-only login, for example, does not see procedures unless it
  has `VIEW DEFINITION`.
- Other databases are read through three-part names, so one pooled connection serves the
  whole server and the session's database context is never changed (`USE` would leak into
  pooled connections). The database name is first checked against `sys.databases` with
  `HAS_DBACCESS`, then quoted by `mssql.QuoteIdent`, which follows QUOTENAME's rules: brackets,
  `]` doubled, at most 128 characters, no NUL. Object names are passed as parameters
  (`OBJECT_ID(@full)`). Integration tests send hostile names to confirm both.
- `desktop.SchemaService` gives each request a 30-second timeout and returns failures as data
  (`not_connected`, `not_found`, `permission`, `timeout`, `cancelled`, `server`), so the
  explorer can show them on the node that failed.
- The frontend loads each tree node only when it is expanded and caches it per connection.
  Refresh, disconnect, delete and switching connections drop that cache. The *current
  database* is a per-connection UI selection (default: the login's database), and queries run
  against it.

### D7c. Executing queries

- `internal/executor` defines a product-neutral model (`Request`, `Limits`, `Column`,
  `Message`, `Summary`), a streaming `Sink`, and the `Runner` interface. `mssql.Executor` is the
  SQL Server runner, chosen in `internal/app`. `app.Core.Execute` runs a request on a connected
  profile.
- **Streaming:** results reach the sink as column metadata followed by row batches of 500, so
  a result is never held in memory twice. Messages (`PRINT`, informational `RAISERROR`) and
  errors (number, severity, state, line, procedure) arrive in server order through
  go-mssqldb's `sqlexp.ReturnMessage` stream. Each message records how many result sets
  preceded it, so the UI can interleave them. Row counts are reported per statement.
- **Limits:** timeout, maximum rows and maximum bytes (an estimate of the converted values)
  apply across the whole batch. When a limit is reached, the runner stops reading and cancels
  the query, which makes the driver send an attention signal so the server stops working. The
  outcome is `truncated`, with `rows` or `bytes` as the reason. Timeout and caller cancellation
  are reported as `timed_out` and `cancelled`.
- **Messages are bounded** (#83): they do not count against the row and byte limits, so a run
  keeps at most `executor.MaxMessages` (5,000), each cut at `MaxMessageText` (8,000 characters,
  the longest PRINT). Past the limit, one notice says the rest are not shown, the run goes on,
  `Summary.MessagesDropped` counts them, and errors are still counted in `ErrorCount`
  (`Summary.AddMessage`).
- **Database context:** the batch runs on one dedicated pooled connection, switched to the
  requested database with a quoted `USE`. The connection's original database is always
  restored afterwards, even if the batch ran its own `USE`, so the next user of that pooled
  connection never inherits a different context. If restoring fails, the connection is
  discarded instead of returned to the pool.
- **Values are display-safe:**
  - Exact numerics (`decimal`, `money`) stay strings.
  - Integers outside JavaScript's safe range become strings.
  - Dates and times use ISO 8601, at the type's precision.
  - GUIDs use SQL Server's byte order.
  - Binary values become `0x…` hex, capped at 512 bytes.
  - NULL stays a distinct value.
- **Privacy:** result rows are never logged. SQL text is logged only at debug level when
  `logging.logSqlText` is on.
- **`GO` batches.** `GO` is a client-side `sqlcmd`/SSMS convention, so `app.Core.Execute`
  splits a script with the parser (D2) into `Request.Batches`, which ignores `GO` inside
  strings and comments. The runner sends them one at a time on the same connection, so
  temp tables, `SET` options and `USE` carry over.
  - `GO n` runs a batch n times. Batches that hold only comments are left out.
  - **An error does not stop the script**, as in SSMS and `sqlcmd` without `-b`: server
    errors are recorded and the next batch runs. A timeout, cancellation, truncation or a
    lost connection stops the whole script. There is no setting for this yet.
  - Messages, result sets and `Summary.Batches` (one `BatchRun` per execution, with its start
    line and error count) carry the batch index. `Message.ScriptLine` is the server's line
    mapped to the script (batch start line + line − 1); it is 0 inside a procedure.
  - Limits apply to the whole script, not to each batch.
  - **Without the parser**, a script that has a line holding only `GO` is refused with a clear
    message instead of being sent as one batch (which would fail at the first `GO`). A script
    without such a line runs as one batch.
- **Session guard:** in read-only mode the runner wraps the batch in the D5 session guard
  (`Request.Policy`, reported in `Summary.Guard`).
- **Lost connections (#84):**
  - **Before a run,** the runner checks the pooled connection it got (reading its database, which
    it needs anyway). A connection the server ended while it was idle (a restart, a failover, a
    firewall's idle timeout) is discarded and the next one tried, up to 3 times, so the first run
    after an outage does not fail. Metadata reads, the write-access check and server info retry
    the same way (they only read catalog views); when every try finds a dead connection they
    return `connection.ErrConnectionLost`.
  - **During a run,** a closed or reset socket, a connection the driver marked bad, or a fatal
    server error (severity 20 and above, which ends the session) stops the script. The run fails
    with "The connection to the server was lost. Run the query again to reconnect." and the
    session is discarded, so the next run gets a new one.
  - **A network that goes quiet** (no reset) cannot be told from a slow query: the run stops at
    its timeout. The cleanup after it (ending the guard, restoring the database) has its own
    5-second deadline; when the server does not answer, the session is discarded and the run
    says so (`mssql.ServerNotAnswering`).
  - Cleanup failures after any run discard the session and are reported in `Summary.Error` when
    nothing else went wrong first.

### D8. Logging

`log/slog` with JSON output to `%LocalAppData%\Qryvanta\logs\qryvanta.log`, with size-based
rotation at startup. A redacting handler masks attributes whose keys look sensitive
(`password`, `pwd`, `secret`, `token`, `connection_string`, ...) and scrubs
`password=...` fragments from string values. SQL text is logged only at debug level.
There is no telemetry and nothing is sent over the network except to the user's own databases.

Third-party components get their own logger through `logging.Logger.ForComponent` /
`app.Core.ComponentLogger`, so their routine chatter can't bury Qryvanta's entries:

- Records go to the same file, with redaction, tagged `component=<name>`.
- Only Warn and above are kept. When Qryvanta's own level is Debug, the floor drops to Info.
- The desktop app gives Wails such a logger and turns off the asset server's per-request logging
  (`AssetOptions.DisableLogging`). A normal session's log then contains Qryvanta's entries plus
  any Wails warnings or errors.

### D9. Frontend

React 19, TypeScript (strict), Vite, Tailwind CSS v4, shadcn/ui, and Zustand for UI state.
Monaco (the SQL editor), TanStack Table and TanStack Virtual (the result grid), and React Flow
(`@xyflow/react`: the plan view and the Structure view; every plan number labelled estimated or
actual, missing values "unavailable"). The dark theme is the default, with a light theme available. All backend calls go
through generated bindings wrapped in `frontend/src/services`, so components never import
bindings directly.

**The Structure view (#76).** The analysis panel's "Query structure" section draws each query
statement of the analyzed SQL as a graph of its logical steps.

- **Logical order, not operator order.** The graph follows how SQL defines the result: FROM and
  its joins, WHERE, GROUP BY (or an aggregate over the whole input), HAVING, window functions,
  the select list, DISTINCT, ORDER BY, then TOP or OFFSET … FETCH, and the output. It is not the
  order the server runs operators in; that is the execution plan (D6). The view says so.
- **The graph** (`internal/querygraph`, a core package) is built from the QueryModel (D2) by
  `querygraph.Build` and served by `AnalysisService.Structure`.
  - **Nodes:** sources (tables or views, CTE references, functions, table variables, VALUES), one
    node per join (type and ON), filters, grouping, windows, the select list, DISTINCT, ORDER BY,
    TOP, set operations, and the output (result, INTO, INSERT, UPDATE, DELETE, MERGE target).
  - **Spans:** every node keeps the span of its clause.
  - **Subgraphs:** CTEs, derived tables and subqueries are subgraphs. A subquery feeds the clause
    that uses it (a dashed edge). A subquery, or an APPLY's derived table, is marked *correlated*
    when it refers to an outer query's source by its qualifier.
  - **Opaque nodes:** constructs the model does not describe (its `unsupported` nodes, MERGE's
    USING and WHEN clauses, the rows of INSERT … VALUES) appear with their text and are never
    dropped.
- **Layout:** React Flow, styled like the plan view, top to bottom to suit the narrow panel.
  Each subgraph is a box around its steps and can be collapsed to one node.
- **Editor sync:** selecting a step selects its clause in the editor, and moving the cursor in
  the analyzed text selects the smallest step around it, switching statements if needed. When
  the text has changed since the analysis, steps stop selecting clauses.
- **Finding badges:** a finding is badged on the step that covers its span most closely, and on
  the steps its query evidence and correction point at. For example, a LEFT JOIN cancelled by
  WHERE shows on the filter, the join and its optional side. A collapsed box carries the badges
  of its steps.
- **Golden tests:** `tests/querygraph` pins the graph JSON of every sample query and every
  parser case. They are built from the parser's golden output, so no sidecar is needed.

**Row counts on the structure (#77).** `internal/rowcount` puts measured rows on the graph's
steps, so the user sees where rows were dropped or multiplied. `Core.RowCounts(analysisID)`
builds the overlay from what the analysis kept: its parse, the plans the plan step read (linked),
its probes and their results, including those of a probe run still in progress.

- **Sources, in order of trust** (`rowcount.Merge`):
  1. **Probe results.**
     - The unmatched-rows probe counts the source table's rows and the rows an inner join drops
       ("−3 dbo.Employees rows").
     - The rows-per-value probe gives a join's fan-out ("×1.50 (up to 3 per value)").
     - The BETWEEN-end probe counts the rows a filter misses.
     - Each lands on the join the measured table feeds (else the join or filter around its
       finding), and lists the findings it explains.
  2. **Actual plan rows,** only where an operator maps to a step unambiguously:
     - the plan root gives the output;
     - a predicate-free scan run once gives its table source;
     - the lowest join operator whose subtree reads exactly a join's tables, with every predicate
       below it mapped into that join's ON, gives the join.

     A WHERE condition pushed below a join, an operator run more than once, a self-join or an
     input that is not a plain table refuses the mapping.
  3. **Estimated plan rows,** with the same mapping, always labelled as estimates.
- **Unavailable:** a step no source measures has no count (`rows: null`) and reads "rows
  unavailable". It is never 0 and never interpolated from its neighbours (D6).
- **Desktop:** each step shows its rows and their source ("12 rows · probe", "9 rows · actual",
  "~9 rows · estimate", "rows unavailable"), with the detail on hover and a legend.
  - Edges carry the rows of the step they leave.
  - Changes are chips that select the explaining finding's condition in the editor.
  - The overlay reloads after an analysis and after a probe run. `AnalysisService.RunProbes`
    emits `qryvanta:probe` as each probe finishes, so counts appear as probes complete.
- **CLI:** `qryvanta-cli diagnose --format json` has `rowCounts`: every step of every query
  statement with its count and source, and its changes. The text output lists the steps that
  have a count or a change.

**The comparison viewer (#79).** Two results compared side by side in the desktop app.

- **Starting a comparison:** a finished result has "Compare with…", which opens a setup dialog.
  - **The other side:** another tab's latest result. The dialog can run that tab first, or run
    both tabs and then compare ("Run both and compare"). It runs tabs only in read-only mode, so
    a run never needs the write confirmation; otherwise it asks the user to run them.
  - **Matching:** full rows (multiset), by key, or selected columns.
  - **Key suggestion:** `CompareService.SuggestKeys` (`Core.SuggestKeys`) suggests a key of a
    table both queries read, from the catalog, when every column of it is in both results. It is
    pre-checked but compared only when the user clicks Compare.
  - **Columns and strings:** columns whose names differ can be mapped. Strings compare exactly
    unless the user asks for case-insensitive.
- **The comparison:**
  - It runs in Go (`CompareService.Compare`, `internal/compare`, D6a). The frontend sends both
    in-memory result sets, and nothing is kept on the backend. Run rows stay in memory only, as
    with normal runs (D9c).
  - `compare.Options.Align` returns every row of both sides paired (`Result.Aligned`): same,
    changed (with the changed columns), added, removed, and duplicate-key rows.
  - Multiset groups pair their rows one to one, and the extra rows carry "3× left, 1× right".
- **The viewer:** a Comparison output tab.
  - **Summary:** the verdict ("equal", "differ", or "no difference found, but incomplete") and the
    counts.
  - **Warnings and notes:** a warning when a result was truncated by the row or size limit (the
    comparison is then incomplete, never equal), columns found on one side only, and the
    comparison notes (NULL handling, strings).
  - **Grids:** two virtualized grids of the compared columns, row for row, with synchronized
    vertical scrolling. Rows are coloured added, removed, changed or duplicate key, changed cells
    are highlighted, and a row missing on one side reads "not on the left/right".
  - **Filter and export:** "Only differences" hides the same rows, and "Copy differences" copies
    them as TSV, a line per side of each difference.

### D9a. Webview hardening (Content-Security-Policy)

The webview loads only Qryvanta's own bundled assets, and it talks to Go through same-origin
requests (`/wails/runtime`, `/wails/stream/…`, the events WebSocket). So the production policy
can be strict:

```
default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:;
font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none';
form-action 'none'; frame-ancestors 'none'
```

- **No inline or external scripts, and no eval.** Neither the app bundle nor `@wailsio/runtime`
  uses `eval` or `new Function`. Native calls such as `ExecJS` use the webview host API, which a
  page's CSP doesn't restrict.
- **No external connections.** Even if markup were injected, it could not send data anywhere,
  which matters for an app that displays query results.
- **`style-src 'unsafe-inline'`** is the one relaxation. React and Radix set `style` attributes
  (positioning, sizes). Inline styles can't execute code.
- **Single source:** the policy lives in `frontend/csp-production.txt`. The Go asset middleware
  (`desktop.SecurityHeaders`) sends it as a header on every response, together with
  `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`. The Vite production build
  also writes it into `index.html` as a `<meta>` tag, without the header-only `frame-ancestors`,
  so it applies even if a webview ignored the header. Tests check both and the policy's key
  directives.
- **Development builds** (`wails3 dev`, no `production` build tag) use `desktop.DevelopmentCSP`.
  It adds `'unsafe-inline'` scripts (Vite's React Refresh preamble) and local
  `ws://`/`http://` connections (hot reload), and still forbids eval, plugins and non-local
  origins.
- **Monaco fits the policy unchanged** (#29). It is bundled from `monaco-editor`'s ESM build;
  nothing comes from a CDN. Its one web worker is a separate file Vite emits next to the bundle
  (`editor.worker-*.js`), started with `new Worker(url)`. With no `worker-src`, the browser falls back to
  `script-src 'self'`, which allows it. No blob: or data: workers are used. Its codicon font is a
  bundled `.ttf` (`font-src 'self'`), and the styles Monaco injects at runtime are covered by
  `style-src 'unsafe-inline'`. A manual check of the production build found no CSP violations
  in the console.
- **Re-checked in #83** against the final frontend (Monaco, React Flow): the production bundle has
  no `eval` or `new Function`, `index.html` has no inline script, Monaco's worker is a bundled file
  (its `blob:` fallback is unused and blocked), and both React Flow views hide the attribution
  link, so the app renders no external links.

### D9b. SQL editor

- **Monaco, trimmed and lazy.** `src/features/editor/monaco.ts` imports the editor core, the
  editing contributions a SQL editor needs (find/replace, folding, multi-cursor, bracket
  matching, comments, suggestions) and the `sql` grammar, which is based on T-SQL. It does not
  load the ~90 other languages or the TypeScript/CSS/HTML/JSON language services that the
  package's main entry registers. `SqlEditor` is loaded with `React.lazy`, so Monaco
  (~3.7 MB, ~0.96 MB gzipped) downloads with the first editor tab, not on first paint.
- **One editor, one model per tab.** Undo history, cursor and scroll position survive tab
  switches. Models of closed tabs are disposed.
- **Tabs remember their connection and database** (`stores/editor-store.ts`). Changing either
  in the header updates the active tab. Switching to a tab reconnects to its connection (the
  workbench has one active connection at a time) and restores its database.
- **Formatting** uses `sql-formatter` with its `transactsql` dialect and the `formatting.*`
  settings. It formats the selection, or the whole document. It is applied as an editor edit,
  so Ctrl+Z undoes it. Text it cannot tokenize is reported, not changed.
- **Files** go through `desktop.FileService` and `internal/sqlfile`. The frontend never names a
  path itself. Save only writes to a path that came from the Open or Save As dialog in this
  run, so a compromised page cannot overwrite arbitrary files.
  - Encodings are detected (UTF-8, UTF-8 with BOM, UTF-16 LE/BE, and Windows-1252 for legacy
    files that are not valid UTF-8). Save writes the file back in the same encoding, so
    sqlcmd and deployment tools read it as before.
  - New files are UTF-8 with a BOM, which sqlcmd reads correctly without `-f 65001`.
  - Files over 16 MB are refused.
- **Unsaved work** is confirmed before a tab closes. The frontend reports unsaved state to
  `desktop.WindowService`, whose `WindowClosing` hook cancels the close and emits
  `qryvanta:close-requested`. The frontend then asks, and calls `WindowService.Close` to close
  anyway.

### D9c. Running queries from the editor

- **Streaming over events, ordered by run ID.** The frontend picks a run ID and calls
  `desktop.QueryService.Execute(runID, connection, database, sql)`, which runs
  `app.Core.Execute` (limits and the read-only policy come from the settings, D5).
  - Result sets, row batches (500 rows) and messages are emitted as `qryvanta:execution`
    events while they are read. A final `done` event carries the summary.
  - Wails delivers events in order through one mailbox, so `done` always comes after the run's
    rows.
  - The store keeps only each tab's latest run and drops events with any other run ID, so a
    cancelled or replaced run can never overwrite a newer one.
- **Stop** calls `QueryService.Cancel(runID)`. This cancels the run's context, and the driver
  cancels the query on the server. The run still ends with a `done` event (outcome
  `cancelled`), so the UI always learns how a run ended.
- **Selection and line numbers.** Execute runs the selection if there is one, otherwise the
  whole tab. SQL Server reports error lines relative to the batch; the backend maps them to the
  script (`scriptLine`, D7c), so the editor line is `scriptLine + selection start − 1`. Errors
  inside a procedure report the procedure's own lines and are not linked to the editor.
- **`GO` batches.** A `batch` event marks the start of each batch execution, and result sets
  carry their batch. With more than one batch, the Messages tab groups output under
  "Batch k · line L" headers (with "ran n times" for `GO n`) and result headings name the batch.
- **Syntax markers.** 300 ms after the active tab stops changing, its text is sent to
  `QueryService.CheckSyntax`, and the diagnostics become Monaco markers (squiggles with hover
  text) and a problems count in the status bar, which jumps to the first problem.
  - A newer check of the same tab aborts the older one, and a result is shown only while the
    tab still has the text it was computed for, so a slow parse never shows stale markers.
    Parsing never blocks typing.
  - When the parser is unavailable there are no markers (the status bar already warns), not
    "no problems".
  - **Running SQL with syntax errors asks first** ("Fix it first" / "Run anyway"). Only
    errors inside the selection count when a selection runs.
- **Results stay in memory.** Rows exist only in the frontend store for the tab's latest run.
  They are never logged (the core logs counts and timings; SQL text only with
  `logging.logSqlText`), and are written to history only as result samples, a separate setting
  that is off by default (D7).
- **The grid is virtualized** (TanStack Table v9 for column sizing, TanStack Virtual for
  rows), so the DOM holds only the visible rows. 10,000 rows from the fixture server render
  in about a third of a second.
  - NULL is styled distinctly from the string `'NULL'`.
  - Copy produces TSV with CRLF lines and Excel-style quoting, and writes NULL as `NULL`.
- **Writes need a confirmation when read-only mode is off.** The first run on a connection
  asks first if the login can or may modify data, or its permissions are unknown. The answer
  holds until the app restarts. With read-only mode on, the session guard (D5) already rolls
  changes back, so there is no prompt.

### D9d. Autocomplete (query model, with a heuristic fallback)

- **The kind of completion comes from a small tokenizer** (`features/editor/completion/context.ts`).
  Text being typed rarely parses, so this stays token-based. It skips strings and comments,
  reads bracketed and quoted identifiers, and answers three questions:
  - Is the cursor after a qualifier (`o.`, `dbo.`, `Sales.dbo.`)?
  - Is it where a table goes (after FROM, JOIN, UPDATE, INTO or APPLY, or after a comma in a
    FROM list)?
  - Otherwise, it is a general position.
- **What names mean comes from the query model** (#45). On each completion request the editor
  sends the tab's text and the cursor offset to `QueryService.CompletionScope`.
  `app.Core.CompletionScope` parses with the model; when the batch at the cursor has syntax
  errors (`SELECT t.` never parses), it retries with a placeholder identifier at the cursor:
  with the rest of the text, then with `IS NULL` after it (in WHERE, ON and HAVING a bare name
  is not a condition), then without the text after the cursor. At most five parses, each a few
  milliseconds.
  - `parser.ScopeAt` finds the innermost query around the cursor and returns its sources, then
    those of the enclosing queries (correlated subqueries see outer aliases; inner names shadow
    outer ones), the UPDATE/DELETE target and FROM, and the statement's CTEs (usable before a
    FROM mentions them: `WITH t AS (...) SELECT t.`).
  - Each source has a kind (table, cte, derived, function, values, variable). CTEs, derived
    tables and VALUES lists carry their output columns: aliases and plain column names, with
    `*` and `t.*` expanded through other CTEs and derived tables, and to the tables they cover
    (whose columns come from metadata). Explicit column lists (`AS d (x, y)`) win. Tables and
    table-valued functions carry their name, and their columns come from metadata.
  - The editor does not use the debounced syntax-check parse (D9c) for this: it is usually
    older than the text at the cursor and has no model. Completion parses on demand instead,
    within its own budget.
- **Fallback:** when the parser is unavailable or nothing parses, and for a qualifier the
  scope does not know, `findTableRefs` reads the tables and aliases of the statement around
  the cursor from the tokens, as before #45. A wrong guess only means a less useful list.
- **Suggestions** (`suggestions.ts`):
  - After FROM/JOIN: the statement's CTEs, then the current database's tables, views and
    functions, schema-qualified, with `dbo` first.
  - After `alias.` or `table.`: that source's columns: metadata columns with type and PK/FK
    details as in the explorer, or the names a CTE, derived table or VALUES list defines.
  - After `schema.`: that schema's objects.
  - Elsewhere: the columns and names of every source in scope, the innermost query's first,
    then keywords and functions.
  - Identifiers that are not regular identifiers (spaces, a leading digit, reserved words) are
    inserted in brackets, with `]` escaped as in `QUOTENAME`.
- **Metadata comes from the schema store**, the same cache the explorer fills. Missing objects
  or columns are requested. One 400 ms budget covers the whole request: the scope is awaited
  for at most 400 ms (then the heuristic is used), and metadata for what remains, at least
  100 ms. After that it returns
  what it has, marked incomplete so Monaco asks again on the next keystroke. A slow server
  never freezes typing.
- Monaco's word-based suggestions are off, so the list contains only SQL-aware items.

### D10. Security model and threat model

[docs/security/threat-model.md](../security/threat-model.md) is the threat model (#83): the assets
(credentials, SQL and history, result data, the user's database, the user's machine), the trust
boundaries (webview ↔ bindings, Go ↔ sidecar, Go ↔ SQL Server, local files, opened `.sql` files),
each threat with its mitigation and tests or the reason it is accepted, and which guarantees are
hard and which best effort. The decisions above implement it; the main ones:

- **Untrusted input is bounded:** results (D7c limits), server messages (5,000 per run, 8,000
  characters each), plans (32 MB, nesting depth), opened files (16 MB, regular files only),
  sidecar requests (16 M characters).
- **Untrusted text is never markup:** the UI renders server data as text, reports escape it
  (D7), and the CSP (D9a) is the second layer.
- **Secrets stay in Go:** passwords live in Credential Manager (D7), never reach the webview,
  logs (D8) or reports, and a stored password is sent only where it was saved for.
- **Secrets are redacted** where text from outside is written: `security.RedactString` scrubs
  `password=` fragments and connection-string secrets from driver and server messages in logs,
  errors and reports.
- **Dependencies are audited in CI:** `govulncheck` and `pnpm audit`, through `tools/auditcheck`,
  fail the build on known vulnerabilities not accepted in `.github/audit-allowlist.txt` (each
  entry with a reason and an expiry date). `go.mod` pins the Go toolchain to a patched release.

A change that adds a boundary (a process, a network call, a file written, a binding that takes a
path or a secret) updates the threat model in the same pull request.

## 6. Main flow: "Execute with debugging"

```
UI ──► AnalysisService.Diagnose ──► app.Core.Diagnose(ctx, sql, options)
                                        │
 1 parse      parser.Parse ──► QueryModel ──► read-only allowlist (refusals reported)
 2 static     static rules ──────────────────────────────► findings (query evidence)
 3 metadata   schema.Reader → catalog → every rule again ─► findings confirmed or dismissed
 4 plan       actual plans of the run, or an estimated plan ► plan rules, plan evidence
 5 probes     instrumentation: probes from the findings' measurements (SQL shown in full)
 6 runProbes  the probes the user approved ──────────────► findings confirmed or dismissed
                                        │
                                        ▼
              session recorded in the history (D7) ──► report (JSON / Markdown / HTML)
```

The query itself runs as Execute does (D7c), alongside the diagnosis, under the same policy and
limits. Each step reports its status as it goes; one `context.Context` cancels them all.

**Implementation (#71, #75).** `app.Core.Diagnose(ctx, sql, DiagnoseOptions)` runs the flow in
six steps. Each step emits `running`, then `done`, `skipped` (with the reason), `failed`, or
`waiting`:

1. **`parse`:** the QueryModel, and the read-only allowlist. Statements read-only mode would
   refuse are reported; the query is not executed here.
2. **`static`:** the rules that need only the query.
3. **`metadata`:** the catalog of the tables, and every rule again with it (metadata rules,
   confirmations and dismissals). It is skipped without a connection.
4. **`plan`:** the plans `DiagnoseOptions.Plans` supplies (the desktop run's actual plans), or one
   captured through `Core.Execute` (under the execution policy and limits) for
   `DiagnoseOptions.Plan`. Then every rule runs again with the plans, and `ConfirmWithPlans`
   applies (D6). It is skipped without a connection or with `PlanNone`.
5. **`probes`:** proposed from the findings' measurements (D4). It is skipped when nothing can be
   measured.
6. **`runProbes`:** the probes the caller's `Approve` returns, run as in `RunProbes`. A nil
   `Approve` leaves probes `waiting`: the desktop app approves later from the panel.

- **Cancelling:** cancelling the context stops the flow. The steps not reached are reported as
  skipped ("Cancelled."), and the findings so far are returned with the context's error.
- **Analyze** is `Diagnose` without approval.
- **Desktop:** "Execute with debugging" (Ctrl+Shift+Enter, or the header button) runs the query as
  Execute does and `AnalysisService.Diagnose` alongside it. With *Include actual plan* on, the
  plan step waits for that run and uses its plans; otherwise it reads an estimated plan. The step statuses stream as
  `qryvanta:diagnosis` events, and the analysis panel shows them above the findings. Stop cancels
  both.
- **CLI:** `qryvanta-cli diagnose` runs the same flow, approving through `--probes`. `--plan`
  chooses the plan (estimated by default with `--conn`).
- **Sessions and reports:** the diagnosis is recorded as a debugging session (D7, #81), and can be
  exported as a report (#82).

## 7. Concurrency

- One `*sql.DB` pool per connection profile, with bounded `SetMaxOpenConns`.
- Each user execution gets a context with timeout. The Stop button cancels it, and go-mssqldb
  sends an attention packet to SQL Server.
- Probes run with bounded parallelism (default 2) so they do not overload the server.
- The sidecar processes requests one at a time per process. Parse requests are short.
- **Lifetime and shutdown (#84):** operations that talk to a server (Execute and therefore Run,
  Diagnose, RunProbes, metadata reads and connection tests through `Core.Begin`) are tied to the
  core's lifetime. `Core.Close` cancels them and waits up to `app.ShutdownTimeout` (5 s) for them
  to return their connections, closes the history database, closes the pool (bounded the same
  way), stops the sidecar, and flushes the log. It is safe to call more than once. The desktop
  app calls it when Wails returns from `Run`; CLI commands defer it, and Ctrl+C cancels the
  command's context first.

## 8. Error handling

Core functions return wrapped errors with `%w`. The desktop adapter maps them to data the UI shows
(`ConnectionError`, `MetadataError`, `Summary.Error`, `Reason` fields). Driver errors keep the SQL
Server error number and line, but never the connection string.

**Wording (#84).** Every error a user can see says what failed and, when there is something to
do, what to do next; driver text, when shown, comes after that context and is redacted. Messages
are sentences ("Could not start the read-only session guard: …"), the same in the dialogs, the
Messages tab, the status bar and the CLI. No stack trace reaches the UI.

**Panels fail alone.** Each panel of the window (side panel, editor, output, analysis, status
bar) and each large dialog (connection, comparison, settings) is wrapped in a
`PanelErrorBoundary`. A rendering error shows "… stopped working" with the error's first line and
a *Reload panel* button in that panel only; the details go to the developer console. A boundary
around the whole window is the last resort.

[docs/development/performance.md](../development/performance.md) lists the failure behaviour and
the measured resource use.

## 9. Testing strategy

| Layer | Approach |
|---|---|
| config, logging, security, compare, plan parsing, analyzer rules | Pure unit tests, table-driven, run on every build |
| parser | Golden tests (`tests/parser`, 79 cases including every sample query): SQL file → expected batches, diagnostics and `QueryModel` JSON, run against the real sidecar in CI; plus sidecar unit tests and Go client tests with a fake sidecar |
| executor, connection, dialect | Integration tests against a real SQL Server (build tag `integration`, configured through `QRYVANTA_TEST_MSSQL_*` variables). CI runs them on Linux against `docker-compose.yml`, as the read-only `qryvanta_reader` login. |
| fixture data | `tests/integration` runs the 10 scenario queries in `tests/sample_queries` and checks the documented wrong and correct results |
| plan parser | `tests/plans` pins the operator graph of the estimated and actual plans of all 20 sample queries (captured from the fixture database into `fixtures/`, expected JSON in `expected/`; `-update` rewrites them), links each plan to its parsed query, and `internal/plan` fuzzes the parser |
| diagnostics end to end | `TestScenarioSuite` runs `Diagnose` with every probe approved on each scenario: the buggy query must produce the finding listed in `manifest.json` (rule ID and classification), and the corrected query must not. Scenarios no rule detects yet (03, 09) say why in `undetected` |
| architecture | `internal/archtest` checks that core packages do not import Wails |
| lint | golangci-lint (`.golangci.yml`: govet, staticcheck, errcheck, ineffassign, gosec, revive, gofmt) and ESLint (`frontend/eslint.config.js`) run in CI as required checks; findings are fixed, and the few line-level suppressions say why |
| release | `tools/release` (version check, stamping, CHANGELOG notes) is unit-tested; the release workflow checks that every built binary reports the tag's version (CONTRIBUTING.md, "Releasing") |
| soak (build tag `soak`) | `tests/soak` runs a few hundred queries, cancellations, parses, analyses and sidecar crashes through the core against the fixture database, and checks that goroutines, sidecar processes, pooled connections and memory stay bounded and that `Close` releases them. It prints the numbers in `docs/development/performance.md`. CI runs it after the integration tests |
| lost connections | Integration tests kill the session part-way through a query, kill idle pooled sessions, and (with `QRYVANTA_TEST_RESTART_SQLSERVER=1`, set in CI) kill and restart the SQL Server container |
| dependencies | CI's *Dependency audit* job runs `govulncheck` and `pnpm audit` through `tools/auditcheck` (D10) |
| security | Each threat in `docs/security/threat-model.md` names the tests that check its mitigation |
| frontend | Vitest + Testing Library for components and stores |

## 10. Future extensions

- **More dialects:** a package under `internal/dialect/` implements the consumer-side interfaces
  SQL Server implements today: `connection.Driver`, `connection.AccessChecker`, `schema.Reader`
  and `executor.Runner` (with its session guard and plan capture). PostgreSQL, MySQL and SQLite
  would be added that way, each with its own parser behind `parser.Parser`.
- **Join and filter analysis, execution statistics:** panels that summarise each join's type,
  predicate and key cardinality, each predicate's NULL handling and precedence, and the I/O and
  timings of a run (`SET STATISTICS IO, TIME`). They were placeholders in the UI before 1.0 and
  were removed until they are built (#87).
- **Optional AI module:** a separate package that consumes the **analysis bundle**
  (QueryModel, schema metadata, plan graph, findings, statistics, the user's stated expectation)
  and returns additional findings marked as AI-generated. The deterministic engine never
  depends on it. v1 includes no AI code, SDKs, or keys.
- **Pure-Go parser:** replaces the sidecar behind `parser.Parser`. The golden tests serve as its
  acceptance suite.
