package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/parser/parsertest"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// recordingCore is a connected core with history, a fake runner and a parser that sees one
// SELECT ... WHERE x = NULL (a finding to record).
func recordingCore(t *testing.T) (*Core, string) {
	t.Helper()
	p := parsertest.Fake{Statements: func(sql string) []parser.Statement {
		col := &parser.Expr{Kind: parser.ExprColumn, Parts: []string{"Region"}, Span: parser.Span{Offset: 33, Length: 6, Line: 1, Column: 34}}
		null := &parser.Expr{Kind: parser.ExprLiteral, LiteralType: "null", Span: parser.Span{Offset: 42, Length: 4, Line: 1, Column: 43}}
		where := &parser.Expr{Kind: parser.ExprCompare, Op: "=", Left: col, Right: null, Span: parser.Span{Offset: 33, Length: 13, Line: 1, Column: 34}}
		return []parser.Statement{{Kind: parser.StmtSelect, Span: parser.Span{Length: len(sql), Line: 1, Column: 1},
			Query: &parser.Query{Kind: parser.QuerySelect, Span: parser.Span{Length: len(sql), Line: 1, Column: 1}, Where: where}}}
	}}
	c, err := New(Options{
		ConfigPath:     filepath.Join(t.TempDir(), "config.json"),
		DisableFileLog: true,
		Credentials:    connection.NewMemoryStore(),
		Driver:         nopDriver{},
		Access:         noAccess{},
		Runner:         &fakeRunner{},
		Parser:         p,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	prof, err := c.Connections().Create(connection.Profile{Name: "Fixture", Server: "db", Database: "Sales", Auth: connection.AuthWindows}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Pool().Connect(context.Background(), prof.ID); err != nil {
		t.Fatal(err)
	}
	return c, prof.ID
}

const nullSQL = "SELECT * FROM dbo.Customers WHERE Region = NULL"

func TestRunRecordsTheRunButNoRows(t *testing.T) {
	ctx := context.Background()
	c, conn := recordingCore(t)
	sum := c.Run(ctx, RunOptions{ConnectionID: conn, RunID: "run-1"}, executor.Request{SQL: nullSQL, Limits: c.ExecutionLimits()}, &executor.Collector{})
	if sum.Outcome != executor.OutcomeSucceeded {
		t.Fatalf("summary = %+v", sum)
	}
	d, err := c.Sessions().Get(ctx, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Session.Kind != "run" || d.Session.ConnectionName != "Fixture" || d.Session.Database != "Sales" || d.Session.SQL != nullSQL || d.Diagnosis != nil {
		t.Fatalf("session = %+v", d.Session)
	}
	r := d.Runs[0]
	if r.Outcome != "succeeded" || r.Rows != 1 || !r.Policy.ReadOnly || r.Policy.MaxRows != 10_000 || r.Policy.TimeoutSeconds != 30 ||
		len(r.ResultSets) != 1 || r.ResultSets[0].Rows != 1 || len(r.Samples) != 0 {
		t.Fatalf("run = %+v", r)
	}

	// With result samples on, the first rows are kept.
	cfg := c.Config()
	cfg.History.StoreResultSamples = true
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	_ = c.Run(ctx, RunOptions{ConnectionID: conn, RunID: "run-2"}, executor.Request{SQL: nullSQL, Limits: c.ExecutionLimits()}, &executor.Collector{})
	if d, err = c.Sessions().Get(ctx, "run-2"); err != nil || len(d.Runs) != 1 {
		t.Fatalf("run-2: %+v, %v", d, err)
	}
	if s := d.Runs[0].Samples; len(s) != 1 || s[0].Rows[0][0] != "row-value-must-not-be-logged" {
		t.Fatalf("samples = %+v", s)
	}
}

func TestRunWithoutHistoryStillRuns(t *testing.T) {
	ctx := context.Background()
	c, conn := recordingCore(t)
	cfg := c.Config()
	cfg.History.Enabled = false
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if sum := c.Run(ctx, RunOptions{ConnectionID: conn}, executor.Request{SQL: nullSQL, Limits: c.ExecutionLimits()}, &executor.Collector{}); sum.Outcome != executor.OutcomeSucceeded {
		t.Fatalf("summary = %+v", sum)
	}
	if _, err := c.Sessions().List(ctx, storage.Filter{}); !errors.Is(err, session.ErrUnavailable) {
		t.Fatalf("list: %v", err)
	}
}

func TestDiagnoseRecordsADebuggingSessionWithItsRun(t *testing.T) {
	ctx := context.Background()
	c, conn := recordingCore(t)
	target := AnalysisTarget{ConnectionID: conn, Database: "Sales"}
	// Execute with debugging: the run and the diagnosis share the session ID.
	_ = c.Run(ctx, RunOptions{ConnectionID: conn, RunID: "dbg-1"}, executor.Request{SQL: nullSQL, Limits: c.ExecutionLimits()}, &executor.Collector{})
	d, err := c.Diagnose(ctx, nullSQL, DiagnoseOptions{Target: target, SessionID: "dbg-1"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Sessions().Get(ctx, "dbg-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Session.Kind != "debug" || len(got.Runs) != 1 || got.Diagnosis == nil || got.Structure == nil {
		t.Fatalf("detail = %+v", got)
	}
	if len(got.Diagnosis.Findings) != len(d.Findings) || len(d.Findings) == 0 || got.Diagnosis.Findings[0].RuleID != d.Findings[0].RuleID ||
		got.Session.Findings != len(d.Findings) || len(got.Diagnosis.Steps) != len(d.Steps) {
		t.Fatalf("recorded %+v, diagnosed %+v", got.Diagnosis, d.Findings)
	}

	// Analyze (no session ID) records nothing.
	if _, err := c.Diagnose(ctx, nullSQL, DiagnoseOptions{Target: target}); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.Sessions().List(ctx, storage.Filter{}); len(list) != 1 {
		t.Fatalf("sessions = %d, want 1", len(list))
	}
}
