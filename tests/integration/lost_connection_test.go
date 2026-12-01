//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/dialect/mssql"
	"github.com/TuanFaied/qryvanta/internal/executor"
)

// killWhenWaiting kills the session of login that is running a WAITFOR, from another
// connection, as a server restart or a network failure would end it. It returns when the session
// was killed (or after 15 s), with the session ID or an error.
func killWhenWaiting(ctx context.Context, admin *sql.DB, login string) (int64, error) {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var spid int64
		err := admin.QueryRowContext(ctx, `SELECT TOP (1) r.session_id FROM sys.dm_exec_requests AS r
JOIN sys.dm_exec_sessions AS s ON s.session_id = r.session_id
WHERE s.login_name = @p1 AND r.wait_type = 'WAITFOR'`, login).Scan(&spid)
		if err == nil {
			_, err = admin.ExecContext(ctx, fmt.Sprintf("KILL %d", spid))
			return spid, err
		}
		if err != sql.ErrNoRows {
			return 0, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, fmt.Errorf("no session of %s reached the WAITFOR", login)
}

// A session killed part-way through a query is reported as a lost connection, and the next run
// on the same pool reconnects (threat model and #84: recoverable errors need no restart).
func TestLostConnectionIsReportedAndTheNextRunReconnects(t *testing.T) {
	reader := os.Getenv("QRYVANTA_TEST_MSSQL_USER")
	db, _ := openFixtureDB(t, "master")
	admin := openAdminDB(t) // sa, to kill the reader's session
	ctx := context.Background()

	for _, policy := range []executor.Policy{{ReadOnly: true, LockTimeout: 5 * time.Second}, {}} {
		killed := make(chan error, 1)
		go func() {
			_, err := killWhenWaiting(ctx, admin, reader)
			killed <- err
		}()
		var sink executor.Collector
		sum := mssql.Executor{}.Execute(ctx, db, executor.Request{
			SQL:    "SELECT 1 AS first; WAITFOR DELAY '00:00:20'; SELECT 2 AS never;",
			Limits: executor.Limits{Timeout: 60 * time.Second}, Policy: policy,
		}, &sink)
		if err := <-killed; err != nil {
			t.Fatalf("KILL: %v", err)
		}
		t.Logf("read-only=%v: outcome %s, error %q, messages %+v", policy.ReadOnly, sum.Outcome, sum.Error, sum.Messages)
		if sum.Outcome != executor.OutcomeFailed || !strings.Contains(sum.Error, mssql.LostConnection) {
			t.Fatalf("read-only=%v: outcome %s, error %q; want failed with %q", policy.ReadOnly, sum.Outcome, sum.Error, mssql.LostConnection)
		}
		if sum.ElapsedMs > 15000 {
			t.Errorf("the lost connection was noticed after %d ms, not when it was killed", sum.ElapsedMs)
		}

		// The next run gets a working connection, without reconnecting by hand.
		var c executor.Collector
		next := mssql.Executor{}.Execute(ctx, db, executor.Request{SQL: "SELECT 1 AS one", Limits: executor.Limits{Timeout: 30 * time.Second}, Policy: policy}, &c)
		if next.Outcome != executor.OutcomeSucceeded || len(c.Data) != 1 || c.Data[0][0][0] != int64(1) {
			t.Fatalf("read-only=%v: the next run: %+v", policy.ReadOnly, next)
		}
	}
}

// Idle pooled sessions that the server ended (a restart, a failover, an idle timeout on a
// firewall) are replaced on the next run instead of failing it.
func TestDeadIdleSessionsAreReplaced(t *testing.T) {
	reader := os.Getenv("QRYVANTA_TEST_MSSQL_USER")
	db, _ := openFixtureDB(t, "master")
	admin := openAdminDB(t) // sa, to kill the reader's sessions
	ctx := context.Background()

	// Fill the pool with idle sessions.
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var c executor.Collector
			mssql.Executor{}.Execute(ctx, db, executor.Request{SQL: "WAITFOR DELAY '00:00:00.2'", Limits: executor.Limits{Timeout: 30 * time.Second}}, &c)
		}()
	}
	wg.Wait()

	var spids []int64
	rows, err := admin.QueryContext(ctx, "SELECT session_id FROM sys.dm_exec_sessions WHERE login_name = @p1 AND session_id <> @@SPID",
		reader)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		spids = append(spids, id)
	}
	rows.Close()
	if len(spids) == 0 {
		t.Fatal("no idle reader sessions to kill")
	}
	for _, id := range spids {
		if _, err := admin.ExecContext(ctx, fmt.Sprintf("KILL %d", id)); err != nil {
			t.Fatalf("KILL %d: %v", id, err)
		}
	}

	for _, policy := range []executor.Policy{{ReadOnly: true, LockTimeout: 5 * time.Second}, {}} {
		var c executor.Collector
		sum := mssql.Executor{}.Execute(ctx, db, executor.Request{SQL: "SELECT 1 AS one", Limits: executor.Limits{Timeout: 30 * time.Second}, Policy: policy}, &c)
		if sum.Outcome != executor.OutcomeSucceeded {
			t.Fatalf("read-only=%v after killing %d idle sessions: %s %q", policy.ReadOnly, len(spids), sum.Outcome, sum.Error)
		}
	}
}

// The SQL Server container is killed part-way through a query and started again. The query
// reports the lost connection, and once the server is back the next run on the same pool works
// without reconnecting by hand. It restarts the fixture server, so it runs only when
// QRYVANTA_TEST_RESTART_SQLSERVER=1 (CI sets it; see docker-compose.yml).
func TestServerRestartIsReportedAndTheNextRunReconnects(t *testing.T) {
	if os.Getenv("QRYVANTA_TEST_RESTART_SQLSERVER") != "1" {
		t.Skip("set QRYVANTA_TEST_RESTART_SQLSERVER=1 to kill and restart the fixture SQL Server container")
	}
	db, _ := openFixtureDB(t, "master")
	ctx := context.Background()
	compose := func(args ...string) {
		t.Helper()
		cmd := exec.Command("docker", append([]string{"compose", "-f", filepath.Join("..", "..", "docker-compose.yml")}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("docker compose %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	// Whatever happens, leave the server running for the other tests.
	t.Cleanup(func() {
		_ = exec.Command("docker", "compose", "-f", filepath.Join("..", "..", "docker-compose.yml"), "start", "sqlserver").Run()
	})

	go func() {
		time.Sleep(time.Second)
		compose("kill", "sqlserver")
	}()
	var c executor.Collector
	sum := mssql.Executor{}.Execute(ctx, db, executor.Request{
		SQL: "SELECT 1 AS first; WAITFOR DELAY '00:00:30'; SELECT 2 AS never;", Limits: executor.Limits{Timeout: 15 * time.Second},
		Policy: executor.Policy{ReadOnly: true, LockTimeout: 5 * time.Second},
	}, &c)
	t.Logf("outcome %s after %d ms: %q", sum.Outcome, sum.ElapsedMs, sum.Error)
	// Where the socket is reset (Linux), the run fails at once as a lost connection. Where the
	// network just goes quiet (Docker Desktop's port proxy keeps the socket open), nothing can
	// tell a dead server from a slow query: the run times out, and the cleanup that gets no answer
	// says the server stopped answering. Either way the connection is discarded.
	lost := sum.Outcome == executor.OutcomeFailed && strings.HasPrefix(sum.Error, mssql.LostConnection)
	silent := sum.Outcome == executor.OutcomeTimedOut &&
		(strings.HasPrefix(sum.Error, mssql.ServerNotAnswering) || strings.HasPrefix(sum.Error, mssql.LostConnection))
	if !lost && !silent {
		t.Fatalf("outcome %s, error %q; want a lost connection, or a timeout saying the server stopped answering", sum.Outcome, sum.Error)
	}
	if sum.ElapsedMs > 25000 {
		t.Errorf("the run took %d ms; the timeout and cleanup must bound it", sum.ElapsedMs)
	}

	compose("start", "sqlserver")
	deadline := time.Now().Add(120 * time.Second)
	for {
		var c executor.Collector
		// Ready once the fixture database has recovered too, so the tests after this one can use it.
		next := mssql.Executor{}.Execute(ctx, db, executor.Request{SQL: "SELECT COUNT(*) AS n FROM QryvantaSample.dbo.Orders",
			Limits: executor.Limits{Timeout: 10 * time.Second}}, &c)
		if next.Outcome == executor.OutcomeSucceeded && next.ErrorCount == 0 && len(c.Data) == 1 {
			break
		}
		// While the server starts, runs fail; none may hang or report a raw driver error.
		if next.Outcome != executor.OutcomeSucceeded && (next.Error == "" || next.Outcome != executor.OutcomeFailed && next.Outcome != executor.OutcomeTimedOut) {
			t.Fatalf("while the server starts: %+v", next)
		}
		// A server error (the database is still recovering) is a message on a succeeded run: wait.
		if time.Now().After(deadline) {
			t.Fatalf("the server did not come back: %s %q", next.Outcome, next.Error)
		}
		time.Sleep(2 * time.Second)
	}
}
