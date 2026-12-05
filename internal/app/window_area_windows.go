//go:build windows

package app

import (
	stdimage "image"
	"math"
	"unsafe"
)

const (
	wsOverlappedWindow = 0x00CF0000
	wsExAppWindow      = 0x00040000
)

var (
	adjustWindowRectExForDpi = user32.NewProc("AdjustWindowRectExForDpi")
	adjustWindowRectEx       = user32.NewProc("AdjustWindowRectEx")
)

// windowWorkArea returns the part of the window's monitor that the taskbar
// does not cover, relative to the monitor's top-left corner, and the frame a
// decorated window adds around its client area. Both are in logical units;
// scale is the number of physical pixels per logical pixel.
func windowWorkArea(scale float64) (stdimage.Rectangle, frameInsets, bool) {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	hwnd := applicationWindow()
	if hwnd == 0 {
		return stdimage.Rectangle{}, frameInsets{}, false
	}
	monitor, _, _ := monitorFromWindow.Call(hwnd, monitorDefaultNearest)
	if monitor == 0 {
		return stdimage.Rectangle{}, frameInsets{}, false
	}
	info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ret, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); ret == 0 {
		return stdimage.Rectangle{}, frameInsets{}, false
	}
	toLogical := func(v int32) int { return int(math.Round(float64(v) / scale)) }
	area := stdimage.Rect(
		toLogical(info.work.left-info.monitor.left), toLogical(info.work.top-info.monitor.top),
		toLogical(info.work.right-info.monitor.left), toLogical(info.work.bottom-info.monitor.top))
	if area.Empty() {
		return stdimage.Rectangle{}, frameInsets{}, false
	}

	// The frame of an empty client area gives the thickness of each side.
	var r rect
	if adjustWindowRectExForDpi.Find() == nil {
		dpi := uintptr(math.Round(96 * scale))
		if ret, _, _ := adjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, wsExAppWindow, dpi); ret == 0 {
			return area, frameInsets{}, true
		}
	} else if ret, _, _ := adjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, wsExAppWindow); ret == 0 {
		return area, frameInsets{}, true
	}
	toLogicalCeil := func(v int32) int { return int(math.Ceil(float64(v) / scale)) }
	frame := frameInsets{
		left: toLogicalCeil(-r.left), top: toLogicalCeil(-r.top),
		right: toLogicalCeil(r.right), bottom: toLogicalCeil(r.bottom),
	}
	return area, frame, true
}
