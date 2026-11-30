package rowcount

import (
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/analyzer"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/plan"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
)

func rows(v float64) *float64 { return &v }

func TestMergePrefersProbeOverActualOverEstimate(t *testing.T) {
	est := Count{Rows: rows(100), Source: SourceEstimated, Detail: "e"}
	act := Count{Rows: rows(12), Source: SourceActual, Detail: "a"}
	probe := Count{Rows: rows(11), Source: SourceProbe, Detail: "p"}
	for _, c := range []struct {
		in   []Count
		want Source
	}{
		{[]Count{est}, SourceEstimated},
		{[]Count{est, act}, SourceActual},
		{[]Count{act, est}, SourceActual},
		{[]Count{est, act, probe}, SourceProbe},
		{[]Count{probe, act}, SourceProbe},
		{[]Count{{Source: SourceProbe, Detail: "no rows"}, est}, SourceEstimated}, // a count without rows never wins
	} {
		if got := Merge(c.in); got.Source != c.want {
			t.Errorf("Merge(%v) = %+v, want %s", c.in, got, c.want)
		}
	}
}

func TestMergeWithNothingIsUnavailable(t *testing.T) {
	for _, in := range [][]Count{nil, {{Source: SourceActual}}} {
		got := Merge(in)
		if got.Available() || got.Rows != nil || got.Source != "" || !strings.HasPrefix(got.Detail, "Unavailable") {
			t.Fatalf("Merge(%v) = %+v, want unavailable (never 0)", in, got)
		}
	}
	// A measured zero is a count, not "unavailable".
	if got := Merge([]Count{{Rows: rows(0), Source: SourceActual}}); !got.Available() || *got.Rows != 0 {
		t.Fatalf("measured zero: %+v", got)
	}
}

// The statement "SELECT * FROM dbo.Employees AS e JOIN dbo.Departments AS d ON d.ID = e.DeptID
// WHERE e.Active = 1", as a graph.
const sql = "SELECT * FROM dbo.Employees AS e JOIN dbo.Departments AS d ON d.ID = e.DeptID WHERE e.Active = 1"

func span(text string) parser.Span {
	i := strings.Index(sql, text)
	return parser.Span{Offset: i, Length: len(text), Line: 1, Column: i + 1}
}

func dspan(text string) diagnostics.Span {
	s := span(text)
	return diagnostics.Span{Offset: s.Offset, Length: s.Length, Line: s.Line, Column: s.Column}
}

func fixture() (*parser.Result, querygraph.Graph) {
	stmt := parser.Span{Length: len(sql), Line: 1, Column: 1}
	res := &parser.Result{Batches: []parser.Batch{{Statements: []parser.Statement{{Kind: parser.StmtSelect, Span: stmt}}}}}
	g := querygraph.Graph{Version: 1, Order: querygraph.OrderLogical, Statements: []querygraph.Statement{{
		Kind: "select", Span: stmt,
		Nodes: []querygraph.Node{
			{ID: "n1", Kind: querygraph.KindTable, Label: "dbo.Employees AS e", Span: span("dbo.Employees AS e"), Object: &parser.ObjectName{Schema: "dbo", Name: "Employees"}, Alias: "e"},
			{ID: "n2", Kind: querygraph.KindTable, Label: "dbo.Departments AS d", Span: span("dbo.Departments AS d"), Object: &parser.ObjectName{Schema: "dbo", Name: "Departments"}, Alias: "d"},
			{ID: "n3", Kind: querygraph.KindJoin, Label: "INNER JOIN", Span: span("dbo.Departments AS d ON d.ID = e.DeptID")},
			{ID: "n4", Kind: querygraph.KindFilter, Label: "WHERE", Span: span("e.Active = 1")},
			{ID: "n5", Kind: querygraph.KindSelect, Label: "SELECT", Span: span("*")},
			{ID: "n6", Kind: querygraph.KindOutput, Label: "Result", Span: stmt},
		},
		Edges: []querygraph.Edge{{From: "n1", To: "n3", Kind: "rows"}, {From: "n2", To: "n3", Kind: "rows"}, {From: "n3", To: "n4", Kind: "rows"},
			{From: "n4", To: "n5", Kind: "rows"}, {From: "n5", To: "n6", Kind: "rows"}},
	}}}
	return res, g
}

func op(id int, physical, logical string, est, act, execs float64, objects []plan.Object, preds []plan.Predicate, children ...*plan.Operator) *plan.Operator {
	o := &plan.Operator{NodeID: id, PhysicalOp: physical, LogicalOp: logical, Estimated: plan.Estimates{Rows: rows(est), Executions: rows(1)},
		Objects: objects, Predicates: preds, Children: children}
	if act >= 0 {
		o.Actual = &plan.Actuals{Rows: rows(act), Executions: rows(execs)}
	}
	return o
}

func clause(text string) *plan.Clause {
	s := span(text)
	return &plan.Clause{Offset: s.Offset, Length: s.Length, Line: 1, Column: s.Column}
}

// employeesPlan: a nested loops join of a scan of e (run once) and a seek of d (run per row),
// whose seek predicate is the ON; the WHERE is applied above the join.
func employeesPlan(actual bool) []analyzer.PlanDoc {
	a := func(v float64) float64 {
		if actual {
			return v
		}
		return -1
	}
	scan := op(2, "Clustered Index Scan", "Clustered Index Scan", 10, a(12), 1, []plan.Object{{Schema: "dbo", Table: "Employees", Alias: "e"}}, nil)
	seek := op(3, "Clustered Index Seek", "Clustered Index Seek", 1, a(9), 12, []plan.Object{{Schema: "dbo", Table: "Departments", Alias: "d"}},
		[]plan.Predicate{{Kind: plan.PredicateSeek, Text: "d.ID = e.DeptID", Clause: clause("d.ID = e.DeptID")}})
	join := op(1, "Nested Loops", "Inner Join", 9, a(9), 1, nil, nil, scan, seek)
	filter := op(0, "Filter", "Filter", 5, a(4), 1, nil, []plan.Predicate{{Kind: plan.PredicateResidual, Text: "e.Active = 1", Clause: clause("e.Active = 1")}}, join)
	p := &plan.Plan{Actual: actual, Statements: []plan.Statement{{Root: filter, Script: &plan.ScriptLink{Batch: 0, Statement: 0, By: "text"}}}}
	return []analyzer.PlanDoc{{Batch: 0, Plan: p}}
}

func stepsOf(t *testing.T, o Overlay) map[string]Step {
	t.Helper()
	if len(o.Statements) != 1 {
		t.Fatalf("statements = %d", len(o.Statements))
	}
	m := map[string]Step{}
	for _, s := range o.Statements[0].Steps {
		m[s.Node] = s
	}
	return m
}

func TestActualPlanCountsMapOnlyUnambiguously(t *testing.T) {
	res, g := fixture()
	s := stepsOf(t, Build(Input{Result: res, Graph: g, Plans: employeesPlan(true)}))
	check := func(node string, want float64, src Source) {
		t.Helper()
		c := s[node].Out
		if !c.Available() || *c.Rows != want || c.Source != src {
			t.Fatalf("%s = %+v, want %v rows (%s)", node, c, want, src)
		}
	}
	check("n1", 12, SourceActual) // the scan of e, run once
	check("n3", 9, SourceActual)  // the join over exactly {e, d}, its seek predicate in the ON
	check("n6", 4, SourceActual)  // the root
	for _, n := range []string{"n2", "n4", "n5"} {
		// d is sought once per employee; WHERE and the select list have no operator of their own
		// here (the filter is the root, counted for the output only).
		if s[n].Out.Available() {
			t.Fatalf("%s should be unavailable: %+v", n, s[n].Out)
		}
	}
	if !strings.Contains(s["n3"].Out.Detail, "Nested Loops (node 1)") {
		t.Fatalf("detail = %q", s["n3"].Out.Detail)
	}
}

func TestEstimatedPlanCountsAreLabelledEstimates(t *testing.T) {
	res, g := fixture()
	s := stepsOf(t, Build(Input{Result: res, Graph: g, Plans: employeesPlan(false)}))
	if c := s["n3"].Out; !c.Available() || *c.Rows != 9 || c.Source != SourceEstimated || !strings.HasPrefix(c.Detail, "Estimated plan") {
		t.Fatalf("join = %+v", c)
	}
}

func TestWherePushedBelowTheJoinRefusesTheJoinCount(t *testing.T) {
	res, g := fixture()
	plans := employeesPlan(true)
	root := plans[0].Plan.Statements[0].Root
	join := root.Children[0]
	// The optimizer applies e.Active = 1 at the scan: the join's rows are then filtered rows.
	join.Children[0].Predicates = []plan.Predicate{{Kind: plan.PredicateResidual, Text: "e.Active = 1", Clause: clause("e.Active = 1")}}
	s := stepsOf(t, Build(Input{Result: res, Graph: g, Plans: plans}))
	if s["n3"].Out.Available() || s["n1"].Out.Available() {
		t.Fatalf("join %+v, scan %+v: both should be unavailable", s["n3"].Out, s["n1"].Out)
	}
}

func TestProbeCountsAndChanges(t *testing.T) {
	res, g := fixture()
	findings := []diagnostics.Finding{
		{RuleID: "QRY-JOIN-005", Title: "INNER JOIN drops rows", Span: dspan("d.ID = e.DeptID")},
		{RuleID: "QRY-JOIN-003", Title: "fan-out", Span: dspan("d.ID = e.DeptID")},
	}
	// Probes carry their measurement; build them the way instrumentation.Plan does.
	unmatched, err := instrumentation.Build(diagnostics.Measurement{Kind: diagnostics.MeasureUnmatched,
		Table: diagnostics.TableRef{Database: "Sales", Schema: "dbo", Name: "Employees"}, Columns: []string{"DeptID"},
		Other: &diagnostics.TableRef{Database: "Sales", Schema: "dbo", Name: "Departments"}, OtherColumns: []string{"ID"}})
	if err != nil {
		t.Fatal(err)
	}
	unmatched.ID, unmatched.Findings = "p1", []int{0}
	fan, err := instrumentation.Build(diagnostics.Measurement{Kind: diagnostics.MeasureFanOut,
		Table: diagnostics.TableRef{Database: "Sales", Schema: "dbo", Name: "Departments"}, Columns: []string{"ID"}})
	if err != nil {
		t.Fatal(err)
	}
	fan.ID, fan.Findings = "p2", []int{1}
	results := []instrumentation.Result{
		{ProbeID: "p1", Summary: "3 of 12 rows have no match.", Values: map[string]string{"total_rows": "12", "unmatched_rows": "3", "null_key_rows": "2"}},
		{ProbeID: "p2", Summary: "up to 4 rows per value.", Values: map[string]string{"key_values": "5", "repeated_values": "2", "max_rows_per_value": "4", "avg_rows_per_value": "1.75"}},
	}
	in := Input{Result: res, Graph: g, Plans: employeesPlan(true), Probes: []instrumentation.Probe{unmatched, fan}, Results: results, Findings: findings}
	s := stepsOf(t, Build(in))

	// The probe's table count wins over the actual plan's.
	if c := s["n1"].Out; *c.Rows != 12 || c.Source != SourceProbe || !strings.Contains(c.Detail, "Probe p1") {
		t.Fatalf("employees = %+v", c)
	}
	ch := s["n3"].Changes
	if len(ch) != 2 || ch[0].Kind != ChangeDropped || ch[0].Label != "−3 dbo.Employees rows" || *ch[0].Rows != 3 ||
		ch[0].Findings[0].RuleID != "QRY-JOIN-005" || ch[1].Kind != ChangeMultiplied || ch[1].Label != "×1.75 (up to 4 per value)" ||
		*ch[1].Factor != 1.75 || ch[1].Findings[0].RuleID != "QRY-JOIN-003" {
		t.Fatalf("join changes = %+v", ch)
	}

	// A failed probe adds nothing; a measurement of zero says so.
	in.Results = []instrumentation.Result{{ProbeID: "p1", Error: "timeout"},
		{ProbeID: "p2", Values: map[string]string{"avg_rows_per_value": "1", "max_rows_per_value": "1"}}}
	s = stepsOf(t, Build(in))
	if c := s["n1"].Out; c.Source != SourceActual {
		t.Fatalf("a failed probe counted: %+v", c)
	}
	if ch := s["n3"].Changes; len(ch) != 1 || ch[0].Label != "No fan-out" {
		t.Fatalf("changes = %+v", ch)
	}
}

func TestEveryStepIsListed(t *testing.T) {
	res, g := fixture()
	o := Build(Input{Result: res, Graph: g})
	if len(o.Statements[0].Steps) != len(g.Statements[0].Nodes) {
		t.Fatalf("steps = %d", len(o.Statements[0].Steps))
	}
	for _, s := range o.Statements[0].Steps {
		if s.Out.Available() || s.Changes == nil {
			t.Fatalf("step %+v: without probes or plans every step is unavailable, with an empty change list", s)
		}
	}
	if o := Build(Input{}); o.Statements == nil || len(o.Statements) != 0 {
		t.Fatalf("empty input: %+v", o)
	}
}
