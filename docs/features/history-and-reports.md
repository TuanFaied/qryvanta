# History and reports

## The history

Qryvanta keeps a history of your runs and debugging sessions on your computer, in
`%AppData%\Qryvanta\history.db`. Nothing is uploaded. The desktop app and the CLI (`run`, `plan`,
`diagnose`) share it.

- **A run** is one Execute: its SQL, connection, database, the read-only policy and limits, how it
  ended, timings, row counts, the shape of each result (columns and row count), messages, and the
  plans it captured.
- **A debugging session** is an Execute with debugging (or `qryvanta-cli diagnose`): the run and
  its analysis together: findings with their evidence and corrections, probes and their results,
  dismissals, plans, the query structure and its row counts, and the result comparisons made from
  it. It is marked with a bug icon.
- It also records the server's name and version and the login's write access. **Never** the
  login, the password or the connection string.

### What it holds, and what it does not

| | Stored? |
|---|---|
| SQL text (queries, probe SQL, plans, finding details that quote SQL) | Yes, unless *Store SQL text* is off; then no SQL at all |
| Result rows | **No**, unless *Store result samples* is on (off by default; at most *Result sample size* rows, 50 by default, and 256 KB per sample) |
| Rows a comparison found different | Only with *Store result samples* on |
| Passwords, connection strings, the login | **Never** |

Old sessions are deleted after *Keep history for* (30 days) or beyond *Keep at most* (500
sessions). **Clear history…** in Settings deletes everything and compacts the file, so deleted SQL
does not linger. Turning history off stops recording; the file stays until you clear it.

If the history file is damaged or from a newer Qryvanta, the status bar says "History off" and
Settings offers to move it aside and start a new one (the old file is kept). If another Qryvanta
holds it, history comes back on its own once it is free.

## The History panel

**History**, next to **Explorer** in the left panel, lists sessions newest first.

- **Search** by SQL text, title or note, and filter by connection, outcome and date.
- **Open** a session to see it exactly as recorded: its SQL and runs, the findings with evidence
  and probe results, its plans in the plan view, and the query structure with its row counts.
  Nothing is run or sent to a server.
- Give it a **title** and a **note**.
- **Rerun in a new tab** opens its SQL on its connection and database, and runs it.
- **Delete** removes one session.
- **Export report…** saves it as a report (below).

## Reports

A report is a session exported to a file you can share, attach to a ticket, or process with tools.

| Format | For |
|---|---|
| **Markdown** (`.md`) | Tickets and pull requests: findings first, with their evidence, then probes, the query, runs, plans, row counts and comparisons. |
| **HTML** (`.html`) | Reading and printing: one self-contained file, with no scripts and nothing loaded from outside. |
| **JSON** (`.json`) | Tools and scripts: it follows a versioned schema, Qryvanta's public contract. |

- A report holds what the session recorded: SQL text, findings, probe SQL and results, plan
  summaries, and result rows only if result samples were stored (the report says whether they
  were). **Review it before sharing**: SQL and probe results can contain data.
- It never holds a password, connection string or login; server messages are redacted.
- Estimated and actual values stay labelled, and a value nothing measured is `null`, never 0.

From the CLI: `qryvanta-cli report <session-id> --out session.md`, or straight from a diagnosis
with `qryvanta-cli diagnose … --report diagnosis.html`.

The JSON schema, its versioning rules and every field are described in
[docs/reports](../reports/README.md).
