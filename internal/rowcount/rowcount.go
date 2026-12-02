// Package rowcount puts measured row counts on the query structure graph (internal/querygraph):
// how many rows each logical step produced, and where rows were dropped or multiplied, so the
// user sees at which step a result went wrong (architecture D9).
//
// Counts come from three sources, in order of trust:
//
//  1. probe results (D4): rows of a source table, rows an inner join drops, rows per join value,
//     rows a BETWEEN end misses;
//  2. actual plan rows, for operators that map unambiguously to a step (D6);
//  3. estimated plan rows, always labelled as estimates.
//
// A step no source measures is "unavailable": its count is absent (nil), never zero and never
// interpolated from its neighbours.
package rowcount

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/TuanFaied/qryvanta/internal/analyzer"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/plan"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
)

// Source says where a count comes from.
type Source string

// Sources, most trusted first.
const (
	SourceProbe     Source = "probe"
	SourceActual    Source = "actual"
	SourceEstimated Source = "estimated"
)

// trust orders sources: a lower number wins.
var trust = map[Source]int{SourceProbe: 0, SourceActual: 1, SourceEstimated: 2}

// Count is the rows a step produced. Rows is nil when no source measured it ("unavailable");
// Detail then says so.
type Count struct {
	Rows   *float64 `json:"rows"`
	Source Source   `json:"source,omitempty"`
	// Detail says where the count comes from (the probe or the plan operator), or why it is
	// unavailable.
	Detail string `json:"detail"`
}

// Available reports whether the count was measured or estimated.
func (c Count) Available() bool { return c.Rows != nil }

// Change kinds.
const (
	ChangeDropped    = "dropped"    // rows an inner join drops (unmatched-rows probe)
	ChangeMultiplied = "multiplied" // rows a join multiplies (rows-per-value probe)
	ChangeMissed     = "missed"     // rows a filter misses (BETWEEN end probe)
)

// Change is a measured change of rows at a step, with the findings it explains.
type Change struct {
	Kind string `json:"kind"`
	// Label is short, for the graph: "−3 dbo.Employees rows", "×1.75".
	Label  string   `json:"label"`
	Rows   *float64 `json:"rows,omitempty"`
	Factor *float64 `json:"factor,omitempty"`
	Source Source   `json:"source"`
	// Detail is the measurement in words.
	Detail   string       `json:"detail"`
	Findings []FindingRef `json:"findings"`
}

// FindingRef names a finding a change explains.
type FindingRef struct {
	RuleID string           `json:"ruleId"`
	Title  string           `json:"title"`
	Span   diagnostics.Span `json:"span"`
}

// Step is the overlay of one graph node.
type Step struct {
	Node    string   `json:"node"`
	Out     Count    `json:"out"`
	Changes []Change `json:"changes"`
}

// Statement is the overlay of one graph statement, matched by batch and span.
type Statement struct {
	Batch int         `json:"batch"`
	Span  parser.Span `json:"span"`
	Steps []Step      `json:"steps"`
}

// Overlay is the row counts of every graph statement.
type Overlay struct {
	Statements []Statement `json:"statements"`
}

// Input is what the overlay is built from. Plans must be linked to Result (analyzer.LinkPlans).
// Findings are the ones the probes were planned from (Probe.Findings indexes them).
type Input struct {
	Result   *parser.Result
	Graph    querygraph.Graph
	Plans    []analyzer.PlanDoc
	Probes   []instrumentation.Probe
	Results  []instrumentation.Result
	Findings []diagnostics.Finding
}

const unavailable = "Unavailable: no probe or plan operator measures this step."

// Build returns the overlay of every statement of in.Graph.
func Build(in Input) Overlay {
	out := Overlay{Statements: []Statement{}}
	for si := range in.Graph.Statements {
		gst := &in.Graph.Statements[si]
		cands := map[string][]Count{}
		changes := map[string][]Change{}
		probeCounts(in, gst, cands, changes)
		for _, p := range plansOf(in, gst) {
			planCounts(gst, p.st, p.actual, cands)
		}
		st := Statement{Batch: gst.Batch, Span: gst.Span, Steps: make([]Step, 0, len(gst.Nodes))}
		for _, n := range gst.Nodes {
			ch := changes[n.ID]
			if ch == nil {
				ch = []Change{}
			}
			st.Steps = append(st.Steps, Step{Node: n.ID, Out: Merge(cands[n.ID]), Changes: ch})
		}
		out.Statements = append(out.Statements, st)
	}
	return out
}

// Merge picks the most trusted available count: probe over actual plan over estimate. With none,
// the count is unavailable.
func Merge(cands []Count) Count {
	best := Count{Detail: unavailable}
	for _, c := range cands {
		if !c.Available() {
			continue
		}
		if !best.Available() || trust[c.Source] < trust[best.Source] {
			best = c
		}
	}
	return best
}

func ptr(v float64) *float64 { return &v }

// fmtRows formats a row count: whole numbers as integers, others with one decimal.
func fmtRows(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func covers(outer parser.Span, inner diagnostics.Span) bool {
	return inner.Offset >= outer.Offset && inner.Offset+inner.Length <= outer.Offset+outer.Length
}

// nodeCovering is the node of kind (any kind when empty) with the smallest span covering span.
func nodeCovering(st *querygraph.Statement, span diagnostics.Span, kind string) *querygraph.Node {
	var best *querygraph.Node
	for i := range st.Nodes {
		n := &st.Nodes[i]
		if (kind == "" || n.Kind == kind) && covers(n.Span, span) && (best == nil || n.Span.Length < best.Span.Length) {
			best = n
		}
	}
	return best
}

// tableNode is the one table source naming t, or nil when none or several do.
func tableNode(st *querygraph.Statement, t diagnostics.TableRef) *querygraph.Node {
	var found *querygraph.Node
	for i := range st.Nodes {
		n := &st.Nodes[i]
		if n.Kind != querygraph.KindTable || n.Object == nil || !strings.EqualFold(n.Object.Name, t.Name) {
			continue
		}
		if n.Object.Schema != "" && t.Schema != "" && !strings.EqualFold(n.Object.Schema, t.Schema) {
			continue
		}
		if found != nil {
			return nil // a self-join: the measurement cannot tell the two apart
		}
		found = n
	}
	return found
}

// joinOf is the join a node feeds directly, or nil.
func joinOf(st *querygraph.Statement, id string) *querygraph.Node {
	for _, e := range st.Edges {
		if e.From != id || e.Kind != querygraph.EdgeRows {
			continue
		}
		for i := range st.Nodes {
			if st.Nodes[i].ID == e.To && st.Nodes[i].Kind == querygraph.KindJoin {
				return &st.Nodes[i]
			}
		}
	}
	return nil
}

func display(t diagnostics.TableRef) string { return t.Schema + "." + t.Name }

// probeCounts adds the counts and changes probe results show.
func probeCounts(in Input, st *querygraph.Statement, cands map[string][]Count, changes map[string][]Change) {
	byID := map[string]instrumentation.Probe{}
	for _, p := range in.Probes {
		byID[p.ID] = p
	}
	for _, r := range in.Results {
		p, ok := byID[r.ProbeID]
		if !ok || r.Error != "" {
			continue
		}
		var refs []FindingRef
		var spans []diagnostics.Span
		for _, i := range p.Findings {
			if i >= 0 && i < len(in.Findings) && covers(st.Span, in.Findings[i].Span) {
				f := in.Findings[i]
				refs = append(refs, FindingRef{RuleID: f.RuleID, Title: f.Title, Span: f.Span})
				spans = append(spans, f.Span)
			}
		}
		if len(spans) == 0 {
			continue // the probe's findings are in another statement
		}
		value := func(name string) (float64, bool) {
			v, err := strconv.ParseFloat(r.Values[name], 64)
			return v, err == nil
		}
		at := func(kind string) *querygraph.Node {
			for _, s := range spans {
				if n := nodeCovering(st, s, kind); n != nil {
					return n
				}
			}
			return nil
		}
		m := p.Measurement()
		detail := fmt.Sprintf("Probe %s: %s", p.ID, r.Summary)
		// A join measurement belongs to the join the measured table feeds; without that (a table
		// joined after another join, or named twice), to the join around the finding.
		measuredJoin := func() *querygraph.Node {
			if src := tableNode(st, m.Table); src != nil {
				if j := joinOf(st, src.ID); j != nil {
					return j
				}
			}
			return at(querygraph.KindJoin)
		}
		switch p.Kind {
		case diagnostics.MeasureUnmatched:
			total, ok1 := value("total_rows")
			unmatched, ok2 := value("unmatched_rows")
			if !ok1 || !ok2 {
				continue
			}
			if src := tableNode(st, m.Table); src != nil {
				cands[src.ID] = append(cands[src.ID], Count{Rows: ptr(total), Source: SourceProbe,
					Detail: fmt.Sprintf("Probe %s: %s has %s rows (measured).", p.ID, display(m.Table), fmtRows(total))})
			}
			if j := measuredJoin(); j != nil {
				label := fmt.Sprintf("−%s %s rows", fmtRows(unmatched), display(m.Table))
				if unmatched == 0 {
					label = "No rows dropped"
				}
				changes[j.ID] = append(changes[j.ID], Change{Kind: ChangeDropped, Label: label, Rows: ptr(unmatched),
					Source: SourceProbe, Detail: detail, Findings: refs})
			}
		case diagnostics.MeasureFanOut:
			avg, ok1 := value("avg_rows_per_value")
			maxRows, ok2 := value("max_rows_per_value")
			if !ok1 || !ok2 {
				continue
			}
			if j := measuredJoin(); j != nil {
				label := fmt.Sprintf("×%.2f (up to %s per value)", avg, fmtRows(maxRows))
				if maxRows <= 1 {
					label = "No fan-out"
				}
				changes[j.ID] = append(changes[j.ID], Change{Kind: ChangeMultiplied, Label: label, Factor: ptr(avg),
					Source: SourceProbe, Detail: detail, Findings: refs})
			}
		case diagnostics.MeasureRangeEnd:
			missed, ok := value("missed_rows")
			if !ok {
				continue
			}
			if f := at(querygraph.KindFilter); f != nil {
				label := fmt.Sprintf("%s rows missed", fmtRows(missed))
				if missed == 0 {
					label = "No rows missed"
				}
				changes[f.ID] = append(changes[f.ID], Change{Kind: ChangeMissed, Label: label, Rows: ptr(missed),
					Source: SourceProbe, Detail: detail, Findings: refs})
			}
		}
	}
}

type planStatement struct {
	st     *plan.Statement
	actual bool
}

// plansOf lists the plan statements linked to the graph statement's top-level statement.
func plansOf(in Input, gst *querygraph.Statement) []planStatement {
	var out []planStatement
	if in.Result == nil {
		return nil
	}
	for _, d := range in.Plans {
		if d.Plan == nil {
			continue
		}
		for i := range d.Plan.Statements {
			st := &d.Plan.Statements[i]
			l := st.Script
			if l == nil || l.Batch != gst.Batch || l.Batch >= len(in.Result.Batches) {
				continue
			}
			stmts := in.Result.Batches[l.Batch].Statements
			if l.Statement < len(stmts) && stmts[l.Statement].Span == gst.Span {
				out = append(out, planStatement{st: st, actual: d.Plan.Actual})
			}
		}
	}
	return out
}

// rowsOf is an operator's rows for all its executions: measured in actual plans, estimated
// otherwise. It is false when the plan has no such value, or when the operator ran (or would
// run) more than once: then its rows are not one step's rows.
func rowsOf(o *plan.Operator, actual bool) (float64, bool) {
	if actual {
		if o.Actual == nil || o.Actual.Rows == nil || (o.Actual.Executions != nil && *o.Actual.Executions > 1) {
			return 0, false
		}
		return *o.Actual.Rows, true
	}
	if o.Estimated.Rows == nil || (o.Estimated.Executions != nil && *o.Estimated.Executions > 1) {
		return 0, false
	}
	return *o.Estimated.Rows, true
}

func planCount(o *plan.Operator, actual bool, what string) (Count, bool) {
	rows, ok := rowsOf(o, actual)
	if !ok {
		return Count{}, false
	}
	src, kind := SourceEstimated, "estimated"
	if actual {
		src, kind = SourceActual, "actual"
	}
	return Count{Rows: ptr(rows), Source: src, Detail: fmt.Sprintf("%s plan: %s (node %d), %s, %s rows.",
		strings.ToUpper(kind[:1])+kind[1:], o.PhysicalOp, o.NodeID, what, fmtRows(rows))}, true
}

// planCounts adds the counts of a plan statement's operators that map unambiguously to a step:
// the root to the output, a predicate-free scan run once to its table source, and the lowest
// join over exactly a join's tables, whose predicates all belong to its ON, to that join.
func planCounts(gst *querygraph.Statement, st *plan.Statement, actual bool, cands map[string][]Count) {
	if st.Root == nil {
		return
	}
	// The output: the root, through operators that pass rows unchanged without counting them.
	root := st.Root
	for root.PhysicalOp == "Compute Scalar" && len(root.Children) == 1 {
		if _, ok := rowsOf(root, actual); ok {
			break
		}
		root = root.Children[0]
	}
	for _, n := range gst.Nodes {
		if n.Kind == querygraph.KindOutput && n.Parent == "" {
			if c, ok := planCount(root, actual, "the statement's rows"); ok {
				cands[n.ID] = append(cands[n.ID], c)
			}
		}
	}

	byAlias := map[string]*querygraph.Node{}
	dup := map[string]bool{}
	for i := range gst.Nodes {
		n := &gst.Nodes[i]
		if n.Kind != querygraph.KindTable || n.Object == nil {
			continue
		}
		a := sourceName(n)
		if byAlias[a] != nil {
			dup[a] = true
		}
		byAlias[a] = n
	}

	// Table sources: a scan of the table with no predicate, run once.
	scans := map[string][]*plan.Operator{}
	st.Walk(func(o *plan.Operator) {
		if len(o.Objects) != 1 || len(o.Predicates) != 0 || !strings.Contains(o.PhysicalOp, "Scan") {
			return
		}
		a := objectName(o.Objects[0])
		scans[a] = append(scans[a], o)
	})
	for a, ops := range scans {
		n := byAlias[a]
		if n == nil || dup[a] || len(ops) != 1 {
			continue
		}
		if c, ok := planCount(ops[0], actual, "all rows of "+n.Label); ok {
			cands[n.ID] = append(cands[n.ID], c)
		}
	}

	// Joins.
	for i := range gst.Nodes {
		n := &gst.Nodes[i]
		if n.Kind != querygraph.KindJoin {
			continue
		}
		want, ok := joinSources(gst, n.ID)
		if !ok {
			continue
		}
		if op := lowestJoinOver(st.Root, want); op != nil && predicatesIn(op, n.Span) {
			if c, ok := planCount(op, actual, "the "+strings.ToLower(n.Label)+"'s rows"); ok {
				cands[n.ID] = append(cands[n.ID], c)
			}
		}
	}
}

// sourceName is how a table source is named in plans: its alias, else its table name.
func sourceName(n *querygraph.Node) string {
	if n.Alias != "" {
		return strings.ToLower(n.Alias)
	}
	return strings.ToLower(n.Object.Name)
}

func objectName(o plan.Object) string {
	if o.Alias != "" {
		return strings.ToLower(o.Alias)
	}
	return strings.ToLower(o.Table)
}

// joinSources are the names of the table sources a join reads, or false when one of its inputs
// is not a plain table (a CTE, derived table or function): the plan names other tables then.
func joinSources(st *querygraph.Statement, joinID string) (map[string]bool, bool) {
	byID := map[string]*querygraph.Node{}
	for i := range st.Nodes {
		byID[st.Nodes[i].ID] = &st.Nodes[i]
	}
	names := map[string]bool{}
	var visit func(id string) bool
	visit = func(id string) bool {
		for _, e := range st.Edges {
			if e.To != id || e.Kind != querygraph.EdgeRows {
				continue
			}
			from := byID[e.From]
			switch from.Kind {
			case querygraph.KindTable:
				if from.Object == nil {
					return false
				}
				names[sourceName(from)] = true
			case querygraph.KindJoin:
				if !visit(from.ID) {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	return names, visit(joinID) && len(names) >= 2
}

// tablesUnder are the names of the tables an operator's subtree reads.
func tablesUnder(o *plan.Operator) map[string]bool {
	names := map[string]bool{}
	var walk func(*plan.Operator)
	walk = func(o *plan.Operator) {
		for _, obj := range o.Objects {
			if obj.Table != "" {
				names[objectName(obj)] = true
			}
		}
		for _, c := range o.Children {
			walk(c)
		}
	}
	walk(o)
	return names
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// lowestJoinOver is the lowest join operator whose subtree reads exactly the tables want.
func lowestJoinOver(o *plan.Operator, want map[string]bool) *plan.Operator {
	if o == nil {
		return nil
	}
	for _, c := range o.Children {
		if found := lowestJoinOver(c, want); found != nil {
			return found
		}
	}
	if strings.Contains(o.LogicalOp, "Join") && sameSet(tablesUnder(o), want) {
		return o
	}
	return nil
}

// predicatesIn reports whether every predicate in the operator's subtree maps into the join's
// span: a WHERE condition applied below the join changes its
// rows, so the operator's count would not be the join's. Predicates that map nowhere are
// ambiguous and refuse the mapping.
func predicatesIn(o *plan.Operator, span parser.Span) bool {
	ok := true
	var walk func(*plan.Operator)
	walk = func(o *plan.Operator) {
		for _, p := range o.Predicates {
			if p.Clause == nil || p.Clause.Offset < span.Offset || p.Clause.Offset+p.Clause.Length > span.Offset+span.Length {
				ok = false
			}
		}
		for _, c := range o.Children {
			walk(c)
		}
	}
	walk(o)
	return ok
}
