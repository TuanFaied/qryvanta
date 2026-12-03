package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

// Every screen in #116: the window and its minimum fit within the work area, so its title bar
// (move, minimise, maximise, close) and its edges (resize) are on screen.
func TestInitialWindowSizeFitsTheScreen(t *testing.T) {
	for name, tc := range map[string]struct {
		work WorkArea
		want WindowSize
	}{
		"1920x1080 at 100%": {WorkArea{1920, 1040}, WindowSize{Width: 1440, Height: 900, MinWidth: 960, MinHeight: 560}},
		"1920x1080 at 125%": {WorkArea{1536, 816}, WindowSize{Width: 1382, Height: 734, MinWidth: 960, MinHeight: 560}},
		"1920x1080 at 150%": {WorkArea{1280, 688}, WindowSize{Width: 1152, Height: 619, MinWidth: 960, MinHeight: 560}},
		"1366x768 at 100%":  {WorkArea{1366, 728}, WindowSize{Width: 1229, Height: 655, MinWidth: 960, MinHeight: 560}},
		"2560x1440 at 175%": {WorkArea{1462, 800}, WindowSize{Width: 1315, Height: 720, MinWidth: 960, MinHeight: 560}},
		"1920x1080 at 200%": {WorkArea{960, 520}, WindowSize{Width: 864, Height: 468, MinWidth: 864, MinHeight: 468, Maximised: true}},
		"3840x2160 at 150%": {WorkArea{2560, 1400}, WindowSize{Width: 1440, Height: 900, MinWidth: 960, MinHeight: 560}},
	} {
		got := InitialWindowSize(tc.work, true, nil)
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
		if got.Width > tc.work.Width || got.Height > tc.work.Height || got.MinWidth > tc.work.Width || got.MinHeight > tc.work.Height {
			t.Errorf("%s: %+v does not fit %+v", name, got, tc.work)
		}
		if got.Width < got.MinWidth || got.Height < got.MinHeight {
			t.Errorf("%s: %+v is smaller than its minimum", name, got)
		}
	}
}

func TestInitialWindowSizeUsesTheRememberedSize(t *testing.T) {
	work := WorkArea{1536, 816}
	if got := InitialWindowSize(work, true, &WindowState{Width: 1100, Height: 700}); got.Width != 1100 || got.Height != 700 || got.Maximised {
		t.Errorf("remembered size: %+v", got)
	}
	if got := InitialWindowSize(work, true, &WindowState{Width: 1200, Height: 650, Maximised: true}); !got.Maximised || got.Width != 1200 {
		t.Errorf("remembered maximised: %+v", got)
	}
	// Saved on a larger screen (or before the scaling changed): shrunk to fit this one.
	if got := InitialWindowSize(work, true, &WindowState{Width: 2400, Height: 1300}); got.Width != 1382 || got.Height != 734 {
		t.Errorf("remembered size larger than the screen: %+v", got)
	}
	// Smaller than the minimum (an edited file): raised to it.
	if got := InitialWindowSize(work, true, &WindowState{Width: 200, Height: 100}); got.Width != MinWindowWidth || got.Height != MinWindowHeight {
		t.Errorf("remembered size below the minimum: %+v", got)
	}
}

func TestInitialWindowSizeWithoutAWorkArea(t *testing.T) {
	want := WindowSize{Width: 1440, Height: 900, MinWidth: 960, MinHeight: 560}
	if got := InitialWindowSize(WorkArea{}, false, nil); got != want {
		t.Errorf("unknown work area: %+v", got)
	}
	if got := InitialWindowSize(WorkArea{}, false, &WindowState{Width: 1000, Height: 600}); got.Width != 1000 || got.Height != 600 {
		t.Errorf("unknown work area, remembered size: %+v", got)
	}
}

func TestWindowStateStore(t *testing.T) {
	dir := t.TempDir()
	s := NewWindowStateStore(filepath.Join(dir, "config.json"))
	if s.Load() != nil {
		t.Fatal("no file: want nil")
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, WindowStateFile)); err == nil {
		t.Fatal("nothing should be written before the window is tracked")
	}

	s.state = WindowState{Width: 1382, Height: 734}
	s.resized(1200, 700, false, false)
	s.resized(1536, 816, true, false) // maximising: not the size to restore
	s.resized(160, 28, false, true)   // minimising: likewise
	s.setMaximised(true)
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	got := NewWindowStateStore(filepath.Join(dir, "config.json")).Load()
	if got == nil || *got != (WindowState{Width: 1200, Height: 700, Maximised: true}) {
		t.Fatalf("loaded %+v", got)
	}

	for name, text := range map[string]string{"not JSON": "{", "zero size": `{"width":0,"height":700}`} {
		if err := os.WriteFile(filepath.Join(dir, WindowStateFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if st := s.Load(); st != nil {
			t.Errorf("%s: loaded %+v, want nil", name, st)
		}
	}
}
