//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/executor"
)

// fixtureOptions saves a profile for the fixture database (QRYVANTA_TEST_MSSQL_* variables)
// in a temporary config, with an in-memory credential store so CI needs no OS keyring.
func fixtureOptions(t *testing.T) app.Options {
	t.Helper()
	server := os.Getenv("QRYVANTA_TEST_MSSQL_SERVER")
	if server == "" {
		t.Skip("QRYVANTA_TEST_MSSQL_SERVER not set; start the fixture database with `docker compose run --rm fixtures`")
	}
	// Read-only mode checks every script with the parser before it runs, so these tests need it.
	if os.Getenv("QRYVANTA_PARSER_PATH") == "" {
		t.Skip("QRYVANTA_PARSER_PATH not set; build the parser sidecar (read-only mode needs it)")
	}
	p := connection.Profile{
		Name: "fixtures", Server: server, Database: "QryvantaSample", Auth: connection.AuthWindows,
		Encrypt:                connection.EncryptMandatory,
		TrustServerCertificate: os.Getenv("QRYVANTA_TEST_MSSQL_TRUST") == "true",
	}
	if port := os.Getenv("QRYVANTA_TEST_MSSQL_PORT"); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatalf("QRYVANTA_TEST_MSSQL_PORT: %v", err)
		}
		p.Port = n
	}
	if user := os.Getenv("QRYVANTA_TEST_MSSQL_USER"); user != "" {
		p.Auth, p.Username = connection.AuthSQL, user
	}
	opts := app.Options{
		ConfigPath:     filepath.Join(t.TempDir(), "config.json"),
		DisableFileLog: true,
		Credentials:    connection.NewMemoryStore(),
	}
	core, err := app.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.Connections().Create(p, os.Getenv("QRYVANTA_TEST_MSSQL_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	_ = core.Close()
	return opts
}

// TestRunSampleQueryJSON runs a documented sample query through "run --format json".
func TestRunSampleQueryJSON(t *testing.T) {
	opts := fixtureOptions(t)
	file := filepath.Join("..", "..", "tests", "sample_queries", "01_employees_without_department.correct.sql")

	var out, errOut bytes.Buffer
	err := cmdRun(context.Background(), []string{"--conn", "fixtures", "--file", file, "--format", "json"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var res runResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if res.Outcome != executor.OutcomeSucceeded || !res.ReadOnly || !res.Guard.Active || res.Database != "QryvantaSample" {
		t.Errorf("result = %+v", res)
	}
	// manifest.json: 12 rows; row 9 has "(no department)", row 11 is EmployeeID 12.
	if len(res.ResultSets) != 1 || len(res.ResultSets[0].Rows) != 12 {
		t.Fatalf("result sets = %+v", res.ResultSets)
	}
	rows := res.ResultSets[0].Rows
	if rows[9][2] != "(no department)" || rows[11][0] != float64(12) {
		t.Errorf("rows[9] = %v, rows[11] = %v", rows[9], rows[11])
	}
}

// TestRunErrorsAndLimitsAgainstFixture checks exit codes, error lines and limits on a real server.
func TestRunErrorsAndLimitsAgainstFixture(t *testing.T) {
	opts := fixtureOptions(t)
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		err := cmdRun(context.Background(), append([]string{"--conn", "fixtures"}, args...), opts, &out, &errOut)
		return out.String(), errOut.String(), exitCode(err, &bytes.Buffer{}, &errOut)
	}

	_, errOut, code := run("--query", "SELECT 1 AS ok;\nSELECT nmae FROM dbo.Customers;")
	if code != exitQueryError || !strings.Contains(errOut, "Msg 207, Level 16, State 1, Line 2") {
		t.Errorf("invalid column: exit %d, stderr %q", code, errOut)
	}

	_, errOut, code = run("--query", "WAITFOR DELAY '00:00:05';", "--timeout", "1")
	if code != exitStopped || !strings.Contains(errOut, "timed out") {
		t.Errorf("timeout: exit %d, stderr %q", code, errOut)
	}

	out, _, code := run("--query", "SELECT TOP (3) name FROM sys.all_objects ORDER BY name;", "--format", "csv", "--max-rows", "2")
	if code != 0 || strings.Count(out, "\n") != 3 {
		t.Errorf("csv with --max-rows 2: exit %d, output %q", code, out)
	}
}

// TestRunGoBatches runs a two-batch script whose second batch reads the first one's temp
// table, and checks the error line is mapped to the script. Local temporary tables are allowed
// in read-only mode.
func TestRunGoBatches(t *testing.T) {
	opts := fixtureOptions(t)
	// The bad column is in a batch of its own: SQL Server compiles a whole batch first, so it
	// would also stop the valid SELECT beside it.
	script := "CREATE TABLE #t (n int);\nINSERT #t VALUES (1), (2);\nGO\nSELECT n FROM #t ORDER BY n;\nGO\nSELECT nope FROM #t;"
	var out, errOut bytes.Buffer
	err := cmdRun(context.Background(), []string{"--conn", "fixtures", "--query", script, "--format", "json"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &bytes.Buffer{}); code != exitQueryError {
		t.Fatalf("exit = %d, want %d (the last batch has an error); stderr %s", code, exitQueryError, errOut.String())
	}
	var res runResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(res.Batches) != 3 || res.Batches[1].Line != 4 || res.Batches[2].Line != 6 {
		t.Fatalf("batches = %+v", res.Batches)
	}
	if len(res.ResultSets) != 1 || res.ResultSets[0].Batch != 1 || len(res.ResultSets[0].Rows) != 2 {
		t.Errorf("result sets = %+v", res.ResultSets)
	}
	var lines []int32
	for _, m := range res.Messages {
		if m.Kind == "error" {
			lines = append(lines, m.ScriptLine)
		}
	}
	if len(lines) != 1 || lines[0] != 6 {
		t.Errorf("error script lines = %v, want [6]; messages %+v", lines, res.Messages)
	}
}

// TestRunReadOnlyRefusalSendsNothing runs a script whose first statements would leave a trace
// (a PRINT message and a result set) followed by one read-only mode refuses. Nothing may
// reach the server: no messages, no result sets.
func TestRunReadOnlyRefusalSendsNothing(t *testing.T) {
	opts := fixtureOptions(t)
	script := "PRINT 'reached the server';\nSELECT 1 AS n;\nUPDATE dbo.Customers SET Name = Name WHERE 1 = 0;"
	var out, errOut bytes.Buffer
	err := cmdRun(context.Background(), []string{"--conn", "fixtures", "--query", script, "--format", "json"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &bytes.Buffer{}); code != exitRefused {
		t.Fatalf("exit = %d, want %d; stderr %s", code, exitRefused, errOut.String())
	}
	var res runResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(res.Messages) != 0 || len(res.ResultSets) != 0 || len(res.Batches) != 0 {
		t.Fatalf("something reached the server: %+v", res)
	}
	if len(res.Refusals) != 1 || res.Refusals[0].Line != 3 || res.Refusals[0].Statement != "UPDATE" {
		t.Errorf("refusals = %+v", res.Refusals)
	}
}

// TestPlanAgainstFixtures captures estimated and actual plans of a sample query through
// "plan", and checks the actual run's results never reach the output.
func TestPlanAgainstFixtures(t *testing.T) {
	opts := fixtureOptions(t)
	file := filepath.Join("..", "..", "tests", "sample_queries", "01_employees_without_department.correct.sql")
	for _, mode := range []string{"--estimated", "--actual"} {
		var out, errOut bytes.Buffer
		err := cmdPlan(context.Background(), []string{"--conn", "fixtures", "--file", file, mode, "--format", "json"}, opts, &out, &errOut)
		if code := exitCode(err, &bytes.Buffer{}, &errOut); code != 0 {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut.String())
		}
		var res planResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("%s: invalid JSON: %v", mode, err)
		}
		if !res.Complete || len(res.Plans) != 1 || !strings.Contains(res.Plans[0].XML, "<ShowPlanXML") {
			t.Fatalf("%s: result = %+v", mode, res)
		}
		// The query lists employees: their names are in the results only, never in a plan.
		if strings.Contains(out.String()+errOut.String(), "Amal Fernando") {
			t.Fatalf("%s: query results reached the output", mode)
		}
	}
}

// TestDiagnoseWithPlanAgainstFixtures: the plan confirms sample 10's cartesian product, with an
// estimated plan (the default with --conn) and with an actual one.
func TestDiagnoseWithPlanAgainstFixtures(t *testing.T) {
	opts := fixtureOptions(t)
	file := filepath.Join("..", "..", "tests", "sample_queries", "10_missing_join_predicate.buggy.sql")
	for _, c := range []struct {
		args   []string
		mode   executor.PlanMode
		actual bool
	}{
		{nil, executor.PlanEstimated, false},
		{[]string{"--plan", "actual"}, executor.PlanActual, true},
	} {
		var out, errOut bytes.Buffer
		args := append([]string{"--conn", "fixtures", "--file", file, "--format", "json", "--probes", "none", "--fail-on", "critical"}, c.args...)
		err := cmdDiagnose(context.Background(), args, opts, &out, &errOut)
		if code := exitCode(err, &bytes.Buffer{}, &errOut); code != 0 {
			t.Fatalf("%s: exit %d: %s", c.mode, code, errOut.String())
		}
		var res diagnoseResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("%s: invalid JSON: %v", c.mode, err)
		}
		if res.Plan != c.mode {
			t.Fatalf("plan = %q, want %q (steps %+v)", res.Plan, c.mode, res.Steps)
		}
		confirmed := false
		for _, f := range res.Findings {
			for _, e := range f.Evidence {
				confirmed = confirmed || (f.RuleID == "QRY-JOIN-001" && string(f.Classification) == "confirmed" &&
					e.Plan != nil && e.Plan.Actual == c.actual && e.Plan.Operator == "Nested Loops")
			}
		}
		if !confirmed {
			t.Fatalf("%s: QRY-JOIN-001 not confirmed by the plan: %+v", c.mode, res.Findings)
		}
	}
}

// TestDiagnoseRowCountsAgainstFixtures: the JSON lists every logical step of sample 01 with its
// rows and their source, and the 3 employees the join drops.
func TestDiagnoseRowCountsAgainstFixtures(t *testing.T) {
	opts := fixtureOptions(t)
	file := filepath.Join("..", "..", "tests", "sample_queries", "01_employees_without_department.buggy.sql")
	var out, errOut bytes.Buffer
	err := cmdDiagnose(context.Background(), []string{"--conn", "fixtures", "--file", file, "--format", "json", "--probes", "all",
		"--plan", "actual", "--fail-on", "critical"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	var res diagnoseResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.RowCounts) != 1 || len(res.RowCounts[0].Steps) < 4 {
		t.Fatalf("rowCounts = %+v", res.RowCounts)
	}
	var join *rowCountStepJSON
	for i, s := range res.RowCounts[0].Steps {
		if s.Kind == "join" {
			join = &res.RowCounts[0].Steps[i]
		}
		if !s.Out.Available() && s.Out.Source != "" {
			t.Fatalf("step %s: an unavailable count with a source: %+v", s.Node, s.Out)
		}
	}
	if join == nil || len(join.Changes) == 0 || join.Changes[0].Label != "−3 dbo.Employees rows" || join.Changes[0].Source != "probe" {
		t.Fatalf("join = %+v", join)
	}
	if !strings.Contains(out.String(), `"source": "actual"`) || !strings.Contains(out.String(), `"rows": null`) {
		t.Fatalf("the JSON should hold actual-plan counts and unavailable (null) ones:\n%s", out.String())
	}
}

// TestCompareAgainstFixtures: scenario 01's buggy result against the corrected one differs by the
// 3 employees without a department (exit 1); a query against itself is equal (exit 0).
func TestCompareAgainstFixtures(t *testing.T) {
	opts := fixtureOptions(t)
	dir := filepath.Join("..", "..", "tests", "sample_queries")
	buggy := filepath.Join(dir, "01_employees_without_department.buggy.sql")
	correct := filepath.Join(dir, "01_employees_without_department.correct.sql")

	var out, errOut bytes.Buffer
	err := cmdCompare(context.Background(), []string{"--conn", "fixtures", "--left", buggy, "--right", correct, "--key", "EmployeeID",
		"--format", "json"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &errOut); code != exitDifferent {
		t.Fatalf("exit %d, want %d: %s", code, exitDifferent, errOut.String())
	}
	var res compareResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if s := res.Result.Summary; res.Result.Mode != "key" || s.Same != 9 || s.Added != 3 || res.Left.Rows != 9 || res.Right.Rows != 12 {
		t.Fatalf("result = %+v", res)
	}

	out.Reset()
	err = cmdCompare(context.Background(), []string{"--conn", "fixtures", "--left", correct, "--right", correct}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &errOut); code != 0 || !strings.Contains(out.String(), "The results are equal.") {
		t.Fatalf("exit %d:\n%s%s", code, out.String(), errOut.String())
	}

	// A key that is not in the results cannot be compared: exit 4, naming the column.
	errOut.Reset()
	err = cmdCompare(context.Background(), []string{"--conn", "fixtures", "--left", buggy, "--right", correct, "--key", "Nope"}, opts, &out, &errOut)
	if code := exitCode(err, &bytes.Buffer{}, &errOut); code != exitNotCompared || !strings.Contains(errOut.String(), `column "Nope" is not in the left result`) {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}
