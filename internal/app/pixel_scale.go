package app

import (
	"image"
	"math"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/nicolaskrawec/PicaGo/internal/render"
)

// High-density displays
//
// The screen buffer has the display's physical resolution so that images are
// drawn pixel for pixel. All viewer state (window size, cursor, view offsets,
// UI layout) stays in logical units, the device-independent pixels Ebitengine
// passes to Layout. Only two places convert:
//   - images are drawn with physicalView, directly into the physical screen;
//   - the interface is drawn into a logical-size layer that is scaled onto the
//     screen, so it keeps its size and look.
// On a 100% display every factor is 1 and nothing changes.

// layoutScale records the logical size and returns the physical screen size.
func (v *Viewer) layoutScale(outsideWidth, outsideHeight int) (int, int) {
	scale := 1.0
	if monitor := ebiten.Monitor(); monitor != nil {
		scale = monitor.DeviceScaleFactor()
	}
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	physicalWidth := max(1, int(math.Ceil(float64(outsideWidth)*scale)))
	physicalHeight := max(1, int(math.Ceil(float64(outsideHeight)*scale)))
	if outsideWidth > 0 && outsideHeight > 0 {
		v.screenScaleX = float64(physicalWidth) / float64(outsideWidth)
		v.screenScaleY = float64(physicalHeight) / float64(outsideHeight)
	}
	return physicalWidth, physicalHeight
}

func (v *Viewer) screenScale() (float64, float64) {
	sx, sy := v.screenScaleX, v.screenScaleY
	if sx <= 0 || sy <= 0 {
		return 1, 1
	}
	return sx, sy
}

// deviceScale is the number of physical pixels per logical pixel.
func (v *Viewer) deviceScale() float64 {
	sx, sy := v.screenScale()
	return (sx + sy) / 2
}

// logicalScreenSize converts the physical screen buffer size to logical units.
func (v *Viewer) logicalScreenSize(physicalWidth, physicalHeight int) (int, int) {
	sx, sy := v.screenScale()
	return max(1, int(math.Round(float64(physicalWidth)/sx))), max(1, int(math.Round(float64(physicalHeight)/sy)))
}

// cursorPosition returns the cursor in logical units.
func (v *Viewer) cursorPosition() (int, int) {
	x, y := ebiten.CursorPosition()
	sx, sy := v.screenScale()
	if sx == 1 && sy == 1 {
		return x, y
	}
	return int(math.Floor(float64(x) / sx)), int(math.Floor(float64(y) / sy))
}

// unitZoom is the logical zoom at which one image pixel covers exactly one
// display pixel: the "100%" view.
func (v *Viewer) unitZoom() float64 {
	return 1 / v.deviceScale()
}

// zoomPercent expresses a logical zoom relative to the display's pixels.
func (v *Viewer) zoomPercent(zoom float64) int {
	return int(math.Round(zoom * v.deviceScale() * 100))
}

// physicalView converts a logical view to the physical screen buffer.
func physicalView(view render.View, sx, sy float64) render.View {
	view.Zoom *= (sx + sy) / 2
	view.OffsetX *= sx
	view.OffsetY *= sy
	return view
}

// uiLayerFor returns a cleared logical-size layer for the interface.
func (v *Viewer) uiLayerFor(width, height int) *ebiten.Image {
	if v.uiLayer != nil {
		bounds := v.uiLayer.Bounds()
		if bounds.Dx() == width && bounds.Dy() == height {
			v.uiLayer.Clear()
			return v.uiLayer
		}
		v.uiLayer.Deallocate()
	}
	// A screen-sized layer: keep it off the texture atlas.
	v.uiLayer = ebiten.NewImageWithOptions(image.Rect(0, 0, width, height), &ebiten.NewImageOptions{Unmanaged: true})
	return v.uiLayer
}
