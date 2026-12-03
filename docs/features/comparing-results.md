# Comparing results

Compare the result of one query with another's, typically a buggy query against its corrected
version, to see exactly which rows were added, removed or changed.

## In the desktop app

1. Open both queries, each in its own tab, and run at least one.
2. On its result, choose **Compare with…**, and pick the other tab. The dialog can run the other
   tab first (or both again) when read-only mode is on.
3. Under **Match rows**, choose how rows are matched (below). When both queries read the same
   table, Qryvanta suggests its key columns from the catalog; confirm them or pick your own.
4. The **Comparison** tab shows both results side by side, with the differences marked, and a
   summary: rows only on the left, only on the right, changed, and duplicate keys.

The comparison is recorded with the left query's session in the [history](history-and-reports.md).

## How rows are matched

| Mode | When | Reports |
|---|---|---|
| **By key** | You choose key columns. | Rows added, removed, or changed (with the changed columns). A key on several rows of one side is reported as a duplicate key, and those rows are not compared. |
| **Selected columns** | You choose columns, without a key. | Those columns are compared as multisets: which combinations appear more often on one side. |
| **Full rows** | Neither (the default). | Whole rows as multisets, so duplicates count ("3× on the left, 1× on the right"). |

Columns are matched by name, ignoring case; map the ones whose names differ. A column on one
side only is listed and not compared, and the results are then not equal.

## How values compare

Values compare by SQL semantics for their types, not by how they are displayed:

- exact numbers as decimals (`1.0` = `1.00`, and `INT` against `DECIMAL`);
- `FLOAT` and `REAL` as floating point;
- dates and times as instants at their precision; `DATETIMEOFFSET` by the moment (two offsets of
  the same instant are equal); `TIME` as a time of day;
- strings exactly, or ignoring case with **Compare strings ignoring case**. Collations are not
  applied: accents and trailing spaces always count;
- binary by bytes, GUIDs ignoring case, `BIT` as true or false;
- **NULL equals NULL** for the comparison, and the summary says so, since in SQL `NULL = NULL` is
  unknown.

Columns of incompatible types (a number against text, a date against an offset) are named as an
error.

## When a comparison is incomplete

The comparison uses the rows in memory. If either result was cut short by *Maximum rows* or
*Maximum result size*, or holds binary values longer than 512 bytes (compared by their first bytes
and length), the comparison is marked **incomplete** with the reason, and is never reported as
equal. Raise the limit and run again to compare everything.

## From the command line

`qryvanta-cli compare` runs two queries under read-only mode and compares their first result
sets: see [the CLI](cli.md#compare).
