//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
)

// overlayOf runs the debugging flow (every probe approved, actual plan) on a sample query and
// returns its first statement's graph and row counts, by node.
func overlayOf(t *testing.T, file string) (querygraph.Statement, map[string]rowcount.Step) {
	t.Helper()
	core, target, ctx := analysisCore(t)
	d, err := core.Diagnose(ctx, readSample(t, file), app.DiagnoseOptions{Target: target, Plan: executor.PlanActual,
		Approve: func(_ context.Context, probes []instrumentation.Probe) ([]string, error) {
			var ids []string
			for _, p := range probes {
				if !p.OverBudget {
					ids = append(ids, p.ID)
				}
			}
			return ids, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	graph, overlay, err := core.RowCounts(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Statements) != 1 || len(overlay.Statements) != 1 {
		t.Fatalf("statements: graph %d, overlay %d", len(graph.Statements), len(overlay.Statements))
	}
	steps := map[string]rowcount.Step{}
	for _, s := range overlay.Statements[0].Steps {
		steps[s.Node] = s
	}
	st := graph.Statements[0]
	for _, n := range st.Nodes {
		s := steps[n.ID]
		rows := "unavailable"
		if s.Out.Available() {
			rows = s.Out.Detail
		}
		t.Logf("%s %-10s %-30s %s %v", n.ID, n.Kind, n.Label, rows, s.Changes)
	}
	return st, steps
}

func nodeByLabel(t *testing.T, st querygraph.Statement, kind, label string) querygraph.Node {
	t.Helper()
	for _, n := range st.Nodes {
		if n.Kind == kind && strings.HasPrefix(n.Label, label) {
			return n
		}
	}
	t.Fatalf("no %s node %q", kind, label)
	return querygraph.Node{}
}

// Scenario 01: the INNER JOIN drops 3 of the 12 employees; the overlay shows it at the join.
func TestRowCountsShowDroppedRows(t *testing.T) {
	st, steps := overlayOf(t, "01_employees_without_department.buggy.sql")
	emp := steps[nodeByLabel(t, st, querygraph.KindTable, "dbo.Employees").ID]
	if !emp.Out.Available() || *emp.Out.Rows != 12 || emp.Out.Source != rowcount.SourceProbe {
		t.Fatalf("Employees: %+v, want 12 rows from the probe", emp.Out)
	}
	join := steps[nodeByLabel(t, st, querygraph.KindJoin, "INNER JOIN").ID]
	var dropped *rowcount.Change
	for i, c := range join.Changes {
		if c.Kind == rowcount.ChangeDropped {
			dropped = &join.Changes[i]
		}
	}
	if dropped == nil || *dropped.Rows != 3 || !strings.Contains(dropped.Label, "−3 dbo.Employees rows") ||
		len(dropped.Findings) == 0 || dropped.Findings[0].RuleID != "QRY-JOIN-005" {
		t.Fatalf("join changes: %+v, want 3 dropped Employees rows explained by QRY-JOIN-005", join.Changes)
	}
	// The actual plan measures the join's own rows: 9 employees with a department.
	if !join.Out.Available() || *join.Out.Rows != 9 || join.Out.Source != rowcount.SourceActual {
		t.Fatalf("join rows: %+v, want 9 from the actual plan", join.Out)
	}
	out := steps[nodeByLabel(t, st, querygraph.KindOutput, "Result").ID]
	if !out.Out.Available() || *out.Out.Rows != 9 {
		t.Fatalf("result rows: %+v", out.Out)
	}
}

// Scenario 02: joining items and payments to the same order multiplies rows; the overlay shows
// the factor at the join.
func TestRowCountsShowFanOut(t *testing.T) {
	st, steps := overlayOf(t, "02_one_to_many_fanout.buggy.sql")
	// The factor is on the join that brings in the repeated OrderItems rows.
	var factor *rowcount.Change
	items := nodeByLabel(t, st, querygraph.KindTable, "dbo.OrderItems")
	for _, n := range st.Nodes {
		fed := false
		for _, e := range st.Edges {
			fed = fed || (e.From == items.ID && e.To == n.ID)
		}
		if n.Kind != querygraph.KindJoin || !fed {
			continue
		}
		for i, c := range steps[n.ID].Changes {
			if c.Kind == rowcount.ChangeMultiplied && c.Factor != nil && *c.Factor > 1 {
				factor = &steps[n.ID].Changes[i]
			}
		}
	}
	if factor == nil || !strings.HasPrefix(factor.Label, "×") || len(factor.Findings) == 0 || factor.Findings[0].RuleID != "QRY-JOIN-003" {
		t.Fatalf("no fan-out factor explained by QRY-JOIN-003 on a join")
	}
	// Every step has a count or says it is unavailable; none is a zero stand-in.
	for _, n := range st.Nodes {
		s := steps[n.ID]
		if !s.Out.Available() && (s.Out.Source != "" || !strings.HasPrefix(s.Out.Detail, "Unavailable")) {
			t.Fatalf("%s: %+v", n.ID, s.Out)
		}
	}
}
