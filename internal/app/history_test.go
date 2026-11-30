package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

func historyCore(t *testing.T, dir string) *Core {
	t.Helper()
	c, err := New(Options{ConfigPath: filepath.Join(dir, "config.json"), DisableFileLog: true, Credentials: connection.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestHistoryOpensNextToTheConfig(t *testing.T) {
	dir := t.TempDir()
	c := historyCore(t, dir)
	st := c.HistoryStatus(context.Background())
	if !st.Enabled || !st.Available || st.Path != filepath.Join(dir, storage.FileName) || c.HistoryStore() == nil {
		t.Fatalf("status = %+v", st)
	}
	p := c.HistoryPolicy()
	if !p.StoreSQLText || p.StoreResultSamples || p.SampleMaxRows != 50 || p.SampleMaxBytes <= 0 {
		t.Fatalf("policy = %+v", p)
	}
}

func TestADamagedHistoryNeverStopsTheApp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, storage.FileName)
	if err := os.WriteFile(path, []byte(strings.Repeat("garbage ", 600)), 0o600); err != nil {
		t.Fatal(err)
	}
	c := historyCore(t, dir)
	st := c.HistoryStatus(context.Background())
	if st.Available || !st.CanMoveAside || !strings.Contains(st.Reason, "damaged") || c.HistoryStore() != nil {
		t.Fatalf("status = %+v", st)
	}
	aside, err := c.MoveHistoryAside()
	if err != nil || !strings.HasPrefix(aside, path+".broken-") {
		t.Fatalf("aside = %q, %v", aside, err)
	}
	if st := c.HistoryStatus(context.Background()); !st.Available || st.Reason != "" || st.CanMoveAside {
		t.Fatalf("after moving aside: %+v", st)
	}
	if _, err := os.Stat(aside); err != nil {
		t.Fatal("the damaged file was not kept")
	}
}

func TestHistoryFollowsTheSettings(t *testing.T) {
	ctx := context.Background()
	c := historyCore(t, t.TempDir())
	s := c.HistoryStore()
	now := time.Now()
	for i, age := range []int{10, 5, 1} {
		id := string(rune('a' + i))
		_ = s.SaveSession(ctx, storage.Session{ID: id, StartedAt: now.Add(-time.Duration(age) * 24 * time.Hour)}, storage.Policy{StoreSQLText: true})
	}
	cfg := c.Config()
	cfg.History.RetentionDays = 7
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if st := c.HistoryStatus(ctx); st.Sessions != 2 {
		t.Fatalf("a shorter retention did not prune: %+v", st)
	}
	if err := c.ClearHistory(ctx); err != nil {
		t.Fatal(err)
	}
	if st := c.HistoryStatus(ctx); st.Sessions != 0 {
		t.Fatalf("after Clear: %+v", st)
	}
	cfg.History.Enabled = false
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if st := c.HistoryStatus(ctx); st.Enabled || st.Available || c.HistoryStore() != nil {
		t.Fatalf("disabled: %+v", st)
	}
	if err := c.ClearHistory(ctx); err == nil {
		t.Fatal("Clear without history must fail")
	}
	cfg.History.Enabled = true
	if err := c.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if st := c.HistoryStatus(ctx); !st.Available {
		t.Fatalf("re-enabled: %+v", st)
	}
}

func TestDisableHistoryOption(t *testing.T) {
	dir := t.TempDir()
	c, err := New(Options{ConfigPath: filepath.Join(dir, "config.json"), DisableFileLog: true, DisableHistory: true,
		Credentials: connection.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if st := c.HistoryStatus(context.Background()); st.Enabled || st.Available {
		t.Fatalf("status = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, storage.FileName)); err == nil {
		t.Fatal("the history file was created although history is disabled")
	}
}
