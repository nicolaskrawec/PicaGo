//go:build !windows

package app

import stdimage "image"

// windowWorkArea is only implemented on Windows. Elsewhere the caller falls
// back to the monitor size.
func windowWorkArea(scale float64) (stdimage.Rectangle, frameInsets, bool) {
	return stdimage.Rectangle{}, frameInsets{}, false
}
