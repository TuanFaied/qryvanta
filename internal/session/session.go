// Package session records runs and debugging sessions in the history database
// (internal/storage, architecture D7) and reads them back exactly as recorded.
//
// A run is one execution: its SQL, connection, database, execution policy and limits, outcome,
// timings, row counts and messages. A debugging session is one "Execute with debugging": its run
// (when the query ran), and its diagnosis, recorded as it was: findings with their evidence,
// probes with their results, plans, and the query structure with its row counts. Reopening a
// session recomputes nothing.
//
// What the user's settings forbid is never written: with "store SQL text" off, findings lose the
// SQL their evidence and corrections quote, probes their SQL, and plans and the query structure
// (which quote it) are left out.
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// ErrUnavailable reports that history is off, or its database cannot be used.
var ErrUnavailable = errors.New("history is not available")

// ErrNotFound reports that no session has the ID.
var ErrNotFound = storage.ErrNotFound

// Artifact kinds.
const (
	artifactDiagnosis   = "diagnosis"
	artifactStructure   = "structure"
	artifactConnection  = "connection"
	artifactComparisons = "comparisons"
)

// MaxComparisons is how many comparisons a session keeps; older ones are dropped first.
const MaxComparisons = 20

// Server is the server a session ran on, as it reported itself. It never holds credentials or
// the login.
type Server struct {
	Name           string `json:"name"`
	ProductVersion string `json:"productVersion"`
	ProductLevel   string `json:"productLevel"`
	Edition        string `json:"edition"`
	EngineEdition  int    `json:"engineEdition"`
	Cloud          bool   `json:"cloud"`
}

// ServerOf keeps what a session records of a connection's server information.
func ServerOf(info connection.ServerInfo) *Server {
	return &Server{Name: info.ServerName, ProductVersion: info.ProductVersion, ProductLevel: info.ProductLevel,
		Edition: info.Edition, EngineEdition: info.EngineEdition, Cloud: info.Cloud}
}

// Connection is what a session records about where it ran: the server, and what the login could
// change in the database (D5). Either may be nil when it was not known.
type Connection struct {
	Server *Server                 `json:"server"`
	Access *connection.WriteAccess `json:"access"`
}

// ComparisonSide is one compared result.
type ComparisonSide struct {
	// RunID is the run whose result was compared (empty when it was not a recorded run).
	RunID string `json:"runId"`
	// Title is the tab's title when compared.
	Title     string `json:"title"`
	Rows      int    `json:"rows"`
	Truncated bool   `json:"truncated"`
}

// ComparisonOptions are how two results were compared.
type ComparisonOptions struct {
	Keys    []string          `json:"keys"`
	Columns []string          `json:"columns"`
	Mapping map[string]string `json:"mapping"`
	Strings string            `json:"strings"`
}

// Comparison is a result comparison, as recorded. Its differences hold result values, so they
// are kept only with result samples on (capped like samples); DifferencesKept says so.
type Comparison struct {
	ComparedAt time.Time         `json:"comparedAt"`
	Left       ComparisonSide    `json:"left"`
	Right      ComparisonSide    `json:"right"`
	Options    ComparisonOptions `json:"options"`
	Result     compare.Result    `json:"result"`
	// DifferencesKept is false when the differing rows were left out (result samples off).
	DifferencesKept bool `json:"differencesKept"`
}

// Policy is the execution policy and limits a run used.
type Policy struct {
	ReadOnly       bool `json:"readOnly"`
	TimeoutSeconds int  `json:"timeoutSeconds"`
	MaxRows        int  `json:"maxRows"`
	MaxResultBytes int  `json:"maxResultBytes"`
}

// ResultSetInfo is a result set's shape: its columns and how many rows it had (never the rows).
type ResultSetInfo struct {
	Batch   int      `json:"batch"`
	Columns []string `json:"columns"`
	Rows    int      `json:"rows"`
}

// Run is one execution to record.
type Run struct {
	ID             string
	SessionID      string
	StartedAt      time.Time
	FinishedAt     time.Time
	ConnectionID   string
	ConnectionName string
	Database       string
	SQL            string
	Policy         Policy
	Summary        executor.Summary
	Plans          []executor.Plan
	// Samples are result rows offered for the history's result samples; they are stored only
	// when the user enabled samples, and capped.
	Samples []storage.ResultSet
	// Connection is the server and write access, when known.
	Connection *Connection
}

// Step is one step of a diagnosis, as it ended.
type Step struct {
	Step   string `json:"step"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// PlanDoc is a plan document a diagnosis read.
type PlanDoc struct {
	Mode  string `json:"mode"`
	Batch int    `json:"batch"`
	XML   string `json:"xml"`
}

// Diagnosis is what a debugging session found, as recorded.
type Diagnosis struct {
	Statements   int                         `json:"statements"`
	SyntaxErrors int                         `json:"syntaxErrors"`
	Findings     []diagnostics.Finding       `json:"findings"`
	Dismissed    []instrumentation.Dismissal `json:"dismissed"`
	Probes       []instrumentation.Probe     `json:"probes"`
	Results      []instrumentation.Result    `json:"results"`
	Steps        []Step                      `json:"steps"`
	PlanMode     string                      `json:"planMode,omitempty"`
	Plans        []PlanDoc                   `json:"plans"`
}

// Structure is the query structure and its row counts, as recorded.
type Structure struct {
	Graph   querygraph.Graph `json:"graph"`
	Overlay rowcount.Overlay `json:"overlay"`
}

// Meta identifies a session when recording.
type Meta struct {
	ID             string
	StartedAt      time.Time
	Kind           string
	ConnectionID   string
	ConnectionName string
	Database       string
	SQL            string
	// Connection is the server and write access, when known.
	Connection *Connection
}

// Recorder records and reads sessions. Its store and policy are read on each call, so it
// follows the settings (history turned off, a file moved aside) without being rebuilt.
type Recorder struct {
	store  func() *storage.Store
	policy func() storage.Policy
}

// New creates a recorder.
func New(store func() *storage.Store, policy func() storage.Policy) *Recorder {
	return &Recorder{store: store, policy: policy}
}

func (r *Recorder) open() (*storage.Store, storage.Policy, error) {
	s := r.store()
	if s == nil {
		return nil, storage.Policy{}, ErrUnavailable
	}
	return s, r.policy(), nil
}

// RecordRun stores a run, in its session (created if needed, as a "run" session).
func (r *Recorder) RecordRun(ctx context.Context, run Run) error {
	s, p, err := r.open()
	if err != nil {
		return err
	}
	if err := s.SaveSession(ctx, storage.Session{ID: run.SessionID, StartedAt: run.StartedAt, Kind: storage.KindRun,
		ConnectionID: run.ConnectionID, ConnectionName: run.ConnectionName, Database: run.Database, SQL: run.SQL}, p); err != nil {
		return err
	}
	sets := make([]ResultSetInfo, 0, len(run.Summary.ResultSets))
	for _, rs := range run.Summary.ResultSets {
		cols := make([]string, len(rs.Columns))
		for i, c := range rs.Columns {
			cols[i] = c.Name
		}
		sets = append(sets, ResultSetInfo{Batch: rs.Batch, Columns: cols, Rows: rs.Rows})
	}
	messages := run.Summary.Messages
	if messages == nil {
		messages = []executor.Message{}
	}
	policy, err := json.Marshal(run.Policy)
	if err != nil {
		return err
	}
	msgs, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	setsJSON, err := json.Marshal(sets)
	if err != nil {
		return err
	}
	plans := make([]storage.Plan, 0, len(run.Plans))
	for _, pl := range run.Plans {
		plans = append(plans, storage.Plan{Mode: string(pl.Mode), Batch: pl.Batch, XML: pl.XML})
	}
	if err := s.SaveRun(ctx, storage.Run{
		ID: run.ID, SessionID: run.SessionID, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
		ConnectionID: run.ConnectionID, ConnectionName: run.ConnectionName, Database: run.Database, SQL: run.SQL,
		Outcome: string(run.Summary.Outcome), Error: run.Summary.Error, ElapsedMs: run.Summary.ElapsedMs, Rows: int64(run.Summary.TotalRows),
		Plans: plans, Results: run.Samples, Policy: policy, Messages: msgs, ResultSets: setsJSON,
	}, p); err != nil {
		return err
	}
	return setConnection(ctx, s, run.SessionID, run.Connection)
}

// setConnection records where a session ran (replacing what was recorded before).
func setConnection(ctx context.Context, s *storage.Store, id string, c *Connection) error {
	if c == nil || (c.Server == nil && c.Access == nil) {
		return nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetArtifact(ctx, id, artifactConnection, data, -1)
}

// RecordComparison adds a comparison to a session (which must exist). The differing rows hold
// result values: they are kept only with result samples on, and at most the samples' row cap.
func (r *Recorder) RecordComparison(ctx context.Context, sessionID string, c Comparison) error {
	s, p, err := r.open()
	if err != nil {
		return err
	}
	if _, err := s.Session(ctx, sessionID); err != nil {
		return err
	}
	c.Result.Aligned = nil
	c.DifferencesKept = p.StoreResultSamples
	if !p.StoreResultSamples {
		c.Result.Rows = []compare.RowDiff{}
		dups := make([]compare.DuplicateKey, len(c.Result.DuplicateKeys))
		for i, d := range c.Result.DuplicateKeys {
			d.Key = nil
			dups[i] = d
		}
		c.Result.DuplicateKeys = dups
	} else if limit := p.SampleMaxRows; limit > 0 && len(c.Result.Rows) > limit {
		c.Result.Rows = c.Result.Rows[:limit]
	}
	artifacts, err := s.Artifacts(ctx, sessionID)
	if err != nil {
		return err
	}
	var list []Comparison
	if data, ok := artifacts[artifactComparisons]; ok {
		if err := json.Unmarshal(data, &list); err != nil {
			return fmt.Errorf("session %s comparisons: %w", sessionID, err)
		}
	}
	list = append(list, c)
	if len(list) > MaxComparisons {
		list = list[len(list)-MaxComparisons:]
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.SetArtifact(ctx, sessionID, artifactComparisons, data, -1)
}

// RecordDiagnosis stores (or replaces) a debugging session's diagnosis and query structure.
// Recording again after approved probes ran replaces them with the updated ones.
func (r *Recorder) RecordDiagnosis(ctx context.Context, m Meta, d Diagnosis, st *Structure) error {
	s, p, err := r.open()
	if err != nil {
		return err
	}
	if err := s.SaveSession(ctx, storage.Session{ID: m.ID, StartedAt: m.StartedAt, Kind: storage.KindDebug,
		ConnectionID: m.ConnectionID, ConnectionName: m.ConnectionName, Database: m.Database, SQL: m.SQL}, p); err != nil {
		return err
	}
	if !p.StoreSQLText {
		d = withoutSQL(d)
	}
	data, err := json.Marshal(normalize(d))
	if err != nil {
		return err
	}
	if err := s.SetArtifact(ctx, m.ID, artifactDiagnosis, data, len(d.Findings)); err != nil {
		return err
	}
	if err := setConnection(ctx, s, m.ID, m.Connection); err != nil {
		return err
	}
	// The structure quotes the query's clauses: it is kept only with SQL text.
	if st != nil && p.StoreSQLText {
		data, err := json.Marshal(st)
		if err != nil {
			return err
		}
		if err := s.SetArtifact(ctx, m.ID, artifactStructure, data, -1); err != nil {
			return err
		}
	}
	return nil
}

// normalize replaces nil lists with empty ones, so a stored diagnosis reads back unchanged.
func normalize(d Diagnosis) Diagnosis {
	if d.Findings == nil {
		d.Findings = []diagnostics.Finding{}
	}
	if d.Dismissed == nil {
		d.Dismissed = []instrumentation.Dismissal{}
	}
	if d.Probes == nil {
		d.Probes = []instrumentation.Probe{}
	}
	if d.Results == nil {
		d.Results = []instrumentation.Result{}
	}
	if d.Steps == nil {
		d.Steps = []Step{}
	}
	if d.Plans == nil {
		d.Plans = []PlanDoc{}
	}
	return d
}

// withoutSQL removes the SQL a diagnosis quotes: evidence text, corrections, probe SQL, plans.
func withoutSQL(d Diagnosis) Diagnosis {
	strip := func(fs []diagnostics.Finding) []diagnostics.Finding {
		out := make([]diagnostics.Finding, len(fs))
		for i, f := range fs {
			ev := make([]diagnostics.Evidence, len(f.Evidence))
			for j, e := range f.Evidence {
				if e.Static != nil {
					st := *e.Static
					st.Text = ""
					e.Static = &st
				}
				if e.Probe != nil {
					pr := *e.Probe
					pr.SQL = ""
					e.Probe = &pr
				}
				ev[j] = e
			}
			f.Evidence = ev
			if f.Correction != nil {
				c := *f.Correction
				c.Replacement = ""
				f.Correction = &c
			}
			out[i] = f
		}
		return out
	}
	d.Findings = strip(d.Findings)
	dismissed := make([]instrumentation.Dismissal, len(d.Dismissed))
	for i, x := range d.Dismissed {
		x.Finding = strip([]diagnostics.Finding{x.Finding})[0]
		dismissed[i] = x
	}
	d.Dismissed = dismissed
	probes := make([]instrumentation.Probe, len(d.Probes))
	for i, p := range d.Probes {
		p.SQL = ""
		p.Params = nil
		probes[i] = p
	}
	d.Probes = probes
	d.Plans = nil
	return d
}

// SessionRecord is a session as listed.
type SessionRecord struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	Title          string    `json:"title"`
	Note           string    `json:"note"`
	StartedAt      time.Time `json:"startedAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
	ConnectionID   string    `json:"connectionId"`
	ConnectionName string    `json:"connectionName"`
	Database       string    `json:"database"`
	SQL            string    `json:"sql"`
	// HasSQL is false when the session was recorded without its SQL text.
	HasSQL    bool   `json:"hasSql"`
	Findings  int    `json:"findings"`
	Runs      int    `json:"runs"`
	Outcome   string `json:"outcome"`
	Rows      int64  `json:"rows"`
	ElapsedMs int64  `json:"elapsedMs"`
}

func recordOf(s storage.StoredSession) SessionRecord {
	return SessionRecord{ID: s.ID, Kind: s.Kind, Title: s.Title, Note: s.Note, StartedAt: s.StartedAt, UpdatedAt: s.UpdatedAt,
		ConnectionID: s.ConnectionID, ConnectionName: s.ConnectionName, Database: s.Database, SQL: s.SQL, HasSQL: s.HasSQL,
		Findings: s.Findings, Runs: s.Runs, Outcome: s.Outcome, Rows: s.Rows, ElapsedMs: s.ElapsedMs}
}

// RunRecord is a run as recorded.
type RunRecord struct {
	ID             string             `json:"id"`
	StartedAt      time.Time          `json:"startedAt"`
	FinishedAt     time.Time          `json:"finishedAt"`
	ConnectionID   string             `json:"connectionId"`
	ConnectionName string             `json:"connectionName"`
	Database       string             `json:"database"`
	SQL            string             `json:"sql"`
	HasSQL         bool               `json:"hasSql"`
	Policy         Policy             `json:"policy"`
	Outcome        string             `json:"outcome"`
	Error          string             `json:"error"`
	ElapsedMs      int64              `json:"elapsedMs"`
	Rows           int64              `json:"rows"`
	ResultSets     []ResultSetInfo    `json:"resultSets"`
	Messages       []executor.Message `json:"messages"`
	Plans          []PlanDoc          `json:"plans"`
	Samples        []storage.Sample   `json:"samples"`
}

// Detail is a session with everything recorded for it.
type Detail struct {
	Session SessionRecord `json:"session"`
	Runs    []RunRecord   `json:"runs"`
	// Diagnosis is nil for a plain run.
	Diagnosis *Diagnosis `json:"diagnosis"`
	// Structure is nil when it was not recorded (a plain run, or SQL text not stored).
	Structure *Structure `json:"structure"`
	// Connection is nil when the server was not known.
	Connection *Connection `json:"connection"`
	// Comparisons are the result comparisons recorded with the session, oldest first.
	Comparisons []Comparison `json:"comparisons"`
}

// List returns the sessions matching f, newest first.
func (r *Recorder) List(ctx context.Context, f storage.Filter) ([]SessionRecord, error) {
	s, _, err := r.open()
	if err != nil {
		return nil, err
	}
	stored, err := s.ListSessions(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]SessionRecord, len(stored))
	for i, st := range stored {
		out[i] = recordOf(st)
	}
	return out, nil
}

// Get returns a session as it was recorded.
func (r *Recorder) Get(ctx context.Context, id string) (Detail, error) {
	s, _, err := r.open()
	if err != nil {
		return Detail{}, err
	}
	st, err := s.Session(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Session: recordOf(st), Runs: []RunRecord{}, Comparisons: []Comparison{}}
	runs, err := s.Runs(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	for _, run := range runs {
		rr := RunRecord{ID: run.ID, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, ConnectionID: run.ConnectionID,
			ConnectionName: run.ConnectionName, Database: run.Database, SQL: run.SQL, HasSQL: run.HasSQL, Outcome: run.Outcome,
			Error: run.Error, ElapsedMs: run.ElapsedMs, Rows: run.Rows, ResultSets: []ResultSetInfo{}, Messages: []executor.Message{},
			Plans: []PlanDoc{}, Samples: run.Samples}
		if rr.Samples == nil {
			rr.Samples = []storage.Sample{}
		}
		if err := unmarshal(run.Policy, &rr.Policy); err != nil {
			return Detail{}, fmt.Errorf("run %s policy: %w", run.ID, err)
		}
		if err := unmarshal(run.Messages, &rr.Messages); err != nil {
			return Detail{}, fmt.Errorf("run %s messages: %w", run.ID, err)
		}
		if err := unmarshal(run.ResultSets, &rr.ResultSets); err != nil {
			return Detail{}, fmt.Errorf("run %s result sets: %w", run.ID, err)
		}
		for _, p := range run.Plans {
			rr.Plans = append(rr.Plans, PlanDoc{Mode: p.Mode, Batch: p.Batch, XML: p.XML})
		}
		d.Runs = append(d.Runs, rr)
	}
	artifacts, err := s.Artifacts(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	if data, ok := artifacts[artifactDiagnosis]; ok {
		var diag Diagnosis
		if err := json.Unmarshal(data, &diag); err != nil {
			return Detail{}, fmt.Errorf("session %s diagnosis: %w", id, err)
		}
		d.Diagnosis = &diag
	}
	if data, ok := artifacts[artifactStructure]; ok {
		var st Structure
		if err := json.Unmarshal(data, &st); err != nil {
			return Detail{}, fmt.Errorf("session %s structure: %w", id, err)
		}
		d.Structure = &st
	}
	if data, ok := artifacts[artifactConnection]; ok {
		var c Connection
		if err := json.Unmarshal(data, &c); err != nil {
			return Detail{}, fmt.Errorf("session %s connection: %w", id, err)
		}
		d.Connection = &c
	}
	if data, ok := artifacts[artifactComparisons]; ok {
		if err := json.Unmarshal(data, &d.Comparisons); err != nil {
			return Detail{}, fmt.Errorf("session %s comparisons: %w", id, err)
		}
	}
	return d, nil
}

func unmarshal(data json.RawMessage, v any) error {
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, v)
}

// Delete deletes a session with everything recorded for it.
func (r *Recorder) Delete(ctx context.Context, id string) error {
	s, _, err := r.open()
	if err != nil {
		return err
	}
	return s.DeleteSession(ctx, id)
}

// SetNote sets a session's title and note.
func (r *Recorder) SetNote(ctx context.Context, id, title, note string) error {
	s, _, err := r.open()
	if err != nil {
		return err
	}
	return s.SetNote(ctx, id, title, note)
}

// DetailOf is a debugging session built in memory (not read from the history), as Get would
// return it after recording m, d and st.
func DetailOf(m Meta, d Diagnosis, st *Structure, updated time.Time) Detail {
	d = normalize(d)
	rec := SessionRecord{ID: m.ID, Kind: storage.KindDebug, StartedAt: m.StartedAt, UpdatedAt: updated, ConnectionID: m.ConnectionID,
		ConnectionName: m.ConnectionName, Database: m.Database, SQL: m.SQL, HasSQL: m.SQL != "", Findings: len(d.Findings)}
	return Detail{Session: rec, Runs: []RunRecord{}, Diagnosis: &d, Structure: st, Connection: m.Connection, Comparisons: []Comparison{}}
}
