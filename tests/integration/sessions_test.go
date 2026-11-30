//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
)

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDiagnoseIsRecordedAndReopenedUnchanged: Execute with debugging on scenario 01 (the run,
// then the diagnosis with every probe approved and the actual plan) is one debugging session,
// and reopening it shows the same findings, evidence and probe results.
func TestDiagnoseIsRecordedAndReopenedUnchanged(t *testing.T) {
	core, target, ctx := analysisCore(t)
	sql := readSample(t, "01_employees_without_department.buggy.sql")
	const id = "dbg-scenario-01"

	sum := core.Run(ctx, app.RunOptions{ConnectionID: target.ConnectionID, RunID: id}, executor.Request{SQL: sql, Database: target.Database,
		Limits: core.ExecutionLimits(), Plan: executor.PlanActual}, &executor.Collector{})
	if sum.Outcome != executor.OutcomeSucceeded {
		t.Fatalf("run: %s %s", sum.Outcome, sum.Error)
	}
	d, err := core.Diagnose(ctx, sql, app.DiagnoseOptions{Target: target, SessionID: id, Plan: executor.PlanActual,
		Approve: func(_ context.Context, probes []instrumentation.Probe) ([]string, error) {
			var ids []string
			for _, p := range probes {
				ids = append(ids, p.ID)
			}
			return ids, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if d.ProbeRun == nil || len(d.Findings) == 0 {
		t.Fatalf("diagnosis = %+v", d)
	}

	got, err := core.Sessions().Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Session.Kind != "debug" || got.Session.SQL != sql || len(got.Runs) != 1 || got.Runs[0].Rows != 9 || got.Diagnosis == nil {
		t.Fatalf("session = %+v, runs %d", got.Session, len(got.Runs))
	}
	if a, b := jsonOf(t, got.Diagnosis.Findings), jsonOf(t, d.Findings); a != b {
		t.Fatalf("findings changed:\n got %s\nwant %s", a, b)
	}
	if a, b := jsonOf(t, got.Diagnosis.Results), jsonOf(t, d.ProbeRun.Results); a != b {
		t.Fatalf("probe results changed:\n got %s\nwant %s", a, b)
	}
	// The row-count overlay was recorded with the session, as it was.
	if got.Structure == nil || len(got.Structure.Overlay.Statements) != 1 {
		t.Fatalf("structure = %+v", got.Structure)
	}
	if len(got.Runs[0].Plans) == 0 || got.Diagnosis.PlanMode != "actual" {
		t.Fatalf("plans: run %d, diagnosis mode %q", len(got.Runs[0].Plans), got.Diagnosis.PlanMode)
	}
}
