package report

import (
	"bufio"
	"fmt"
	"io"
	"sort"
	"strings"
)

// writeMarkdown renders a report for tickets and pull requests: the findings first, with their
// evidence below each, then the probes, the query, the runs, the plans, the row counts and the
// comparisons. Text from the session is escaped; SQL is fenced.
func writeMarkdown(w io.Writer, r Report) error {
	b := bufio.NewWriter(w)
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }

	p("# %s\n\n", mdText(title(r)))
	p("%s\n\n", mdText(generatedLine(r)))

	p("| | |\n|---|---|\n")
	p("| Session | %s (%s) |\n", mdCell(kindLabel(r.Session.Kind)), mdCell(r.Session.ID))
	p("| Started | %s |\n", when(r.Session.StartedAt))
	conn := r.Connection.Name
	if conn == "" {
		conn = "none"
	}
	p("| Connection | %s |\n", mdCell(conn))
	if s := serverLine(r.Connection.Server); s != "" {
		p("| Server | %s |\n", mdCell(s))
	}
	if r.Connection.Database != "" {
		p("| Database | %s |\n", mdCell(r.Connection.Database))
	}
	p("| Write access | %s |\n", mdCell(accessText(r.Connection.WriteAccess)))
	if len(r.Runs) > 0 {
		last := r.Runs[len(r.Runs)-1]
		p("| Outcome | %s, %s, %d ms |\n", mdCell(outcome(last.Outcome)), countLabel(int(last.Rows), "row", "rows"), last.ElapsedMs)
	}
	if r.Diagnosis != nil {
		p("| Findings | %d |\n", len(r.Diagnosis.Findings))
	}
	p("\n")
	if r.Session.Note != "" {
		p("%s\n\n", mdBlock(r.Session.Note))
	}
	if a := r.Connection.WriteAccess; a != nil && (len(a.Reasons) > 0 || a.Error != "") {
		for _, x := range a.Reasons {
			p("- Write access (%s): %s\n", mdText(x.Kind), mdText(x.Text))
		}
		if a.Error != "" {
			p("- Write access check: %s\n", mdText(a.Error))
		}
		p("\n")
	}

	if d := r.Diagnosis; d != nil {
		p("## Findings (%d)\n\n", len(d.Findings))
		if len(d.Findings) == 0 {
			p("No findings.\n\n")
		}
		for i, f := range d.Findings {
			mdFinding(b, i+1, f)
		}
		if len(d.Dismissed) > 0 {
			p("## Dismissed by probes (%d)\n\n", len(d.Dismissed))
			for _, x := range d.Dismissed {
				p("- **%s** (%s, line %d): %s\n", mdText(x.Finding.Title), mdText(x.Finding.RuleID), x.Finding.Span.Line, mdText(x.Reason))
			}
			p("\n")
		}
		if len(d.Probes) > 0 {
			p("## Probes (%d)\n\n", len(d.Probes))
			for _, pr := range d.Probes {
				mdProbe(b, pr)
			}
		}
	}

	p("## Query\n\n")
	if r.Query.Stored {
		p("%s\n\n", fence("sql", r.Query.SQL))
	} else {
		p("The SQL text was not stored (the history's \"Store SQL text\" setting was off).\n\n")
	}

	if len(r.Runs) > 0 {
		p("## Runs (%d)\n\n", len(r.Runs))
		for i, run := range r.Runs {
			p("### Run %d: %s\n\n", i+1, mdText(outcome(run.Outcome)))
			p("- Started %s, %d ms, %s\n", when(run.StartedAt), run.ElapsedMs, countLabel(int(run.Rows), "row", "rows"))
			p("- Policy: %s\n", mdText(policyLine(run.Policy)))
			if run.Error != "" {
				p("- Error: %s\n", mdText(run.Error))
			}
			for _, rs := range run.ResultSets {
				p("- Result set (batch %d): %s; columns %s\n", rs.Batch+1, countLabel(rs.Rows, "row", "rows"), mdText(strings.Join(rs.Columns, ", ")))
			}
			p("\n")
			if len(run.Messages) > 0 {
				p("Messages:\n\n")
				for _, m := range run.Messages {
					p("- [%s] %s\n", mdText(m.Kind), mdText(m.Text))
				}
				p("\n")
			}
			for _, s := range run.Samples {
				mdSample(b, s)
			}
		}
	}
	p("%s\n\n", mdText(r.ResultSamples.Note))

	if len(r.Plans) > 0 {
		p("## Plans (%d)\n\n", len(r.Plans))
		for _, pl := range r.Plans {
			mdPlan(b, pl)
		}
	}

	if len(r.RowCounts) > 0 {
		p("## Row counts\n\n")
		p("Each step's rows are labelled: measured by a probe, measured in an actual plan, or estimated. A step nothing measured shows –.\n\n")
		for _, st := range r.RowCounts {
			p("### %s statement, line %d (batch %d)\n\n", mdText(strings.ToUpper(st.Kind)), st.Line, st.Batch+1)
			p("| Step | Rows | Source | Changes |\n|---|---:|---|---|\n")
			for _, s := range st.Steps {
				changes := []string{}
				for _, c := range s.Changes {
					changes = append(changes, c.Label+" ("+rowSource(c.Source)+")")
				}
				p("| %s | %s | %s | %s |\n", mdCell(s.Label), optNum(s.Rows), mdCell(rowSource(s.Source)), mdCell(strings.Join(changes, "; ")))
			}
			p("\n")
		}
	}

	if len(r.Comparisons) > 0 {
		p("## Comparisons (%d)\n\n", len(r.Comparisons))
		for i, c := range r.Comparisons {
			mdComparison(b, i+1, c)
		}
	}
	return b.Flush()
}

func mdFinding(b *bufio.Writer, n int, f Finding) {
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	p("### %d. %s · %s · %s\n\n", n, mdText(strings.ToUpper(f.Severity)), mdText(classification(f.Classification)), mdText(f.Title))
	p("Rule %s, line %d, column %d.\n\n", mdText(f.RuleID), f.Span.Line, f.Span.Column)
	if f.Explanation != "" {
		p("%s\n\n", mdBlock(f.Explanation))
	}
	if len(f.Evidence) > 0 {
		p("Evidence:\n\n")
		for _, e := range f.Evidence {
			p("- **%s**: %s\n", mdText(e.Kind), mdText(e.Summary))
			switch {
			case e.Static != nil && e.Static.Text != "":
				p("\n%s\n\n", indent(fence("sql", e.Static.Text)))
			case e.Metadata != nil:
				p("  - %s%s: %s = %s\n", mdText(e.Metadata.Object), mdText(prefixed(".", e.Metadata.Column)), mdText(e.Metadata.Property), mdText(e.Metadata.Value))
			case e.Plan != nil:
				label := "estimated"
				if e.Plan.Actual {
					label = "actual"
				}
				p("  - %s (node %d): %s = %s (%s)\n", mdText(e.Plan.Operator), e.Plan.NodeID, mdText(e.Plan.Property), mdText(e.Plan.Value), label)
			case e.Probe != nil:
				if e.Probe.SQL != "" {
					p("\n%s\n\n", indent(fence("sql", e.Probe.SQL)))
				}
				if e.Probe.Result != "" {
					p("  - Result: %s\n", mdText(e.Probe.Result))
				}
			}
		}
		p("\n")
	}
	if c := f.Correction; c != nil {
		p("Suggested correction: %s\n\n", mdText(c.Description))
		if c.Replacement != "" {
			p("%s\n\n", fence("sql", c.Replacement))
		}
	}
}

func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func mdProbe(b *bufio.Writer, pr Probe) {
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	state := "not run"
	if pr.Ran {
		state = "ran"
	}
	p("### %s (%s)\n\n", mdText(pr.Title), state)
	if pr.Proves != "" {
		p("%s\n\n", mdBlock(pr.Proves))
	}
	if pr.SQL != "" {
		p("%s\n\n", fence("sql", pr.SQL))
	}
	for _, x := range pr.Params {
		p("- Parameter %s = %s\n", mdText(x.Name), mdText(x.Value))
	}
	if res := pr.Result; res != nil {
		if res.Error != "" {
			p("- Failed after %d ms: %s\n", res.ElapsedMs, mdText(res.Error))
		} else {
			p("- Result (%d ms): %s\n", res.ElapsedMs, mdText(res.Summary))
		}
		keys := make([]string, 0, len(res.Values))
		for k := range res.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p("  - %s: %s\n", mdText(k), mdText(res.Values[k]))
		}
	}
	p("\n")
}

func mdSample(b *bufio.Writer, s Sample) {
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	note := ""
	if s.Truncated {
		note = ", first rows only"
	}
	p("Result set %d (%s%s):\n\n", s.ResultSet+1, countLabel(len(s.Rows), "row kept", "rows kept"), note)
	if len(s.Columns) == 0 {
		return
	}
	cols := make([]string, len(s.Columns))
	for i, c := range s.Columns {
		cols[i] = mdCell(c)
	}
	p("| %s |\n|%s\n", strings.Join(cols, " | "), strings.Repeat("---|", len(cols)))
	for _, row := range s.Rows {
		cells := make([]string, len(s.Columns))
		for i := range cells {
			if i < len(row) {
				cells[i] = mdCell(cell(row[i]))
			}
		}
		p("| %s |\n", strings.Join(cells, " | "))
	}
	p("\n")
}

func mdPlan(b *bufio.Writer, pl Plan) {
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	p("### %s plan, batch %d (%s)\n\n", mdText(capitalize(pl.Mode)), pl.Batch+1, mdText(planSource(pl.Source)))
	if pl.Error != "" {
		p("%s\n\n", mdText(pl.Error))
		return
	}
	for i, st := range pl.Statements {
		p("Statement %d (%s): %s, estimated %s rows, estimated cost %s", i+1, mdText(st.Type), countLabel(st.Operators, "operator", "operators"),
			optNum(st.Estimated.Rows), optNum(st.Estimated.SubtreeCost))
		if st.Actual != nil {
			p("; actual %s ms elapsed, %s ms CPU", optNum(st.Actual.ElapsedMs), optNum(st.Actual.CPUMs))
		}
		p(".\n\n")
		if len(st.CostliestOperators) > 0 {
			p("| Operator | Objects | Est. rows | Est. cost | Actual rows | Executions |\n|---|---|---:|---:|---:|---:|\n")
			for _, o := range st.CostliestOperators {
				actualRows, execs := "–", "–"
				if o.Actual != nil {
					actualRows, execs = optNum(o.Actual.Rows), optNum(o.Actual.Executions)
				}
				p("| %s (node %d) | %s | %s | %s | %s | %s |\n", mdCell(o.PhysicalOp), o.NodeID, mdCell(strings.Join(o.Objects, ", ")),
					optNum(o.Estimated.Rows), optNum(o.Estimated.Cost), actualRows, execs)
			}
			p("\n")
		}
		for _, g := range st.EstimateGaps {
			dir := "over-estimated"
			if g.Under {
				dir = "under-estimated"
			}
			p("- Estimate gap at %s (node %d): estimated %s rows, actual %s (%s×, %s)\n", mdText(g.PhysicalOp), g.NodeID, num(g.EstimatedRows),
				num(g.ActualRows), num(g.Factor), dir)
		}
		for _, w := range st.Warnings {
			p("- Warning (%s): %s\n", mdText(w.Kind), mdText(w.Text))
		}
		if len(st.EstimateGaps) > 0 || len(st.Warnings) > 0 {
			p("\n")
		}
	}
}

func planSource(s string) string {
	if s == "diagnosis" {
		return "read by the diagnosis"
	}
	return "captured by a run"
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func mdComparison(b *bufio.Writer, n int, c Comparison) {
	p := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	verdict := "different"
	switch {
	case c.Equal:
		verdict = "equal"
	case !c.Complete && c.Summary.Added+c.Summary.Removed+c.Summary.Changed == 0:
		verdict = "incomplete"
	}
	p("### %d. %s vs %s: %s\n\n", n, mdText(c.Left.Title), mdText(c.Right.Title), verdict)
	p("- Compared %s, mode %s", when(c.ComparedAt), mdText(c.Mode))
	if len(c.Keys) > 0 {
		p(", keys %s", mdText(strings.Join(c.Keys, ", ")))
	}
	p(", strings %s\n", mdText(c.Strings))
	s := c.Summary
	p("- Left %d rows, right %d rows: %d same, %d added, %d removed, %d changed, %d duplicate keys\n", s.LeftRows, s.RightRows, s.Same, s.Added,
		s.Removed, s.Changed, s.DuplicateKeys)
	for _, x := range c.Incomplete {
		p("- Incomplete: %s\n", mdText(x))
	}
	if len(c.OnlyLeft) > 0 {
		p("- Only on the left (not compared): %s\n", mdText(strings.Join(c.OnlyLeft, ", ")))
	}
	if len(c.OnlyRight) > 0 {
		p("- Only on the right (not compared): %s\n", mdText(strings.Join(c.OnlyRight, ", ")))
	}
	for _, x := range c.Notes {
		p("- %s\n", mdText(x))
	}
	p("\n")
	if !c.DifferencesKept {
		p("The differing rows are not included: the history kept no result samples.\n\n")
		return
	}
	if len(c.Differences) == 0 {
		return
	}
	cols := make([]string, len(c.Columns))
	for i, col := range c.Columns {
		cols[i] = mdCell(col.Left)
	}
	p("| Change | Side | %s |\n|---|---|%s\n", strings.Join(cols, " | "), strings.Repeat("---|", len(cols)))
	for _, d := range c.Differences {
		for _, side := range []struct {
			name   string
			values []any
		}{{"left", d.Left}, {"right", d.Right}} {
			if side.values == nil {
				continue
			}
			cells := make([]string, len(c.Columns))
			for i := range cells {
				if i < len(side.values) {
					cells[i] = mdCell(cell(side.values[i]))
				}
			}
			p("| %s | %s | %s |\n", mdText(d.Kind), side.name, strings.Join(cells, " | "))
		}
	}
	p("\n")
}

// mdEscaper escapes the characters Markdown would read as formatting or HTML.
var mdEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `&lt;`, ">", `&gt;`, "&", `&amp;`,
	"|", `\|`, "#", `\#`, "~", `\~`,
)

// mdText escapes inline text, on one line.
func mdText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", " ")
	return mdEscaper.Replace(s)
}

// mdCell escapes text for a table cell.
func mdCell(s string) string { return mdText(s) }

// mdBlock escapes a paragraph, keeping its line breaks.
func mdBlock(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i, l := range lines {
		lines[i] = mdEscaper.Replace(l)
	}
	return strings.Join(lines, "  \n")
}

// fence wraps code in a fence longer than any run of backticks inside it.
func fence(lang, code string) string {
	longest, run := 0, 0
	for _, r := range code {
		if r == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", max(3, longest+1))
	return f + lang + "\n" + strings.TrimRight(strings.ReplaceAll(code, "\r\n", "\n"), "\n") + "\n" + f
}

// indent indents a block under a list item.
func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = "  " + l
		}
	}
	return strings.Join(lines, "\n")
}
