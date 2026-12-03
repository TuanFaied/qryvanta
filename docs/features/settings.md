# Settings

Open **Settings** from the header (the gear). Settings are saved in `%AppData%\Qryvanta\config.json`
and apply to the desktop app and the CLI. A value out of range is refused with the reason, and
**Reset to defaults** restores every default.

## Appearance

| Setting | Default | Values |
|---|---|---|
| Theme | Dark | Dark, Light, or Match system (follows Windows; "System" in the header's theme menu, which switches it too) |
| Editor font size | 14 px | 8–32 |

## Formatting

Used by **Format Document** (Shift+Alt+F).

| Setting | Default | Values |
|---|---|---|
| Keyword case | Upper | Upper, Lower, Preserve |
| Indent size | 4 spaces | 1–8 |
| Indent with tabs | Off | |

## Execution

Limits applied to every query, from the desktop app and the CLI. See
[Writing and running queries](running-queries.md#limits) and [Read-only mode](read-only-mode.md).

| Setting | Default | Values |
|---|---|---|
| Read-only mode | **On** | Turning it off asks for confirmation. |
| Lock wait limit (read-only mode) | 5 seconds | 1–300 |
| Query timeout | 30 seconds | 1–3,600 |
| Maximum rows | 10,000 | 1–1,000,000 |
| Maximum result size | 64 MB | 1–2,048 |
| Connection timeout | 15 seconds | 1–300; a connection can set its own |

## Debugging probes

Probes are generated read-only queries that collect evidence; they are always shown before they
run. See [Execute with debugging](debugging.md#probes).

| Setting | Default | Values |
|---|---|---|
| Maximum probe queries per run | 10 | 0–50; 0 turns probes off |
| Probe query timeout | 15 seconds | 1–600 |

## History

See [History and reports](history-and-reports.md).

| Setting | Default | Values |
|---|---|---|
| Keep debugging history | On | |
| Keep history for | 30 days | 1–3,650 |
| Keep at most | 500 sessions | 1–100,000 |
| Store SQL text | On | Off: no SQL at all is kept (queries, probe SQL, plans, finding details) |
| Store result samples | **Off** | Results may contain sensitive data |
| Result sample size | 50 rows | 1–1,000 (shown when samples are on) |

Below them: where the history file is, how much it holds, **Clear history…**, and, when the file
is damaged or from a newer version, **Move the file aside and start a new history**.

## Logging

Logs are written to `%LocalAppData%\Qryvanta\logs\qryvanta.log` (rotated at 5 MB, 3 kept).
Passwords and connection-string secrets are always masked.

| Setting | Default | Values |
|---|---|---|
| Log level | Info | Debug, Info, Warning, Error |
| Include SQL text in debug logs | Off | SQL may contain sensitive literals. |

**Open folder** opens the log folder. Result rows are never logged.

## About

The version, commit, Go version and platform of this build.

## Other files

| File | Holds |
|---|---|
| `%AppData%\Qryvanta\connections.json` | Connection profiles (no passwords) |
| Windows Credential Manager, `Qryvanta:connection:<id>` | Saved passwords |
| `%AppData%\Qryvanta\window.json` | The window's size and whether it was maximised |
| `%AppData%\qryvanta.exe` | The window's WebView2 profile (layout of the panels, caches) |

`qryvanta-cli data paths` lists them; `qryvanta-cli data remove --yes` deletes them all (see
[the CLI](cli.md#data)).
