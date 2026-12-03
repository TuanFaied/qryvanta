# The command line

`qryvanta-cli` uses the same engine and protections as the desktop app: the same settings,
connections, saved passwords, read-only mode, limits and history. It is installed next to the app
(the installer can add it to `PATH`), and ships on its own for Windows and Linux. The T-SQL parser
(`qryvanta-tsqlparser`) must be next to it.

`qryvanta-cli --help` prints every command and flag. Global flags:

- `--config PATH` uses another configuration file (and the connections and history next to it).
- `--version` prints the version.

Results go to stdout and messages to stderr, so output can be piped.

## connections

```bash
qryvanta-cli connections add --name fixtures --server localhost --port 14333 --database QryvantaSample --user qryvanta_reader --password-stdin
```

- `add` saves a profile; the password is read from the first line of stdin (`--password-stdin`),
  never from a flag, and stored in Windows Credential Manager. Other flags: `--auth sql|windows`,
  `--encrypt mandatory|strict|optional`, `--trust-server-certificate`, `--read-only-intent`,
  `--timeout SECONDS`.
- `list [--json]` lists profiles (passwords are never shown).
- `test NAME` connects, reports the server and the login's write access, and disconnects.
- `remove NAME` deletes a profile and its saved password.

## run

```bash
qryvanta-cli run --conn fixtures --file query.sql --format json
```

Runs a script (from `--file`, `--query` or stdin) under read-only mode and the limits.
`--format table|json|csv`, `--max-rows N`, `--timeout SECONDS`, `--database DB`, `--no-history`.
`--allow-writes` turns read-only mode off for this run. Ctrl+C cancels the query on the server.

| Exit code | Meaning |
|---|---|
| 0 | Success |
| 1 | Query error |
| 2 | Usage error |
| 3 | Timed out or cancelled |
| 4 | Refused by read-only mode |

## diagnose

```bash
qryvanta-cli diagnose --conn fixtures --file query.sql --report diagnosis.html
```

Runs the analysis of [Execute with debugging](debugging.md): static rules, and with `--conn` the
metadata rules, plan rules and probes.

- `--plan estimated|actual|none`: estimated (the default with `--conn`) runs nothing; actual runs
  the query under read-only mode for measured rows and discards its results.
- `--probes ask|all|none`: `ask` shows each probe's SQL and asks (the default on a terminal),
  `all` runs them within the probe budget, `none` skips them (the default otherwise).
- `--format text|json`, `--report FILE` (`.json`, `.md` or `.html`, also with `--no-history`).
- Without `--conn`, only the static rules run: a lint step for CI.

| Exit code | Meaning |
|---|---|
| 0 | No findings at or above `--fail-on` (default `high`) |
| 1 | Findings at or above `--fail-on` |
| 2 | Usage error |
| 3 | Timed out or cancelled |
| 4 | The diagnosis could not run |

## plan

```bash
qryvanta-cli plan --conn fixtures --file query.sql --estimated > query.sqlplan
```

`--estimated` compiles the query without running it; `--actual` runs it under read-only mode and
prints only the plans. `--format xml` (showplan XML, which SSMS opens) or `json`; with several
plans, `--out DIR` saves each as a `.sqlplan` file. Exit codes as for `run`.

## compare

```bash
qryvanta-cli compare --conn fixtures --left buggy.sql --right fixed.sql --key OrderID
```

Runs two queries under read-only mode and compares their first result sets, as described in
[Comparing results](comparing-results.md): `--key COL,…` (by key), `--columns COL,…` (selected
columns), neither (full rows); `--map LEFT=RIGHT,…`, `--case-insensitive`,
`--format text|json`.

| Exit code | Meaning |
|---|---|
| 0 | Equal |
| 1 | Different, or incomplete (a result was truncated) |
| 2 | Usage error |
| 4 | A query failed, or the columns cannot be compared |

## history and report

```bash
qryvanta-cli history list --search Orders --kind debug
```

```bash
qryvanta-cli report <session-id> --out session.md
```

- `history list` (newest first; `--search`, `--conn`, `--outcome`, `--kind run|debug`, `--from`,
  `--to`, `--limit`, `--format text|json`), `history show ID`, `history delete ID`.
- `report ID [--format json|md|html] [--out FILE]`: the format defaults to the file's extension,
  else JSON; without `--out` it goes to stdout.
- Exit codes: 0 success, 1 not found or history unavailable, 2 usage error.

See [History and reports](history-and-reports.md).

## parse

`qryvanta-cli parse --file script.sql` splits a script into `GO` batches and reports syntax
errors (`--json`, `--model` for the parsed query model, `--compat LEVEL`). Exit codes: 0 no
errors, 1 syntax errors or parser unavailable, 2 usage error.

## data

- `data paths [--json]` shows where your Qryvanta data is.
- `data remove --yes` deletes it all, including the saved passwords. Close Qryvanta first; it
  cannot be undone. The Windows uninstaller runs it when you ask it to remove your data.

## config and version

`config path` prints the configuration file's path, `config show` the effective configuration as
JSON, and `version [--json]` the version, commit, Go version and platform.
