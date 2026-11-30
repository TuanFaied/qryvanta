package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

func TestHistoryService(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, storage.FileName), []byte(strings.Repeat("x", 4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := app.New(app.Options{ConfigPath: filepath.Join(dir, "config.json"), DisableFileLog: true, Credentials: connection.NewMemoryStore()})
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	s := NewHistoryService(core)
	ctx := context.Background()
	if st := s.Status(ctx); st.Available || !st.CanMoveAside {
		t.Fatalf("status = %+v", st)
	}
	if r := s.Clear(ctx); r.Error == "" {
		t.Fatal("Clear without an open history must report an error")
	}
	r := s.MoveAside(ctx)
	if r.Error != "" || !strings.Contains(r.MovedTo, ".broken-") || !r.Status.Available {
		t.Fatalf("move aside = %+v", r)
	}
	if r := s.Clear(ctx); r.Error != "" || r.Status.Sessions != 0 {
		t.Fatalf("clear = %+v", r)
	}
}

func TestExecuteIsRecordedAndListed(t *testing.T) {
	q, _, id := newQueryTestService(t, &planRunner{})
	ctx := context.Background()
	if _, err := q.Execute(ctx, "run-h1", id, "", "SELECT * FROM dbo.Orders", "estimated"); err != nil {
		t.Fatal(err)
	}
	h := NewHistoryService(q.core)
	list := h.List(ctx, HistoryFilter{Text: "orders"})
	if list.Error != "" || len(list.Sessions) != 1 || list.Sessions[0].ID != "run-h1" || list.Sessions[0].Kind != "run" {
		t.Fatalf("list = %+v", list)
	}
	if l := h.List(ctx, HistoryFilter{From: "not a date"}); l.Error == "" {
		t.Fatal("a bad date must be reported")
	}
	today := time.Now().Format("2006-01-02")
	if l := h.List(ctx, HistoryFilter{From: today, To: today}); len(l.Sessions) != 1 {
		t.Fatalf("today: %+v", l)
	}
	d := h.Get(ctx, "run-h1")
	if d.Error != "" || d.Detail == nil || len(d.Detail.Runs) != 1 || len(d.Detail.Runs[0].Plans) != 2 {
		t.Fatalf("detail = %+v", d)
	}
	// The fake plans are not showplan XML: the error says so, as for a live run.
	if g := h.PlanGraph(ctx, "run-h1", "run", 0, 1); g.Error == "" || g.Gaps == nil {
		t.Fatalf("plan graph = %+v", g)
	}
	if g := h.PlanGraph(ctx, "run-h1", "run", 0, 9); g.Error != "This plan was not recorded." {
		t.Fatalf("plan graph = %+v", g)
	}
	if msg := h.SetNote(ctx, "run-h1", "Orders", "baseline"); msg != "" {
		t.Fatal(msg)
	}
	if msg := h.Delete(ctx, "run-h1"); msg != "" {
		t.Fatal(msg)
	}
	if d := h.Get(ctx, "run-h1"); d.Error == "" {
		t.Fatal("deleted session still found")
	}
	if msg := h.Delete(ctx, "run-h1"); msg == "" {
		t.Fatal("deleting twice must report it")
	}
}

func TestHistoryExplainsAnEmptyListWhenOff(t *testing.T) {
	q, _, _ := newQueryTestService(t, &planRunner{})
	cfg := q.core.Config()
	cfg.History.Enabled = false
	if err := q.core.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	l := NewHistoryService(q.core).List(context.Background(), HistoryFilter{})
	if l.Error != "History is turned off (Settings > History)." || l.Sessions == nil {
		t.Fatalf("list = %+v", l)
	}
}
