package desktop

import "github.com/wailsapp/wails/v3/pkg/w32"

// PrimaryWorkArea returns the primary screen's work area in logical pixels. It works before
// the Wails application runs (Wails reads its screens only in Run), which is when the main
// window's size must be chosen. The app's manifest makes it per-monitor DPI aware, so the
// monitor reports physical pixels and its scale.
func PrimaryWorkArea() (WorkArea, bool) {
	screens, err := w32.GetAllScreens()
	if err != nil {
		return WorkArea{}, false
	}
	for _, s := range screens {
		if !s.IsPrimary {
			continue
		}
		scale := s.ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		w := s.RcWork.Right - s.RcWork.Left
		h := s.RcWork.Bottom - s.RcWork.Top
		return WorkArea{Width: int(float32(w) / scale), Height: int(float32(h) / scale)}, true
	}
	return WorkArea{}, false
}
