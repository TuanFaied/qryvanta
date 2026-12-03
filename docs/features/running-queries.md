# Writing and running queries

## The editor

The editor is Monaco (the editor of VS Code) with T-SQL highlighting.

- **Tabs:** each tab remembers its own connection and database; switching tabs switches to them.
  Rename a tab with F2. Closing a tab with unsaved changes asks first, and so does closing the
  window.
- **Autocomplete** suggests tables, views and columns from the connected database, aliases and
  CTEs of the query you are writing, and keywords.
- **Syntax errors** are underlined as you type, with the parser's message on hover; the status bar
  counts them and jumps to the first. Running a script with syntax errors asks first.
- **Format Document** (Shift+Alt+F) formats the selection or the whole tab, following
  *Settings > Formatting*. Ctrl+Z undoes it.
- **Files:** **Open** (Ctrl+O), **Save** (Ctrl+S) and **Save As** (Ctrl+Shift+S) read and write
  `.sql` files. A file keeps its encoding (UTF-8, UTF-8 with a BOM, UTF-16, or Windows-1252 for
  older files), so sqlcmd and deployment tools read it as before. New files are UTF-8 with a BOM.
  Files over 16 MB are not opened.

| Shortcut | Action |
|---|---|
| Ctrl+Enter | Execute (the selection, or the whole tab) |
| Ctrl+Shift+Enter | [Execute with debugging](debugging.md) |
| Ctrl+L | Show the estimated plan (runs nothing) |
| Ctrl+M | Include the actual plan with every Execute (on or off) |
| Shift+Alt+F | Format Document |
| Ctrl+N, Ctrl+O, Ctrl+S, Ctrl+Shift+S, Ctrl+W | New tab, open, save, save as, close tab |
| F2 | Rename the tab |

## Running a script

**Execute** runs the selection if there is one, otherwise the whole tab, on the tab's connection
and database, under [read-only mode](read-only-mode.md) and the limits below. **Stop** cancels the
query on the server.

- **`GO` batches** work as in SSMS: batches run one after another on the same session, so
  temporary tables and SET options carry over, and `GO 5` runs a batch five times. `GO` inside
  strings and comments is not a separator. An error in one batch does not stop the next; a
  timeout, Stop or a lost connection stops the script.
- **Error lines** in the Messages tab are script lines: select one to jump to it in the editor.
  Errors inside a procedure report the procedure's own line and are not linked.
- **With read-only mode off,** the first run on a connection whose login could modify data asks
  for confirmation.

## Results and messages

- **Results:** one grid per result set, with each column's SQL type in its header. NULL is shown
  distinctly from the text `'NULL'`. Select cells and copy (Ctrl+C) as tab-separated text that
  pastes into Excel; Ctrl+A selects everything. The grid draws only the visible rows, so large
  results stay fast.
- **Messages:** `PRINT` output, server messages and errors in the order the server sent them,
  grouped by batch when there are several, then rows affected, how the run ended and how long it
  took. A run keeps at most 5,000 messages of up to 8,000 characters each; a notice says when more
  were not shown.
- **Compare with…** on a result compares it with another tab's result: see
  [Comparing results](comparing-results.md).

Results stay in memory for the tab's latest run only. They are never logged, and are kept in the
history only if you turn on *Store result samples* (off by default).

## Limits

Every run is bounded by *Settings > Execution*, in the desktop app and the CLI:

| Limit | Default | When it is reached |
|---|---|---|
| **Query timeout** | 30 seconds | The query is cancelled on the server; the run ends "timed out". |
| **Maximum rows** | 10,000 | Reading stops and the query is cancelled; the run ends "truncated", and the results say so. |
| **Maximum result size** | 64 MB | The same, counted on the values' size. |
| **Lock wait limit** (read-only mode) | 5 seconds | A statement waiting longer for a lock fails with SQL Server's error 1222. |

If the connection is lost during a run, it ends with "The connection to the server was lost. Run
the query again to reconnect." and the next run reconnects by itself.

## Panels

The window has the explorer (with the History panel) on the left, the editor in the middle, the
output (Results, Messages, Execution plan, Comparison) at the bottom, and the analysis panel on
the right. Drag the dividers to resize them; the header's buttons show or hide each panel. If a
panel fails to draw, it says so and offers **Reload panel**; the rest of the window keeps working.

The window opens at a size that fits your screen, centred, and remembers its size and whether it
was maximised.
