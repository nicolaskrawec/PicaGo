//go:build windows

package app

import (
	"image/color"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// While the user drags a window edge, Windows enlarges the window before
// PicaGo presents a frame of the new size. GLFW leaves the window class
// without a background brush and swallows WM_ERASEBKGND, so the uncovered
// strip showed uninitialised memory. PicaGo subclasses its window to fill
// that strip with the current background colour instead.

var (
	setWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	callWindowProc   = user32.NewProc("CallWindowProcW")
	getClientRect    = user32.NewProc("GetClientRect")
	fillRect         = user32.NewProc("FillRect")
	createSolidBrush = gdi32.NewProc("CreateSolidBrush")
)

const (
	gwlpWndProc  = ^uintptr(3) // GWLP_WNDPROC (-4)
	wmEraseBkgnd = 0x0014

	// maxWindowBackgroundAttempts bounds the search for the window when it
	// cannot be found, which would otherwise enumerate windows every frame.
	maxWindowBackgroundAttempts = 600
)

var windowBackground struct {
	// colorRef is the COLORREF (0x00BBGGRR) to paint, written by Draw and
	// read by the window procedure on the main thread.
	colorRef atomic.Uint32

	// Used by Draw only.
	installed bool
	attempts  int

	// Used by the window procedure only.
	originalWndProc uintptr
	brush           uintptr
	brushColorRef   uint32
}

// setWindowBackgroundColor records the colour that Windows paints in the
// part of the window PicaGo has not drawn yet, and subclasses the window the
// first time it is found. It is called from Draw.
func setWindowBackgroundColor(c color.RGBA) {
	windowBackground.colorRef.Store(uint32(c.R) | uint32(c.G)<<8 | uint32(c.B)<<16)
	if windowBackground.installed || windowBackground.attempts >= maxWindowBackgroundAttempts {
		return
	}
	windowBackground.attempts++
	if setWindowLongPtr.Find() != nil {
		windowBackground.attempts = maxWindowBackgroundAttempts
		return
	}
	hwnd := applicationWindow()
	if hwnd == 0 {
		return
	}
	original, _, _ := setWindowLongPtr.Call(hwnd, gwlpWndProc, syscall.NewCallback(windowBackgroundProc))
	if original == 0 {
		windowBackground.attempts = maxWindowBackgroundAttempts
		return
	}
	windowBackground.originalWndProc = original
	windowBackground.installed = true
}

func windowBackgroundProc(hwnd, message, wParam, lParam uintptr) uintptr {
	if message == wmEraseBkgnd && paintWindowBackground(hwnd, wParam) {
		return 1
	}
	result, _, _ := callWindowProc.Call(windowBackground.originalWndProc, hwnd, message, wParam, lParam)
	return result
}

func paintWindowBackground(hwnd, dc uintptr) bool {
	colorRef := windowBackground.colorRef.Load()
	if windowBackground.brush == 0 || windowBackground.brushColorRef != colorRef {
		if windowBackground.brush != 0 {
			deleteObject.Call(windowBackground.brush)
		}
		windowBackground.brush, _, _ = createSolidBrush.Call(uintptr(colorRef))
		windowBackground.brushColorRef = colorRef
	}
	if windowBackground.brush == 0 || dc == 0 {
		return false
	}
	var client rect
	if ok, _, _ := getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return false
	}
	fillRect.Call(dc, uintptr(unsafe.Pointer(&client)), windowBackground.brush)
	return true
}
