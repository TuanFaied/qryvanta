# Adding a diagnostic rule

A rule looks for one kind of logic error in a parsed query and reports **findings** with their
evidence (architecture D3). This page walks through adding one. The [rule reference](../features/rules.md)
lists the existing rules; read a similar one before you start.

## 1. Pick an ID and the evidence

- **ID:** `QRY-<AREA>-<NNN>`, the next free number in its area (`NULL`, `LOGIC`, `JOIN`, `PRED`,
  `DATE`, `COUNT`, `PLAN`). A published ID never changes meaning and is never reused. A new area
  is added to the table in `rules.md`.
- **Evidence kinds** the rule may attach, from cheapest to most expensive: `static` (the query
  text), `metadata` (the catalog), `plan` (an estimated or actual plan), `probe` (a measurement
  the user approved). The engine rejects a finding with a kind the rule did not declare.
- **Classification:** *Confirmed* only when the evidence proves the issue (a finding classified
  *Confirmed* without evidence is rejected); otherwise *Potential*, or *Optimization* for a
  correct query that could be better.

Open an issue with the **Diagnostic case** template first: the query, the data, and what is
wrong. It becomes the rule's test case.

## 2. Write the rule

Rules live in `internal/analyzer`, one file per family (`rule_null.go`, `rule_join.go`, …). A rule
is a type with two methods:

```go
// orphanFilter is QRY-PRED-003: <what it finds, in one sentence>.
type orphanFilter struct{}

func (orphanFilter) Info() analyzer.Info {
	return analyzer.Info{
		ID:       "QRY-PRED-003",
		Title:    "…",
		Severity: diagnostics.SeverityMedium,
		Evidence: []diagnostics.EvidenceKind{diagnostics.EvidenceStatic},
	}
}

func (orphanFilter) Check(in *analyzer.Input) ([]diagnostics.Finding, error) {
	var out []diagnostics.Finding
	in.Walk(analyzer.Visitor{Expr: func(e *parser.Expr) {
		// Look at the QueryModel (internal/parser/model.go), never at the SQL text.
		// SpanOf(e.Span) is the finding's position; in.Text(e.Span) its SQL.
	}})
	return out, nil
}
```

- **Read the model, not the text.** `Input` holds the parsed QueryModel. Keywords in comments and
  strings are never statements, and `a OR b AND c` is already `OR(a, AND(b, c))`. Constructs the
  model does not describe are `unsupported`: skip them, never guess.
- **Metadata:** `in.Catalog` resolves table and column names to the catalog (types,
  nullability, keys, foreign keys) when the analysis is connected. A rule that needs it returns
  nothing without it.
- **Plans:** `in.Plans` holds the linked plan statements; values the plan lacks are `nil`, never
  zero. Always say whether a value is estimated or actual.
- **Probes:** a rule never writes SQL. It describes a `diagnostics.Measurement` (`fanOut`,
  `unmatched`, `nulls`, `rangeEnd`), and `internal/instrumentation` turns it into a probe from a
  template. A new kind of measurement needs a new template there, with its own tests.
- **Corrections** are text with a span (`diagnostics.Correction`). They are shown as a diff and
  never applied or run; offer one only when it is certainly what the user meant.
- **Errors and panics** in `Check` are reported as a rule failure and never stop the other rules.

Register the rule in `Builtin()` in `internal/analyzer/analyzer.go`.

## 3. Test it

- **Rule cases** with the real parser, in `internal/app/rules_*_parser_test.go`
  (`runRuleCases`). Each case is a query and the SQL the findings should point at (and the
  correction, and the classification). Include **cases that must not trigger it**: the same
  query written correctly, and look-alikes. Run them with the sidecar:

  ```bash
  QRYVANTA_PARSER_PATH=... go test -tags parser ./internal/app/
  ```

- **Metadata and plan rules:** add cases with a catalog (`internal/analyzer/metadata_parser_test.go`) or a plan
  fixture (`internal/analyzer/plans_test.go`).
- **Scenarios:** if a sample query in `tests/sample_queries` shows the problem, list the rule in
  `manifest.json`. `TestScenarioSuite` (integration) then checks it fires on the buggy query, with
  the classification you expect, and not on the corrected one.

## 4. Document it

Add a section for the ID to [docs/features/rules.md](../features/rules.md):

- what it finds and why it matters;
- an example that triggers it and the corrected query;
- its evidence and how metadata, plans or probes confirm or dismiss it;
- what it does not cover.

`TestBuiltinRules` (`internal/analyzer`) fails when a built-in rule has no section. Add a line to the CHANGELOG.
