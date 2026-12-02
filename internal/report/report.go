// Package report renders a recorded session (internal/session) as a report: JSON, Markdown or
// HTML (architecture D7, "Session reports").
//
// The JSON report is Qryvanta's public contract (architecture 3.1). Its schema is published in
// docs/reports/session-report.schema.json and versioned by SchemaVersion: an additive change
// bumps the minor version; a breaking change bumps the major version and is listed in the
// CHANGELOG. Markdown and HTML are readable renderings of the same Report.
//
// A report holds what the session recorded, and nothing more: no credentials, no connection
// string and no login. Result rows appear only when the history kept result samples, and the
// report says whether it did. Estimated and actual values are kept apart and labelled.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/plan"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
	"github.com/TuanFaied/qryvanta/internal/security"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/version"
)

// SchemaVersion is the version of the JSON report schema ("major.minor").
const SchemaVersion = "1.0"

// Format is a report format.
type Format string

// Report formats.
const (
	JSON     Format = "json"
	Markdown Format = "md"
	HTML     Format = "html"
)

// ParseFormat reads a format name: json, md (or markdown) or html.
func ParseFormat(s string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "json":
		return JSON, nil
	case "md", "markdown":
		return Markdown, nil
	case "html", "htm":
		return HTML, nil
	}
	return "", fmt.Errorf("unknown report format %q (json, md or html)", s)
}

// FormatOfPath is the format a file name's extension names (.json, .md, .html).
func FormatOfPath(path string) (Format, error) {
	i := strings.LastIndex(path, ".")
	if i < 0 || strings.ContainsAny(path[i:], `/\`) {
		return "", fmt.Errorf("%s has no extension: use .json, .md or .html", path)
	}
	return ParseFormat(path[i+1:])
}

// Extension is the file extension of a format, with its dot.
func (f Format) Extension() string {
	switch f {
	case Markdown:
		return ".md"
	case HTML:
		return ".html"
	}
	return ".json"
}

// Generator names the program that wrote a report.
type Generator struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

// Report is a session report. Its JSON form is the published schema.
type Report struct {
	SchemaVersion string    `json:"schemaVersion"`
	Generator     Generator `json:"generator"`
	GeneratedAt   time.Time `json:"generatedAt"`
	Session       Session   `json:"session"`
	Query         Query     `json:"query"`
	Connection    Conn      `json:"connection"`
	Runs          []Run     `json:"runs"`
	// ResultSamples says whether result rows are in the report (Run.Samples).
	ResultSamples ResultSamples `json:"resultSamples"`
	// Diagnosis is null for a plain run.
	Diagnosis *Diagnosis `json:"diagnosis"`
	Plans     []Plan     `json:"plans"`
	// RowCounts is the row-count overlay of the query structure, per statement.
	RowCounts   []RowCountStatement `json:"rowCounts"`
	Comparisons []Comparison        `json:"comparisons"`
}

// Session identifies the session.
type Session struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Note      string    `json:"note"`
	StartedAt time.Time `json:"startedAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Query is the session's SQL. Stored is false when the history kept no SQL text.
type Query struct {
	SQL    string `json:"sql"`
	Stored bool   `json:"stored"`
}

// Conn is where the session ran. It never holds credentials, a connection string or the login.
type Conn struct {
	Name     string `json:"name"`
	Database string `json:"database"`
	// Server is null when it was not recorded.
	Server *Server `json:"server"`
	// WriteAccess is what the login could change in the database (null when not checked).
	WriteAccess *WriteAccess `json:"writeAccess"`
}

// Server is the server as it reported itself.
type Server struct {
	Name           string `json:"name"`
	ProductVersion string `json:"productVersion"`
	ProductLevel   string `json:"productLevel"`
	Edition        string `json:"edition"`
	EngineEdition  int    `json:"engineEdition"`
	Cloud          bool   `json:"cloud"`
}

// WriteAccess is the login's write access in a database: read_only, may_write, can_write or
// unknown. It is guidance, not a guarantee.
type WriteAccess struct {
	Database string         `json:"database"`
	Level    string         `json:"level"`
	Reasons  []AccessReason `json:"reasons"`
	Error    string         `json:"error"`
}

// AccessReason is one permission that allows writing.
type AccessReason struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Run is one execution of the query.
type Run struct {
	ID         string      `json:"id"`
	StartedAt  time.Time   `json:"startedAt"`
	FinishedAt time.Time   `json:"finishedAt"`
	Outcome    string      `json:"outcome"`
	Error      string      `json:"error"`
	ElapsedMs  int64       `json:"elapsedMs"`
	Rows       int64       `json:"rows"`
	Policy     Policy      `json:"policy"`
	ResultSets []ResultSet `json:"resultSets"`
	Messages   []Message   `json:"messages"`
	// Samples are result rows, present only when the history kept result samples.
	Samples []Sample `json:"samples"`
}

// Policy is the execution policy and limits of a run.
type Policy struct {
	ReadOnly       bool `json:"readOnly"`
	TimeoutSeconds int  `json:"timeoutSeconds"`
	MaxRows        int  `json:"maxRows"`
	MaxResultBytes int  `json:"maxResultBytes"`
}

// ResultSet is a result set's shape (never its rows).
type ResultSet struct {
	Batch   int      `json:"batch"`
	Columns []string `json:"columns"`
	Rows    int      `json:"rows"`
}

// Message is a server message.
type Message struct {
	Kind      string `json:"kind"`
	Number    int32  `json:"number"`
	Severity  uint8  `json:"severity"`
	State     uint8  `json:"state"`
	Line      int32  `json:"line"`
	Procedure string `json:"procedure"`
	Text      string `json:"text"`
	Batch     int    `json:"batch"`
}

// Sample is the first rows of a result set, as the history kept them.
type Sample struct {
	ResultSet int      `json:"resultSet"`
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	// Truncated is true when the history kept only part of the result.
	Truncated bool `json:"truncated"`
}

// ResultSamples says whether the report has result rows.
type ResultSamples struct {
	Included bool   `json:"included"`
	Note     string `json:"note"`
}

// Diagnosis is what Execute with debugging found.
type Diagnosis struct {
	Statements   int    `json:"statements"`
	SyntaxErrors int    `json:"syntaxErrors"`
	PlanMode     string `json:"planMode"`
	Steps        []Step `json:"steps"`
	// Findings are ordered by severity, most severe first.
	Findings  []Finding   `json:"findings"`
	Dismissed []Dismissal `json:"dismissed"`
	Probes    []Probe     `json:"probes"`
}

// Step is one step of the diagnosis, as it ended.
type Step struct {
	Step   string `json:"step"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// Span is a place in the query.
type Span struct {
	Offset int `json:"offset"`
	Length int `json:"length"`
	Line   int `json:"line"`
	Column int `json:"column"`
}

// Finding is one thing Qryvanta found, with its evidence.
type Finding struct {
	RuleID         string      `json:"ruleId"`
	Title          string      `json:"title"`
	Explanation    string      `json:"explanation"`
	Severity       string      `json:"severity"`
	Classification string      `json:"classification"`
	Span           Span        `json:"span"`
	Evidence       []Evidence  `json:"evidence"`
	Correction     *Correction `json:"correction"`
}

// Evidence supports a finding. Exactly the object of its kind is set.
type Evidence struct {
	Kind     string            `json:"kind"`
	Summary  string            `json:"summary"`
	Static   *StaticEvidence   `json:"static,omitempty"`
	Metadata *MetadataEvidence `json:"metadata,omitempty"`
	Plan     *PlanEvidence     `json:"plan,omitempty"`
	Probe    *ProbeEvidence    `json:"probe,omitempty"`
}

// StaticEvidence is the SQL text a rule matched.
type StaticEvidence struct {
	Span Span   `json:"span"`
	Text string `json:"text"`
}

// MetadataEvidence is a catalog fact.
type MetadataEvidence struct {
	Object   string `json:"object"`
	Column   string `json:"column"`
	Property string `json:"property"`
	Value    string `json:"value"`
}

// PlanEvidence is a plan property. Actual says whether it was measured (an actual plan) or
// estimated.
type PlanEvidence struct {
	NodeID   int    `json:"nodeId"`
	Operator string `json:"operator"`
	Property string `json:"property"`
	Value    string `json:"value"`
	Actual   bool   `json:"actual"`
}

// ProbeEvidence is a probe's SQL and what it measured.
type ProbeEvidence struct {
	SQL    string `json:"sql"`
	Result string `json:"result"`
}

// Correction is a suggested change to the query.
type Correction struct {
	Description string `json:"description"`
	Span        Span   `json:"span"`
	Replacement string `json:"replacement"`
}

// Dismissal is a finding a probe showed not to apply.
type Dismissal struct {
	Finding Finding `json:"finding"`
	Reason  string  `json:"reason"`
}

// Probe is a measurement Qryvanta proposed. Ran is true when the user approved it and it ran;
// Result is then its result, in full.
type Probe struct {
	ID         string       `json:"id"`
	Kind       string       `json:"kind"`
	Title      string       `json:"title"`
	Proves     string       `json:"proves"`
	SQL        string       `json:"sql"`
	Params     []Param      `json:"params"`
	Findings   []int        `json:"findings"`
	OverBudget bool         `json:"overBudget"`
	Ran        bool         `json:"ran"`
	Result     *ProbeResult `json:"result"`
}

// Param is a probe parameter.
type Param struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ProbeResult is what a probe measured.
type ProbeResult struct {
	ElapsedMs    int64             `json:"elapsedMs"`
	Error        string            `json:"error"`
	Summary      string            `json:"summary"`
	ShowsProblem bool              `json:"showsProblem"`
	Values       map[string]string `json:"values"`
}

// Plan summarizes one recorded plan. Source is "run" (captured by a run) or "diagnosis" (read by
// the diagnosis); Mode is "estimated" or "actual".
type Plan struct {
	Source     string          `json:"source"`
	Mode       string          `json:"mode"`
	Batch      int             `json:"batch"`
	Statements []PlanStatement `json:"statements"`
	// Error is set when the recorded plan could not be read.
	Error string `json:"error"`
}

// PlanStatement summarizes a plan statement.
type PlanStatement struct {
	Text      string           `json:"text"`
	Type      string           `json:"type"`
	Estimated PlanEstimates    `json:"estimated"`
	Actual    *StatementActual `json:"actual"`
	// DegreeOfParallelism is null when the plan does not say.
	DegreeOfParallelism *int          `json:"degreeOfParallelism"`
	Warnings            []PlanWarning `json:"warnings"`
	Operators           int           `json:"operators"`
	// CostliestOperators are the operators with the highest estimated cost of their own
	// (excluding their inputs), at most five.
	CostliestOperators []Operator `json:"costliestOperators"`
	// EstimateGaps are the operators whose actual rows differ much from the estimate (actual
	// plans only).
	EstimateGaps []EstimateGap `json:"estimateGaps"`
}

// PlanEstimates are the optimizer's estimates; null when the plan has none.
type PlanEstimates struct {
	Rows        *float64 `json:"rows"`
	SubtreeCost *float64 `json:"subtreeCost"`
}

// StatementActual is what an actual plan measured for a statement.
type StatementActual struct {
	ElapsedMs *float64 `json:"elapsedMs"`
	CPUMs     *float64 `json:"cpuMs"`
}

// PlanWarning is a plan warning.
type PlanWarning struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// Operator is a plan operator with its estimated and (in actual plans) measured values.
type Operator struct {
	NodeID     int               `json:"nodeId"`
	PhysicalOp string            `json:"physicalOp"`
	LogicalOp  string            `json:"logicalOp"`
	Objects    []string          `json:"objects"`
	Estimated  OperatorEstimates `json:"estimated"`
	Actual     *OperatorActuals  `json:"actual"`
}

// OperatorEstimates are an operator's estimates. Cost is its own estimated cost (its subtree's
// cost minus its inputs').
type OperatorEstimates struct {
	Rows        *float64 `json:"rows"`
	Cost        *float64 `json:"cost"`
	SubtreeCost *float64 `json:"subtreeCost"`
}

// OperatorActuals are an operator's measured values (actual plans).
type OperatorActuals struct {
	Rows         *float64 `json:"rows"`
	Executions   *float64 `json:"executions"`
	ElapsedMs    *float64 `json:"elapsedMs"`
	LogicalReads *float64 `json:"logicalReads"`
}

// EstimateGap is an operator whose actual rows differ much from the estimate.
type EstimateGap struct {
	NodeID        int     `json:"nodeId"`
	PhysicalOp    string  `json:"physicalOp"`
	EstimatedRows float64 `json:"estimatedRows"`
	ActualRows    float64 `json:"actualRows"`
	Factor        float64 `json:"factor"`
	// Under is true when the optimizer under-estimated.
	Under bool `json:"under"`
}

// RowCountStatement is the row counts of one statement's logical steps.
type RowCountStatement struct {
	Batch int            `json:"batch"`
	Line  int            `json:"line"`
	Kind  string         `json:"kind"`
	Steps []RowCountStep `json:"steps"`
}

// RowCountStep is the rows one logical step produced. Rows is null when nothing measured it;
// Source is then empty. Source says whether a count was measured by a probe, measured in an
// actual plan, or estimated.
type RowCountStep struct {
	Node    string           `json:"node"`
	Label   string           `json:"label"`
	Kind    string           `json:"kind"`
	Rows    *float64         `json:"rows"`
	Source  string           `json:"source"`
	Detail  string           `json:"detail"`
	Changes []RowCountChange `json:"changes"`
}

// RowCountChange is a measured change of rows at a step: dropped, multiplied or missed.
type RowCountChange struct {
	Kind   string   `json:"kind"`
	Label  string   `json:"label"`
	Rows   *float64 `json:"rows"`
	Factor *float64 `json:"factor"`
	Source string   `json:"source"`
	Detail string   `json:"detail"`
}

// Comparison is a result comparison recorded with the session.
type Comparison struct {
	ComparedAt      time.Time          `json:"comparedAt"`
	Left            ComparisonSide     `json:"left"`
	Right           ComparisonSide     `json:"right"`
	Mode            string             `json:"mode"`
	Keys            []string           `json:"keys"`
	Mapping         map[string]string  `json:"mapping"`
	Strings         string             `json:"strings"`
	Equal           bool               `json:"equal"`
	Complete        bool               `json:"complete"`
	Incomplete      []string           `json:"incomplete"`
	Columns         []ComparedColumn   `json:"columns"`
	OnlyLeft        []string           `json:"onlyLeft"`
	OnlyRight       []string           `json:"onlyRight"`
	Summary         ComparisonSummary  `json:"summary"`
	Notes           []string           `json:"notes"`
	DifferencesKept bool               `json:"differencesKept"`
	Differences     []ComparisonChange `json:"differences"`
}

// ComparisonSide is one compared result.
type ComparisonSide struct {
	RunID     string `json:"runId"`
	Title     string `json:"title"`
	Rows      int    `json:"rows"`
	Truncated bool   `json:"truncated"`
}

// ComparedColumn is one compared column.
type ComparedColumn struct {
	Left  string `json:"left"`
	Right string `json:"right"`
	Kind  string `json:"kind"`
	Key   bool   `json:"key"`
}

// ComparisonSummary counts a comparison.
type ComparisonSummary struct {
	LeftRows      int `json:"leftRows"`
	RightRows     int `json:"rightRows"`
	Same          int `json:"same"`
	Added         int `json:"added"`
	Removed       int `json:"removed"`
	Changed       int `json:"changed"`
	DuplicateKeys int `json:"duplicateKeys"`
}

// ComparisonChange is one differing row (only when the history kept result samples).
type ComparisonChange struct {
	Kind       string   `json:"kind"`
	Key        []any    `json:"key"`
	Left       []any    `json:"left"`
	Right      []any    `json:"right"`
	Changed    []string `json:"changed"`
	LeftCount  int      `json:"leftCount"`
	RightCount int      `json:"rightCount"`
}

// Build makes the report of a recorded session.
func Build(d session.Detail, gen Generator, now time.Time) Report {
	s := d.Session
	r := Report{
		SchemaVersion: SchemaVersion,
		Generator:     gen,
		GeneratedAt:   now.UTC(),
		Session:       Session{ID: s.ID, Kind: s.Kind, Title: s.Title, Note: s.Note, StartedAt: s.StartedAt.UTC(), UpdatedAt: s.UpdatedAt.UTC()},
		Query:         Query{SQL: s.SQL, Stored: s.HasSQL},
		Connection:    Conn{Name: s.ConnectionName, Database: s.Database},
		Runs:          []Run{},
		Plans:         []Plan{},
		RowCounts:     []RowCountStatement{},
		Comparisons:   []Comparison{},
	}
	if !s.HasSQL {
		r.Query.SQL = ""
	}
	if c := d.Connection; c != nil {
		if sv := c.Server; sv != nil {
			r.Connection.Server = &Server{Name: sv.Name, ProductVersion: sv.ProductVersion, ProductLevel: sv.ProductLevel,
				Edition: sv.Edition, EngineEdition: sv.EngineEdition, Cloud: sv.Cloud}
		}
		if a := c.Access; a != nil {
			wa := &WriteAccess{Database: a.Database, Level: string(a.Level), Reasons: []AccessReason{}, Error: clean(a.Error)}
			for _, x := range a.Reasons {
				wa.Reasons = append(wa.Reasons, AccessReason{Kind: x.Kind, Text: x.Text})
			}
			r.Connection.WriteAccess = wa
		}
	}
	seen := map[string]bool{}
	for _, run := range d.Runs {
		r.Runs = append(r.Runs, runOf(run))
		for _, p := range run.Plans {
			if !seen[p.XML] {
				seen[p.XML] = true
				r.Plans = append(r.Plans, planOf("run", p))
			}
		}
	}
	for _, run := range r.Runs {
		if len(run.Samples) > 0 {
			r.ResultSamples.Included = true
		}
	}
	if r.ResultSamples.Included {
		r.ResultSamples.Note = "Result rows are included as the history kept them: the first rows of each result set only."
	} else {
		r.ResultSamples.Note = "No result rows are included: the history kept no result samples for this session."
	}
	if dg := d.Diagnosis; dg != nil {
		r.Diagnosis = diagnosisOf(*dg)
		for _, p := range dg.Plans {
			if !seen[p.XML] {
				seen[p.XML] = true
				r.Plans = append(r.Plans, planOf("diagnosis", p))
			}
		}
	}
	if st := d.Structure; st != nil {
		r.RowCounts = rowCountsOf(*st)
	}
	for _, c := range d.Comparisons {
		r.Comparisons = append(r.Comparisons, comparisonOf(c))
	}
	return r
}

// clean removes secrets a server or driver message might carry (D10): such text is not the
// user's SQL, so redacting it changes nothing the user wrote.
func clean(s string) string { return security.RedactString(s) }

func runOf(run session.RunRecord) Run {
	out := Run{ID: run.ID, StartedAt: run.StartedAt.UTC(), FinishedAt: run.FinishedAt.UTC(), Outcome: run.Outcome, Error: clean(run.Error),
		ElapsedMs: run.ElapsedMs, Rows: run.Rows,
		Policy:     Policy{ReadOnly: run.Policy.ReadOnly, TimeoutSeconds: run.Policy.TimeoutSeconds, MaxRows: run.Policy.MaxRows, MaxResultBytes: run.Policy.MaxResultBytes},
		ResultSets: []ResultSet{}, Messages: []Message{}, Samples: []Sample{}}
	for _, rs := range run.ResultSets {
		out.ResultSets = append(out.ResultSets, ResultSet{Batch: rs.Batch, Columns: nonNil(rs.Columns), Rows: rs.Rows})
	}
	for _, m := range run.Messages {
		out.Messages = append(out.Messages, messageOf(m))
	}
	for _, s := range run.Samples {
		rows := s.Rows
		if rows == nil {
			rows = [][]any{}
		}
		out.Samples = append(out.Samples, Sample{ResultSet: s.Index, Columns: nonNil(s.Columns), Rows: rows, Truncated: s.Truncated})
	}
	return out
}

func messageOf(m executor.Message) Message {
	return Message{Kind: m.Kind, Number: m.Number, Severity: m.Severity, State: m.State, Line: m.Line, Procedure: m.Procedure,
		Text: clean(m.Text), Batch: m.Batch}
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func spanOf(s diagnostics.Span) Span {
	return Span{Offset: s.Offset, Length: s.Length, Line: s.Line, Column: s.Column}
}

// severityRank orders findings, most severe first.
var severityRank = map[diagnostics.Severity]int{
	diagnostics.SeverityCritical: 0, diagnostics.SeverityHigh: 1, diagnostics.SeverityMedium: 2,
	diagnostics.SeverityLow: 3, diagnostics.SeverityInformational: 4,
}

func findingOf(f diagnostics.Finding) Finding {
	out := Finding{RuleID: f.RuleID, Title: f.Title, Explanation: f.Explanation, Severity: string(f.Severity),
		Classification: string(f.Classification), Span: spanOf(f.Span), Evidence: []Evidence{}}
	for _, e := range f.Evidence {
		ev := Evidence{Kind: string(e.Kind), Summary: e.Summary}
		if e.Static != nil {
			ev.Static = &StaticEvidence{Span: spanOf(e.Static.Span), Text: e.Static.Text}
		}
		if e.Metadata != nil {
			ev.Metadata = &MetadataEvidence{Object: e.Metadata.Object, Column: e.Metadata.Column, Property: e.Metadata.Property, Value: e.Metadata.Value}
		}
		if e.Plan != nil {
			ev.Plan = &PlanEvidence{NodeID: e.Plan.NodeID, Operator: e.Plan.Operator, Property: e.Plan.Property, Value: e.Plan.Value, Actual: e.Plan.Actual}
		}
		if e.Probe != nil {
			ev.Probe = &ProbeEvidence{SQL: e.Probe.SQL, Result: e.Probe.Result}
		}
		out.Evidence = append(out.Evidence, ev)
	}
	if c := f.Correction; c != nil {
		out.Correction = &Correction{Description: c.Description, Span: spanOf(c.Span), Replacement: c.Replacement}
	}
	return out
}

func diagnosisOf(d session.Diagnosis) *Diagnosis {
	out := &Diagnosis{Statements: d.Statements, SyntaxErrors: d.SyntaxErrors, PlanMode: d.PlanMode,
		Steps: []Step{}, Findings: []Finding{}, Dismissed: []Dismissal{}, Probes: []Probe{}}
	for _, s := range d.Steps {
		out.Steps = append(out.Steps, Step{Step: s.Step, Status: s.Status, Reason: s.Reason})
	}
	// Findings are ordered most severe first; order maps a recorded index to the report's, for
	// the probes that refer to findings by index.
	idx := make([]int, len(d.Findings))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		return severityRank[d.Findings[idx[a]].Severity] < severityRank[d.Findings[idx[b]].Severity]
	})
	order := make(map[int]int, len(idx))
	for j, i := range idx {
		order[i] = j
		out.Findings = append(out.Findings, findingOf(d.Findings[i]))
	}
	for _, x := range d.Dismissed {
		out.Dismissed = append(out.Dismissed, Dismissal{Finding: findingOf(x.Finding), Reason: x.Reason})
	}
	results := map[string]instrumentation.Result{}
	for _, r := range d.Results {
		results[r.ProbeID] = r
	}
	for _, p := range d.Probes {
		pr := Probe{ID: p.ID, Kind: string(p.Kind), Title: p.Title, Proves: p.Proves, SQL: p.SQL, Params: []Param{},
			Findings: []int{}, OverBudget: p.OverBudget}
		for _, x := range p.Params {
			pr.Params = append(pr.Params, Param{Name: x.Name, Value: x.Value})
		}
		for _, i := range p.Findings {
			if j, ok := order[i]; ok {
				pr.Findings = append(pr.Findings, j)
			}
		}
		if res, ok := results[p.ID]; ok {
			values := res.Values
			if values == nil {
				values = map[string]string{}
			}
			pr.Ran = true
			pr.Result = &ProbeResult{ElapsedMs: res.ElapsedMs, Error: clean(res.Error), Summary: res.Summary, ShowsProblem: res.ShowsProblem, Values: values}
		}
		out.Probes = append(out.Probes, pr)
	}
	return out
}

func planOf(source string, doc session.PlanDoc) Plan {
	out := Plan{Source: source, Mode: doc.Mode, Batch: doc.Batch, Statements: []PlanStatement{}}
	p, err := plan.Parse(strings.NewReader(doc.XML), 0)
	if err != nil {
		out.Error = "The recorded plan could not be read: " + err.Error()
		return out
	}
	for _, st := range p.Statements {
		ps := PlanStatement{Text: st.Text, Type: st.Type, Estimated: PlanEstimates{Rows: st.EstimatedRows, SubtreeCost: st.SubtreeCost},
			DegreeOfParallelism: st.DegreeOfParallelism, Warnings: []PlanWarning{}, CostliestOperators: []Operator{}, EstimateGaps: []EstimateGap{}}
		if p.Actual && (st.ElapsedMs != nil || st.CPUMs != nil) {
			ps.Actual = &StatementActual{ElapsedMs: st.ElapsedMs, CPUMs: st.CPUMs}
		}
		for _, w := range st.Warnings {
			ps.Warnings = append(ps.Warnings, PlanWarning{Kind: w.Kind, Text: w.Text})
		}
		var ops []Operator
		var walk func(o *plan.Operator)
		walk = func(o *plan.Operator) {
			if o == nil {
				return
			}
			ops = append(ops, operatorOf(o))
			for _, w := range o.Warnings {
				ps.Warnings = append(ps.Warnings, PlanWarning{Kind: w.Kind, Text: fmt.Sprintf("%s (node %d): %s", o.PhysicalOp, o.NodeID, w.Text)})
			}
			if g, ok := plan.EstimateGap(o); ok && g.Big {
				ps.EstimateGaps = append(ps.EstimateGaps, EstimateGap{NodeID: o.NodeID, PhysicalOp: o.PhysicalOp, EstimatedRows: round(g.EstimatedRows),
					ActualRows: g.ActualRows, Factor: round(g.Factor), Under: g.Under})
			}
			for _, c := range o.Children {
				walk(c)
			}
		}
		walk(st.Root)
		ps.Operators = len(ops)
		sort.SliceStable(ops, func(i, j int) bool { return costOf(ops[i]) > costOf(ops[j]) })
		for _, o := range ops {
			if len(ps.CostliestOperators) == 5 || o.Estimated.Cost == nil {
				break
			}
			ps.CostliestOperators = append(ps.CostliestOperators, o)
		}
		out.Statements = append(out.Statements, ps)
	}
	return out
}

func costOf(o Operator) float64 {
	if o.Estimated.Cost == nil {
		return -1
	}
	return *o.Estimated.Cost
}

// round keeps 4 decimal places, so derived numbers render the same on every platform.
func round(v float64) float64 { return math.Round(v*1e4) / 1e4 }

func operatorOf(o *plan.Operator) Operator {
	out := Operator{NodeID: o.NodeID, PhysicalOp: o.PhysicalOp, LogicalOp: o.LogicalOp, Objects: []string{},
		Estimated: OperatorEstimates{Rows: o.Estimated.Rows, SubtreeCost: o.Estimated.SubtreeCost}}
	if o.Estimated.SubtreeCost != nil {
		own := *o.Estimated.SubtreeCost
		for _, c := range o.Children {
			if c != nil && c.Estimated.SubtreeCost != nil {
				own -= *c.Estimated.SubtreeCost
			}
		}
		own = round(math.Max(own, 0))
		out.Estimated.Cost = &own
	}
	if a := o.Actual; a != nil {
		out.Actual = &OperatorActuals{Rows: a.Rows, Executions: a.Executions, ElapsedMs: a.ElapsedMs, LogicalReads: a.LogicalReads}
	}
	for _, ob := range o.Objects {
		parts := []string{}
		for _, p := range []string{ob.Database, ob.Schema, ob.Table} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		name := strings.Join(parts, ".")
		if ob.Index != "" {
			name += " (" + ob.Index + ")"
		}
		if name != "" {
			out.Objects = append(out.Objects, name)
		}
	}
	return out
}

func rowCountsOf(st session.Structure) []RowCountStatement {
	out := []RowCountStatement{}
	for _, gs := range st.Graph.Statements {
		rs := RowCountStatement{Batch: gs.Batch, Line: gs.Span.Line, Kind: gs.Kind, Steps: []RowCountStep{}}
		var overlay *rowcount.Statement
		for i := range st.Overlay.Statements {
			o := &st.Overlay.Statements[i]
			if o.Batch == gs.Batch && o.Span == gs.Span {
				overlay = o
				break
			}
		}
		steps := map[string]rowcount.Step{}
		if overlay != nil {
			for _, s := range overlay.Steps {
				steps[s.Node] = s
			}
		}
		for _, n := range gs.Nodes {
			s, ok := steps[n.ID]
			if !ok {
				continue
			}
			step := RowCountStep{Node: n.ID, Label: n.Label, Kind: n.Kind, Rows: s.Out.Rows, Source: string(s.Out.Source), Detail: s.Out.Detail,
				Changes: []RowCountChange{}}
			for _, c := range s.Changes {
				step.Changes = append(step.Changes, RowCountChange{Kind: c.Kind, Label: c.Label, Rows: c.Rows, Factor: c.Factor,
					Source: string(c.Source), Detail: c.Detail})
			}
			rs.Steps = append(rs.Steps, step)
		}
		if len(rs.Steps) > 0 {
			out = append(out, rs)
		}
	}
	return out
}

func comparisonOf(c session.Comparison) Comparison {
	res := c.Result
	mapping := c.Options.Mapping
	if mapping == nil {
		mapping = map[string]string{}
	}
	out := Comparison{
		ComparedAt: c.ComparedAt.UTC(),
		Left:       ComparisonSide{RunID: c.Left.RunID, Title: c.Left.Title, Rows: c.Left.Rows, Truncated: c.Left.Truncated},
		Right:      ComparisonSide{RunID: c.Right.RunID, Title: c.Right.Title, Rows: c.Right.Rows, Truncated: c.Right.Truncated},
		Mode:       res.Mode, Keys: nonNil(c.Options.Keys), Mapping: mapping, Strings: c.Options.Strings,
		Equal: res.Equal, Complete: res.Complete, Incomplete: nonNil(res.Incomplete), Columns: []ComparedColumn{},
		OnlyLeft: nonNil(res.OnlyLeft), OnlyRight: nonNil(res.OnlyRight), Notes: nonNil(res.Notes),
		Summary: ComparisonSummary{LeftRows: res.Summary.LeftRows, RightRows: res.Summary.RightRows, Same: res.Summary.Same,
			Added: res.Summary.Added, Removed: res.Summary.Removed, Changed: res.Summary.Changed, DuplicateKeys: res.Summary.DuplicateKeys},
		DifferencesKept: c.DifferencesKept, Differences: []ComparisonChange{},
	}
	if out.Strings == "" {
		out.Strings = compare.StringsExact
	}
	for _, col := range res.Columns {
		out.Columns = append(out.Columns, ComparedColumn{Left: col.Left, Right: col.Right, Kind: col.Kind, Key: col.Key})
	}
	if c.DifferencesKept {
		for _, d := range res.Rows {
			out.Differences = append(out.Differences, ComparisonChange{Kind: d.Kind, Key: nonNil(d.Key), Left: d.Left, Right: d.Right,
				Changed: nonNil(d.Changed), LeftCount: d.LeftCount, RightCount: d.RightCount})
		}
	}
	return out
}

// Write renders a report in a format.
func Write(w io.Writer, r Report, f Format) error {
	switch f {
	case JSON:
		return writeJSON(w, r)
	case Markdown:
		return writeMarkdown(w, r)
	case HTML:
		return writeHTML(w, r)
	}
	return fmt.Errorf("unknown report format %q", f)
}

func writeJSON(w io.Writer, r Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(true)
	return enc.Encode(r)
}

// ThisBuild names the running build of Qryvanta as a report's generator.
func ThisBuild() Generator {
	v := version.Get()
	return Generator{Name: "Qryvanta", Version: v.Version, Commit: v.Commit}
}
