//go:build !windows

package desktop

// PrimaryWorkArea is not read on this platform; the window opens at its preferred size and
// the window manager keeps it on screen.
func PrimaryWorkArea() (WorkArea, bool) { return WorkArea{}, false }
