// Package querygraph builds the logical structure of a query from the QueryModel: its sources,
// joins, filters, grouping, windows, DISTINCT, ORDER BY, TOP, set operations and output, as a
// graph the desktop app draws in the analysis panel's Structure view (architecture D9).
//
// The graph shows logical clause order, the order SQL defines the result in (FROM, then WHERE,
// GROUP BY, HAVING, SELECT, DISTINCT, ORDER BY, TOP), not the order the server runs operators in:
// that is the execution plan's (D6). Every node keeps the span of its clause. CTEs, derived
// tables and subqueries are subgraphs. Constructs the model does not describe are opaque nodes
// with their text, never dropped.
package querygraph

import (
	"fmt"
	"strings"

	"github.com/TuanFaied/qryvanta/internal/parser"
)

// Version is the graph format's version. It changes when a field's meaning changes.
const Version = 1

// OrderLogical is the only order a graph has: clause order, not operator order.
const OrderLogical = "logical"

// Node kinds.
const (
	// Sources.
	KindTable    = "table" // a table or view (the model cannot tell them apart without metadata)
	KindCteRef   = "cte"   // a FROM reference to a CTE of the statement
	KindFunction = "function"
	KindVariable = "variable"
	KindValues   = "values"
	// Clauses.
	KindJoin      = "join"
	KindFilter    = "filter"   // WHERE
	KindGroupBy   = "groupBy"  // GROUP BY, or an aggregate over the whole input
	KindHaving    = "having"   // HAVING
	KindWindow    = "window"   // window functions of the select list
	KindSelect    = "select"   // the select list
	KindDistinct  = "distinct" // SELECT DISTINCT
	KindOrderBy   = "orderBy"  // ORDER BY
	KindTop       = "top"      // TOP, or OFFSET ... FETCH
	KindSetOp     = "setOp"    // UNION, UNION ALL, EXCEPT, INTERSECT
	KindOutput    = "output"   // what the statement produces or changes
	KindSubgraph  = "subgraph" // a CTE, derived table or subquery: its nodes have it as Parent
	KindOpaque    = "opaque"   // a construct the model does not describe; Detail is its text
	maxDetailText = 400        // characters of clause text kept in Detail
)

// Subgraph kinds.
const (
	SubCte      = "cte"
	SubDerived  = "derived"
	SubSubquery = "subquery"
)

// Edge kinds.
const (
	// EdgeRows: rows flow from one step to the next.
	EdgeRows = "rows"
	// EdgeSubquery: a subquery's result is used by an expression of the target's clause.
	EdgeSubquery = "subquery"
)

// Graph is the structure of every query statement of a script.
type Graph struct {
	Version int `json:"version"`
	// Order is always OrderLogical: clause order, not physical operator order.
	Order      string      `json:"order"`
	Statements []Statement `json:"statements"`
}

// Statement is the graph of one statement that reads or writes rows (SELECT, INSERT, UPDATE,
// DELETE, MERGE), nested ones (inside IF, WHILE, blocks) included.
type Statement struct {
	// Batch is the 0-based batch index.
	Batch int         `json:"batch"`
	Kind  string      `json:"kind"`
	Span  parser.Span `json:"span"`
	Nodes []Node      `json:"nodes"`
	Edges []Edge      `json:"edges"`
}

// Node is one logical step.
type Node struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Detail is the clause's text (whitespace collapsed, at most 400 characters).
	Detail string `json:"detail,omitempty"`
	// Span is the clause in the script. Selecting the node selects it in the editor.
	Span parser.Span `json:"span"`
	// Parent is the subgraph the node belongs to, empty at the statement's top level.
	Parent string `json:"parent,omitempty"`
	// JoinType is the join's type (inner, left, right, full, cross, crossApply, outerApply, comma).
	JoinType string `json:"joinType,omitempty"`
	// SubKind is a subgraph's kind: cte, derived or subquery.
	SubKind string `json:"subKind,omitempty"`
	// Correlated marks a subquery (or APPLY's derived table) that refers to a column of an outer
	// query by its qualifier. Unqualified references cannot be told apart and are not marked.
	Correlated bool `json:"correlated,omitempty"`
	// Recursive marks a recursive CTE.
	Recursive bool `json:"recursive,omitempty"`
	// Unsupported is the ScriptDom class of an opaque node.
	Unsupported string `json:"unsupported,omitempty"`
	// Object is a table source's name as written (schema and name; no schema when omitted), and
	// Alias its alias, so measurements of a table can be placed on its source.
	Object *parser.ObjectName `json:"object,omitempty"`
	Alias  string             `json:"alias,omitempty"`
}

// Edge connects two nodes in the direction rows flow.
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// Build returns the graph of a parsed script. res must come from a parse with
// parser.Options{Model: true}; sql is the parsed script (for clause text).
func Build(sql string, res *parser.Result) Graph {
	g := Graph{Version: Version, Order: OrderLogical, Statements: []Statement{}}
	if res == nil {
		return g
	}
	for bi, b := range res.Batches {
		for i := range b.Statements {
			g.Statements = append(g.Statements, statements(sql, bi, &b.Statements[i])...)
		}
	}
	return g
}

// statements returns the graphs of st and the statements nested in it.
func statements(sql string, batch int, st *parser.Statement) []Statement {
	var out []Statement
	switch st.Kind {
	case parser.StmtSelect, parser.StmtInsert, parser.StmtUpdate, parser.StmtDelete, parser.StmtMerge:
		out = append(out, build(sql, batch, st))
	}
	for i := range st.Body {
		out = append(out, statements(sql, batch, &st.Body[i])...)
	}
	for i := range st.Else {
		out = append(out, statements(sql, batch, &st.Else[i])...)
	}
	return out
}

// builder builds one statement's graph.
type builder struct {
	sql   string
	st    Statement
	ctes  map[string]string // CTE name (lower case) → its subgraph's ID
	count int
}

func build(sql string, batch int, st *parser.Statement) Statement {
	b := &builder{sql: sql, ctes: map[string]string{},
		st: Statement{Batch: batch, Kind: st.Kind, Span: st.Span, Nodes: []Node{}, Edges: []Edge{}}}
	// CTEs first: FROM references link to them. Names are registered before the queries are
	// built, so a recursive CTE's reference to itself links to its own subgraph.
	cteGroups := make([]string, len(st.Ctes))
	for i := range st.Ctes {
		c := &st.Ctes[i]
		label := "WITH " + c.Name
		if len(c.Columns) > 0 {
			label += " (" + strings.Join(c.Columns, ", ") + ")"
		}
		cteGroups[i] = b.add(Node{Kind: KindSubgraph, SubKind: SubCte, Label: label, Span: c.Span, Recursive: c.Recursive})
		b.ctes[strings.ToLower(c.Name)] = cteGroups[i]
	}
	for i := range st.Ctes {
		b.query(st.Ctes[i].Query, cteGroups[i], nil)
	}

	var last string
	switch st.Kind {
	case parser.StmtSelect:
		last = b.query(st.Query, "", nil)
		label := "Result"
		if st.Into != nil {
			label = "INTO " + objectName(st.Into)
		}
		b.output(last, label, st.Span)
	case parser.StmtInsert:
		label := "INSERT"
		if st.Target != nil {
			label = "INSERT INTO " + b.sourceLabel(st.Target)
		}
		if st.Query != nil {
			last = b.query(st.Query, "", nil)
		} else {
			// INSERT ... VALUES, DEFAULT VALUES or EXEC: the model does not describe the rows.
			last = b.add(Node{Kind: KindOpaque, Label: "Rows not described", Detail: b.text(st.Span), Span: st.Span, Unsupported: "InsertSource"})
		}
		b.output(last, label, targetSpan(st))
	case parser.StmtUpdate, parser.StmtDelete:
		verb := strings.ToUpper(st.Kind)
		from := st.From
		if from == nil {
			from = st.Target
		}
		last, _ = b.source(from, "", nil)
		last = b.filter(last, st.Where, "", sourceNames(from))
		label := verb
		if st.Target != nil {
			label += " " + b.sourceLabel(st.Target)
		}
		b.output(last, label, targetSpan(st))
	case parser.StmtMerge:
		if st.Target != nil {
			last, _ = b.source(st.Target, "", nil)
		}
		// The model describes MERGE's target only: its USING and WHEN clauses stay opaque.
		op := b.add(Node{Kind: KindOpaque, Label: "MERGE: USING and WHEN clauses", Detail: b.text(st.Span), Span: st.Span, Unsupported: "MergeSpecification"})
		b.edge(last, op, EdgeRows)
		label := "MERGE"
		if st.Target != nil {
			label += " " + b.sourceLabel(st.Target)
		}
		b.output(op, label, targetSpan(st))
	}
	return b.st
}

func targetSpan(st *parser.Statement) parser.Span {
	if st.Target != nil {
		return st.Target.Span
	}
	return st.Span
}

func (b *builder) output(from, label string, span parser.Span) {
	out := b.add(Node{Kind: KindOutput, Label: label, Span: span})
	b.edge(from, out, EdgeRows)
}

func (b *builder) add(n Node) string {
	b.count++
	n.ID = fmt.Sprintf("n%d", b.count)
	b.st.Nodes = append(b.st.Nodes, n)
	return n.ID
}

func (b *builder) edge(from, to, kind string) {
	if from != "" && to != "" {
		b.st.Edges = append(b.st.Edges, Edge{From: from, To: to, Kind: kind})
	}
}

// text returns a span's script text, whitespace collapsed and shortened.
func (b *builder) text(s parser.Span) string {
	if s.Length <= 0 {
		return ""
	}
	t := strings.Join(strings.Fields(parser.SpanText(b.sql, s)), " ")
	if r := []rune(t); len(r) > maxDetailText {
		t = string(r[:maxDetailText-1]) + "…"
	}
	return t
}

// cover is the span from the start of first to the end of last.
func cover(first, last parser.Span) parser.Span {
	s := first
	if end := last.Offset + last.Length; end > s.Offset+s.Length {
		s.Length = end - s.Offset
	}
	return s
}

// query adds the steps of q under parent and returns the ID of its last step. outer are the
// source names of the enclosing queries, for correlation.
func (b *builder) query(q *parser.Query, parent string, outer []string) string {
	if q == nil {
		return ""
	}
	switch q.Kind {
	case parser.QuerySelect:
		return b.selectQuery(q, parent, outer)
	case parser.QuerySetOp:
		left := b.query(q.Left, parent, outer)
		right := b.query(q.Right, parent, outer)
		op := b.add(Node{Kind: KindSetOp, Label: setOpLabel(q.Op), Span: q.Span, Parent: parent})
		b.edge(left, op, EdgeRows)
		b.edge(right, op, EdgeRows)
		return b.tail(op, q, parent, outer)
	default:
		return b.add(Node{Kind: KindOpaque, Label: "Not described: " + q.Kind, Detail: b.text(q.Span), Span: q.Span, Parent: parent, Unsupported: unsupportedType(q.Kind, "")})
	}
}

func unsupportedType(kind, typ string) string {
	if typ != "" {
		return typ
	}
	return kind
}

func setOpLabel(op string) string {
	switch op {
	case "unionAll":
		return "UNION ALL"
	case "":
		return "Set operation"
	default:
		return strings.ToUpper(op)
	}
}

// selectQuery adds FROM, WHERE, GROUP BY, HAVING, windows, the select list, DISTINCT, ORDER BY
// and TOP, in logical order.
func (b *builder) selectQuery(q *parser.Query, parent string, outer []string) string {
	last, names := b.source(q.From, parent, outer)
	scope := append(append([]string{}, names...), outer...)
	last = b.filter(last, q.Where, parent, scope)

	aggregate := false
	for i := range q.Select {
		aggregate = aggregate || hasAggregate(q.Select[i].Expr)
	}
	switch {
	case len(q.GroupBy) > 0:
		span := cover(q.GroupBy[0].Span, q.GroupBy[len(q.GroupBy)-1].Span)
		n := b.add(Node{Kind: KindGroupBy, Label: "GROUP BY", Detail: b.text(span), Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		b.subqueries(n, parent, scope, q.GroupBy...)
		last = n
	case aggregate || q.Having != nil:
		span := q.Span
		if len(q.Select) > 0 {
			span = cover(q.Select[0].Span, q.Select[len(q.Select)-1].Span)
		}
		n := b.add(Node{Kind: KindGroupBy, Label: "Aggregate (one group)", Detail: "Aggregates without GROUP BY: the whole input is one group.", Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		last = n
	}
	if q.Having != nil {
		n := b.add(Node{Kind: KindHaving, Label: "HAVING", Detail: b.text(q.Having.Span), Span: q.Having.Span, Parent: parent, Unsupported: unsupportedExpr(q.Having)})
		b.edge(last, n, EdgeRows)
		b.subqueries(n, parent, scope, q.Having)
		last = n
	}

	var windows []*parser.Expr
	for i := range q.Select {
		windows = append(windows, windowFunctions(q.Select[i].Expr)...)
	}
	if len(windows) > 0 {
		texts := make([]string, len(windows))
		for i, w := range windows {
			texts[i] = b.text(w.Span)
		}
		label := "Window function"
		if len(windows) > 1 {
			label = fmt.Sprintf("%d window functions", len(windows))
		}
		n := b.add(Node{Kind: KindWindow, Label: label, Detail: strings.Join(texts, "; "), Span: cover(windows[0].Span, windows[len(windows)-1].Span), Parent: parent})
		b.edge(last, n, EdgeRows)
		last = n
	}

	if len(q.Select) > 0 {
		span := cover(q.Select[0].Span, q.Select[len(q.Select)-1].Span)
		label := fmt.Sprintf("SELECT %d column", len(q.Select))
		if len(q.Select) != 1 {
			label += "s"
		}
		n := b.add(Node{Kind: KindSelect, Label: label, Detail: b.text(span), Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		exprs := make([]*parser.Expr, 0, len(q.Select))
		for i := range q.Select {
			exprs = append(exprs, q.Select[i].Expr)
		}
		b.subqueries(n, parent, scope, exprs...)
		last = n
	}
	if q.Distinct {
		// DISTINCT applies to the select list; the model has no span for the keyword.
		span := q.Span
		if len(q.Select) > 0 {
			span = cover(q.Select[0].Span, q.Select[len(q.Select)-1].Span)
		}
		n := b.add(Node{Kind: KindDistinct, Label: "DISTINCT", Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		last = n
	}
	return b.tail(last, q, parent, scope)
}

// tail adds ORDER BY, TOP and OFFSET ... FETCH, which belong to the whole query.
func (b *builder) tail(last string, q *parser.Query, parent string, scope []string) string {
	if len(q.OrderBy) > 0 {
		span := cover(q.OrderBy[0].Expr.Span, q.OrderBy[len(q.OrderBy)-1].Expr.Span)
		n := b.add(Node{Kind: KindOrderBy, Label: "ORDER BY", Detail: b.text(span), Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		last = n
	}
	if q.Top != nil && q.Top.Expr != nil {
		label := "TOP (" + b.text(q.Top.Expr.Span) + ")"
		if q.Top.Percent {
			label += " PERCENT"
		}
		if q.Top.WithTies {
			label += " WITH TIES"
		}
		n := b.add(Node{Kind: KindTop, Label: label, Span: q.Top.Expr.Span, Parent: parent})
		b.edge(last, n, EdgeRows)
		b.subqueries(n, parent, scope, q.Top.Expr)
		last = n
	}
	if q.Offset != nil {
		span := q.Offset.Span
		label := "OFFSET " + b.text(q.Offset.Span)
		if q.Fetch != nil {
			span = cover(span, q.Fetch.Span)
			label += " FETCH " + b.text(q.Fetch.Span)
		}
		n := b.add(Node{Kind: KindTop, Label: label, Span: span, Parent: parent})
		b.edge(last, n, EdgeRows)
		last = n
	}
	return last
}

// filter adds a WHERE step after last.
func (b *builder) filter(last string, where *parser.Expr, parent string, scope []string) string {
	if where == nil {
		return last
	}
	n := b.add(Node{Kind: KindFilter, Label: "WHERE", Detail: b.text(where.Span), Span: where.Span, Parent: parent, Unsupported: unsupportedExpr(where)})
	b.edge(last, n, EdgeRows)
	b.subqueries(n, parent, scope, where)
	return n
}

func unsupportedExpr(e *parser.Expr) string {
	if e != nil && e.Kind == parser.KindUnsupported {
		return unsupportedType(e.Kind, e.Type)
	}
	return ""
}

// source adds a FROM tree and returns its last step and the names its sources define.
func (b *builder) source(s *parser.Source, parent string, outer []string) (string, []string) {
	if s == nil {
		return "", nil
	}
	switch s.Kind {
	case parser.SourceJoin:
		left, leftNames := b.source(s.Left, parent, outer)
		// APPLY's right side can refer to the left side's columns.
		rightOuter := outer
		if s.JoinType == parser.JoinCrossApply || s.JoinType == parser.JoinOuterApply {
			rightOuter = append(append([]string{}, leftNames...), outer...)
		}
		right, rightNames := b.source(s.Right, parent, rightOuter)
		names := append(leftNames, rightNames...)
		span := s.Span
		if s.Right != nil {
			span = s.Right.Span
			if s.On != nil {
				span = cover(span, s.On.Span)
			}
		}
		n := Node{Kind: KindJoin, Label: joinLabel(s.JoinType), JoinType: s.JoinType, Span: span, Parent: parent}
		if s.On != nil {
			n.Detail = "ON " + b.text(s.On.Span)
			n.Unsupported = unsupportedExpr(s.On)
		}
		id := b.add(n)
		b.edge(left, id, EdgeRows)
		b.edge(right, id, EdgeRows)
		if s.On != nil {
			b.subqueries(id, parent, append(append([]string{}, names...), outer...), s.On)
		}
		return id, names
	case parser.SourceDerived:
		label := "Derived table"
		if s.Alias != "" {
			label = s.Alias + " (derived table)"
		}
		g := b.add(Node{Kind: KindSubgraph, SubKind: SubDerived, Label: label, Span: s.Span, Parent: parent,
			Correlated: correlated(s.Query, outer)})
		b.query(s.Query, g, outer)
		return g, aliasNames(s)
	case parser.SourceTable:
		if s.Cte && s.Name != nil {
			n := b.add(Node{Kind: KindCteRef, Label: b.sourceLabel(s), Span: s.Span, Parent: parent, Alias: s.Alias})
			b.edge(b.ctes[strings.ToLower(s.Name.Name)], n, EdgeRows)
			return n, aliasNames(s)
		}
		return b.add(Node{Kind: KindTable, Label: b.sourceLabel(s), Span: s.Span, Parent: parent, Object: s.Name, Alias: s.Alias}), aliasNames(s)
	case parser.SourceFunction:
		n := b.add(Node{Kind: KindFunction, Label: b.sourceLabel(s), Detail: b.text(s.Span), Span: s.Span, Parent: parent})
		b.subqueries(n, parent, outer, s.Args...)
		return n, aliasNames(s)
	case parser.SourceVariable:
		return b.add(Node{Kind: KindVariable, Label: b.sourceLabel(s), Span: s.Span, Parent: parent}), aliasNames(s)
	case parser.SourceValues:
		label := "VALUES"
		if s.Alias != "" {
			label += " AS " + s.Alias
		}
		return b.add(Node{Kind: KindValues, Label: label, Detail: b.text(s.Span), Span: s.Span, Parent: parent}), aliasNames(s)
	default:
		return b.add(Node{Kind: KindOpaque, Label: "Not described: source", Detail: b.text(s.Span), Span: s.Span, Parent: parent,
			Unsupported: unsupportedType(s.Kind, s.Type)}), aliasNames(s)
	}
}

func joinLabel(t string) string {
	switch t {
	case parser.JoinInner:
		return "INNER JOIN"
	case parser.JoinLeft:
		return "LEFT JOIN"
	case parser.JoinRight:
		return "RIGHT JOIN"
	case parser.JoinFull:
		return "FULL JOIN"
	case parser.JoinCross:
		return "CROSS JOIN"
	case parser.JoinCrossApply:
		return "CROSS APPLY"
	case parser.JoinOuterApply:
		return "OUTER APPLY"
	case parser.JoinComma:
		return "Comma join"
	default:
		return "JOIN"
	}
}

func objectName(o *parser.ObjectName) string {
	parts := []string{}
	for _, p := range []string{o.Server, o.Database, o.Schema, o.Name} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ".")
}

// sourceLabel names a source as written: schema.name AS alias, @variable, function(...).
func (b *builder) sourceLabel(s *parser.Source) string {
	var name string
	switch {
	case s.Name != nil:
		name = objectName(s.Name)
	case s.Variable != "":
		name = s.Variable
	default:
		name = b.text(s.Span)
	}
	if s.Kind == parser.SourceFunction {
		name += "(…)"
	}
	if s.Alias != "" && !strings.EqualFold(s.Alias, lastPart(name)) {
		name += " AS " + s.Alias
	}
	return name
}

func lastPart(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}

// aliasNames are the names a source's columns can be qualified with.
func aliasNames(s *parser.Source) []string {
	if s.Alias != "" {
		return []string{strings.ToLower(s.Alias)}
	}
	switch {
	case s.Name != nil:
		return []string{strings.ToLower(s.Name.Name)}
	case s.Variable != "":
		return []string{strings.ToLower(s.Variable)}
	}
	return nil
}

func sourceNames(s *parser.Source) []string {
	if s == nil {
		return nil
	}
	if s.Kind == parser.SourceJoin {
		return append(sourceNames(s.Left), sourceNames(s.Right)...)
	}
	return aliasNames(s)
}

// subqueries adds a subgraph for each subquery in es (not inside other subqueries), feeding the
// clause node `to`.
func (b *builder) subqueries(to, parent string, scope []string, es ...*parser.Expr) {
	for _, e := range es {
		for _, sq := range subqueriesOf(e) {
			g := b.add(Node{Kind: KindSubgraph, SubKind: SubSubquery, Label: subqueryLabel(sq), Span: sq.Query.Span, Parent: parent,
				Correlated: correlated(sq.Query, scope)})
			b.query(sq.Query, g, scope)
			b.edge(g, to, EdgeSubquery)
		}
	}
}

func subqueryLabel(e *parser.Expr) string {
	switch e.Kind {
	case parser.ExprExists:
		if e.Not {
			return "NOT EXISTS subquery"
		}
		return "EXISTS subquery"
	case parser.ExprIn:
		if e.Not {
			return "NOT IN subquery"
		}
		return "IN subquery"
	case parser.ExprCompare:
		if e.Quantifier != "" {
			return strings.ToUpper(e.Quantifier) + " subquery"
		}
	}
	return "Subquery"
}

// subqueriesOf lists the expressions of e that hold a subquery, outermost only.
func subqueriesOf(e *parser.Expr) []*parser.Expr {
	if e == nil {
		return nil
	}
	if e.Query != nil {
		return []*parser.Expr{e}
	}
	var out []*parser.Expr
	for _, c := range children(e) {
		out = append(out, subqueriesOf(c)...)
	}
	return out
}

// children are an expression's sub-expressions (not its subquery).
func children(e *parser.Expr) []*parser.Expr {
	cs := []*parser.Expr{e.Left, e.Right, e.Operand, e.Low, e.High, e.Pattern, e.Escape, e.Else}
	cs = append(cs, e.Values...)
	cs = append(cs, e.Args...)
	if e.Over != nil {
		cs = append(cs, e.Over.PartitionBy...)
		for _, o := range e.Over.OrderBy {
			cs = append(cs, o.Expr)
		}
	}
	for _, w := range e.Whens {
		cs = append(cs, w.When, w.Then)
	}
	out := cs[:0]
	for _, c := range cs {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

func hasAggregate(e *parser.Expr) bool {
	if e == nil || e.Query != nil {
		return false
	}
	if e.Kind == parser.ExprFunction && e.Aggregate && e.Over == nil {
		return true
	}
	for _, c := range children(e) {
		if hasAggregate(c) {
			return true
		}
	}
	return false
}

func windowFunctions(e *parser.Expr) []*parser.Expr {
	if e == nil || e.Query != nil {
		return nil
	}
	if e.Kind == parser.ExprFunction && e.Over != nil {
		return []*parser.Expr{e}
	}
	var out []*parser.Expr
	for _, c := range children(e) {
		out = append(out, windowFunctions(c)...)
	}
	return out
}

// correlated reports whether q refers by qualifier to a name of outer that q itself does not
// define.
func correlated(q *parser.Query, outer []string) bool {
	if q == nil || len(outer) == 0 {
		return false
	}
	defined := map[string]bool{}
	var refs []string
	collectQuery(q, defined, &refs)
	outerSet := map[string]bool{}
	for _, n := range outer {
		outerSet[n] = true
	}
	for _, r := range refs {
		if !defined[r] && outerSet[r] {
			return true
		}
	}
	return false
}

func collectQuery(q *parser.Query, defined map[string]bool, refs *[]string) {
	if q == nil {
		return
	}
	collectSource(q.From, defined, refs)
	es := []*parser.Expr{q.Where, q.Having, q.Offset, q.Fetch}
	if q.Top != nil {
		es = append(es, q.Top.Expr)
	}
	for i := range q.Select {
		es = append(es, q.Select[i].Expr)
	}
	es = append(es, q.GroupBy...)
	for _, o := range q.OrderBy {
		es = append(es, o.Expr)
	}
	for _, e := range es {
		collectExpr(e, defined, refs)
	}
	collectQuery(q.Left, defined, refs)
	collectQuery(q.Right, defined, refs)
}

func collectSource(s *parser.Source, defined map[string]bool, refs *[]string) {
	if s == nil {
		return
	}
	for _, n := range aliasNames(s) {
		defined[n] = true
	}
	collectQuery(s.Query, defined, refs)
	collectSource(s.Left, defined, refs)
	collectSource(s.Right, defined, refs)
	collectExpr(s.On, defined, refs)
	for _, a := range s.Args {
		collectExpr(a, defined, refs)
	}
}

func collectExpr(e *parser.Expr, defined map[string]bool, refs *[]string) {
	if e == nil {
		return
	}
	if e.Kind == parser.ExprColumn && len(e.Parts) >= 2 {
		*refs = append(*refs, strings.ToLower(e.Parts[len(e.Parts)-2]))
	}
	collectQuery(e.Query, defined, refs)
	for _, c := range children(e) {
		collectExpr(c, defined, refs)
	}
}
