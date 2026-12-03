# Plans and the query structure

## Execution plans

Qryvanta captures SQL Server's own execution plans and draws them.

- **Show estimated plan** (Ctrl+L) compiles the query without running it.
- **Include actual plan** (Ctrl+M) makes every Execute also capture the plan the server
  actually used, with actual row counts. The query runs as usual, under read-only mode and the
  limits; the plans appear in the **Execution plan** tab, never among the results.

The plan view draws each statement as a tree, from the result on the left to the tables on the
right (or the other way round, with the direction toggle).

- **Operators** show their name, the object they read and their share of the cost. A badge marks
  warnings (an implicit conversion, a missing join predicate, a spill to tempdb, a memory grant
  problem) and, in actual plans, estimates that are far from the actual rows (×factor).
- **Arrows** are as thick as the rows they carry: actual rows in actual plans, estimated rows
  otherwise.
- **Details:** select an operator to see its estimated and actual values side by side. A value
  the plan does not have reads "unavailable", never zero. Predicates that match one condition of
  your query select it in the editor.
- **Navigation:** pick a statement by batch; zoom, fit, **Copy XML** and **Save .sqlplan** (which
  SSMS opens).

Plans are kept in memory for the tab's latest run (up to 32 MB each). Plans also feed the
analysis: see [Execute with debugging](debugging.md#the-steps).

## The query structure

The analysis panel's **Query structure** section draws each statement of the analyzed query as
a graph of its logical steps: the sources and joins, `WHERE`, grouping, `HAVING`, window
functions, the select list, `DISTINCT`, `ORDER BY`, `TOP`, and the output.

- **Logical order, not execution order.** The graph follows how SQL defines the result. The order
  in which the server runs operators is the execution plan.
- **Subqueries, CTEs and derived tables** are boxes you can collapse. A subquery that refers to
  the outer query is marked *correlated*.
- **Editor sync:** selecting a step selects its clause in the editor, and moving the cursor
  selects the step around it.
- **Finding badges** sit on the steps a finding is about. A `LEFT JOIN` cancelled by `WHERE`, for
  example, shows on the filter, the join and the optional side.
- Constructs the graph does not model appear as plain text, never dropped.

## Row counts on the structure

After a debugging run, steps show the rows they produced, so you can see where rows were dropped
or multiplied, and why.

| Label | Source | Trust |
|---|---|---|
| **probe** | A probe you approved measured it: rows a join dropped ("−3 dbo.Employees rows"), a join's fan-out ("×1.50, up to 3 per value"), rows a filter missed. | Highest: measured on the data. |
| **actual** | The actual plan, where an operator maps to the step unambiguously. | Measured during the run. |
| **estimated** | The plan's estimate, prefixed "~". | An estimate, never presented as a measurement. |

A step nothing measured reads "rows unavailable", never 0. The legend says which kind each
number is, and a count updates as each approved probe finishes.
