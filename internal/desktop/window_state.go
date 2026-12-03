package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/TuanFaied/qryvanta/internal/config"
	"github.com/TuanFaied/qryvanta/internal/fsutil"
)

// WindowStateFile holds the main window's size and maximised state, next to the config file.
const WindowStateFile = config.WindowStateFile

// WindowStateStore remembers the main window's size between runs (#116). It follows the window
// while it runs, keeping the last size the window had when it was neither maximised nor
// minimised, and writes it when the app exits.
type WindowStateStore struct {
	path  string
	mu    sync.Mutex
	state WindowState
}

// NewWindowStateStore keeps the window state next to the config file at configPath.
func NewWindowStateStore(configPath string) *WindowStateStore {
	return &WindowStateStore{path: filepath.Join(filepath.Dir(configPath), WindowStateFile)}
}

// Load returns the remembered state, or nil when there is none or the file cannot be read: the
// window then opens at its preferred size.
func (s *WindowStateStore) Load() *WindowState {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil
	}
	var st WindowState
	if json.Unmarshal(data, &st) != nil || st.Width <= 0 || st.Height <= 0 {
		return nil
	}
	return &st
}

// Track starts from the size the window opens with and follows w's resizes and maximising.
func (s *WindowStateStore) Track(w *application.WebviewWindow, opened WindowSize) {
	s.mu.Lock()
	s.state = WindowState{Width: opened.Width, Height: opened.Height, Maximised: opened.Maximised}
	s.mu.Unlock()

	w.OnWindowEvent(events.Common.WindowDidResize, func(*application.WindowEvent) {
		width, height := w.Size()
		s.resized(width, height, w.IsMaximised(), w.IsMinimised())
	})
	maximised := func(*application.WindowEvent) { s.setMaximised(w.IsMaximised()) }
	w.OnWindowEvent(events.Common.WindowMaximise, maximised)
	w.OnWindowEvent(events.Common.WindowUnMaximise, maximised)
	w.OnWindowEvent(events.Common.WindowRestore, maximised)
}

// resized records a new size, unless the window is maximised or minimised: those sizes are not
// the one to restore.
func (s *WindowStateStore) resized(width, height int, maximised, minimised bool) {
	if maximised || minimised || width <= 0 || height <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Width, s.state.Height = width, height
}

func (s *WindowStateStore) setMaximised(maximised bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Maximised = maximised
}

// Save writes the state. Nothing is written before Track.
func (s *WindowStateStore) Save() error {
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()
	if st.Width <= 0 || st.Height <= 0 {
		return nil
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.path, append(data, '\n'), 0o600)
}
