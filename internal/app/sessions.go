package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// Recording runs and debugging sessions in the history (architecture D7, #81). Recording is
// best effort: a run never fails because the history is off or cannot be written.

// Sessions returns the history of runs and debugging sessions.
func (c *Core) Sessions() *session.Recorder { return c.sessions }

// RunOptions identify a recorded run.
type RunOptions struct {
	ConnectionID string
	// SessionID groups the run with a debugging session; empty uses the run's own ID.
	SessionID string
	// RunID names the run; empty generates one.
	RunID string
}

// Run executes like Execute and records the run in the history: its SQL, connection, database,
// policy and limits, outcome, timings, row counts, messages and plans, and result samples when
// the user enabled them. Internal executions (plan capture for a diagnosis, probes) use Execute
// and are not recorded as runs.
func (c *Core) Run(ctx context.Context, o RunOptions, req executor.Request, sink executor.Sink) executor.Summary {
	if o.RunID == "" {
		o.RunID = newID()
	}
	if o.SessionID == "" {
		o.SessionID = o.RunID
	}
	policy := c.HistoryPolicy()
	rec := &recordingSink{inner: sink}
	if policy.StoreResultSamples {
		rec.sampleRows = policy.SampleMaxRows
	}
	started := time.Now()
	sum := c.Execute(ctx, o.ConnectionID, req, rec)
	finished := time.Now()
	if c.HistoryStore() == nil {
		return sum
	}

	name, database := "", req.Database
	if prof, err := c.connections.Get(o.ConnectionID); err == nil {
		name = prof.Name
		if database == "" {
			database = prof.Database
		}
	}
	limits := req.Limits
	run := session.Run{
		ID: o.RunID, SessionID: o.SessionID, StartedAt: started, FinishedAt: finished,
		ConnectionID: o.ConnectionID, ConnectionName: name, Database: database, SQL: req.SQL,
		Policy: session.Policy{ReadOnly: c.ExecutionPolicy().ReadOnly, TimeoutSeconds: int(limits.Timeout / time.Second),
			MaxRows: limits.MaxRows, MaxResultBytes: int(limits.MaxBytes)},
		Summary: sum, Plans: rec.plans, Samples: rec.samples(),
		Connection: c.connectionInfo(ctx, o.ConnectionID, database),
	}
	// The run is over; a cancelled request still gets recorded.
	if err := c.sessions.RecordRun(context.WithoutCancel(ctx), run); err != nil && !errors.Is(err, session.ErrUnavailable) {
		c.log.Warn("the run could not be recorded in the history", "error", err)
	}
	return sum
}

// recordingSink passes everything to the caller's sink and keeps what the history records:
// the plans, and (only when result samples are on) the first rows of each result set.
type recordingSink struct {
	inner      executor.Sink
	plans      []executor.Plan
	sampleRows int
	columns    [][]string
	rows       [][][]any
}

func (s *recordingSink) ResultSet(index int, columns []executor.Column) error {
	if s.sampleRows > 0 {
		names := make([]string, len(columns))
		for i, c := range columns {
			names[i] = c.Name
		}
		for len(s.columns) <= index {
			s.columns = append(s.columns, nil)
			s.rows = append(s.rows, nil)
		}
		s.columns[index] = names
	}
	return s.inner.ResultSet(index, columns)
}

func (s *recordingSink) Rows(index int, rows [][]executor.Value) error {
	if s.sampleRows > 0 && index < len(s.rows) {
		for _, r := range rows {
			if len(s.rows[index]) >= s.sampleRows {
				break
			}
			s.rows[index] = append(s.rows[index], append([]any(nil), r...))
		}
	}
	return s.inner.Rows(index, rows)
}

func (s *recordingSink) Message(m executor.Message) error { return s.inner.Message(m) }

func (s *recordingSink) Plan(p executor.Plan) error {
	s.plans = append(s.plans, p)
	if ps, ok := s.inner.(executor.PlanSink); ok {
		return ps.Plan(p)
	}
	return nil
}

func (s *recordingSink) BatchStart(r executor.BatchRun) error {
	if bs, ok := s.inner.(executor.BatchSink); ok {
		return bs.BatchStart(r)
	}
	return nil
}

func (s *recordingSink) samples() []storage.ResultSet {
	out := make([]storage.ResultSet, 0, len(s.columns))
	for i, cols := range s.columns {
		out = append(out, storage.ResultSet{Columns: cols, Rows: s.rows[i]})
	}
	return out
}

// recordDiagnosis records (or updates) a debugging session's diagnosis and query structure.
func (c *Core) recordDiagnosis(ctx context.Context, rec *analysisRecord, d session.Diagnosis) {
	if rec == nil || rec.sessionID == "" || c.HistoryStore() == nil {
		return
	}
	meta := c.sessionMeta(ctx, rec)
	if err := c.sessions.RecordDiagnosis(context.WithoutCancel(ctx), meta, d, c.structureOf(rec)); err != nil && !errors.Is(err, session.ErrUnavailable) {
		c.log.Warn("the debugging session could not be recorded in the history", "error", err)
	}
}

// structureOf is an analysis's query structure with its row counts (nil without a parse).
func (c *Core) structureOf(rec *analysisRecord) *session.Structure {
	if rec.result == nil {
		return nil
	}
	if g, overlay, err := c.RowCounts(rec.id); err == nil {
		return &session.Structure{Graph: g, Overlay: overlay}
	}
	return &session.Structure{Graph: querygraph.Build(rec.sql, rec.result)}
}

// DiagnosisDetail is a finished Diagnose as a session, built in memory rather than read from the
// history: what "qryvanta-cli diagnose --report" writes, also with the history off. It holds
// the SQL, plans and structure whatever the history's privacy settings, since nothing is stored.
func (c *Core) DiagnosisDetail(ctx context.Context, d *Diagnosis, sql string, opts DiagnoseOptions, started time.Time) session.Detail {
	snap := snapshotOf(d)
	rec := c.analyses.get(d.ID)
	if rec == nil {
		rec = &analysisRecord{id: d.ID, target: opts.Target, sql: sql}
	}
	id := opts.SessionID
	if id == "" {
		id = d.ID
	}
	c.analyses.mu.Lock()
	probe := *rec
	c.analyses.mu.Unlock()
	probe.sessionID, probe.started = id, started
	meta := c.sessionMeta(ctx, &probe)
	return session.DetailOf(meta, snap, c.structureOf(rec), time.Now())
}

// RecordComparison adds a result comparison to the session of the run its left side came from.
// It is best effort, like all recording: an error is logged, and the comparison is still shown.
func (c *Core) RecordComparison(ctx context.Context, sessionID string, cmp session.Comparison) {
	if sessionID == "" || c.HistoryStore() == nil {
		return
	}
	if err := c.sessions.RecordComparison(context.WithoutCancel(ctx), sessionID, cmp); err != nil &&
		!errors.Is(err, session.ErrUnavailable) && !errors.Is(err, session.ErrNotFound) {
		c.log.Warn("the comparison could not be recorded in the history", "error", err)
	}
}

// sessionMeta identifies the debugging session of an analysis.
func (c *Core) sessionMeta(ctx context.Context, rec *analysisRecord) session.Meta {
	meta := session.Meta{ID: rec.sessionID, StartedAt: rec.started, Kind: storage.KindDebug, ConnectionID: rec.target.ConnectionID,
		Database: rec.target.Database, SQL: rec.sql}
	if prof, err := c.connections.Get(rec.target.ConnectionID); err == nil {
		meta.ConnectionName = prof.Name
		if meta.Database == "" {
			meta.Database = prof.Database
		}
	}
	c.analyses.mu.Lock()
	conn := rec.connection
	c.analyses.mu.Unlock()
	if conn == nil {
		conn = c.connectionInfo(ctx, rec.target.ConnectionID, meta.Database)
		c.analyses.mu.Lock()
		rec.connection = conn
		c.analyses.mu.Unlock()
	}
	meta.Connection = conn
	return meta
}

// snapshotOf is a diagnosis as the history records it.
func snapshotOf(d *Diagnosis) session.Diagnosis {
	snap := session.Diagnosis{Statements: d.Statements, SyntaxErrors: d.SyntaxErrors, Findings: d.Findings, Probes: d.Probes,
		PlanMode: string(d.PlanMode)}
	for _, s := range d.Steps {
		snap.Steps = append(snap.Steps, session.Step{Step: string(s.Step), Status: string(s.Status), Reason: s.Reason})
	}
	if d.ProbeRun != nil {
		snap.Results, snap.Dismissed = d.ProbeRun.Results, d.ProbeRun.Dismissed
	}
	for _, p := range d.rawPlans {
		if p.Execution <= 1 {
			snap.Plans = append(snap.Plans, session.PlanDoc{Mode: string(p.Mode), Batch: p.Batch, XML: p.XML})
		}
	}
	return snap
}

// recordDiagnosisOf records a finished (or stopped) Diagnose as a debugging session.
func (c *Core) recordDiagnosisOf(ctx context.Context, d *Diagnosis, sql string, opts DiagnoseOptions, started time.Time) {
	snap := snapshotOf(d)
	rec := c.analyses.get(d.ID)
	if rec == nil {
		// Stopped before the analysis was kept (a parse failure): record what there is.
		rec = &analysisRecord{id: d.ID, target: opts.Target, sql: sql}
	}
	c.analyses.mu.Lock()
	rec.sessionID, rec.started, rec.snapshot = opts.SessionID, started, snap
	c.analyses.mu.Unlock()
	c.recordDiagnosis(ctx, rec, snap)
}

// recordProbeRun updates a debugging session after approved probes ran: the findings they
// confirmed or dismissed, their results, and the row counts they measured.
func (c *Core) recordProbeRun(ctx context.Context, rec *analysisRecord, run ProbeRun) {
	c.analyses.mu.Lock()
	if rec.sessionID == "" {
		c.analyses.mu.Unlock()
		return
	}
	snap := rec.snapshot
	latest := map[string]int{}
	results := append([]instrumentation.Result(nil), snap.Results...)
	for i, r := range results {
		latest[r.ProbeID] = i
	}
	for _, r := range run.Results {
		if i, ok := latest[r.ProbeID]; ok {
			results[i] = r
		} else {
			latest[r.ProbeID] = len(results)
			results = append(results, r)
		}
	}
	snap.Findings, snap.Dismissed, snap.Results = run.Findings, run.Dismissed, results
	steps := make([]session.Step, 0, len(snap.Steps))
	for _, s := range snap.Steps {
		if s.Step == string(StepRunProbes) {
			s.Status, s.Reason = string(StepDone), fmt.Sprintf("%d probe(s) ran; %d finding(s) dismissed.", len(run.Results), len(run.Dismissed))
		}
		if s.Step == string(StepProbes) && s.Status == string(StepWaiting) {
			s.Status = string(StepDone)
		}
		steps = append(steps, s)
	}
	snap.Steps = steps
	rec.snapshot = snap
	c.analyses.mu.Unlock()
	c.recordDiagnosis(ctx, rec, snap)
}
