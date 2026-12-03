# User guide

Qryvanta helps you find out why a SQL query returned the rows it did: rows lost by a join, rows
multiplied by one, comparisons with NULL that are never true, `AND`/`OR` mixed up. Every finding
comes with its evidence, and Qryvanta never guesses.

It works with Microsoft SQL Server 2016 and later, and Azure SQL.

1. [Connecting to SQL Server](connecting.md): connections, passwords, encryption, and why to use
   a read-only login
2. [Read-only mode](read-only-mode.md): what it checks, what it guarantees, and what it cannot
3. [Writing and running queries](running-queries.md): the editor, `GO` batches, results,
   messages, limits and files
4. [Execute with debugging](debugging.md): findings, evidence, probes and their approval
5. [Plans and the query structure](plans-and-structure.md): execution plans, the structure
   graph and its row counts
6. [Comparing results](comparing-results.md): what changed between two queries' results
7. [History and reports](history-and-reports.md): sessions, search, rerun, and reports in
   JSON, Markdown and HTML
8. [Settings](settings.md): every setting, its default and its range
9. [The command line](cli.md): `qryvanta-cli`, its commands and exit codes
10. [Diagnostic rules](rules.md): every rule, what it finds, and its evidence

Installing, upgrading and uninstalling are covered in the [README](../../README.md#install).
Security: [SECURITY.md](../../SECURITY.md) and the [threat model](../security/threat-model.md).

## What Qryvanta is not

- **Not a database administration tool.** It does not create, alter or back up databases, and in
  read-only mode it does not change data.
- **Not a query optimizer.** It reads execution plans to find logic errors; a few plan rules
  point out costly patterns, but tuning is not its goal.
- **Not an AI assistant.** Findings come from fixed rules and measured evidence. Nothing is sent
  anywhere but to the databases you connect to.
- **Not a replacement for SSMS or Azure Data Studio.** It runs queries well enough to debug them,
  without the full administration surface of those tools.
