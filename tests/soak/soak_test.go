//go:build soak

// Package soak runs Qryvanta's core for a few hundred queries, cancellations, parses and parser
// crashes against the fixture SQL Server, and checks that goroutines, sidecar processes and
// memory stay bounded and that shutdown releases everything (#84). It also measures the numbers
// recorded in docs/development/performance.md.
//
//	docker compose run --rm fixtures
//	QRYVANTA_PARSER_PATH=... QRYVANTA_TEST_MSSQL_SERVER=localhost QRYVANTA_TEST_MSSQL_PORT=14333 \
//	QRYVANTA_TEST_MSSQL_USER=qryvanta_reader QRYVANTA_TEST_MSSQL_PASSWORD=... QRYVANTA_TEST_MSSQL_TRUST=true \
//	go test -tags soak -count=1 -v ./tests/soak/
//
// QRYVANTA_SOAK_RUNS sets the number of iterations (default 300).
package soak

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/parser"
	"github.com/TuanFaied/qryvanta/internal/plan"
)

// Bounds the soak checks against. Goroutines may differ by a few (timers, the runtime); a leak
// grows with the number of iterations.
const (
	goroutineSlack = 10
	heapGrowthMax  = 32 << 20
)

func heapAfterGC() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// settledGoroutines waits briefly for goroutines that are finishing, then counts them.
func settledGoroutines(limit int) int {
	deadline := time.Now().Add(5 * time.Second)
	for {
		n := runtime.NumGoroutine()
		if n <= limit || time.Now().After(deadline) {
			return n
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// grown is how much the heap grew from before to after, or zero.
func grown(before, after uint64) uint64 {
	if after < before {
		return 0
	}
	return after - before
}

func mb(b uint64) string {
	if b < 1<<20 {
		return fmt.Sprintf("%d KB", b>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
}

func profile(t *testing.T) (connection.Profile, string) {
	t.Helper()
	server := os.Getenv("QRYVANTA_TEST_MSSQL_SERVER")
	if server == "" || os.Getenv("QRYVANTA_PARSER_PATH") == "" {
		t.Skip("needs the fixture database (QRYVANTA_TEST_MSSQL_*) and the parser sidecar (QRYVANTA_PARSER_PATH)")
	}
	p := connection.Profile{Name: "soak", Server: server, Database: "QryvantaSample", Auth: connection.AuthSQL,
		Username: os.Getenv("QRYVANTA_TEST_MSSQL_USER"), Encrypt: connection.EncryptMandatory,
		TrustServerCertificate: os.Getenv("QRYVANTA_TEST_MSSQL_TRUST") == "true"}
	if port := os.Getenv("QRYVANTA_TEST_MSSQL_PORT"); port != "" {
		p.Port, _ = strconv.Atoi(port)
	}
	return p, os.Getenv("QRYVANTA_TEST_MSSQL_PASSWORD")
}

// bigScript is a script of n statements, to parse.
func bigScript(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "SELECT o.OrderID, c.Name, %d AS n FROM dbo.Orders AS o JOIN dbo.Customers AS c ON c.CustomerID = o.CustomerID WHERE o.Status = N'Shipped' AND o.OrderID > %d;\n", i, i)
	}
	return b.String()
}

// tenThousandRows returns 10,000 rows of an int, a GUID string and a 50-character string.
const tenThousandRows = `SELECT TOP (10000) ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS n,
    CONVERT(varchar(36), NEWID()) AS id, REPLICATE('x', 50) AS pad
FROM sys.all_objects AS a CROSS JOIN sys.all_objects AS b`

func TestSoak(t *testing.T) {
	prof, password := profile(t)
	runs := 300
	if v, err := strconv.Atoi(os.Getenv("QRYVANTA_SOAK_RUNS")); err == nil && v > 0 {
		runs = v
	}
	before, err := sidecarProcesses()
	if err != nil {
		t.Fatalf("list processes: %v", err)
	}
	goroutinesBefore := runtime.NumGoroutine()
	ctx := context.Background()
	numbers := map[string]string{}

	// Startup: the core, connecting, and the first checked query (which starts the sidecar).
	start := time.Now()
	core, err := app.New(app.Options{
		ConfigPath:     filepath.Join(t.TempDir(), "config.json"),
		DisableFileLog: true,
		Credentials:    connection.NewMemoryStore(),
	})
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = core.Close()
		}
	}()
	numbers["core start"] = time.Since(start).Round(time.Millisecond).String()
	saved, err := core.Connections().Create(prof, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.Pool().Connect(ctx, saved.ID); err != nil {
		t.Fatalf("connect: %v", err)
	}
	numbers["connect"] = time.Since(start).Round(time.Millisecond).String()
	run := func(ctx context.Context, sql string, sink executor.Sink) executor.Summary {
		return core.Run(ctx, app.RunOptions{ConnectionID: saved.ID}, executor.Request{SQL: sql, Database: prof.Database, Limits: core.ExecutionLimits()}, sink)
	}
	if sum := run(ctx, "SELECT 1 AS one", &executor.Collector{}); sum.Outcome != executor.OutcomeSucceeded {
		t.Fatalf("first query: %s %q", sum.Outcome, sum.Error)
	}
	numbers["first query (cold sidecar)"] = time.Since(start).Round(time.Millisecond).String()

	ours := func() map[int]int64 {
		t.Helper()
		all, err := sidecarProcesses()
		if err != nil {
			t.Fatalf("list processes: %v", err)
		}
		for pid := range before {
			delete(all, pid)
		}
		return all
	}

	// Warm up, then take the baseline.
	for range 20 {
		run(ctx, "SELECT TOP (100) * FROM dbo.Orders", &executor.Collector{})
	}
	goroutinesBase, heapBase := runtime.NumGoroutine(), heapAfterGC()
	t.Logf("baseline: %d goroutines, heap %s, %d sidecar process(es)", goroutinesBase, mb(heapBase), len(ours()))

	script := bigScript(2000)
	sample := "SELECT e.Name FROM dbo.Employees AS e LEFT JOIN dbo.Departments AS d ON d.DepartmentID = e.DepartmentID WHERE d.Name <> N'Sales'"
	counts := map[string]int{}
	for i := range runs {
		switch i % 10 {
		case 6:
			// Cancelled part-way, as the Cancel button does.
			cctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			sum := run(cctx, "SELECT 1 AS first; WAITFOR DELAY '00:00:05'; SELECT 2;", &executor.Collector{})
			cancel()
			if sum.Outcome != executor.OutcomeCancelled && sum.Outcome != executor.OutcomeTimedOut {
				t.Fatalf("run %d: cancel ended %s %q", i, sum.Outcome, sum.Error)
			}
			counts["cancelled"]++
		case 7:
			if _, err := core.Parser().Parse(ctx, script, parser.Options{Model: true}); err != nil {
				t.Fatalf("run %d: parse: %v", i, err)
			}
			counts["large parses"]++
		case 8:
			if _, err := core.Analyze(ctx, sample, app.AnalysisTarget{ConnectionID: saved.ID, Database: prof.Database}); err != nil {
				t.Fatalf("run %d: analyze: %v", i, err)
			}
			counts["analyses"]++
		case 9:
			sum := run(ctx, "SELECT 1/0 AS boom", &executor.Collector{})
			if sum.Outcome != executor.OutcomeSucceeded || sum.ErrorCount != 1 {
				t.Fatalf("run %d: error query: %s %q", i, sum.Outcome, sum.Error)
			}
			counts["server errors"]++
		default:
			sum := run(ctx, "SELECT TOP (500) o.*, c.Name FROM dbo.Orders AS o CROSS JOIN dbo.Customers AS c", &executor.Collector{})
			if sum.Outcome != executor.OutcomeSucceeded {
				t.Fatalf("run %d: %s %q", i, sum.Outcome, sum.Error)
			}
			counts["queries"]++
		}
		if i%100 == 50 {
			// A sidecar crash: the next parse starts a new process.
			for pid := range ours() {
				if err := killProcess(pid); err != nil {
					t.Fatalf("kill sidecar %d: %v", pid, err)
				}
			}
			counts["sidecar crashes"]++
		}
	}
	t.Logf("ran %v", counts)

	goroutinesAfter := settledGoroutines(goroutinesBase + goroutineSlack)
	heapAfter := heapAfterGC()
	procs := ours()
	t.Logf("after %d iterations: %d goroutines (baseline %d), heap %s (baseline %s), %d sidecar process(es)",
		runs, goroutinesAfter, goroutinesBase, mb(heapAfter), mb(heapBase), len(procs))
	if goroutinesAfter > goroutinesBase+goroutineSlack {
		buf := make([]byte, 1<<20)
		t.Errorf("goroutines grew from %d to %d:\n%s", goroutinesBase, goroutinesAfter, buf[:runtime.Stack(buf, true)])
	}
	if heapAfter > heapBase+heapGrowthMax {
		t.Errorf("heap grew from %s to %s", mb(heapBase), mb(heapAfter))
	}
	if len(procs) > 1 {
		t.Errorf("%d sidecar processes are running; a crash or restart left one behind", len(procs))
	}
	// Every pooled connection went back to the pool (or was discarded): none is still in use.
	db, err := core.Pool().DB(saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st := db.Stats(); st.InUse != 0 || st.OpenConnections > 4 {
		t.Errorf("pool after the soak: %d in use, %d open (want 0 in use, at most 4 open)", st.InUse, st.OpenConnections)
	} else {
		t.Logf("pool after the soak: %d open, %d idle, %d closed as idle, %d waits", st.OpenConnections, st.Idle, st.MaxIdleClosed+st.MaxIdleTimeClosed, st.WaitCount)
	}

	// Measurements.
	h0 := heapAfterGC()
	var rows executor.Collector
	sum := run(ctx, tenThousandRows, &rows)
	if sum.Outcome != executor.OutcomeSucceeded || sum.TotalRows != 10000 {
		t.Fatalf("10,000 rows: %s %q, %d rows", sum.Outcome, sum.Error, sum.TotalRows)
	}
	numbers["10,000 rows (3 columns), held in memory"] = mb(grown(h0, heapAfterGC()))
	numbers["10,000 rows, size counted against the limit"] = mb(uint64(sum.TotalBytes))
	runtime.KeepAlive(&rows)

	if _, err := core.Parser().Parse(ctx, script, parser.Options{Model: true}); err != nil {
		t.Fatal(err)
	}
	for _, rss := range ours() {
		numbers[fmt.Sprintf("sidecar resident memory after a %d KB script", len(script)>>10)] = mb(uint64(rss))
	}

	// A large plan: the largest fixture plan's statement repeated to about 5 MB, as a long script
	// with an actual plan would produce, parsed the way the plan view parses it.
	largest, size := "", int64(0)
	files, _ := filepath.Glob(filepath.Join("..", "plans", "fixtures", "*.sqlplan"))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && st.Size() > size {
			largest, size = f, st.Size()
		}
	}
	if largest != "" {
		doc, err := os.ReadFile(largest)
		if err != nil {
			t.Fatal(err)
		}
		xml := string(doc)
		from, to := strings.Index(xml, "<StmtSimple"), strings.LastIndex(xml, "</StmtSimple>")
		if from < 0 || to < 0 {
			t.Fatalf("%s has no StmtSimple", largest)
		}
		stmt := xml[from : to+len("</StmtSimple>")]
		big := xml[:from] + strings.Repeat(stmt, max(1, (5<<20)/len(stmt))) + xml[to+len("</StmtSimple>"):]
		h0 := heapAfterGC()
		began := time.Now()
		p, err := plan.Parse(strings.NewReader(big), 0)
		took := time.Since(began)
		if err != nil {
			t.Fatal(err)
		}
		numbers[fmt.Sprintf("plan of %s (%d statements) parsed: heap", mb(uint64(len(big))), len(p.Statements))] = mb(grown(h0, heapAfterGC()))
		numbers[fmt.Sprintf("plan of %s parsed: time", mb(uint64(len(big))))] = took.Round(time.Millisecond).String()
		runtime.KeepAlive(p)
		runtime.KeepAlive(big)
	}

	// Shutdown releases everything: no sidecar, and the goroutines from before the core started.
	start = time.Now()
	if err := core.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	closed = true
	numbers["shutdown"] = time.Since(start).Round(time.Millisecond).String()
	if n := settledGoroutines(goroutinesBefore + 3); n > goroutinesBefore+3 {
		buf := make([]byte, 1<<20)
		t.Errorf("after Close, %d goroutines are running (before the core: %d):\n%s", n, goroutinesBefore, buf[:runtime.Stack(buf, true)])
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(ours()) > 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if n := len(ours()); n > 0 {
		t.Errorf("after Close, %d sidecar processes are still running", n)
	}

	keys := make([]string, 0, len(numbers))
	for k := range numbers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var report strings.Builder
	fmt.Fprintf(&report, "Measured on %s/%s, %s:\n", runtime.GOOS, runtime.GOARCH, runtime.Version())
	for _, k := range keys {
		fmt.Fprintf(&report, "  %-55s %s\n", k, numbers[k])
	}
	t.Log(report.String())
}
