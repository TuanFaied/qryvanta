package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
