# Execute with debugging

**Execute with debugging** (Ctrl+Shift+Enter, or the header's bug button) runs your query as
Execute does, and analyzes it alongside: the findings fill the analysis panel step by step, each
with the evidence behind it. **Analyze** in the analysis panel runs the same analysis without
running the query.

![Execute with debugging on sample query 01, in the light theme: a confirmed finding with metadata and probe evidence, and the query structure showing the INNER JOIN dropping 3 employees](../images/debugging-light.png)

## The steps

The analysis panel shows each step as it runs, done, skipped (with the reason) or failed:

1. **Parse:** the query is parsed. Statements [read-only mode](read-only-mode.md) would refuse
   are reported; batches with syntax errors are not analyzed.
2. **Static rules:** rules that need only the query text: comparisons with NULL, `AND`/`OR`
   precedence, `NOT IN` over a subquery, a `LEFT JOIN` cancelled by the `WHERE` clause, a join
   without a predicate, a `BETWEEN` that misses the last day, `COUNT` that skips NULLs, and more.
3. **Metadata:** with a connection, the catalog of the tables the query names (types,
   nullability, keys, foreign keys). Each finding is checked again with it: some are confirmed,
   some dismissed, and rules that need the catalog run (a join on columns that are not a key, a
   type mismatch, a foreign key the join ignores).
4. **Plan:** with *Include actual plan* (Ctrl+M) on, the plans of the run you just started;
   otherwise an estimated plan, which runs nothing. Plan rules run (estimate gaps, implicit
   conversions, spills, nested loops over many rows), and the plan can confirm findings: a join
   whose output is larger than its input, rows a join dropped.
5. **Probes:** queries that would measure what the findings claim are proposed (below).
6. **Run probes:** the probes you approve run, and confirm or dismiss findings.

Without a connection, only the static rules run. **Stop** cancels the query and the analysis;
the findings reached so far stay.

## Findings

Findings are grouped by severity (Critical, High, Medium, Low, Informational). Each one shows:

- its **rule ID** and a title; the [rule reference](rules.md) explains every rule;
- its **classification**:
  - *Confirmed issue*: the evidence proves it;
  - *Potential issue*: the query may be wrong, depending on data or intent;
  - *Optimization suggestion*: correct, but could be faster or clearer;
- the **evidence**, labelled by kind: *static* (the query text), *metadata* (the catalog), *plan*
  (always marked estimated or actual) or *probe* (a measurement you approved);
- where it is: select it to highlight the SQL it is about in the editor;
- sometimes a **suggested correction**, shown as a diff against your SQL. It is only text:
  Qryvanta never applies or runs it.

A finding is *Confirmed* only with evidence that proves it; Qryvanta never invents row counts,
statistics or plan values, and a value it does not have reads "unavailable".

## Probes

A probe is a read-only query generated from a fixed template that measures what a finding claims,
for example how many rows share each value of a join key, or how many rows find no match.

- Every probe is listed **before anything runs**, with its SQL, its parameters and what it would
  prove.
- Nothing runs until you choose **Run N probes**. The approval is for this analysis only;
  analyze again to run them again.
- Probes run under read-only mode's checks and rolled-back transaction, with the *Probe query
  timeout* (15 seconds by default), at most two at a time, and return at most 10 rows. **Cancel**
  stops them.
- *Maximum probe queries per run* (10 by default; 0 turns probes off) limits how many are
  proposed. Probes over the limit are listed but cannot run.
- A probe that shows the problem makes its findings *Confirmed* ("up to 4 rows per value, 1.75 on
  average"). One that shows none **dismisses** them: dismissed findings are listed under the
  probes with the measurement. A measurement describes today's data; a key or constraint
  guarantees it for good.

## The structure and row counts

Below the findings, **Query structure** draws the query's sources, joins, filters and grouping as
a graph, with the rows each step produced when a plan or a probe measured them. See
[Plans and the query structure](plans-and-structure.md).

## Afterwards

The run and its analysis are saved together as a **debugging session** in the history, with the
findings, evidence, probe results and plans. You can open it later as it was, give it a title and
a note, rerun it, or export it as a report. See [History and reports](history-and-reports.md).

From the command line, `qryvanta-cli diagnose` runs the same analysis: see [the CLI](cli.md).
