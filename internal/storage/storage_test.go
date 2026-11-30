package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

func tempPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), FileName)
}

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenCreatesTheLatestSchemaInWALMode(t *testing.T) {
	path := tempPath(t)
	s := openTest(t, path)
	if v, err := s.Version(ctx); err != nil || v != SchemaVersion || SchemaVersion < 1 {
		t.Fatalf("version = %d (%v), want %d", v, err, SchemaVersion)
	}
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode = %q (%v)", mode, err)
	}
	var fk int
	if err := s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign keys = %d (%v)", fk, err)
	}
	// Reopening an up-to-date database changes nothing.
	_ = s.Close()
	s2 := openTest(t, path)
	if v, _ := s2.Version(ctx); v != SchemaVersion {
		t.Fatalf("version after reopen = %d", v)
	}
}

// testMigrations extends the built-in ones with two more, to check migrating from every
// earlier version, as a future schema change would.
func testMigrations() []migration {
	ms := builtinMigrations()
	n := len(ms)
	return append(ms,
		migration{Version: n + 1, Name: "test_tags", SQL: "CREATE TABLE tags (session_id TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE, tag TEXT NOT NULL);"},
		migration{Version: n + 2, Name: "test_notes", SQL: "ALTER TABLE sessions ADD COLUMN notes TEXT NOT NULL DEFAULT '';"},
	)
}

func TestMigratesFromEveryEarlierVersion(t *testing.T) {
	all := testMigrations()
	for from := 0; from <= len(all); from++ {
		t.Run(fmt.Sprintf("from %d", from), func(t *testing.T) {
			path := tempPath(t)
			s, err := open(path, all[:from], time.Now)
			if err != nil {
				t.Fatal(err)
			}
			if from >= 1 {
				// Written as schema 1 knew it; later columns get their defaults.
				if _, err := s.db.Exec(`INSERT INTO sessions (id, started_at, title) VALUES ('s1', 0, 'kept')`); err != nil {
					_ = s.Close()
					t.Fatal(err)
				}
			}
			_ = s.Close()

			s, err = open(path, all, time.Now)
			if err != nil {
				t.Fatalf("migrate from %d: %v", from, err)
			}
			defer s.Close()
			if v, _ := s.Version(ctx); v != len(all) {
				t.Fatalf("version = %d, want %d", v, len(all))
			}
			if _, err := s.db.Exec(`INSERT INTO sessions (id, started_at, notes) VALUES ('s2', 0, 'x')`); err != nil {
				t.Fatalf("the latest schema is not in place: %v", err)
			}
			if from >= 1 {
				var title string
				if err := s.db.QueryRow(`SELECT title FROM sessions WHERE id = 's1'`).Scan(&title); err != nil || title != "kept" {
					t.Fatalf("data written at version %d was lost: %q %v", from, title, err)
				}
			}
		})
	}
}

func TestAFailedMigrationLeavesTheVersionUnchanged(t *testing.T) {
	path := tempPath(t)
	ms := append(builtinMigrations(), migration{Version: SchemaVersion + 1, Name: "broken", SQL: "CREATE TABLE ok_part (x INT); THIS IS NOT SQL;"})
	if _, err := open(path, ms, time.Now); err == nil || !strings.Contains(err.Error(), "history migration broken") {
		t.Fatalf("err = %v", err)
	}
	s := openTest(t, path)
	if v, _ := s.Version(ctx); v != SchemaVersion {
		t.Fatalf("version = %d after a failed migration, want %d", v, SchemaVersion)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ok_part`).Scan(new(int)); err == nil {
		t.Fatal("the failed migration's first statement was not rolled back")
	}
}

func TestANewerSchemaIsRefusedNotDowngraded(t *testing.T) {
	path := tempPath(t)
	s, err := open(path, testMigrations(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_, err = Open(path)
	if !errors.Is(err, ErrNewerSchema) || !strings.Contains(err.Error(), fmt.Sprintf("schema %d; this version knows schema %d", SchemaVersion+2, SchemaVersion)) {
		t.Fatalf("err = %v", err)
	}
	s, err = open(path, testMigrations(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, _ := s.Version(ctx); v != SchemaVersion+2 {
		t.Fatalf("the newer database was changed: version %d", v)
	}
}

func TestACorruptFileIsReportedAndMovedAside(t *testing.T) {
	path := tempPath(t)
	if err := os.WriteFile(path, []byte(strings.Repeat("this is not a database ", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(path)
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want ErrCorrupt", err)
	}
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	aside, err := MoveAside(path, now)
	if err != nil {
		t.Fatal(err)
	}
	if aside != path+".broken-20261201T093000" {
		t.Fatalf("moved to %s", aside)
	}
	if data, err := os.ReadFile(aside); err != nil || !strings.HasPrefix(string(data), "this is not") {
		t.Fatal("the damaged file was not kept")
	}
	s := openTest(t, path)
	if v, _ := s.Version(ctx); v != SchemaVersion {
		t.Fatalf("a fresh database was not created: version %d", v)
	}
}

func TestALockedDatabaseIsReported(t *testing.T) {
	path := tempPath(t)
	s := openTest(t, path)
	// Another process holds an exclusive lock (a second connection stands in for it).
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK") //nolint:errcheck
	c2, err := s.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if _, err := c2.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}
	_, err = c2.ExecContext(ctx, `INSERT INTO sessions (id, started_at) VALUES ('x', 0)`)
	if err = classify(err); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
}

func run(id, session string, started time.Time) Run {
	return Run{
		ID: id, SessionID: session, StartedAt: started, FinishedAt: started.Add(20 * time.Millisecond),
		ConnectionID: "c1", ConnectionName: "Fixture", Database: "Sales",
		SQL: "SELECT * FROM dbo.Customers WHERE Region = NULL", Outcome: "succeeded", ElapsedMs: 20, Rows: 2,
		Findings: []Finding{{RuleID: "QRY-NULL-001", Severity: "high", Classification: "confirmed", Title: "= NULL is never true",
			Detail: json.RawMessage(`{"evidence":[{"static":{"text":"Region = NULL"}}]}`)}},
		Probes: []Probe{{ID: "p1", Kind: "nulls", SQL: "SELECT COUNT_BIG(*) AS null_rows FROM [dbo].[Customers] WHERE [Region] IS NULL",
			Summary: "3 NULLs", Values: map[string]string{"null_rows": "3"}}},
		Plans:   []Plan{{Mode: "estimated", XML: `<ShowPlanXML><StmtSimple StatementText="SELECT * FROM dbo.Customers"/></ShowPlanXML>`}},
		Results: []ResultSet{{Columns: []string{"ID", "Name"}, Rows: [][]any{{float64(1), "Ann"}, {float64(2), "Bob"}}}},
	}
}

var defaultPolicy = Policy{StoreSQLText: true, SampleMaxRows: 100, SampleMaxBytes: 64 << 10}

func TestSavesARunWithoutResultRowsByDefault(t *testing.T) {
	s := openTest(t, tempPath(t))
	now := time.Now()
	if err := s.SaveSession(ctx, Session{ID: "s1", StartedAt: now, Title: "Debug", ConnectionName: "Fixture"}, defaultPolicy); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRun(ctx, run("r1", "s1", now), defaultPolicy); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, "s1")
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v (%v)", runs, err)
	}
	r := runs[0]
	if !r.HasSQL || r.SQL != "SELECT * FROM dbo.Customers WHERE Region = NULL" || r.Rows != 2 || r.Outcome != "succeeded" ||
		len(r.Findings) != 1 || len(r.Findings[0].Detail) == 0 || len(r.Probes) != 1 || r.Probes[0].Values["null_rows"] != "3" ||
		len(r.Plans) != 1 {
		t.Fatalf("run = %+v", r)
	}
	if len(r.Samples) != 0 {
		t.Fatalf("result rows were stored without result samples enabled: %+v", r.Samples)
	}
	// Nothing in the file holds the result's values.
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM result_samples`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("result_samples has %d rows (%v)", n, err)
	}
	_ = s.Close()
	data, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	wal, _ := os.ReadFile(s.Path() + "-wal")
	if strings.Contains(string(data)+string(wal), "Bob") {
		t.Fatal("a result value is in the database file")
	}
}

func TestResultSamplesAreCapped(t *testing.T) {
	s := openTest(t, tempPath(t))
	now := time.Now()
	_ = s.SaveSession(ctx, Session{ID: "s1", StartedAt: now}, defaultPolicy)
	r := run("r1", "s1", now)
	r.Results = append(r.Results, ResultSet{Columns: []string{"V"}, Rows: [][]any{{"a"}, {"b"}, {"c"}, {"d"}}})
	p := defaultPolicy
	p.StoreResultSamples, p.SampleMaxRows = true, 3
	if err := s.SaveRun(ctx, r, p); err != nil {
		t.Fatal(err)
	}
	runs, _ := s.Runs(ctx, "s1")
	sm := runs[0].Samples
	if len(sm) != 2 || len(sm[0].Rows) != 2 || sm[0].Truncated || len(sm[1].Rows) != 3 || !sm[1].Truncated || sm[0].Rows[1][1] != "Bob" {
		t.Fatalf("samples = %+v", sm)
	}
	// The byte cap applies too.
	r2 := run("r2", "s1", now)
	p.SampleMaxRows, p.SampleMaxBytes = 100, 12
	_ = s.SaveRun(ctx, r2, p)
	runs, _ = s.Runs(ctx, "s1")
	if sm := runs[1].Samples; len(sm[0].Rows) != 1 || !sm[0].Truncated {
		t.Fatalf("byte cap: %+v", sm)
	}
}

func TestNoSQLTextWhenTheSettingIsOff(t *testing.T) {
	s := openTest(t, tempPath(t))
	now := time.Now()
	_ = s.SaveSession(ctx, Session{ID: "s1", StartedAt: now}, defaultPolicy)
	if err := s.SaveRun(ctx, run("r1", "s1", now), Policy{StoreSQLText: false}); err != nil {
		t.Fatal(err)
	}
	runs, _ := s.Runs(ctx, "s1")
	r := runs[0]
	if r.HasSQL || r.SQL != "" || r.Probes[0].SQL != "" || len(r.Plans) != 0 || r.Findings[0].Detail != nil {
		t.Fatalf("SQL was stored: %+v", r)
	}
	// What remains is still useful: the rule, the counts, the probe's measurement.
	if r.Findings[0].RuleID != "QRY-NULL-001" || r.Probes[0].Summary != "3 NULLs" || r.Rows != 2 {
		t.Fatalf("run = %+v", r)
	}
	_ = s.Close()
	data, _ := os.ReadFile(s.Path())
	wal, _ := os.ReadFile(s.Path() + "-wal")
	if strings.Contains(string(data)+string(wal), "Region = NULL") || strings.Contains(string(data)+string(wal), "COUNT_BIG") {
		t.Fatal("SQL text is in the database file")
	}
}

func TestRetention(t *testing.T) {
	path := tempPath(t)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s, err := open(path, builtinMigrations(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i, age := range []int{40, 31, 29, 2, 1, 0} {
		id := fmt.Sprintf("s%d", i)
		started := now.Add(-time.Duration(age) * 24 * time.Hour)
		_ = s.SaveSession(ctx, Session{ID: id, StartedAt: started}, defaultPolicy)
		if err := s.SaveRun(ctx, run("r"+id, id, started), defaultPolicy); err != nil {
			t.Fatal(err)
		}
	}
	// 30 days: the sessions 40 and 31 days old go, with their runs, findings and probes.
	if n, err := s.Prune(ctx, 30, 100); err != nil || n != 2 {
		t.Fatalf("pruned %d (%v), want 2", n, err)
	}
	if sessions, runs, _ := s.Counts(ctx); sessions != 4 || runs != 4 {
		t.Fatalf("left %d sessions, %d runs", sessions, runs)
	}
	var orphans int
	_ = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM findings WHERE run_id NOT IN (SELECT id FROM runs)) +
		(SELECT COUNT(*) FROM probes WHERE run_id NOT IN (SELECT id FROM runs))`).Scan(&orphans)
	if orphans != 0 {
		t.Fatalf("%d findings or probes outlived their run", orphans)
	}
	// At most 2 sessions: the newest stay.
	if n, err := s.Prune(ctx, 30, 2); err != nil || n != 2 {
		t.Fatalf("pruned %d (%v), want 2", n, err)
	}
	for _, id := range []string{"s4", "s5"} {
		if runs, _ := s.Runs(ctx, id); len(runs) != 1 {
			t.Fatalf("session %s was pruned", id)
		}
	}
	if _, err := s.Prune(ctx, 0, 10); err == nil {
		t.Fatal("a retention of 0 days must be refused")
	}
}

func TestClearDeletesEverythingAndVacuums(t *testing.T) {
	s := openTest(t, tempPath(t))
	now := time.Now()
	for i := range 20 {
		id := fmt.Sprintf("s%d", i)
		_ = s.SaveSession(ctx, Session{ID: id, StartedAt: now}, defaultPolicy)
		r := run("r"+id, id, now)
		r.SQL = strings.Repeat("SELECT 'secret text' AS x; ", 200)
		_ = s.SaveRun(ctx, r, defaultPolicy)
	}
	if err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if sessions, runs, _ := s.Counts(ctx); sessions != 0 || runs != 0 {
		t.Fatalf("left %d sessions, %d runs", sessions, runs)
	}
	_ = s.Close()
	data, _ := os.ReadFile(s.Path())
	wal, _ := os.ReadFile(s.Path() + "-wal")
	if strings.Contains(string(data)+string(wal), "secret text") {
		t.Fatal("cleared SQL text is still in the file")
	}
}

func TestConcurrentWritesAndReads(t *testing.T) {
	s := openTest(t, tempPath(t))
	now := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := range 16 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			id := fmt.Sprintf("s%d", i)
			if err := s.SaveSession(ctx, Session{ID: id, StartedAt: now}, defaultPolicy); err != nil {
				errs <- err
				return
			}
			if err := s.SaveRun(ctx, run("r"+id, id, now), defaultPolicy); err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			if _, _, err := s.Counts(ctx); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if sessions, runs, _ := s.Counts(ctx); sessions != 16 || runs != 16 {
		t.Fatalf("%d sessions, %d runs", sessions, runs)
	}
}

func TestPasswordsHaveNoPlaceInTheSchema(t *testing.T) {
	s := openTest(t, tempPath(t))
	rows, err := s.db.Query(`SELECT m.name, p.name FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var table, col string
		_ = rows.Scan(&table, &col)
		for _, bad := range []string{"password", "secret", "connection_string", "dsn"} {
			if strings.Contains(strings.ToLower(col), bad) {
				t.Errorf("%s.%s looks like it stores credentials", table, col)
			}
		}
	}
}
