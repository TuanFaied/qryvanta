package app

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/executor"
	"github.com/TuanFaied/qryvanta/internal/parser/parsertest"
)

func TestLifetimeCancelsAndWaits(t *testing.T) {
	l := newLifetime()
	ctx, done := l.begin(context.Background())
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done() // the operation notices the cancellation and returns
		done()
		close(stopped)
	}()
	if n := l.close(time.Second); n != 0 {
		t.Fatalf("close left %d operations running", n)
	}
	<-stopped

	// After close, new operations start cancelled and do not count.
	ctx, done = l.begin(context.Background())
	if ctx.Err() == nil {
		t.Error("an operation begun after close must be cancelled")
	}
	done()
	if n := l.close(10 * time.Millisecond); n != 0 {
		t.Errorf("closing again: %d running", n)
	}
}

func TestLifetimeCloseIsBounded(t *testing.T) {
	l := newLifetime()
	_, done := l.begin(context.Background()) // never notices the cancellation
	start := time.Now()
	if n := l.close(50 * time.Millisecond); n != 1 {
		t.Fatalf("close reported %d running, want 1", n)
	}
	if time.Since(start) > time.Second {
		t.Error("close waited past its timeout")
	}
	done()
	done() // done is idempotent
}

func TestLifetimeEndsWithTheCallersContext(t *testing.T) {
	l := newLifetime()
	parent, cancel := context.WithCancel(context.Background())
	ctx, done := l.begin(parent)
	defer done()
	cancel()
	if ctx.Err() == nil {
		t.Error("the operation's context must end with the caller's")
	}
}

// blockingRunner runs until its context ends, like a long query.
type blockingRunner struct{ started chan struct{} }

func (r blockingRunner) Execute(ctx context.Context, _ *sql.DB, _ executor.Request, _ executor.Sink) executor.Summary {
	close(r.started)
	<-ctx.Done()
	return executor.Summary{Outcome: executor.OutcomeCancelled}
}

// countingParser counts Close calls, to check the sidecar is stopped at shutdown.
type countingParser struct {
	parsertest.Fake
	closed *atomic.Int32
}

func (p countingParser) Close() error { p.closed.Add(1); return nil }

// Closing the app cancels a running query, waits for it, and stops the parser, well within
// the shutdown bound; closing twice is harmless.
func TestCloseCancelsRunningQueriesAndStopsTheParser(t *testing.T) {
	runner := blockingRunner{started: make(chan struct{})}
	var closed atomic.Int32
	c, err := New(Options{
		ConfigPath:     filepath.Join(t.TempDir(), "config.json"),
		DisableFileLog: true,
		Credentials:    connection.NewMemoryStore(),
		Driver:         nopDriver{},
		Access:         noAccess{},
		Runner:         runner,
		Parser:         countingParser{closed: &closed},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := c.Config()
	cfg.Execution.ReadOnly = false // no parse needed before the runner
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	p, _ := c.Connections().Create(connection.Profile{Name: "x", Server: "db", Auth: connection.AuthWindows}, "")
	if _, err := c.Pool().Connect(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}

	result := make(chan executor.Summary, 1)
	go func() {
		result <- c.Execute(context.Background(), p.ID, executor.Request{SQL: "WAITFOR DELAY '01:00:00'", Batches: []executor.Batch{{SQL: "x"}}}, &executor.Collector{})
	}()
	<-runner.started

	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if took := time.Since(start); took > ShutdownTimeout {
		t.Errorf("Close took %s", took)
	}
	select {
	case sum := <-result:
		if sum.Outcome != executor.OutcomeCancelled {
			t.Errorf("the running query ended %s, want cancelled", sum.Outcome)
		}
	case <-time.After(time.Second):
		t.Fatal("the running query was not cancelled")
	}
	if closed.Load() != 1 {
		t.Errorf("parser closed %d times, want 1", closed.Load())
	}
	if err := c.Close(); err != nil || closed.Load() != 1 {
		t.Errorf("a second Close: %v, parser closed %d times", err, closed.Load())
	}
	// Nothing new starts after Close.
	if sum := c.Execute(context.Background(), p.ID, executor.Request{SQL: "SELECT 1", Batches: []executor.Batch{{SQL: "x"}}}, &executor.Collector{}); sum.Outcome == executor.OutcomeSucceeded {
		t.Errorf("Execute after Close: %+v", sum)
	}
}
