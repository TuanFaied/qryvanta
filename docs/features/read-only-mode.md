# Read-only mode

Read-only mode is **on by default**, in the desktop app and in the CLI. It protects the database
you are debugging in three layers. Only the first is a hard guarantee, and none is as strong as a
login that cannot write.

| Layer | Kind | What it does |
|---|---|---|
| 1. Statement check | **Hard** | Before anything is sent to the server, every statement is parsed and checked against an allowlist. A script with any statement that is not allowed is refused, and nothing runs. |
| 2. Rolled-back transaction | **Best effort** | What runs is inside a transaction that is always rolled back, with a lock wait limit. |
| 3. Write-access check | **Guidance** | Qryvanta shows whether the login could modify data (see [Connecting](connecting.md#use-a-read-only-login)). |
| A read-only database login | **The only reliable guarantee** | Set up by your DBA. Use one for debugging whenever you can. |

## 1. The statement check

**Allowed:**

- `SELECT`, with CTEs, set operations and `FOR XML/JSON`;
- `DECLARE` of variables and table variables, `SET @variable`;
- `IF`, `WHILE`, `BEGIN … END`, `TRY … CATCH`, `PRINT`, `RAISERROR`, `THROW`, `RETURN`, `BREAK`,
  `CONTINUE`, `GOTO`, `WAITFOR DELAY/TIME`;
- SET options that change how queries are evaluated or reported: `NOCOUNT`, `ANSI_*` (except
  `ANSI_DEFAULTS`), `QUOTED_IDENTIFIER`, `STATISTICS`, `DATEFORMAT`, `LANGUAGE`, the isolation
  level, `ROWCOUNT`, and the like;
- **temporary tables:** `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `TRUNCATE` and `SELECT … INTO`
  whose every target is a local temporary table (`#name`) or a table variable, and `CREATE TABLE`,
  `CREATE INDEX` and `DROP TABLE` on `#tables`. Debugging scripts need them, and they are rolled
  back with everything else;
- several statements, and several `GO` batches, when each one is allowed.

**Refused, with the reason and its position in the script:**

- writes to any other table, also when hidden in `OUTPUT … INTO`, a CTE used as a target, or an
  alias;
- all other DDL; global temporary tables (`##name`), which other sessions share;
- `EXEC` of procedures, `sp_executesql`, dynamic SQL and `INSERT … EXEC`;
- transaction statements (they would end the protective transaction), `USE`, cursors, `DBCC`,
  `BULK INSERT`, `GRANT` and every statement not listed above;
- `OPENROWSET`, `OPENQUERY` and `OPENDATASOURCE`, and `WAITFOR` on a Service Broker queue;
- SET options that change transactions or the lock wait (`IMPLICIT_TRANSACTIONS`, `XACT_ABORT`,
  `ANSI_DEFAULTS`, `LOCK_TIMEOUT`, …), and `SHOWPLAN_*`, `IDENTITY_INSERT`, `CONTEXT_INFO`.

**Refused rather than guessed at:** a script with syntax errors, any script when the T-SQL parser
is not available (the status bar says why), and a parser of another version. Keywords in comments
and strings are never mistaken for statements.

## 2. The rolled-back transaction

Each run gets a dedicated session with `SET IMPLICIT_TRANSACTIONS OFF`, a lock wait limit
(*Lock wait limit*, 5 seconds by default), and a transaction that is rolled back after the run,
also after errors, timeouts and cancelling. One transaction spans all the `GO` batches of a
script, so a temporary table from one batch is visible to the next, as in SSMS.

**What it cannot undo:** anything outside the transaction:

- functions with side effects (CLR, `xp_` procedures called from functions);
- linked servers reached through four-part names;
- consumed identity and sequence values;
- e-mail (Database Mail).

If a script's own `COMMIT` or `ROLLBACK` ended the transaction early (the statement check
refuses them, so this is a second line of defence), the Messages tab says so and a new
transaction protects the batches after it.

## Turning read-only mode off

*Settings > Execution > Read-only mode* asks for a confirmation before turning it off. Then
`UPDATE`, `DELETE`, DDL and procedure calls take effect immediately on the server, with no
check and no transaction. A script that read-only mode refuses offers **Turn off read-only
mode…** in the Messages tab, which opens that setting; there is no "run once without the check".

In the CLI, `qryvanta-cli run --allow-writes` turns it off for that one run. The other commands
(`plan`, `compare`, `diagnose`) always follow the setting.

## Probes

Probes (see [Execute with debugging](debugging.md#probes)) are generated read-only queries. They
are checked by the same allowlist, run inside the same rolled-back transaction with their own
timeout, and run only after you approve them, also when read-only mode is off.
