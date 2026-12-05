package app

import (
	stdimage "image"
	"math"
)

// frameInsets is the thickness of the window decoration (title bar and
// borders) around the client area, in logical units.
type frameInsets struct {
	left, top, right, bottom int
}

// fitWindowToArea shrinks a client area of w x h at (x, y), keeping its
// proportions, so that it fits in area together with its frame, then moves it
// inside area. It returns the new position and size and the factor applied to
// the size, which is 1 when the window already fits.
func fitWindowToArea(x, y, w, h int, area stdimage.Rectangle, frame frameInsets) (int, int, int, int, float64) {
	scale := 1.0
	maxWidth := area.Dx() - frame.left - frame.right
	maxHeight := area.Dy() - frame.top - frame.bottom
	if w > 0 && h > 0 && maxWidth > 0 && maxHeight > 0 {
		scale = min(1, float64(maxWidth)/float64(w), float64(maxHeight)/float64(h))
	}
	if scale < 1 {
		// Shrink around the center so the image stays where it was.
		newWidth := min(maxWidth, max(1, int(math.Round(float64(w)*scale))))
		newHeight := min(maxHeight, max(1, int(math.Round(float64(h)*scale))))
		x += (w - newWidth) / 2
		y += (h - newHeight) / 2
		w, h = newWidth, newHeight
	}
	if !area.Empty() {
		x = clampInt(x, area.Min.X+frame.left, max(area.Min.X+frame.left, area.Max.X-frame.right-w))
		y = clampInt(y, area.Min.Y+frame.top, max(area.Min.Y+frame.top, area.Max.Y-frame.bottom-h))
	}
	return x, y, w, h, scale
}
