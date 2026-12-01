# Security policy

## Reporting a vulnerability

Please **do not** open a public issue for security problems. Report them privately through
GitHub's "Report a vulnerability" feature on this repository (Security → Advisories).
You will get an acknowledgement within 7 days.

## Supported versions

Qryvanta has not had a release yet. Once it does, security fixes will go to the latest minor release.

## Security model (summary)

Qryvanta connects to your databases with your credentials, so it is designed to keep them safe:

- Passwords are stored in the operating system's credential store (Windows Credential Manager),
  never in configuration files, and are never sent to the UI layer.
- A saved password is sent only to the server, port and login it was saved for, with encryption
  no weaker. Change any of them in a saved connection, and Qryvanta asks for the password again.
- Logs mask password-like fields and scrub secrets from connection strings and driver errors.
- Read-only mode is on by default:
  - **Statement check (hard):** before anything is sent to the server, every statement is parsed
    and checked against an allowlist. Queries are allowed, and so are writes to temporary tables
    (`#name`) and table variables. Writes to tables (including through `OUTPUT INTO`, CTEs and
    `SELECT INTO`), DDL, `EXEC` and dynamic SQL, transaction statements, `USE`,
    `OPENROWSET`/`OPENQUERY`, and SET options that change transactions are refused with the
    reason. A script the parser cannot read, or any script when the parser is unavailable, is
    refused rather than guessed at, and so is a parser of another version.
  - **Rolled-back transaction (best effort):** what runs is inside a transaction that is always
    rolled back, with a lock wait limit. Effects outside the transaction are not undone: functions
    with side effects (CLR, `xp_` procedures called from functions), linked servers reached through
    four-part names, consumed identity and sequence values, e-mail.
  - Turning read-only mode off requires a confirmation.
  - Qryvanta also tells you whether your login could modify data. **A read-only database login
    is the only reliable guarantee.**
- **Local history:** the desktop app and the CLI (`run`, `plan`, `diagnose`) keep a history of
  runs and debugging sessions in `%AppData%\Qryvanta\history.db` (SQLite) on your computer.
  Nothing is uploaded. `--no-history` skips one CLI command; the History panel and
  `qryvanta-cli history delete` delete single sessions.
  - **The file contains SQL text** (queries, probe SQL, execution plans and finding details), plus
    connection profile names and IDs, database names, server names and versions, the login's
    write access (not the login itself), timings, row counts, findings, and the counts of result
    comparisons.
    Settings > History > *Store SQL text* turns this off, and then no SQL text is stored at all.
  - **Result rows are not stored,** unless you turn on *Store result samples*. That setting is off
    by default, and samples are capped. The rows a comparison found different follow the same
    setting.
  - **Passwords and connection strings are never stored** in it.
  - Old sessions are deleted after 30 days, or beyond 500 sessions; both are configurable.
    *Clear history* deletes everything and compacts the file.
  - Turning history off stops recording; the file stays until you clear or delete it.
- **Session reports** (JSON, Markdown, HTML) are written only where you save them. They hold what
  the session recorded: SQL text, findings, probe SQL and results, and result rows only if
  result samples were stored. They never hold passwords, connection strings or the login. HTML
  reports have no scripts and load nothing from outside the file. Review a report before sharing
  it: its SQL and probe results can contain data.
- Generated query changes are never executed automatically.
- No telemetry. Nothing is sent anywhere except to the databases you connect to.
- Data from the server is bounded: results by the row, size and time limits, server messages at
  5,000 per run, and execution plans at 32 MB.
- The desktop webview runs under a strict Content-Security-Policy: no inline or external
  scripts, no eval, and no network connections other than to the app's own backend.

- Dependencies are checked for known vulnerabilities in CI (`govulncheck` and `pnpm audit`).
  Accepted exceptions are listed, with a reason and an expiry date, in
  `.github/audit-allowlist.txt`.

## Threat model

The full threat model is in [docs/security/threat-model.md](docs/security/threat-model.md): the
assets, the trust boundaries, each threat with its mitigation and tests (or why the risk is
accepted), and which guarantees are hard and which are best effort.
