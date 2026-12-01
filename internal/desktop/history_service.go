package desktop

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/TuanFaied/qryvanta/internal/app"
	"github.com/TuanFaied/qryvanta/internal/fsutil"
	"github.com/TuanFaied/qryvanta/internal/report"
	"github.com/TuanFaied/qryvanta/internal/session"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// HistoryService manages the local history database for the UI: its status (the status bar
// warns when it is unavailable), Clear history, and moving a damaged file aside.
type HistoryService struct {
	core    *app.Core
	dialogs ReportDialogs
	now     func() time.Time
}

// ReportDialogs asks where to save a report. It returns an empty path when the user cancels.
type ReportDialogs interface {
	SaveReport(name string, format report.Format) (string, error)
}

// NewHistoryService creates the service.
func NewHistoryService(core *app.Core) *HistoryService {
	return &HistoryService{core: core, dialogs: wailsDialogs{}, now: time.Now}
}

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
		r.Error = "The history could not be cleared: " + historyError(ctx, s.core, err)
	}
	r.Status = s.core.HistoryStatus(ctx)
	return r
}

// MoveAside renames the history file (kept, never deleted) and starts a new, empty one.
func (s *HistoryService) MoveAside(ctx context.Context) HistoryResult {
	r := HistoryResult{}
	to, err := s.core.MoveHistoryAside()
	if err != nil {
		r.Error = "The history file could not be moved aside: " + historyError(ctx, s.core, err)
	}
	r.MovedTo = to
	r.Status = s.core.HistoryStatus(ctx)
	return r
}

// HistoryFilter selects sessions in the History panel. From and To are days (YYYY-MM-DD, local
// time), To included; empty fields match everything.
type HistoryFilter struct {
	Text       string `json:"text"`
	Connection string `json:"connection"`
	Outcome    string `json:"outcome"`
	Kind       string `json:"kind"`
	From       string `json:"from"`
	To         string `json:"to"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

// SessionList is the History panel's list. Error says why the history cannot be read (off,
// damaged): runs still work, and the panel explains the empty list.
type SessionList struct {
	Error    string                  `json:"error"`
	Sessions []session.SessionRecord `json:"sessions"`
}

func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.ParseInLocation("2006-01-02", s, time.Local)
}

// List returns the sessions matching f, newest first.
func (s *HistoryService) List(ctx context.Context, f HistoryFilter) SessionList {
	from, err := parseDay(f.From)
	if err != nil {
		return SessionList{Error: "The start date is not a date (YYYY-MM-DD).", Sessions: []session.SessionRecord{}}
	}
	to, err := parseDay(f.To)
	if err != nil {
		return SessionList{Error: "The end date is not a date (YYYY-MM-DD).", Sessions: []session.SessionRecord{}}
	}
	if !to.IsZero() {
		to = to.AddDate(0, 0, 1) // the whole end day
	}
	list, err := s.core.Sessions().List(ctx, storage.Filter{Text: f.Text, Connection: f.Connection, Outcome: f.Outcome, Kind: f.Kind,
		From: from, To: to, Limit: f.Limit, Offset: f.Offset})
	if err != nil {
		return SessionList{Error: historyError(ctx, s.core, err), Sessions: []session.SessionRecord{}}
	}
	return SessionList{Sessions: list}
}

func historyError(ctx context.Context, core *app.Core, err error) string {
	if errors.Is(err, session.ErrUnavailable) {
		st := core.HistoryStatus(ctx)
		if !st.Enabled {
			return "History is turned off (Settings > History)."
		}
		if st.Reason != "" {
			return st.Reason
		}
	}
	switch {
	case errors.Is(err, storage.ErrLocked):
		return "The history file is busy: another Qryvanta window or CLI command is writing to it. Try again in a moment."
	case errors.Is(err, storage.ErrCorrupt):
		return "The history file is damaged. Settings > History can move it aside and start a new one."
	}
	return err.Error()
}

// SessionDetail is a session as recorded, or why it cannot be shown.
type SessionDetail struct {
	Error  string          `json:"error"`
	Detail *session.Detail `json:"detail"`
}

// Get returns a session exactly as it was recorded; nothing is recomputed.
func (s *HistoryService) Get(ctx context.Context, id string) SessionDetail {
	d, err := s.core.Sessions().Get(ctx, id)
	if err != nil {
		return SessionDetail{Error: historyError(ctx, s.core, err)}
	}
	return SessionDetail{Detail: &d}
}

// Delete deletes one session with everything recorded for it. It returns an error message, or
// an empty string.
func (s *HistoryService) Delete(ctx context.Context, id string) string {
	if err := s.core.Sessions().Delete(ctx, id); err != nil {
		return historyError(ctx, s.core, err)
	}
	return ""
}

// SetNote sets a session's title and note. It returns an error message, or an empty string.
func (s *HistoryService) SetNote(ctx context.Context, id, title, note string) string {
	if err := s.core.Sessions().SetNote(ctx, id, title, note); err != nil {
		return historyError(ctx, s.core, err)
	}
	return ""
}

// PlanGraph shows a recorded plan: source "run" is plan index of run runIndex, "diagnosis" plan
// index of the session's diagnosis. It is linked to the recorded SQL.
func (s *HistoryService) PlanGraph(ctx context.Context, id, source string, runIndex, index int) PlanGraph {
	d, err := s.core.Sessions().Get(ctx, id)
	if err != nil {
		return PlanGraph{Error: historyError(ctx, s.core, err), Gaps: []NodeGap{}}
	}
	var docs []session.PlanDoc
	sql := d.Session.SQL
	switch {
	case source == "run" && runIndex >= 0 && runIndex < len(d.Runs):
		docs, sql = d.Runs[runIndex].Plans, d.Runs[runIndex].SQL
	case source == "diagnosis" && d.Diagnosis != nil:
		docs = d.Diagnosis.Plans
	}
	if index < 0 || index >= len(docs) {
		return PlanGraph{Error: "This plan was not recorded.", Gaps: []NodeGap{}}
	}
	return planGraphOf(ctx, s.core.Parser(), sql, docs[index].Batch, docs[index].XML)
}

// ExportResult is the outcome of ExportReport. Errors are data so the UI can show them inline.
type ExportResult struct {
	Cancelled bool   `json:"cancelled"`
	Path      string `json:"path"`
	Error     string `json:"error"`
}

// ExportReport asks where to save a session's report and writes it there, in format (json, md or
// html). The report is built from the session as recorded (internal/report).
func (s *HistoryService) ExportReport(ctx context.Context, id, format string) ExportResult {
	f, err := report.ParseFormat(format)
	if err != nil {
		return ExportResult{Error: err.Error()}
	}
	d, err := s.core.Sessions().Get(ctx, id)
	if err != nil {
		return ExportResult{Error: historyError(ctx, s.core, err)}
	}
	r := report.Build(d, report.ThisBuild(), s.now())
	var b bytes.Buffer
	if err := report.Write(&b, r, f); err != nil {
		return ExportResult{Error: "The report could not be rendered: " + err.Error()}
	}
	path, err := s.dialogs.SaveReport(reportFileName(d.Session)+f.Extension(), f)
	if err != nil {
		return ExportResult{Error: "The save dialog could not be shown: " + err.Error()}
	}
	if path == "" {
		return ExportResult{Cancelled: true}
	}
	path = filepath.Clean(withExtension(path, f.Extension(), "Report"+f.Extension()))
	if err := fsutil.WriteFileAtomic(path, b.Bytes(), 0o644); err != nil {
		return ExportResult{Error: writeError(path, err)}
	}
	return ExportResult{Path: path}
}

// reportFileName suggests a file name: "Qryvanta report 2026-12-01 0930".
func reportFileName(s session.SessionRecord) string {
	return "Qryvanta report " + s.StartedAt.Local().Format("2006-01-02 1504")
}
