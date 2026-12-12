//go:build !windows

package app

import "image/color"

// setWindowBackgroundColor only matters on Windows, where the window system
// would otherwise show uninitialised memory while the window is resized.
func setWindowBackgroundColor(color.RGBA) {}
