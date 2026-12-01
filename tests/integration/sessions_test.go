//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/report"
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

	// Its report (#82) holds the server, the login's write access, the findings, the probe results
	// and the actual plan, validates against the published schema, and holds no credentials.
	if got.Connection == nil || got.Connection.Server == nil || got.Connection.Access == nil {
		t.Fatalf("connection = %+v", got.Connection)
	}
	r := report.Build(got, report.ThisBuild(), time.Now())
	if r.Diagnosis == nil || len(r.Diagnosis.Findings) != len(d.Findings) || len(r.Plans) == 0 || r.Plans[0].Mode != "actual" ||
		r.Connection.WriteAccess == nil || r.Connection.Server.ProductVersion == "" {
		t.Fatalf("report = %+v", r)
	}
	ran := 0
	for _, p := range r.Diagnosis.Probes {
		if p.Ran {
			ran++
		}
	}
	if ran != len(d.ProbeRun.Results) {
		t.Fatalf("report probes ran = %d, want %d", ran, len(d.ProbeRun.Results))
	}
	schemaPath, err := filepath.Abs(filepath.Join("..", "..", "docs", "reports", "session-report.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	schema, err := c.Compile(schemaPath)
	if err != nil {
		t.Fatal(err)
	}
	password := os.Getenv("QRYVANTA_TEST_MSSQL_PASSWORD")
	for _, f := range []report.Format{report.JSON, report.Markdown, report.HTML} {
		var b bytes.Buffer
		if err := report.Write(&b, r, f); err != nil {
			t.Fatal(err)
		}
		if password != "" && strings.Contains(b.String(), password) {
			t.Fatalf("the %s report contains the password", f)
		}
		if f == report.JSON {
			v, err := jsonschema.UnmarshalJSON(&b)
			if err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(v); err != nil {
				t.Fatalf("the report does not validate: %v", err)
			}
		}
	}
}
