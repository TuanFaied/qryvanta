package session

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

func fixtureConnection() *Connection {
	return &Connection{
		Server: ServerOf(connection.ServerInfo{ServerName: "SQL1", ProductVersion: "16.0.4135.4", ProductLevel: "RTM", Edition: "Developer Edition (64-bit)",
			EngineEdition: 3, Database: "Sales", Login: "qryvanta_reader"}),
		Access: &connection.WriteAccess{Database: "Sales", Level: connection.AccessReadOnly, Reasons: []connection.AccessReason{}},
	}
}

func TestTheConnectionIsRecordedWithoutTheLogin(t *testing.T) {
	r, _ := recorder(t, allowAll)
	started := time.Now().Truncate(time.Millisecond)
	rn := run(started)
	rn.Connection = fixtureConnection()
	if err := r.RecordRun(ctx, rn); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if asJSON(t, got.Connection) != asJSON(t, fixtureConnection()) {
		t.Fatalf("connection = %s", asJSON(t, got.Connection))
	}
	if s := asJSON(t, got); strings.Contains(s, "qryvanta_reader") {
		t.Fatalf("the login was recorded: %s", s)
	}

	// The diagnosis of the same session keeps the connection when it has none of its own.
	if err := r.RecordDiagnosis(ctx, Meta{ID: "run-1", StartedAt: started, SQL: sql}, diagnosis(), nil); err != nil {
		t.Fatal(err)
	}
	got, _ = r.Get(ctx, "run-1")
	if got.Connection == nil || got.Connection.Server.Name != "SQL1" {
		t.Fatalf("connection after the diagnosis = %s", asJSON(t, got.Connection))
	}
}

func comparison() Comparison {
	return Comparison{
		ComparedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Left:       ComparisonSide{RunID: "run-1", Title: "Buggy", Rows: 9},
		Right:      ComparisonSide{RunID: "run-2", Title: "Fixed", Rows: 12},
		Options:    ComparisonOptions{Keys: []string{"ID"}, Strings: compare.StringsExact},
		Result: compare.Result{Mode: compare.ModeKey, Complete: true, Incomplete: []string{},
			Columns: []compare.ColumnPair{{Left: "ID", Right: "ID", Kind: "exact", Key: true}, {Left: "Name", Right: "Name", Kind: "string"}},
			Summary: compare.Summary{LeftRows: 9, RightRows: 12, Same: 9, Added: 3},
			Rows: []compare.RowDiff{
				{Kind: compare.RowAdded, Key: []executor.Value{float64(10)}, Right: []executor.Value{float64(10), "Jun"}},
				{Kind: compare.RowAdded, Key: []executor.Value{float64(11)}, Right: []executor.Value{float64(11), "Kim"}},
				{Kind: compare.RowAdded, Key: []executor.Value{float64(12)}, Right: []executor.Value{float64(12), "Lee"}},
			},
			DuplicateKeys: []compare.DuplicateKey{{Side: "left", Key: []executor.Value{float64(1)}, Rows: 2}},
			Aligned:       []compare.AlignedRow{{Kind: compare.RowSame, Left: 0, Right: 0}},
		},
	}
}

func TestAComparisonKeepsItsRowsOnlyWithResultSamples(t *testing.T) {
	r, _ := recorder(t, allowAll)
	started := time.Now().Truncate(time.Millisecond)
	if err := r.RecordRun(ctx, run(started)); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordComparison(ctx, "run-1", comparison()); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Comparisons) != 1 {
		t.Fatalf("comparisons = %+v", got.Comparisons)
	}
	c := got.Comparisons[0]
	if c.DifferencesKept || len(c.Result.Rows) != 0 || c.Result.DuplicateKeys[0].Key != nil || c.Result.Aligned != nil {
		t.Fatalf("rows were kept without samples: %s", asJSON(t, c))
	}
	if c.Result.Summary.Added != 3 || c.Left.Title != "Buggy" || c.Options.Keys[0] != "ID" {
		t.Fatalf("comparison = %s", asJSON(t, c))
	}

	samples := allowAll
	samples.StoreResultSamples, samples.SampleMaxRows = true, 2
	r2, _ := recorder(t, samples)
	if err := r2.RecordRun(ctx, run(started)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxComparisons+3; i++ {
		if err := r2.RecordComparison(ctx, "run-1", comparison()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = r2.Get(ctx, "run-1")
	if len(got.Comparisons) != MaxComparisons {
		t.Fatalf("kept %d comparisons, want %d", len(got.Comparisons), MaxComparisons)
	}
	c = got.Comparisons[0]
	if !c.DifferencesKept || len(c.Result.Rows) != 2 || c.Result.Rows[0].Right[1] != "Jun" {
		t.Fatalf("rows with samples (capped at 2) = %s", asJSON(t, c.Result.Rows))
	}
}

func TestAComparisonNeedsItsSession(t *testing.T) {
	r, _ := recorder(t, allowAll)
	if err := r.RecordComparison(ctx, "missing", comparison()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	off := New(func() *storage.Store { return nil }, func() storage.Policy { return allowAll })
	if err := off.RecordComparison(ctx, "run-1", comparison()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestDetailOfMatchesARecordedSession(t *testing.T) {
	started := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	m := Meta{ID: "s1", StartedAt: started, ConnectionID: "c1", ConnectionName: "Fixture", Database: "Sales", SQL: sql, Connection: fixtureConnection()}
	d := DetailOf(m, diagnosis(), structure(), started)
	if d.Session.Kind != storage.KindDebug || !d.Session.HasSQL || d.Session.Findings != 1 || d.Diagnosis == nil || d.Structure == nil ||
		d.Connection == nil || len(d.Runs) != 0 || d.Comparisons == nil {
		t.Fatalf("detail = %s", asJSON(t, d))
	}
}
