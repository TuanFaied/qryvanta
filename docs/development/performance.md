# Resource use and failure behaviour

Measured for #84 (the error handling and resource usage pass). The numbers come from the soak test
(`tests/soak`) and from running the CLI. Re-measure after changes to the executor, the parser
sidecar, the plan parser or the result grid, and update this page.

## Measured numbers

Windows 11, x64, Go 1.26.11, SQL Server 2022 in Docker Desktop (fixture database), parser sidecar
published for win-x64. Times vary by a few tens of milliseconds between runs.

### Startup

| What | Time |
|---|---|
| Core start (config, connections, history) | 21–28 ms |
| Connect to the server (login, server info) | 55–65 ms after start |
| First checked query (starts the parser sidecar cold) | 550–630 ms after start |
| CLI `version` | 70–110 ms |
| CLI `run --query "SELECT 1"` end to end (process start, connect, sidecar cold start, query) | 570–790 ms |

The parser sidecar starts on first use, so CLI commands that never parse pay nothing for it. In
the desktop app it starts in the background when the window opens.

### Memory

| What | Memory |
|---|---|
| 10,000 rows (int, GUID string, 50-character string) held in the core | 2.2 MB of Go heap |
| The same rows as counted against *Max result size* | 0.94 MB |
| CLI `run` of those 10,000 rows, peak working set, `--format csv` | 21 MB |
| CLI `run` of those 10,000 rows, peak working set, `--format table` | 27 MB |
| CLI `run` of `SELECT 1`, peak working set | 15.5 MB |
| Parser sidecar, resident, after parsing a 314 KB script (2,000 statements) | 110–113 MB |
| A 5 MB execution plan (228 statements): Go heap after parsing | 3.2 MB (parsed in 137 ms) |

- **The result-size limit counts value bytes,** not the memory a row takes. In the core, rows take
  about 2.3 times what the limit counts (interface and slice headers). With the default
  *Max result size*, the Go side holds at most a few times that.
- **The grid is virtualized:** it renders only the visible rows, so its DOM does not grow with
  the result. The rows themselves are held once in the frontend's store. The webview's memory
  was not measured.
- **The sidecar** is a .NET single-file executable. Most of its memory is the runtime and
  ScriptDom; parsing a large script adds little.
- **Plans** are capped at 32 MB when captured and when parsed (threat model T-SRV-4). The plan
  view draws one statement's operator graph at a time.

### Bounded under load (soak test)

300 iterations: 180 queries of 500 rows, 30 cancelled part-way, 30 parses of a 314 KB script,
30 analyses with metadata, 30 queries with a server error, and 3 sidecar crashes (the process is
killed):

| What | Before | After |
|---|---|---|
| Goroutines | 9 | 9 |
| Go heap | 0.9 MB | 1.5 MB |
| Parser sidecar processes | 1 | 1 |
| Pooled connections in use | — | 0 (1 open, 1 idle) |
| Shutdown (`Core.Close`) | — | 21–28 ms |

After `Close`, the goroutines return to the count before the core started, and no sidecar
process is left.

## Failure behaviour

| Failure | What the user sees | Recovery |
|---|---|---|
| **Connection lost during a query** (server restart, session killed, network reset) | The run fails with "The connection to the server was lost. Run the query again to reconnect." | The session is discarded; the next run gets a new connection. No reconnect by hand. |
| **The network goes quiet** (no reset: a dead server behind a proxy, a cut cable) | The run stops at its timeout; then "The server did not answer after the run, so Qryvanta closed the connection…" | As above, once the server answers again. Nothing can tell a dead server from a slow query sooner. |
| **Idle pooled connections the server ended** (restart, failover, firewall idle timeout) | Nothing: the run does not fail. | The runner checks each pooled connection before use and replaces dead ones (up to 3 tries); metadata reads retry the same way. |
| **The read-only transaction could not be rolled back** (session gone) | "…the session ended before Qryvanta could roll it back. SQL Server rolls back an open transaction when its session ends." | SQL Server rolls the transaction back when the session ends. |
| **Parser sidecar crashed or was killed** | Nothing, if it died between requests. A request that crashes it fails once with "parser unavailable". | The next request starts a new process; a request that finds the process dead is sent to a new one. |
| **History file locked by another process** | The status bar says history is off, and why. | Qryvanta tries again every 30 seconds; history comes back on its own. |
| **History file damaged or from a newer version** | The status bar says so; Settings > History offers to move it aside. | Moving it aside starts a new history; nothing else is affected. |
| **A panel fails to render** | That panel shows "… stopped working" with the error's first line and *Reload panel*; the rest of the window works. Dialogs show the same as a floating notice. | *Reload panel* renders it again. The details go to the developer console, never into the UI. |

### Shutdown

Closing the app (or the end of a CLI command) runs `Core.Close`, in this order, each step bounded:

1. Running operations (queries, probes, diagnoses, metadata reads, connection tests) are
   cancelled, and Close waits up to 5 seconds (`app.ShutdownTimeout`) for them to return their
   connections.
2. History pruning stops, and the history database is closed.
3. The connection pool closes (up to 5 seconds more).
4. The parser sidecar is stopped.
5. The log is flushed and closed, with a final "qryvanta stopped" entry and the time it took.

A server that stopped answering cannot hold the app open for longer than these bounds.

## How to measure

The soak test needs the fixture database and a published sidecar (see [setup.md](setup.md)):

```bash
dotnet publish sidecar/tsqlparser -c Release -r win-x64 -o publish
QRYVANTA_PARSER_PATH="$PWD/publish/qryvanta-tsqlparser.exe" \
QRYVANTA_TEST_MSSQL_SERVER=localhost QRYVANTA_TEST_MSSQL_PORT=14333 \
QRYVANTA_TEST_MSSQL_USER=qryvanta_reader QRYVANTA_TEST_MSSQL_PASSWORD='<reader password>' \
QRYVANTA_TEST_MSSQL_TRUST=true \
go test -tags soak -count=1 -v ./tests/soak/
```

It prints the measured numbers at the end. `QRYVANTA_SOAK_RUNS` changes the number of iterations
(300 by default). CI runs it after the integration tests, on Linux.

The CLI numbers were taken with PowerShell, sampling `PeakWorkingSet64` of the CLI process, on a
query of `sys.all_objects` cross-joined to 10,000 rows (see `tenThousandRows` in the soak test).
