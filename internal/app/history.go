package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/TuanFaied/qryvanta/internal/config"
	"github.com/TuanFaied/qryvanta/internal/storage"
)

// The history database (architecture D7). It never stops the app from starting: when it cannot
// be opened, history is off with a reason the status bar shows, and a damaged (or newer) file
// can be moved aside on request.

// pruneEvery is how often retention runs while the app is open (it also runs at startup).
const pruneEvery = 24 * time.Hour

// lockedRetry is how often a history file that another process held at startup is tried again,
// so history comes back on its own once the file is free.
const lockedRetry = 30 * time.Second

// sampleMaxBytes caps one stored result sample, whatever its row count.
const sampleMaxBytes = 256 << 10

// HistoryStatus describes the history database for the UI.
type HistoryStatus struct {
	// Enabled is the setting (Settings > History).
	Enabled bool `json:"enabled"`
	// Available is true when history is enabled and the database is open.
	Available bool   `json:"available"`
	Path      string `json:"path"`
	// Reason says why an enabled history is unavailable.
	Reason string `json:"reason"`
	// CanMoveAside is true when the file exists but is damaged or from a newer version: moving
	// it aside starts an empty history.
	CanMoveAside bool `json:"canMoveAside"`
	Sessions     int  `json:"sessions"`
	Runs         int  `json:"runs"`
}

type history struct {
	mu       sync.Mutex
	disabled bool // Options.DisableHistory
	path     string
	store    *storage.Store
	reason   string
	aside    bool
	// retryAt is when to try again to open a file that was locked (zero: do not retry).
	retryAt time.Time
	stop    chan struct{}
	done    chan struct{}
}

// openHistory opens the database if history is enabled, and prunes it. Failures are recorded
// in the status, never returned: history is optional.
func (c *Core) openHistory(cfg config.History) {
	c.hist.mu.Lock()
	defer c.hist.mu.Unlock()
	c.openHistoryLocked(cfg)
}

// openHistoryLocked is openHistory with h.mu held.
func (c *Core) openHistoryLocked(cfg config.History) {
	h := &c.hist
	if h.disabled || !cfg.Enabled || h.store != nil {
		return
	}
	s, err := storage.Open(h.path)
	if err != nil {
		h.reason = historyProblem(err)
		h.aside = errors.Is(err, storage.ErrCorrupt) || errors.Is(err, storage.ErrNewerSchema)
		h.retryAt = time.Time{}
		if errors.Is(err, storage.ErrLocked) {
			h.retryAt = time.Now().Add(lockedRetry)
		}
		c.log.Warn("history is unavailable", "path", h.path, "error", err)
		return
	}
	if h.reason != "" {
		c.log.Info("history is available again", "path", h.path)
	}
	h.store, h.reason, h.aside, h.retryAt = s, "", false, time.Time{}
	c.pruneLocked(cfg)
}

// retryLockedHistoryLocked opens the history again when it was locked at the last try and
// lockedRetry has passed. h.mu must be held.
func (c *Core) retryLockedHistoryLocked() {
	h := &c.hist
	if h.store == nil && !h.retryAt.IsZero() && time.Now().After(h.retryAt) {
		c.openHistoryLocked(c.Config().History)
	}
}

func historyProblem(err error) string {
	switch {
	case errors.Is(err, storage.ErrCorrupt):
		return "The history file is damaged. Move it aside to start a new history; nothing else is affected."
	case errors.Is(err, storage.ErrNewerSchema):
		return "The history file was written by a newer version of Qryvanta. Update Qryvanta, or move the file aside to start a new history."
	case errors.Is(err, storage.ErrLocked):
		return "The history file is in use by another Qryvanta window or process. History is off until it is free; Qryvanta tries again every 30 seconds."
	default:
		return "The history file cannot be opened: " + err.Error()
	}
}

func (c *Core) closeHistoryLocked() {
	if c.hist.store != nil {
		if err := c.hist.store.Close(); err != nil {
			c.log.Warn("close history", "error", err)
		}
		c.hist.store = nil
	}
}

// pruneLocked applies the retention settings. h.mu must be held.
func (c *Core) pruneLocked(cfg config.History) {
	if c.hist.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	n, err := c.hist.store.Prune(ctx, cfg.RetentionDays, cfg.MaxSessions)
	if err != nil {
		c.log.Warn("history pruning failed", "error", err)
		return
	}
	if n > 0 {
		c.log.Info("history pruned", "sessions", n)
	}
}

// startPruning runs retention once a day until Close.
func (c *Core) startPruning() {
	h := &c.hist
	h.stop, h.done = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(h.done)
		t := time.NewTicker(pruneEvery)
		defer t.Stop()
		for {
			select {
			case <-h.stop:
				return
			case <-t.C:
				cfg := c.Config().History
				h.mu.Lock()
				c.pruneLocked(cfg)
				h.mu.Unlock()
			}
		}
	}()
}

// applyHistoryConfig opens or closes the database when the setting changes, and prunes with
// new retention settings.
func (c *Core) applyHistoryConfig(old, cfg config.History) {
	switch {
	case cfg.Enabled && !old.Enabled:
		c.openHistory(cfg)
	case !cfg.Enabled && old.Enabled:
		c.hist.mu.Lock()
		c.closeHistoryLocked()
		c.hist.reason, c.hist.aside, c.hist.retryAt = "", false, time.Time{}
		c.hist.mu.Unlock()
	case cfg.RetentionDays < old.RetentionDays || cfg.MaxSessions < old.MaxSessions:
		c.hist.mu.Lock()
		c.pruneLocked(cfg)
		c.hist.mu.Unlock()
	}
}

// HistoryStatus reports whether history is on and working, and how much it holds.
func (c *Core) HistoryStatus(ctx context.Context) HistoryStatus {
	enabled := c.Config().History.Enabled && !c.hist.disabled
	h := &c.hist
	h.mu.Lock()
	defer h.mu.Unlock()
	if enabled {
		c.retryLockedHistoryLocked()
	}
	st := HistoryStatus{Enabled: enabled, Path: h.path, Reason: h.reason, CanMoveAside: h.aside}
	if h.store != nil {
		st.Available = true
		if sessions, runs, err := h.store.Counts(ctx); err == nil {
			st.Sessions, st.Runs = sessions, runs
		}
	}
	return st
}

// HistoryStore returns the open history database, or nil when history is off or unavailable.
func (c *Core) HistoryStore() *storage.Store {
	c.hist.mu.Lock()
	defer c.hist.mu.Unlock()
	if !c.hist.disabled {
		c.retryLockedHistoryLocked()
	}
	return c.hist.store
}

// HistoryPolicy is what the settings allow to be stored.
func (c *Core) HistoryPolicy() storage.Policy {
	h := c.Config().History
	return storage.Policy{StoreSQLText: h.StoreSQLText, StoreResultSamples: h.StoreResultSamples,
		SampleMaxRows: h.ResultSampleRows, SampleMaxBytes: sampleMaxBytes}
}

// ClearHistory deletes all history and compacts the file.
func (c *Core) ClearHistory(ctx context.Context) error {
	c.hist.mu.Lock()
	defer c.hist.mu.Unlock()
	if c.hist.store == nil {
		return errors.New("history is not available")
	}
	if err := c.hist.store.Clear(ctx); err != nil {
		return err
	}
	c.log.Info("history cleared")
	return nil
}

// MoveHistoryAside renames the history file (damaged, newer, or just to start over) and opens
// a new, empty one. It returns where the old file went.
func (c *Core) MoveHistoryAside() (string, error) {
	c.hist.mu.Lock()
	c.closeHistoryLocked()
	path := c.hist.path
	if _, err := os.Stat(path); err != nil {
		c.hist.mu.Unlock()
		return "", fmt.Errorf("no history file at %s", path)
	}
	aside, err := storage.MoveAside(path, time.Now())
	c.hist.reason, c.hist.aside = "", false
	c.hist.mu.Unlock()
	if err != nil {
		c.openHistory(c.Config().History)
		return "", err
	}
	c.log.Info("history file moved aside", "to", aside)
	c.openHistory(c.Config().History)
	return aside, nil
}
