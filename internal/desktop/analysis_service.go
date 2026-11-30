package desktop

import (
	"context"
	"errors"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/TuanFaied/qryvanta/internal/analyzer"
	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
)

// EventDiagnosis carries the step statuses of a running diagnosis to the frontend.
const EventDiagnosis = "qryvanta:diagnosis"

func init() {
	application.RegisterEvent[DiagnosisEvent](EventDiagnosis)
	application.RegisterEvent[ProbeEvent](EventProbe)
}

// DiagnosisEvent is one step status of a diagnosis ("Execute with debugging"). The frontend drops
// events whose RunID is not the diagnosis it shows.
// EventProbe announces that one approved probe finished, so the row-count overlay can update
// before the whole run ends.
const EventProbe = "qryvanta:probe"

// ProbeEvent names the analysis and the probe that just finished.
type ProbeEvent struct {
	AnalysisID string `json:"analysisId"`
	ProbeID    string `json:"probeId"`
}

type DiagnosisEvent struct {
	RunID  string         `json:"runId"`
	Step   app.Step       `json:"step"`
	Status app.StepStatus `json:"status"`
	Reason string         `json:"reason"`
	// Findings is the number of findings after the step, when it changed them (-1 otherwise).
	Findings int `json:"findings"`
}

// AnalysisService runs the diagnostic rules for the analysis panel. It executes nothing but
// probes the user approved; with a connection it reads catalog metadata for the metadata rules.
type AnalysisService struct {
	core      *app.Core
	emit      func(DiagnosisEvent)
	emitProbe func(ProbeEvent)
	// queries keeps the plans of recent runs, for a diagnosis that uses a run's actual plan.
	queries *QueryService
}

// NewAnalysisService creates the service. Diagnosis events go to every window of the running app.
// Execute with debugging reads the actual plans of runs from queries.
func NewAnalysisService(core *app.Core, queries *QueryService) *AnalysisService {
	s := newAnalysisService(core, func(e DiagnosisEvent) {
		if a := application.Get(); a != nil {
			a.Event.Emit(EventDiagnosis, e)
		}
	})
	s.queries = queries
	s.emitProbe = func(e ProbeEvent) {
		if a := application.Get(); a != nil {
			a.Event.Emit(EventProbe, e)
		}
	}
	return s
}

func newAnalysisService(core *app.Core, emit func(DiagnosisEvent)) *AnalysisService {
	return &AnalysisService{core: core, emit: emit, emitProbe: func(ProbeEvent) {}}
}

// Analysis is the analysis panel's view of a script.
type Analysis struct {
	// ID names the analysis for RunProbes.
	ID string `json:"id"`
	// Available is false when the parser cannot run; Reason says why. Then there are no
	// findings, which is not the same as "no findings".
	Available bool                  `json:"available"`
	Reason    string                `json:"reason"`
	Findings  []diagnostics.Finding `json:"findings"`
	// Failures are rules that failed; the other rules' findings are still listed.
	Failures []analyzer.RuleFailure `json:"failures"`
	// Rules is how many rules ran.
	Rules int `json:"rules"`
	// Statements is how many top-level statements were analyzed.
	Statements int `json:"statements"`
	// SyntaxErrors counts syntax errors; the batches that have them were not analyzed.
	SyntaxErrors int `json:"syntaxErrors"`
	// Metadata says whether keys, types and nullability were checked, and which tables could not be.
	Metadata app.MetadataStatus `json:"metadata"`
	// Probes could confirm or dismiss findings. They are shown in full and run only when the
	// user approves them (RunProbes).
	Probes []instrumentation.Probe `json:"probes"`
	// Steps is the final status of each step of a diagnosis (empty for Analyze).
	Steps []app.StepEvent `json:"steps"`
	// Stopped is true when the diagnosis was cancelled part-way; the findings are those found so far.
	Stopped bool `json:"stopped"`
}

// Analyze runs the rules over sql. connectionID and database select the catalog the metadata
// rules read; with an empty connectionID, or one that is not connected, they are skipped and
// Metadata says so. Lists are never null.
func (s *AnalysisService) Analyze(ctx context.Context, sql, connectionID, database string) Analysis {
	a, err := s.core.Analyze(ctx, sql, app.AnalysisTarget{ConnectionID: connectionID, Database: database})
	if err != nil {
		return Analysis{Reason: err.Error(), Findings: []diagnostics.Finding{}, Failures: []analyzer.RuleFailure{},
			Metadata: app.MetadataStatus{Unresolved: []app.UnresolvedTable{}}, Probes: []instrumentation.Probe{}, Steps: []app.StepEvent{}}
	}
	return Analysis{
		ID:           a.ID,
		Available:    true,
		Findings:     a.Findings,
		Failures:     a.Failures,
		Rules:        a.Rules,
		Statements:   a.Statements,
		SyntaxErrors: a.SyntaxErrors,
		Metadata:     a.Metadata,
		Probes:       a.Probes,
		Steps:        []app.StepEvent{},
	}
}

// QueryStructure is the logical structure of a script for the analysis panel's Structure view.
type QueryStructure struct {
	// Available is false when the parser cannot run; Reason says why.
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	// SyntaxErrors is the number of syntax errors; the batches that have them have no graph.
	SyntaxErrors int              `json:"syntaxErrors"`
	Graph        querygraph.Graph `json:"graph"`
}

// Structure parses sql and returns the logical structure of its queries (clause order, not
// operator order). Spans are UTF-16 offsets into sql, like findings'.
func (s *AnalysisService) Structure(ctx context.Context, sql string) QueryStructure {
	if strings.TrimSpace(sql) == "" {
		return QueryStructure{Available: true, Graph: querygraph.Build(sql, nil)}
	}
	res, err := s.core.Parser().Parse(ctx, sql, parser.Options{Model: true})
	if err != nil {
		return QueryStructure{Reason: err.Error(), Graph: querygraph.Build(sql, nil)}
	}
	return QueryStructure{Available: true, SyntaxErrors: len(res.Diagnostics), Graph: querygraph.Build(sql, res)}
}

// Diagnose runs the debugging flow ("Execute with debugging"): parse and policy, static rules,
// metadata rules, plan rules, and proposed probes, which wait for the user's approval
// (RunProbes). Each step's status is emitted as an EventDiagnosis with runID as it happens.
// Cancelling the call stops the flow; the steps not reached are reported as skipped and the
// findings so far are returned.
//
// plan is "estimated" (compile sql for its plan, without running it), "actual" or empty (no
// plan). "actual" uses the plans of the query run planRunID ("Include actual plan"), waiting for
// it to end; it never runs the query itself, and falls back to an estimated plan when that run
// gave no plan for exactly sql. planRunID, when given, is also the history session the
// diagnosis is recorded in (with that run); without it, the session is runID.
func (s *AnalysisService) Diagnose(ctx context.Context, runID, sql, connectionID, database, plan, planRunID string) Analysis {
	opts := app.DiagnoseOptions{
		Target: app.AnalysisTarget{ConnectionID: connectionID, Database: database},
		Emit: func(e app.StepEvent) {
			n := -1
			if e.Findings != nil {
				n = len(e.Findings)
			}
			s.emit(DiagnosisEvent{RunID: runID, Step: e.Step, Status: e.Status, Reason: e.Reason, Findings: n})
		},
	}
	// The diagnosis is a debugging session in the history: with the query run Execute with
	// debugging started (planRunID), it shares that run's session.
	opts.SessionID = runID
	if planRunID != "" {
		opts.SessionID = planRunID
	}
	switch executor.PlanMode(plan) {
	case executor.PlanEstimated:
		opts.Plan = executor.PlanEstimated
	case executor.PlanActual:
		opts.Plan = executor.PlanEstimated
		if s.queries != nil && planRunID != "" {
			opts.Plans = func(ctx context.Context) []executor.Plan {
				s.queries.waitRun(ctx, planRunID)
				ran, plans := s.queries.runPlans(planRunID)
				if ran != sql {
					return nil
				}
				return plans
			}
		}
	}
	d, err := s.core.Diagnose(ctx, sql, opts)
	stopped := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	if err != nil && !stopped {
		return Analysis{Reason: err.Error(), Findings: []diagnostics.Finding{}, Failures: []analyzer.RuleFailure{},
			Metadata: app.MetadataStatus{Unresolved: []app.UnresolvedTable{}}, Probes: []instrumentation.Probe{}, Steps: d.Steps}
	}
	return Analysis{
		ID:           d.ID,
		Available:    true,
		Findings:     d.Findings,
		Failures:     d.Failures,
		Rules:        d.Rules,
		Statements:   d.Statements,
		SyntaxErrors: d.SyntaxErrors,
		Metadata:     d.Metadata,
		Probes:       d.Probes,
		Steps:        d.Steps,
		Stopped:      stopped,
	}
}

// ProbeRun is the result of running approved probes.
type ProbeRun struct {
	// Error is set when the probes could not run at all (unknown analysis, over budget, not
	// connected); each probe's own failure is in its result.
	Error     string                      `json:"error"`
	Results   []instrumentation.Result    `json:"results"`
	Findings  []diagnostics.Finding       `json:"findings"`
	Dismissed []instrumentation.Dismissal `json:"dismissed"`
}

// RunProbes runs the probes the user approved, by ID, for an analysis. The SQL comes from the
// analysis kept on the server, never from the caller. Cancelling the call cancels every probe.
func (s *AnalysisService) RunProbes(ctx context.Context, analysisID string, probeIDs []string) ProbeRun {
	run, err := s.core.RunProbesNotify(ctx, analysisID, probeIDs, func(r instrumentation.Result) {
		s.emitProbe(ProbeEvent{AnalysisID: analysisID, ProbeID: r.ProbeID})
	})
	if err != nil {
		return ProbeRun{Error: err.Error(), Results: []instrumentation.Result{}, Findings: []diagnostics.Finding{},
			Dismissed: []instrumentation.Dismissal{}}
	}
	return ProbeRun{Results: run.Results, Findings: run.Findings, Dismissed: run.Dismissed}
}

// RowCounts is the row-count overlay of an analysis for the Structure view.
type RowCounts struct {
	// Error is set when the analysis is no longer kept; analyze again.
	Error   string           `json:"error"`
	Overlay rowcount.Overlay `json:"overlay"`
}

// RowCounts returns the rows each logical step of an analysis produced, from its probe results
// (including those of a run in progress) and its plans, with where each count comes from. Steps
// nothing measured are unavailable. The node IDs are those of Structure for the same SQL.
func (s *AnalysisService) RowCounts(analysisID string) RowCounts {
	_, overlay, err := s.core.RowCounts(analysisID)
	if err != nil {
		return RowCounts{Error: err.Error(), Overlay: rowcount.Overlay{Statements: []rowcount.Statement{}}}
	}
	return RowCounts{Overlay: overlay}
}

// ForgetMetadata drops the cached catalog metadata of a connection, so the next analysis reads
// it again. The explorer calls it when it refreshes.
func (s *AnalysisService) ForgetMetadata(connectionID string) {
	s.core.ForgetMetadata(connectionID)
}
