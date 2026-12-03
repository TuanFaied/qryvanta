package desktop

// The main window's first size (#116). It must fit the screen it opens on: a window taller than
// the work area is placed with its title bar above the screen, where it cannot be moved,
// resized, minimised, maximised or closed with the mouse.

// Preferred and minimum window sizes, in logical pixels (scaled by the display setting).
const (
	PreferredWindowWidth  = 1440
	PreferredWindowHeight = 900
	MinWindowWidth        = 960
	MinWindowHeight       = 560
)

// windowMargin is the share of the work area a new window may take (percent), so its edges
// and title bar stay clear of the screen's edges.
const windowMargin = 90

// WorkArea is a screen's work area (the screen without the taskbar), in logical pixels.
type WorkArea struct {
	Width  int
	Height int
}

// WindowState is the window size the user left the app with, remembered between runs.
type WindowState struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximised bool `json:"maximised"`
}

// WindowSize is how the main window opens.
type WindowSize struct {
	Width, Height       int
	MinWidth, MinHeight int
	// Maximised opens the window maximised: the user left it so, or the screen is too small
	// for the minimum size with a margin.
	Maximised bool
}

// InitialWindowSize chooses the main window's first size: the remembered size (saved, when
// there is one) or the preferred size, shrunk to fit within the work area with a margin and never
// below the minimum. The minimum is lowered on a screen smaller than it, so the window never has
// to be larger than the screen. Without a known work area (known false) the preferred size is
// used as it is.
func InitialWindowSize(work WorkArea, known bool, saved *WindowState) WindowSize {
	s := WindowSize{Width: PreferredWindowWidth, Height: PreferredWindowHeight, MinWidth: MinWindowWidth, MinHeight: MinWindowHeight}
	if saved != nil && saved.Width > 0 && saved.Height > 0 {
		s.Width, s.Height, s.Maximised = saved.Width, saved.Height, saved.Maximised
	}
	if !known || work.Width <= 0 || work.Height <= 0 {
		s.Width, s.Height = max(s.Width, s.MinWidth), max(s.Height, s.MinHeight)
		return s
	}
	maxWidth, maxHeight := work.Width*windowMargin/100, work.Height*windowMargin/100
	s.MinWidth, s.MinHeight = min(s.MinWidth, maxWidth), min(s.MinHeight, maxHeight)
	if maxWidth < MinWindowWidth || maxHeight < MinWindowHeight {
		// Too small for the layout with a margin: use the whole screen.
		s.Maximised = true
	}
	s.Width = clamp(s.Width, s.MinWidth, maxWidth)
	s.Height = clamp(s.Height, s.MinHeight, maxHeight)
	return s
}

func clamp(v, lo, hi int) int {
	return max(lo, min(v, hi))
}
