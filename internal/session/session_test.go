package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

var ctx = context.Background()

func recorder(t *testing.T, p storage.Policy) (*Recorder, *storage.Store) {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), storage.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return New(func() *storage.Store { return s }, func() storage.Policy { return p }), s
}

var allowAll = storage.Policy{StoreSQLText: true, SampleMaxRows: 50, SampleMaxBytes: 1 << 16}

const sql = "SELECT * FROM dbo.Customers WHERE Region = NULL"

func span(text string) diagnostics.Span {
	i := strings.Index(sql, text)
	return diagnostics.Span{Offset: i, Length: len(text), Line: 1, Column: i + 1}
}

func diagnosis() Diagnosis {
	f := diagnostics.Finding{
		RuleID: "QRY-NULL-001", Title: `"= NULL" is never true`, Explanation: "Use IS NULL.", Severity: diagnostics.SeverityHigh,
		Classification: diagnostics.Confirmed, Span: span("Region = NULL"),
		Evidence: []diagnostics.Evidence{
			{Kind: diagnostics.EvidenceStatic, Summary: "Compares with NULL.", Static: &diagnostics.StaticEvidence{Span: span("Region = NULL"), Text: "Region = NULL"}},
			{Kind: diagnostics.EvidenceMetadata, Summary: "Region allows NULL.", Metadata: &diagnostics.MetadataEvidence{Object: "dbo.Customers", Column: "Region", Property: "nullable", Value: "yes"}},
			{Kind: diagnostics.EvidencePlan, Summary: "Filter.", Plan: &diagnostics.PlanEvidence{NodeID: 2, Operator: "Filter", Property: "rows", Value: "0", Actual: true}},
			{Kind: diagnostics.EvidenceProbe, Summary: "3 NULLs.", Probe: &diagnostics.ProbeEvidence{SQL: "SELECT COUNT_BIG(*) FROM [dbo].[Customers]", Result: "3"}},
		},
		Correction: &diagnostics.Correction{Description: "Use IS NULL.", Span: span("Region = NULL"), Replacement: "Region IS NULL"},
	}
	return Diagnosis{
		Statements: 1,
		Findings:   []diagnostics.Finding{f},
		Dismissed:  []instrumentation.Dismissal{{Finding: f, Reason: "unique today"}},
		Probes:     []instrumentation.Probe{{ID: "p1", Kind: diagnostics.MeasureNulls, Title: "NULLs in Region", SQL: "SELECT COUNT_BIG(*) FROM [dbo].[Customers]", Params: []instrumentation.Param{{Name: "p", Value: "1"}}, Findings: []int{0}}},
		Results:    []instrumentation.Result{{ProbeID: "p1", ElapsedMs: 4, Summary: "3 NULLs (measured).", ShowsProblem: true, Values: map[string]string{"null_rows": "3"}}},
		Steps:      []Step{{Step: "parse", Status: "done", Reason: "1 batch(es), 1 statement(s)."}, {Step: "probes", Status: "waiting", Reason: "1 probe(s) proposed."}},
		PlanMode:   "estimated",
		Plans:      []PlanDoc{{Mode: "estimated", Batch: 0, XML: `<ShowPlanXML StatementText="SELECT *"/>`}},
	}
}

func structure() *Structure {
	nine := 9.0
	return &Structure{
		Graph: querygraph.Graph{Version: 1, Order: "logical", Statements: []querygraph.Statement{{Kind: "select", Span: parser.Span{Length: len(sql)},
			Nodes: []querygraph.Node{{ID: "n1", Kind: "table", Label: "dbo.Customers"}, {ID: "n2", Kind: "output", Label: "Result"}},
			Edges: []querygraph.Edge{{From: "n1", To: "n2", Kind: "rows"}}}}},
		Overlay: rowcount.Overlay{Statements: []rowcount.Statement{{Span: parser.Span{Length: len(sql)}, Steps: []rowcount.Step{
			{Node: "n1", Out: rowcount.Count{Rows: &nine, Source: rowcount.SourceActual, Detail: "Actual plan."}, Changes: []rowcount.Change{}},
			{Node: "n2", Out: rowcount.Count{Detail: "Unavailable."}, Changes: []rowcount.Change{}},
		}}}},
	}
}

func run(started time.Time) Run {
	return Run{
		ID: "run-1", SessionID: "run-1", StartedAt: started, FinishedAt: started.Add(25 * time.Millisecond),
		ConnectionID: "c1", ConnectionName: "Fixture", Database: "Sales", SQL: sql,
		Policy: Policy{ReadOnly: true, TimeoutSeconds: 30, MaxRows: 10000, MaxResultBytes: 64 << 20},
		Summary: executor.Summary{Outcome: executor.OutcomeSucceeded, ElapsedMs: 25, TotalRows: 2,
			ResultSets: []executor.ResultSet{{Index: 0, Batch: 0, Columns: []executor.Column{{Name: "ID", Type: "INT"}, {Name: "Name", Type: "NVARCHAR"}}, Rows: 2}},
			Messages:   []executor.Message{{Kind: "info", Text: "(2 rows affected)"}}},
		Plans:   []executor.Plan{{Mode: executor.PlanActual, Batch: 0, Execution: 1, Statement: 1, XML: "<ShowPlanXML/>"}},
		Samples: []storage.ResultSet{{Columns: []string{"ID", "Name"}, Rows: [][]any{{float64(1), "Ann"}, {float64(2), "Bob"}}}},
	}
}

// asJSON compares values the way the UI and the CLI see them.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestARunAndASessionRoundTripUnchanged(t *testing.T) {
	r, _ := recorder(t, allowAll)
	started := time.Now().Truncate(time.Millisecond)
	if err := r.RecordRun(ctx, run(started)); err != nil {
		t.Fatal(err)
	}
	d, st := diagnosis(), structure()
	if err := r.RecordDiagnosis(ctx, Meta{ID: "run-1", StartedAt: started, ConnectionID: "c1", ConnectionName: "Fixture", Database: "Sales", SQL: sql}, d, st); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	s := got.Session
	if s.Kind != "debug" || s.SQL != sql || !s.HasSQL || s.Findings != 1 || s.Runs != 1 || s.Outcome != "succeeded" || s.Rows != 2 || s.ConnectionName != "Fixture" {
		t.Fatalf("session = %+v", s)
	}
	if asJSON(t, got.Diagnosis) != asJSON(t, d) {
		t.Fatalf("diagnosis changed:\n got %s\nwant %s", asJSON(t, got.Diagnosis), asJSON(t, d))
	}
	if asJSON(t, got.Structure) != asJSON(t, st) {
		t.Fatalf("structure changed:\n got %s\nwant %s", asJSON(t, got.Structure), asJSON(t, st))
	}
	if len(got.Runs) != 1 {
		t.Fatalf("runs = %+v", got.Runs)
	}
	rr := got.Runs[0]
	want := RunRecord{ID: "run-1", StartedAt: started, FinishedAt: started.Add(25 * time.Millisecond), ConnectionID: "c1", ConnectionName: "Fixture",
		Database: "Sales", SQL: sql, HasSQL: true, Policy: Policy{ReadOnly: true, TimeoutSeconds: 30, MaxRows: 10000, MaxResultBytes: 64 << 20},
		Outcome: "succeeded", ElapsedMs: 25, Rows: 2, ResultSets: []ResultSetInfo{{Batch: 0, Columns: []string{"ID", "Name"}, Rows: 2}},
		Messages: []executor.Message{{Kind: "info", Text: "(2 rows affected)"}}, Plans: []PlanDoc{{Mode: "actual", Batch: 0, XML: "<ShowPlanXML/>"}},
		Samples: []storage.Sample{}}
	if asJSON(t, rr) != asJSON(t, want) {
		t.Fatalf("run changed:\n got %s\nwant %s", asJSON(t, rr), asJSON(t, want))
	}
}

func TestRecordingTheDiagnosisFirstThenTheRun(t *testing.T) {
	r, _ := recorder(t, allowAll)
	started := time.Now()
	if err := r.RecordDiagnosis(ctx, Meta{ID: "run-1", StartedAt: started, SQL: sql}, diagnosis(), nil); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordRun(ctx, run(started)); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, "run-1")
	if err != nil || got.Session.Kind != "debug" || got.Session.ConnectionName != "Fixture" || len(got.Runs) != 1 || got.Diagnosis == nil || got.Structure != nil {
		t.Fatalf("detail = %+v (%v)", got, err)
	}
	// Recording the diagnosis again (after probes ran) replaces it.
	d := diagnosis()
	d.Findings = nil
	_ = r.RecordDiagnosis(ctx, Meta{ID: "run-1", StartedAt: started}, d, nil)
	got, _ = r.Get(ctx, "run-1")
	if len(got.Diagnosis.Findings) != 0 || got.Session.Findings != 0 {
		t.Fatalf("diagnosis not replaced: %+v", got.Diagnosis)
	}
}

func TestNoSQLIsRecordedWhenTheSettingIsOff(t *testing.T) {
	r, _ := recorder(t, storage.Policy{StoreSQLText: false})
	started := time.Now()
	_ = r.RecordRun(ctx, run(started))
	_ = r.RecordDiagnosis(ctx, Meta{ID: "run-1", StartedAt: started, SQL: sql}, diagnosis(), structure())
	got, err := r.Get(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	all := asJSON(t, got)
	for _, quoted := range []string{"Region = NULL", "Region IS NULL", "COUNT_BIG", "ShowPlanXML", "SELECT"} {
		if strings.Contains(all, quoted) {
			t.Errorf("%q was recorded: %s", quoted, all)
		}
	}
	if got.Session.HasSQL || got.Structure != nil || len(got.Diagnosis.Plans) != 0 {
		t.Fatalf("detail = %+v", got)
	}
	// What remains is still the diagnosis: rules, evidence summaries, probe results.
	f := got.Diagnosis.Findings[0]
	if f.RuleID != "QRY-NULL-001" || len(f.Evidence) != 4 || f.Evidence[0].Summary != "Compares with NULL." || got.Diagnosis.Results[0].Summary != "3 NULLs (measured)." {
		t.Fatalf("finding = %+v", f)
	}
}

func TestListDeleteAndNote(t *testing.T) {
	r, _ := recorder(t, allowAll)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, q := range []string{"SELECT 1", "SELECT * FROM dbo.Orders", "SELECT * FROM dbo.Customers"} {
		rn := run(base.Add(time.Duration(i) * time.Hour))
		rn.ID, rn.SessionID, rn.SQL = "r"+string(rune('a'+i)), "r"+string(rune('a'+i)), q
		if i == 1 {
			rn.Summary.Outcome, rn.ConnectionName = executor.OutcomeFailed, "Staging"
		}
		if err := r.RecordRun(ctx, rn); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(f storage.Filter) string {
		list, err := r.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range list {
			out = append(out, s.ID)
		}
		return strings.Join(out, ",")
	}
	if got := ids(storage.Filter{}); got != "rc,rb,ra" {
		t.Fatalf("all = %s", got)
	}
	if got := ids(storage.Filter{Text: "dbo."}); got != "rc,rb" {
		t.Fatalf("text = %s", got)
	}
	if got := ids(storage.Filter{Text: "100%_"}); got != "" {
		t.Fatalf("wildcards must be literal: %s", got)
	}
	if got := ids(storage.Filter{Connection: "stag"}); got != "rb" {
		t.Fatalf("connection = %s", got)
	}
	if got := ids(storage.Filter{Outcome: "failed"}); got != "rb" {
		t.Fatalf("outcome = %s", got)
	}
	if got := ids(storage.Filter{From: base.Add(30 * time.Minute), To: base.Add(90 * time.Minute)}); got != "rb" {
		t.Fatalf("dates = %s", got)
	}
	if got := ids(storage.Filter{Limit: 1, Offset: 1}); got != "rb" {
		t.Fatalf("page = %s", got)
	}
	if err := r.SetNote(ctx, "ra", "Smoke test", "Before the release"); err != nil {
		t.Fatal(err)
	}
	if got := ids(storage.Filter{Text: "release"}); got != "ra" {
		t.Fatalf("note search = %s", got)
	}
	if err := r.Delete(ctx, "rb"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, "rb"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted session: %v", err)
	}
	if err := r.Delete(ctx, "rb"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
}

func TestWithoutAStoreEverythingSaysUnavailable(t *testing.T) {
	r := New(func() *storage.Store { return nil }, func() storage.Policy { return allowAll })
	if err := r.RecordRun(ctx, run(time.Now())); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.List(ctx, storage.Filter{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, "x"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
