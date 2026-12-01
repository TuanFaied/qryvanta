package report

import (
	"html/template"
	"io"
	"sort"
	"strings"
)

// writeHTML renders a report as one self-contained, printable HTML file: inline CSS, no scripts,
// no external references (its Content-Security-Policy forbids loading anything). html/template
// escapes every value from the session.
func writeHTML(w io.Writer, r Report) error {
	return htmlTemplate.Execute(w, r)
}

// findingArgs passes a finding and its index to the "finding" template.
type findingArgs struct {
	I int
	F Finding
}

var htmlTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"title":          title,
	"generated":      generatedLine,
	"when":           when,
	"kindLabel":      kindLabel,
	"serverLine":     serverLine,
	"accessText":     accessText,
	"outcome":        outcome,
	"policyLine":     policyLine,
	"classification": classification,
	"upper":          strings.ToUpper,
	"capitalize":     capitalize,
	"planSource":     planSource,
	"rowSource":      rowSource,
	"optNum":         optNum,
	"num":            num,
	"cell":           cell,
	"join":           strings.Join,
	"add1":           func(i int) int { return i + 1 },
	"args":           func(i int, f Finding) findingArgs { return findingArgs{I: i, F: f} },
	"count":          countLabel,
	"int":            func(v int64) int { return int(v) },
	"sortedKeys": func(m map[string]string) []string {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys
	},
	"lastRun": func(runs []Run) Run { return runs[len(runs)-1] },
	"at": func(values []any, i int) any {
		if i < len(values) {
			return values[i]
		}
		return nil
	},
	"verdict": func(c Comparison) string {
		switch {
		case c.Equal:
			return "equal"
		case !c.Complete && c.Summary.Added+c.Summary.Removed+c.Summary.Changed == 0:
			return "incomplete"
		}
		return "different"
	},
}).Parse(htmlSource))

const htmlSource = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="generator" content="{{.Generator.Name}} {{.Generator.Version}}">
<title>{{title .}}</title>
<style>
:root { --fg: #1f2328; --muted: #59636e; --border: #d1d9e0; --bg-soft: #f6f8fa; --critical: #a40e26; --high: #cf222e; --medium: #9a6700; --low: #0969da; --info: #59636e; }
* { box-sizing: border-box; }
body { margin: 0 auto; max-width: 960px; padding: 24px 16px 48px; color: var(--fg); background: #fff; font: 14px/1.5 -apple-system, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; }
h1 { font-size: 22px; margin: 0 0 4px; word-break: break-word; }
h2 { font-size: 17px; margin: 32px 0 8px; padding-bottom: 4px; border-bottom: 1px solid var(--border); }
h3 { font-size: 15px; margin: 20px 0 6px; }
p, ul { margin: 6px 0; }
.muted { color: var(--muted); }
table { border-collapse: collapse; margin: 8px 0; width: 100%; font-size: 13px; }
th, td { border: 1px solid var(--border); padding: 4px 8px; text-align: left; vertical-align: top; word-break: break-word; }
th { background: var(--bg-soft); font-weight: 600; }
td.num { text-align: right; font-variant-numeric: tabular-nums; }
table.facts th { width: 160px; }
pre { margin: 6px 0; padding: 8px 10px; background: var(--bg-soft); border: 1px solid var(--border); border-radius: 4px; overflow-x: auto; white-space: pre-wrap; word-break: break-word; font: 12px/1.45 Consolas, "SFMono-Regular", Menlo, monospace; }
code { font: 12px Consolas, "SFMono-Regular", Menlo, monospace; }
.finding { border: 1px solid var(--border); border-left-width: 4px; border-radius: 4px; padding: 8px 12px; margin: 12px 0; break-inside: avoid; }
.finding.critical { border-left-color: var(--critical); } .finding.high { border-left-color: var(--high); } .finding.medium { border-left-color: var(--medium); }
.finding.low { border-left-color: var(--low); } .finding.informational { border-left-color: var(--info); }
.badge { display: inline-block; padding: 0 6px; border: 1px solid var(--border); border-radius: 10px; font-size: 11px; font-weight: 600; text-transform: uppercase; margin-right: 4px; }
.label { display: inline-block; padding: 0 5px; border-radius: 3px; background: var(--bg-soft); border: 1px solid var(--border); font-size: 11px; }
footer { margin-top: 40px; color: var(--muted); font-size: 12px; }
@media print { body { padding: 0; max-width: none; } h2 { break-after: avoid; } pre, table, .finding { break-inside: avoid; } }
</style>
</head>
<body>
<header>
<h1>{{title .}}</h1>
<p class="muted">{{generated .}}</p>
</header>

<table class="facts">
<tr><th>Session</th><td>{{kindLabel .Session.Kind}} <code>{{.Session.ID}}</code></td></tr>
<tr><th>Started</th><td>{{when .Session.StartedAt}}</td></tr>
<tr><th>Connection</th><td>{{if .Connection.Name}}{{.Connection.Name}}{{else}}none{{end}}</td></tr>
{{with serverLine .Connection.Server}}<tr><th>Server</th><td>{{.}}</td></tr>{{end}}
{{with .Connection.Database}}<tr><th>Database</th><td>{{.}}</td></tr>{{end}}
<tr><th>Write access</th><td>{{accessText .Connection.WriteAccess}}{{with .Connection.WriteAccess}}{{if or .Reasons .Error}}<ul>{{range .Reasons}}<li>{{.Kind}}: {{.Text}}</li>{{end}}{{with .Error}}<li>{{.}}</li>{{end}}</ul>{{end}}{{end}}</td></tr>
{{if .Runs}}{{with lastRun .Runs}}<tr><th>Outcome</th><td>{{outcome .Outcome}}, {{count (int .Rows) "row" "rows"}}, {{.ElapsedMs}} ms</td></tr>{{end}}{{end}}
{{with .Diagnosis}}<tr><th>Findings</th><td>{{len .Findings}}</td></tr>{{end}}
</table>
{{with .Session.Note}}<p>{{.}}</p>{{end}}

{{with .Diagnosis}}
<h2>Findings ({{len .Findings}})</h2>
{{if not .Findings}}<p>No findings.</p>{{end}}
{{range $i, $f := .Findings}}{{template "finding" (args $i $f)}}{{end}}
{{if .Dismissed}}
<h2>Dismissed by probes ({{len .Dismissed}})</h2>
<ul>{{range .Dismissed}}<li><strong>{{.Finding.Title}}</strong> ({{.Finding.RuleID}}, line {{.Finding.Span.Line}}): {{.Reason}}</li>{{end}}</ul>
{{end}}
{{if .Probes}}
<h2>Probes ({{len .Probes}})</h2>
{{range .Probes}}
<h3>{{.Title}} <span class="label">{{if .Ran}}ran{{else}}not run{{end}}</span></h3>
{{with .Proves}}<p>{{.}}</p>{{end}}
{{with .SQL}}<pre>{{.}}</pre>{{end}}
{{if .Params}}<ul>{{range .Params}}<li>Parameter <code>{{.Name}}</code> = <code>{{.Value}}</code></li>{{end}}</ul>{{end}}
{{with .Result}}
{{if .Error}}<p>Failed after {{.ElapsedMs}} ms: {{.Error}}</p>{{else}}<p>Result ({{.ElapsedMs}} ms): {{.Summary}}</p>{{end}}
{{if .Values}}<table><tr><th>Measure</th><th>Value</th></tr>{{$v := .Values}}{{range sortedKeys .Values}}<tr><td>{{.}}</td><td>{{index $v .}}</td></tr>{{end}}</table>{{end}}
{{end}}
{{end}}
{{end}}
{{end}}

<h2>Query</h2>
{{if .Query.Stored}}<pre>{{.Query.SQL}}</pre>{{else}}<p>The SQL text was not stored (the history's “Store SQL text” setting was off).</p>{{end}}

{{if .Runs}}
<h2>Runs ({{len .Runs}})</h2>
{{range $i, $r := .Runs}}
<h3>Run {{add1 $i}}: {{outcome .Outcome}}</h3>
<ul>
<li>Started {{when .StartedAt}}, {{.ElapsedMs}} ms, {{count (int .Rows) "row" "rows"}}</li>
<li>Policy: {{policyLine .Policy}}</li>
{{with .Error}}<li>Error: {{.}}</li>{{end}}
{{range .ResultSets}}<li>Result set (batch {{add1 .Batch}}): {{count .Rows "row" "rows"}}; columns {{join .Columns ", "}}</li>{{end}}
</ul>
{{if .Messages}}<p>Messages:</p><ul>{{range .Messages}}<li>[{{.Kind}}] {{.Text}}</li>{{end}}</ul>{{end}}
{{range .Samples}}
<p>Result set {{add1 .ResultSet}} ({{count (len .Rows) "row kept" "rows kept"}}{{if .Truncated}}, first rows only{{end}}):</p>
{{if .Columns}}<table><tr>{{range .Columns}}<th>{{.}}</th>{{end}}</tr>{{$cols := .Columns}}{{range .Rows}}{{$row := .}}<tr>{{range $j, $c := $cols}}<td>{{cell (at $row $j)}}</td>{{end}}</tr>{{end}}</table>{{end}}
{{end}}
{{end}}
{{end}}
<p class="muted">{{.ResultSamples.Note}}</p>

{{if .Plans}}
<h2>Plans ({{len .Plans}})</h2>
{{range .Plans}}
<h3>{{capitalize .Mode}} plan, batch {{add1 .Batch}} <span class="label">{{planSource .Source}}</span></h3>
{{if .Error}}<p>{{.Error}}</p>{{else}}
{{range $i, $s := .Statements}}
<p>Statement {{add1 $i}} ({{.Type}}): {{count .Operators "operator" "operators"}}, estimated {{optNum .Estimated.Rows}} rows, estimated cost {{optNum .Estimated.SubtreeCost}}{{with .Actual}}; actual {{optNum .ElapsedMs}} ms elapsed, {{optNum .CPUMs}} ms CPU{{end}}.</p>
{{if .CostliestOperators}}<table><tr><th>Operator</th><th>Objects</th><th>Est. rows</th><th>Est. cost</th><th>Actual rows</th><th>Executions</th></tr>
{{range .CostliestOperators}}<tr><td>{{.PhysicalOp}} (node {{.NodeID}})</td><td>{{join .Objects ", "}}</td><td class="num">{{optNum .Estimated.Rows}}</td><td class="num">{{optNum .Estimated.Cost}}</td>{{if .Actual}}<td class="num">{{optNum .Actual.Rows}}</td><td class="num">{{optNum .Actual.Executions}}</td>{{else}}<td class="num">–</td><td class="num">–</td>{{end}}</tr>
{{end}}</table>{{end}}
{{if or .EstimateGaps .Warnings}}<ul>
{{range .EstimateGaps}}<li>Estimate gap at {{.PhysicalOp}} (node {{.NodeID}}): estimated {{num .EstimatedRows}} rows, actual {{num .ActualRows}} ({{num .Factor}}×, {{if .Under}}under-estimated{{else}}over-estimated{{end}})</li>{{end}}
{{range .Warnings}}<li>Warning ({{.Kind}}): {{.Text}}</li>{{end}}
</ul>{{end}}
{{end}}
{{end}}
{{end}}
{{end}}

{{if .RowCounts}}
<h2>Row counts</h2>
<p class="muted">Each step's rows are labelled: measured by a probe, measured in an actual plan, or estimated. A step nothing measured shows –.</p>
{{range .RowCounts}}
<h3>{{upper .Kind}} statement, line {{.Line}} (batch {{add1 .Batch}})</h3>
<table><tr><th>Step</th><th>Rows</th><th>Source</th><th>Changes</th></tr>
{{range .Steps}}<tr><td>{{.Label}}</td><td class="num">{{optNum .Rows}}</td><td>{{rowSource .Source}}</td><td>{{range $i, $c := .Changes}}{{if $i}}; {{end}}{{.Label}} ({{rowSource .Source}}){{end}}</td></tr>
{{end}}</table>
{{end}}
{{end}}

{{if .Comparisons}}
<h2>Comparisons ({{len .Comparisons}})</h2>
{{range $i, $c := .Comparisons}}
<h3>{{add1 $i}}. {{.Left.Title}} vs {{.Right.Title}}: {{verdict .}}</h3>
<ul>
<li>Compared {{when .ComparedAt}}, mode {{.Mode}}{{if .Keys}}, keys {{join .Keys ", "}}{{end}}, strings {{.Strings}}</li>
{{with .Summary}}<li>Left {{.LeftRows}} rows, right {{.RightRows}} rows: {{.Same}} same, {{.Added}} added, {{.Removed}} removed, {{.Changed}} changed, {{.DuplicateKeys}} duplicate keys</li>{{end}}
{{range .Incomplete}}<li>Incomplete: {{.}}</li>{{end}}
{{if .OnlyLeft}}<li>Only on the left (not compared): {{join .OnlyLeft ", "}}</li>{{end}}
{{if .OnlyRight}}<li>Only on the right (not compared): {{join .OnlyRight ", "}}</li>{{end}}
{{range .Notes}}<li>{{.}}</li>{{end}}
</ul>
{{if not .DifferencesKept}}<p class="muted">The differing rows are not included: the history kept no result samples.</p>
{{else if .Differences}}<table><tr><th>Change</th><th>Side</th>{{range .Columns}}<th>{{.Left}}</th>{{end}}</tr>
{{$cols := .Columns}}{{range .Differences}}{{$d := .}}{{if .Left}}<tr><td>{{$d.Kind}}</td><td>left</td>{{range $j, $col := $cols}}<td>{{cell (at $d.Left $j)}}</td>{{end}}</tr>{{end}}{{if .Right}}<tr><td>{{$d.Kind}}</td><td>right</td>{{range $j, $col := $cols}}<td>{{cell (at $d.Right $j)}}</td>{{end}}</tr>{{end}}
{{end}}</table>{{end}}
{{end}}
{{end}}

<footer>{{generated .}} Report schema {{.SchemaVersion}}.</footer>
</body>
</html>
{{define "finding"}}{{$f := .F}}
<div class="finding {{$f.Severity}}">
<h3>{{add1 .I}}. <span class="badge">{{$f.Severity}}</span><span class="badge">{{classification $f.Classification}}</span>{{$f.Title}}</h3>
<p class="muted">Rule {{$f.RuleID}}, line {{$f.Span.Line}}, column {{$f.Span.Column}}.</p>
{{with $f.Explanation}}<p>{{.}}</p>{{end}}
{{if $f.Evidence}}<p>Evidence:</p><ul>
{{range $f.Evidence}}<li><strong>{{.Kind}}</strong>: {{.Summary}}
{{with .Static}}{{with .Text}}<pre>{{.}}</pre>{{end}}{{end}}
{{with .Metadata}}<br><code>{{.Object}}{{with .Column}}.{{.}}{{end}}</code>: {{.Property}} = {{.Value}}{{end}}
{{with .Plan}}<br>{{.Operator}} (node {{.NodeID}}): {{.Property}} = {{.Value}} <span class="label">{{if .Actual}}actual{{else}}estimated{{end}}</span>{{end}}
{{with .Probe}}{{with .SQL}}<pre>{{.}}</pre>{{end}}{{with .Result}}Result: {{.}}{{end}}{{end}}
</li>{{end}}
</ul>{{end}}
{{with $f.Correction}}<p>Suggested correction: {{.Description}}</p>{{with .Replacement}}<pre>{{.}}</pre>{{end}}{{end}}
</div>
{{end}}`
