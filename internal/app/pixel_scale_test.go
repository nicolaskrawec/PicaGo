package app

import (
	"math"
	"testing"

	"github.com/nicolaskrawec/PicaGo/internal/render"
)

func TestPixelScaleConversions(t *testing.T) {
	v := Viewer{screenScaleX: 2, screenScaleY: 2, windowWidth: 1000, windowHeight: 500}
	if got := v.unitZoom(); got != 0.5 {
		t.Fatalf("unit zoom = %v, want 0.5 (one image pixel per display pixel)", got)
	}
	if got := v.zoomPercent(0.5); got != 100 {
		t.Fatalf("zoom percent = %d, want 100", got)
	}
	if w, h := v.logicalScreenSize(2000, 1000); w != 1000 || h != 500 {
		t.Fatalf("logical size = %dx%d, want 1000x500", w, h)
	}
	if got := v.previewDimension(); got != 2000 {
		t.Fatalf("preview dimension = %d, want 2000 physical pixels", got)
	}
	view := physicalView(render.View{Zoom: 0.25, OffsetX: 10, OffsetY: -4, Gamma: 1.5}, 2, 2)
	if view.Zoom != 0.5 || view.OffsetX != 20 || view.OffsetY != -8 || view.Gamma != 1.5 {
		t.Fatalf("physical view = %+v", view)
	}

	// The image rectangle scales exactly with the screen.
	logical := render.ImageRectForView(1000, 500, 400, 200, render.View{Zoom: 0.25, OffsetX: 10, OffsetY: -4})
	physical := render.ImageRectForView(2000, 1000, 400, 200, view)
	if physical.Min.X != 2*logical.Min.X || physical.Max.Y != 2*logical.Max.Y {
		t.Fatalf("physical rect %v is not twice logical rect %v", physical, logical)
	}
}

func TestPixelScaleDefaultsToIdentity(t *testing.T) {
	var v Viewer
	if v.unitZoom() != 1 || v.zoomPercent(1) != 100 {
		t.Fatal("unscaled display changed the 100% zoom")
	}
	if w, h := v.logicalScreenSize(1280, 720); w != 1280 || h != 720 {
		t.Fatalf("logical size = %dx%d", w, h)
	}
	if view := physicalView(render.View{Zoom: 0.3, OffsetX: 7}, 1, 1); math.Abs(view.Zoom-0.3) > 1e-12 || view.OffsetX != 7 {
		t.Fatalf("identity conversion changed the view: %+v", view)
	}
}
