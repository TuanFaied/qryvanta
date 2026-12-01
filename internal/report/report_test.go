package report

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/TuanFaied/qryvanta/internal/compare"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/diagnostics"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/instrumentation"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/querygraph"
	"github.com/TuanFaied/qryvanta/internal/rowcount"
	"github.com/TuanFaied/qryvanta/internal/security"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var ctx = context.Background()

// The stored scenario: scenario 01 (employees without a department), run with its actual plan
// and debugged, its probe approved, and compared with the corrected query.

const scenarioSQL = `-- Question: list every employee with their department.
SELECT e.EmployeeID, e.Name, d.Name AS Department
FROM dbo.Employees AS e
INNER JOIN dbo.Departments AS d ON d.DepartmentID = e.DepartmentID
ORDER BY e.EmployeeID;
`

var (
	started  = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	reported = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	gen      = Generator{Name: "Qryvanta", Version: "1.0.0-test", Commit: "abc1234"}
)

func span(text string) diagnostics.Span {
	i := strings.Index(scenarioSQL, text)
	line := strings.Count(scenarioSQL[:i], "\n") + 1
	col := i - strings.LastIndex(scenarioSQL[:i], "\n")
	return diagnostics.Span{Offset: i, Length: len(text), Line: line, Column: col}
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "tests", "plans", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func f64(v float64) *float64 { return &v }

// recordScenario records the scenario session in a new history and reads it back.
func recordScenario(t *testing.T, samples bool) session.Detail {
	t.Helper()
	st, err := storage.Open(filepath.Join(t.TempDir(), storage.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	policy := storage.Policy{StoreSQLText: true, StoreResultSamples: samples, SampleMaxRows: 3, SampleMaxBytes: 1 << 16}
	rec := session.New(func() *storage.Store { return st }, func() storage.Policy { return policy })
	actual := readFixture(t, "01_employees_without_department.buggy.actual.sqlplan")
	conn := &session.Connection{
		Server: session.ServerOf(connection.ServerInfo{ServerName: "SQLDEV01", ProductVersion: "16.0.4135.4", ProductLevel: "RTM",
			Edition: "Developer Edition (64-bit)", EngineEdition: 3, Database: "QryvantaFixtures", Login: "qryvanta_reader"}),
		Access: &connection.WriteAccess{Database: "QryvantaFixtures", Level: connection.AccessReadOnly, Reasons: []connection.AccessReason{}},
	}
	run := session.Run{
		ID: "run-01", SessionID: "run-01", StartedAt: started, FinishedAt: started.Add(42 * time.Millisecond),
		ConnectionID: "conn-1", ConnectionName: "Fixtures", Database: "QryvantaFixtures", SQL: scenarioSQL,
		Policy: session.Policy{ReadOnly: true, TimeoutSeconds: 30, MaxRows: 10000, MaxResultBytes: 64 << 20},
		Summary: executor.Summary{Outcome: executor.OutcomeSucceeded, ElapsedMs: 42, TotalRows: 9,
			ResultSets: []executor.ResultSet{{Index: 0, Batch: 0, Rows: 9, Columns: []executor.Column{{Name: "EmployeeID", Type: "INT"},
				{Name: "Name", Type: "NVARCHAR"}, {Name: "Department", Type: "NVARCHAR"}}}},
			Messages: []executor.Message{{Kind: "info", Text: "(9 rows affected)", AfterResultSet: 1}}},
		Plans: []executor.Plan{{Mode: executor.PlanActual, Batch: 0, Execution: 1, Statement: 1, XML: actual}},
		Samples: []storage.ResultSet{{Columns: []string{"EmployeeID", "Name", "Department"}, Rows: [][]any{
			{float64(1), "Ann", "Sales"}, {float64(2), "Bob", "Sales"}, {float64(3), "Cy", "R&D"}, {float64(4), "Di", "R&D"}}}},
		Connection: conn,
	}
	if err := rec.RecordRun(ctx, run); err != nil {
		t.Fatal(err)
	}

	join := span("INNER JOIN dbo.Departments AS d ON d.DepartmentID = e.DepartmentID")
	onCol := span("e.DepartmentID")
	finding := diagnostics.Finding{
		RuleID: "QRY-JOIN-005", Title: "INNER JOIN on a nullable column drops rows", Severity: diagnostics.SeverityMedium,
		Explanation:    "Employees whose DepartmentID is NULL, or names a missing department, have no match and are left out.",
		Classification: diagnostics.Confirmed, Span: join,
		Evidence: []diagnostics.Evidence{
			{Kind: diagnostics.EvidenceStatic, Summary: "The join is an INNER JOIN.", Static: &diagnostics.StaticEvidence{Span: join, Text: "INNER JOIN dbo.Departments AS d ON d.DepartmentID = e.DepartmentID"}},
			{Kind: diagnostics.EvidenceMetadata, Summary: "DepartmentID allows NULL.", Metadata: &diagnostics.MetadataEvidence{Object: "dbo.Employees", Column: "DepartmentID", Property: "nullable", Value: "yes"}},
			{Kind: diagnostics.EvidencePlan, Summary: "The join returned fewer rows than the employees scanned.", Plan: &diagnostics.PlanEvidence{NodeID: 2, Operator: "Hash Match", Property: "ActualRows", Value: "9", Actual: true}},
			{Kind: diagnostics.EvidenceProbe, Summary: "3 employees have no department.", Probe: &diagnostics.ProbeEvidence{SQL: "SELECT COUNT_BIG(*) FROM [dbo].[Employees] AS e WHERE NOT EXISTS (SELECT 1 FROM [dbo].[Departments] AS d WHERE d.[DepartmentID] = e.[DepartmentID])", Result: "3 rows"}},
		},
		Correction: &diagnostics.Correction{Description: "Keep every employee with a LEFT JOIN.", Span: span("INNER JOIN"), Replacement: "LEFT JOIN"},
	}
	info := diagnostics.Finding{RuleID: "QRY-COUNT-001", Title: "A note with `backticks`, *stars* and <tags>", Severity: diagnostics.SeverityInformational,
		Classification: diagnostics.Potential, Span: onCol, Evidence: []diagnostics.Evidence{}}
	dismissed := diagnostics.Finding{RuleID: "QRY-JOIN-003", Title: "Join on non-key columns", Severity: diagnostics.SeverityMedium,
		Classification: diagnostics.Potential, Span: join, Evidence: []diagnostics.Evidence{}}
	diag := session.Diagnosis{
		Statements: 1,
		Findings:   []diagnostics.Finding{info, finding},
		Dismissed:  []instrumentation.Dismissal{{Finding: dismissed, Reason: "Every DepartmentID matches at most one department (measured)."}},
		Probes: []instrumentation.Probe{
			{ID: "p1", Kind: diagnostics.MeasureUnmatched, Title: "Employees without a matching department", Proves: "How many rows the INNER JOIN drops.",
				SQL:    "SELECT COUNT_BIG(*) FROM [dbo].[Employees] AS e WHERE NOT EXISTS (SELECT 1 FROM [dbo].[Departments] AS d WHERE d.[DepartmentID] = e.[DepartmentID])",
				Params: []instrumentation.Param{}, Findings: []int{1}},
			{ID: "p2", Kind: diagnostics.MeasureFanOut, Title: "Departments per DepartmentID", Proves: "Whether the join can multiply rows.",
				SQL: "SELECT TOP (1) COUNT_BIG(*) FROM [dbo].[Departments] GROUP BY [DepartmentID] ORDER BY 1 DESC", Params: []instrumentation.Param{}, Findings: []int{0}},
		},
		Results: []instrumentation.Result{{ProbeID: "p1", ElapsedMs: 3, Summary: "3 employees have no matching department.", ShowsProblem: true,
			Values: map[string]string{"unmatched_rows": "3", "total_rows": "12"}}},
		Steps:    []session.Step{{Step: "parse", Status: "done", Reason: "1 batch(es), 1 statement(s)."}, {Step: "runProbes", Status: "done", Reason: "1 probe(s) ran; 1 finding(s) dismissed."}},
		PlanMode: "actual",
		Plans:    []session.PlanDoc{{Mode: "actual", Batch: 0, XML: actual}},
	}
	stmtSpan := parser.Span{Offset: strings.Index(scenarioSQL, "SELECT"), Length: len(scenarioSQL) - strings.Index(scenarioSQL, "SELECT") - 1, Line: 2, Column: 1}
	structure := &session.Structure{
		Graph: querygraph.Graph{Version: 1, Order: "logical", Statements: []querygraph.Statement{{Batch: 0, Kind: "select", Span: stmtSpan,
			Nodes: []querygraph.Node{{ID: "n1", Kind: "table", Label: "dbo.Employees AS e"}, {ID: "n2", Kind: "table", Label: "dbo.Departments AS d"},
				{ID: "n3", Kind: "join", Label: "INNER JOIN", JoinType: "inner"}, {ID: "n4", Kind: "output", Label: "Result"}},
			Edges: []querygraph.Edge{{From: "n1", To: "n3", Kind: "rows"}, {From: "n2", To: "n3", Kind: "rows"}, {From: "n3", To: "n4", Kind: "rows"}}}}},
		Overlay: rowcount.Overlay{Statements: []rowcount.Statement{{Batch: 0, Span: stmtSpan, Steps: []rowcount.Step{
			{Node: "n1", Out: rowcount.Count{Rows: f64(12), Source: rowcount.SourceProbe, Detail: "12 rows (probe)."}, Changes: []rowcount.Change{}},
			{Node: "n2", Out: rowcount.Count{Rows: f64(4), Source: rowcount.SourceEstimated, Detail: "Estimated by the plan."}, Changes: []rowcount.Change{}},
			{Node: "n3", Out: rowcount.Count{Rows: f64(9), Source: rowcount.SourceActual, Detail: "Hash Match (node 2)."}, Changes: []rowcount.Change{
				{Kind: rowcount.ChangeDropped, Label: "−3 dbo.Employees rows", Rows: f64(3), Source: rowcount.SourceProbe, Detail: "3 employees have no matching department.",
					Findings: []rowcount.FindingRef{{RuleID: "QRY-JOIN-005", Title: finding.Title, Span: join}}}}},
			{Node: "n4", Out: rowcount.Count{Detail: "Unavailable: nothing measured this step."}, Changes: []rowcount.Change{}},
		}}}},
	}
	meta := session.Meta{ID: "run-01", StartedAt: started, ConnectionID: "conn-1", ConnectionName: "Fixtures", Database: "QryvantaFixtures", SQL: scenarioSQL, Connection: conn}
	if err := rec.RecordDiagnosis(ctx, meta, diag, structure); err != nil {
		t.Fatal(err)
	}
	cmp := session.Comparison{
		ComparedAt: started.Add(5 * time.Minute),
		Left:       session.ComparisonSide{RunID: "run-01", Title: "01 buggy", Rows: 9},
		Right:      session.ComparisonSide{RunID: "run-02", Title: "01 correct", Rows: 12},
		Options:    session.ComparisonOptions{Keys: []string{"EmployeeID"}, Strings: compare.StringsExact},
		Result: compare.Result{Mode: compare.ModeKey, Complete: true, Incomplete: []string{},
			Columns:  []compare.ColumnPair{{Left: "EmployeeID", Right: "EmployeeID", Kind: "exact", Key: true}, {Left: "Name", Right: "Name", Kind: "string"}, {Left: "Department", Right: "Department", Kind: "string"}},
			OnlyLeft: []string{}, OnlyRight: []string{},
			Summary: compare.Summary{LeftRows: 9, RightRows: 12, Same: 9, Added: 3},
			Rows: []compare.RowDiff{{Kind: compare.RowAdded, Key: []executor.Value{float64(10)}, Right: []executor.Value{float64(10), "Jun", nil}},
				{Kind: compare.RowAdded, Key: []executor.Value{float64(11)}, Right: []executor.Value{float64(11), "Kim", nil}},
				{Kind: compare.RowAdded, Key: []executor.Value{float64(12)}, Right: []executor.Value{float64(12), "Lee", nil}}},
			DuplicateKeys: []compare.DuplicateKey{}, Notes: []string{"NULL equals NULL."}},
	}
	if err := rec.RecordComparison(ctx, "run-01", cmp); err != nil {
		t.Fatal(err)
	}
	if err := rec.SetNote(ctx, "run-01", "Employees missing from the department list", "Seen in ticket 42."); err != nil {
		t.Fatal(err)
	}
	d, err := rec.Get(ctx, "run-01")
	if err != nil {
		t.Fatal(err)
	}
	// UpdatedAt is the time of recording; the golden files need a fixed one.
	d.Session.UpdatedAt = started.Add(5 * time.Minute)
	return d
}

func render(t *testing.T, r Report, f Format) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, r, f); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/report -update to create it)", err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from the golden file (run go test ./internal/report -update and review the diff):\n%s", name, firstDiff(string(got), string(want)))
	}
}

func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			return "line " + strconv.Itoa(i+1) + ":\n got: " + a + "\nwant: " + b
		}
	}
	return ""
}

func TestGoldenReports(t *testing.T) {
	r := Build(recordScenario(t, true), gen, reported)
	golden(t, "scenario01.json", render(t, r, JSON))
	golden(t, "scenario01.md", render(t, r, Markdown))
	golden(t, "scenario01.html", render(t, r, HTML))
}

func TestGoldenReportWithoutSamples(t *testing.T) {
	r := Build(recordScenario(t, false), gen, reported)
	golden(t, "scenario01-no-samples.md", render(t, r, Markdown))
	if r.ResultSamples.Included || len(r.Runs[0].Samples) != 0 || r.Comparisons[0].DifferencesKept || len(r.Comparisons[0].Differences) != 0 {
		t.Fatalf("result rows without samples: %+v", r)
	}
	md := string(render(t, r, Markdown))
	for _, want := range []string{"No result rows are included", "The differing rows are not included"} {
		if !strings.Contains(md, want) {
			t.Fatalf("the report does not say %q", want)
		}
	}
}

func schema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	path, err := filepath.Abs(filepath.Join("..", "..", "docs", "reports", "session-report.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(path)
	if err != nil {
		t.Fatalf("the published schema does not compile: %v", err)
	}
	return s
}

func validate(t *testing.T, s *jsonschema.Schema, doc []byte) {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(v); err != nil {
		t.Fatalf("the report does not validate against the published schema: %v", err)
	}
}

func TestJSONReportsValidateAgainstThePublishedSchema(t *testing.T) {
	s := schema(t)
	validate(t, s, render(t, Build(recordScenario(t, true), gen, reported), JSON))
	validate(t, s, render(t, Build(recordScenario(t, false), gen, reported), JSON))

	// A plain run, and a session recorded without SQL text, plans or connection.
	plain := session.Detail{Session: session.SessionRecord{ID: "r", Kind: storage.KindRun}, Runs: []session.RunRecord{{ID: "r", Outcome: "failed",
		Error: "Invalid object name 'dbo.Nope'.", ResultSets: []session.ResultSetInfo{}, Messages: []executor.Message{{Kind: "error", Number: 208, Text: "Invalid object name 'dbo.Nope'."}},
		Plans: []session.PlanDoc{{Mode: "estimated", XML: "not xml"}}, Samples: []storage.Sample{}}}, Comparisons: []session.Comparison{}}
	r := Build(plain, gen, reported)
	if r.Diagnosis != nil || r.Query.Stored || r.Plans[0].Error == "" {
		t.Fatalf("plain run report = %+v", r)
	}
	validate(t, s, render(t, r, JSON))

	// Something the schema forbids is caught: the test really validates.
	var doc map[string]any
	if err := json.Unmarshal(render(t, r, JSON), &doc); err != nil {
		t.Fatal(err)
	}
	doc["password"] = "x"
	bad, _ := json.Marshal(doc)
	val, _ := jsonschema.UnmarshalJSON(bytes.NewReader(bad))
	if s.Validate(val) == nil {
		t.Fatal("the schema accepted an unknown property")
	}
}

func TestTheSchemaVersionIsTheOnePublished(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "reports", "session-report.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	major := strings.SplitN(SchemaVersion, ".", 2)[0]
	if !strings.Contains(string(b), `"pattern": "^`+major+`\\.[0-9]+$"`) || !strings.Contains(string(b), "Schema version "+SchemaVersion) {
		t.Fatalf("docs/reports/session-report.schema.json does not describe version %s", SchemaVersion)
	}
}

func TestHTMLEscapesSessionTextAndLoadsNothing(t *testing.T) {
	d := recordScenario(t, true)
	evil := `SELECT '<script>alert(1)</script>' AS x, '"><img src=x onerror=alert(2)>' AS y -- </pre><a href="https://example.com">`
	d.Session.SQL, d.Session.Title, d.Session.Note = evil, `<b>title</b>`, `<iframe src="https://example.com"></iframe>`
	d.Runs[0].Messages = append(d.Runs[0].Messages, executor.Message{Kind: "info", Text: `<script src="https://evil.example/x.js"></script>`})
	d.Runs[0].Samples[0].Rows = append(d.Runs[0].Samples[0].Rows, []any{float64(9), `<style>body{background:url(https://evil.example/)}</style>`, "x"})
	d.Diagnosis.Findings[0].Explanation = `<link rel="stylesheet" href="https://evil.example/a.css">`
	html := string(render(t, Build(d, gen, reported), HTML))

	// Session text never becomes markup: every tag it holds is escaped.
	for _, bad := range []string{"<script", "<img", "<iframe", "<link", "<a ", "<b>", "<style>body"} {
		if strings.Contains(strings.ToLower(html), bad) {
			t.Fatalf("the HTML report contains %q", bad)
		}
	}
	// The report's own markup references nothing outside the file.
	plain := strings.ToLower(string(render(t, Build(recordScenario(t, true), gen, reported), HTML)))
	for _, bad := range []string{"<script", "src=", "href=", "url(", "http://", "https://", "@import", "<link", "<img", "<iframe", "<object", "<embed"} {
		if strings.Contains(plain, bad) {
			t.Fatalf("the HTML report references something outside it: %q", bad)
		}
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;b&gt;title&lt;/b&gt;", "&lt;iframe"} {
		if !strings.Contains(html, want) {
			t.Fatalf("the HTML report lost the escaped text %q", want)
		}
	}
	if !strings.Contains(html, `content="default-src 'none'; style-src 'unsafe-inline'"`) {
		t.Fatal("the HTML report has no Content-Security-Policy forbidding loads")
	}
	if strings.Count(html, "<style>") != 1 {
		t.Fatal("the HTML report has more than its own inline style")
	}
}

func TestMarkdownEscapesSessionText(t *testing.T) {
	d := recordScenario(t, true)
	d.Session.Title = "Title with [a link](https://evil.example) and <b>html</b> | pipe"
	d.Session.SQL = "SELECT '```' AS fence\n```\n# not a heading"
	md := string(render(t, Build(d, gen, reported), Markdown))
	if strings.Contains(md, "[a link](https://") || strings.Contains(md, "<b>") {
		t.Fatalf("the Markdown report lets formatting through:\n%s", md[:200])
	}
	if !strings.Contains(md, "````sql\nSELECT '```' AS fence\n```\n# not a heading\n````") {
		t.Fatal("the SQL fence is not longer than the backticks in the SQL")
	}
}

func TestReportsNeverHoldCredentials(t *testing.T) {
	d := recordScenario(t, true)
	const secret = "S3cret-Pa55"
	d.Runs[0].Error = "login failed: server=sql1;user id=sa;password=" + secret + ";encrypt=true"
	d.Runs[0].Messages = append(d.Runs[0].Messages, executor.Message{Kind: "error", Text: "sqlserver://sa:" + secret + "@sql1:1433?database=x"})
	d.Diagnosis.Results[0].Error = "pwd=" + secret
	r := Build(d, gen, reported)
	for _, f := range []Format{JSON, Markdown, HTML} {
		out := string(render(t, r, f))
		if strings.Contains(out, secret) {
			t.Fatalf("the %s report contains the password", f)
		}
		// The login the session connected with is not recorded either.
		if strings.Contains(out, "qryvanta_reader") {
			t.Fatalf("the %s report contains the login", f)
		}
	}
	// No field of the report can hold a secret.
	checkFields(t, reflect.TypeOf(Report{}), "Report", map[reflect.Type]bool{})
}

// checkFields fails when a report field's JSON name looks like it holds a secret or a connection
// string (security.IsSensitiveKey).
func checkFields(t *testing.T, typ reflect.Type, path string, seen map[reflect.Type]bool) {
	t.Helper()
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || seen[typ] || typ.PkgPath() != reflect.TypeOf(Report{}).PkgPath() {
		return
	}
	seen[typ] = true
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if security.IsSensitiveKey(name) || strings.EqualFold(name, "login") || strings.EqualFold(name, "user") {
			t.Errorf("%s.%s (%q) may hold a secret", path, f.Name, name)
		}
		checkFields(t, f.Type, path+"."+f.Name, seen)
	}
}

func TestFormats(t *testing.T) {
	for in, want := range map[string]Format{"json": JSON, "MD": Markdown, "markdown": Markdown, "html": HTML, "htm": HTML} {
		if got, err := ParseFormat(in); err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := ParseFormat("pdf"); err == nil {
		t.Error("ParseFormat(pdf) succeeded")
	}
	for in, want := range map[string]Format{"a/report.json": JSON, `C:\r\x.md`: Markdown, "x.HTML": HTML} {
		if got, err := FormatOfPath(in); err != nil || got != want {
			t.Errorf("FormatOfPath(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"report", "dir.d/report", "x.txt"} {
		if _, err := FormatOfPath(in); err == nil {
			t.Errorf("FormatOfPath(%q) succeeded", in)
		}
	}
}

func TestFindingsComeFirstMostSevereFirst(t *testing.T) {
	r := Build(recordScenario(t, true), gen, reported)
	if r.Diagnosis.Findings[0].RuleID != "QRY-JOIN-005" || r.Diagnosis.Findings[1].RuleID != "QRY-COUNT-001" {
		t.Fatalf("findings order = %s, %s", r.Diagnosis.Findings[0].RuleID, r.Diagnosis.Findings[1].RuleID)
	}
	// The probes' finding indexes follow the new order.
	if r.Diagnosis.Probes[0].Findings[0] != 0 || r.Diagnosis.Probes[1].Findings[0] != 1 {
		t.Fatalf("probe findings = %v, %v", r.Diagnosis.Probes[0].Findings, r.Diagnosis.Probes[1].Findings)
	}
	if !r.Diagnosis.Probes[0].Ran || r.Diagnosis.Probes[0].Result == nil || r.Diagnosis.Probes[1].Ran || r.Diagnosis.Probes[1].Result != nil {
		t.Fatalf("probes = %+v", r.Diagnosis.Probes)
	}
	md := string(render(t, r, Markdown))
	if strings.Index(md, "## Findings") > strings.Index(md, "## Query") || strings.Index(md, "Evidence:") > strings.Index(md, "### 2.") {
		t.Fatal("the Markdown report does not put findings first, with evidence below each")
	}
	// The actual plan appears once (the run's and the diagnosis's are the same document).
	if len(r.Plans) != 1 || r.Plans[0].Mode != "actual" || r.Plans[0].Statements[0].Operators == 0 {
		t.Fatalf("plans = %+v", r.Plans)
	}
	if !strings.Contains(md, "Generated by Qryvanta 1.0.0-test on 2026-12-01 10:00:00 UTC.") {
		t.Fatal("no Generated by line")
	}
}
