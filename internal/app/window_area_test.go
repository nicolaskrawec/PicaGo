package app

import (
	stdimage "image"
	"testing"
)

func TestFitWindowToAreaLeavesRoomForTheFrameAndTaskbar(t *testing.T) {
	// A 1920x1080 monitor with a 48 pixel taskbar at the bottom.
	area := stdimage.Rect(0, 0, 1920, 1032)
	frame := frameInsets{left: 8, top: 31, right: 8, bottom: 8}

	// A landscape image that filled the whole screen.
	x, y, w, h, scale := fitWindowToArea(0, 0, 1920, 1080, area, frame)
	if scale >= 1 {
		t.Fatalf("scale = %v, want < 1", scale)
	}
	if y-frame.top < area.Min.Y || y+h+frame.bottom > area.Max.Y || x-frame.left < area.Min.X || x+w+frame.right > area.Max.X {
		t.Fatalf("window %dx%d at (%d,%d) does not fit in %v with its frame", w, h, x, y, area)
	}
	if ratio := float64(w) / float64(h); ratio < 16.0/9-0.01 || ratio > 16.0/9+0.01 {
		t.Fatalf("ratio = %v, want 16:9", ratio)
	}

	// A portrait image centered on the screen only needs to lose some height.
	x, y, w, h, scale = fitWindowToArea(660, 0, 600, 1080, area, frame)
	if scale >= 1 || y < area.Min.Y+frame.top || y+h+frame.bottom > area.Max.Y {
		t.Fatalf("portrait: window %dx%d at (%d,%d), scale %v", w, h, x, y, scale)
	}
	if center := x + w/2; center < 958 || center > 962 {
		t.Fatalf("portrait: center x = %d, want the screen center", center)
	}
}

func TestFitWindowToAreaKeepsAWindowThatFits(t *testing.T) {
	area := stdimage.Rect(0, 0, 1920, 1032)
	frame := frameInsets{left: 8, top: 31, right: 8, bottom: 8}
	x, y, w, h, scale := fitWindowToArea(400, 300, 800, 600, area, frame)
	if x != 400 || y != 300 || w != 800 || h != 600 || scale != 1 {
		t.Fatalf("got %dx%d at (%d,%d), scale %v", w, h, x, y, scale)
	}
}
