package desktop

import (
	"context"

	"github.com/TuanFaied/qryvanta/internal/app"
)

// HistoryService manages the local history database for the UI: its status (the status bar
// warns when it is unavailable), Clear history, and moving a damaged file aside.
type HistoryService struct {
	core *app.Core
}

// NewHistoryService creates the service.
func NewHistoryService(core *app.Core) *HistoryService { return &HistoryService{core: core} }

// Status reports whether history is on and working, and how much it holds.
func (s *HistoryService) Status(ctx context.Context) app.HistoryStatus {
	return s.core.HistoryStatus(ctx)
}

// HistoryResult is the outcome of a history action: Error is empty on success.
type HistoryResult struct {
	Error string `json:"error"`
	// MovedTo is where MoveAside put the old file.
	MovedTo string            `json:"movedTo"`
	Status  app.HistoryStatus `json:"status"`
}

// Clear deletes all history and compacts the file.
func (s *HistoryService) Clear(ctx context.Context) HistoryResult {
	r := HistoryResult{}
	if err := s.core.ClearHistory(ctx); err != nil {
		r.Error = err.Error()
	}
	r.Status = s.core.HistoryStatus(ctx)
	return r
}

// MoveAside renames the history file (kept, never deleted) and starts a new, empty one.
func (s *HistoryService) MoveAside(ctx context.Context) HistoryResult {
	r := HistoryResult{}
	to, err := s.core.MoveHistoryAside()
	if err != nil {
		r.Error = err.Error()
	}
	r.MovedTo = to
	r.Status = s.core.HistoryStatus(ctx)
	return r
}
