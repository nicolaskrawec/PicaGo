package app

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	imagedata "github.com/nicolaskrawec/PicaGo/internal/image"
	"github.com/nicolaskrawec/PicaGo/internal/render"
)

func (v *Viewer) startAsyncImageFileLoad(path string, slot asyncImageSlot, resetView, animateFit bool) {
	v.nextImageLoadID++
	id := v.nextImageLoadID
	// A new request supersedes a preview whose full-resolution upload has not
	// started yet. The old decode may still finish in its goroutine, but its
	// result is already invalidated by the new request ID.
	v.pendingHighRes[slot] = nil
	v.trackPendingImageLoad(slot, id)
	cancel := v.imageLoadCancel[slot]
	v.loadingImageName = filepath.Base(path)
	v.loadError = ""
	ebiten.SetWindowTitle(windowTitle(v.message("status.loading", v.loadingImageName)))
	maxDimension := v.previewDimension()

	go func() {
		if !v.acquireImageDecode(cancel) {
			return
		}
		decoded, err := imagedata.DecodeFileForDisplay(path, maxDimension)
		<-v.decodeSlots
		v.imageLoadResults <- asyncImageResult{
			id:          id,
			slot:        slot,
			decoded:     decoded,
			err:         err,
			resetView:   resetView,
			animateFit:  animateFit,
			activateFit: true,
			loadFull: func() (*imagedata.DecodedImage, error) {
				return imagedata.DecodeFile(path)
			},
		}
		ebiten.ScheduleFrame()
	}()
}

func (v *Viewer) startAsyncImageFSLoad(fsys fs.FS, path string, slot asyncImageSlot, resetView, animateFit bool) {
	v.nextImageLoadID++
	id := v.nextImageLoadID
	v.pendingHighRes[slot] = nil
	v.trackPendingImageLoad(slot, id)
	cancel := v.imageLoadCancel[slot]
	v.loadingImageName = filepath.Base(path)
	v.loadError = ""
	ebiten.SetWindowTitle(windowTitle(v.message("status.loading", v.loadingImageName)))
	maxDimension := v.previewDimension()

	go func() {
		if !v.acquireImageDecode(cancel) {
			return
		}
		decoded, err := imagedata.DecodeFSForDisplay(fsys, path, maxDimension)
		<-v.decodeSlots
		v.imageLoadResults <- asyncImageResult{
			id:          id,
			slot:        slot,
			decoded:     decoded,
			err:         err,
			resetView:   resetView,
			animateFit:  animateFit,
			activateFit: true,
			loadFull: func() (*imagedata.DecodedImage, error) {
				return imagedata.DecodeFS(fsys, path)
			},
		}
		ebiten.ScheduleFrame()
	}()
}

func (v *Viewer) trackPendingImageLoad(slot asyncImageSlot, id int) {
	if cancel := v.imageLoadCancel[slot]; cancel != nil {
		close(cancel)
		v.imageLoadCancel[slot] = nil
	}
	if id != 0 {
		v.imageLoadCancel[slot] = make(chan struct{})
	}
	switch slot {
	case asyncImageSlotA:
		v.pendingImageLoadAID = id
		v.pendingPrefetchPath = ""
	case asyncImageSlotB:
		v.pendingImageLoadBID = id
	}
}

// Only foreground requests may wait for a decoder. Superseded requests leave
// the queue before doing expensive work, even during rapid navigation.
func (v *Viewer) acquireImageDecode(cancel <-chan struct{}) bool {
	select {
	case <-cancel:
		return false
	case v.decodeSlots <- struct{}{}:
	}
	select {
	case <-cancel:
		<-v.decodeSlots
		return false
	default:
		return true
	}
}

// tryBackgroundDecode reserves a decoder for prefetching, thumbnails or a
// full-resolution upgrade. Background work is limited to backgroundSlots so
// that one decoder always stays free for the image the user asked for:
// running background decodes cannot be interrupted.
func (v *Viewer) tryBackgroundDecode() bool {
	if v.pendingImageLoadAID != 0 || v.pendingImageLoadBID != 0 {
		return false
	}
	if v.backgroundSlots != nil {
		select {
		case v.backgroundSlots <- struct{}{}:
		default:
			return false
		}
	}
	select {
	case v.decodeSlots <- struct{}{}:
		return true
	default:
		if v.backgroundSlots != nil {
			<-v.backgroundSlots
		}
		return false
	}
}

// releaseBackgroundDecode returns the slots taken by tryBackgroundDecode. It
// is called from the decoding goroutine.
func (v *Viewer) releaseBackgroundDecode() {
	<-v.decodeSlots
	if v.backgroundSlots != nil {
		<-v.backgroundSlots
	}
}

// needsHigherResolution reports whether the image is displayed larger than
// its current texture, so that the full-resolution decode would be visible.
func (v *Viewer) needsHigherResolution(slot asyncImageSlot, loaded *imagedata.LoadedImage) bool {
	if loaded == nil || loaded.Width <= 0 || loaded.Height <= 0 || loaded.GPUTexture == nil {
		return true
	}
	base := v.imageA
	if base == nil || base.Width <= 0 || base.Height <= 0 {
		base = loaded
	}
	zoom := v.targetView.Zoom
	if zoom <= 0 {
		return false
	}
	// Logical zoom times the device scale gives display pixels per image
	// pixel, which is what the texture must cover.
	scale := zoom * v.deviceScale()
	if slot == asyncImageSlotB && base != loaded {
		// B is fitted into A's rectangle (see render.compareRectForView).
		scale *= math.Min(float64(base.Width)/float64(loaded.Width), float64(base.Height)/float64(loaded.Height))
	}
	return displayExceedsTexture(loaded.TextureLongestSide(), loaded.Width, loaded.Height, scale)
}

// displayExceedsTexture reports whether an image of width x height pixels,
// drawn at scale screen pixels per image pixel, needs more texture pixels
// than textureLongest. A 5% margin avoids decoding for invisible gains.
func displayExceedsTexture(textureLongest, width, height int, scale float64) bool {
	longest := max(width, height)
	if textureLongest >= longest || scale <= 0 {
		return false
	}
	return float64(longest)*scale > float64(textureLongest)*1.05
}

func (v *Viewer) collectAsyncImageLoads() {
	for {
		select {
		case result := <-v.imageLoadResults:
			v.applyAsyncImageLoad(result)
		default:
			return
		}
	}
}

func (v *Viewer) promotePendingHighResImages() {
	now := time.Now()
	for i, pending := range v.pendingHighRes {
		if pending == nil || now.Before(pending.readyAt) {
			continue
		}
		// Keep the full-resolution decode out of the animated fit period. The
		// screen-sized preview is sufficient while the image zooms in.
		if pending.slot == asyncImageSlotA && (v.pendingResetFit || v.viewAnimationActive || v.openingAnimationActive) {
			continue
		}
		current := v.imageA
		if pending.slot == asyncImageSlotB {
			current = v.imageB
		}
		if current != pending.loaded || pending.loadFull == nil {
			v.pendingHighRes[i] = nil
			continue
		}
		// The screen-sized preview is already as sharp as the display while
		// the image is fitted or zoomed out. Keep the request pending and
		// decode the full image only once the user zooms past the preview.
		if !v.needsHigherResolution(pending.slot, pending.loaded) {
			continue
		}
		if !v.tryBackgroundDecode() {
			continue
		}
		v.pendingHighRes[i] = nil
		go func(pending *pendingHighResImage) {
			decoded, err := pending.loadFull()
			v.releaseBackgroundDecode()
			v.highResResults <- highResImageResult{
				slot: pending.slot, loaded: pending.loaded, decoded: decoded, err: err,
			}
			ebiten.ScheduleFrame()
		}(pending)
	}
}

func (v *Viewer) collectHighResolutionImages() {
	for {
		select {
		case result := <-v.highResResults:
			current := v.imageA
			if result.slot == asyncImageSlotB {
				current = v.imageB
			}
			if result.err == nil && result.decoded != nil && current == result.loaded {
				imagedata.UpgradeLoadedImage(result.loaded, result.decoded)
			}
			// Uploading copies pixels to the GPU. Never retain the full CPU
			// decode after this point, including stale and failed requests.
			result.decoded.Release()
		default:
			return
		}
	}
}

// previewDimension is the longest side, in physical pixels, of a preview
// that fills the window. On a high-density display that is the logical
// window size times the device scale.
func (v *Viewer) previewDimension() int {
	dimension := v.windowWidth
	if v.windowHeight > dimension {
		dimension = v.windowHeight
	}
	if dimension < 1 {
		return 1920
	}
	return int(math.Ceil(float64(dimension) * v.deviceScale()))
}

func (v *Viewer) collectPrefetchedImages() {
	for {
		select {
		case result := <-v.prefetchResults:
			delete(v.prefetchInFlight, result.path)
			stale := v.prefetchStale[result.path]
			delete(v.prefetchStale, result.path)
			if stale && result.path != v.pendingPrefetchPath {
				// The file changed during the decode: keep nothing from it.
				result.decoded.Release()
				continue
			}
			if result.err != nil && v.isWantedPrefetchPath(result.path) {
				v.prefetchFailed[result.path] = true
			}
			if result.path == v.pendingPrefetchPath && v.pendingImageLoadAID != 0 {
				path := result.path
				droppedFS := v.droppedFolderFSForPath(path)
				v.applyAsyncImageLoad(asyncImageResult{
					id: v.pendingImageLoadAID, slot: asyncImageSlotA,
					decoded: result.decoded, err: result.err, resetView: true, activateFit: true,
					loadFull: func() (*imagedata.DecodedImage, error) {
						if droppedFS != nil {
							return imagedata.DecodeFS(droppedFS, path)
						}
						return imagedata.DecodeFile(path)
					},
				})
			} else if result.err == nil && result.decoded != nil && v.isWantedPrefetchPath(result.path) {
				loaded := imagedata.NewLoadedPreviewImage(result.decoded)
				result.decoded.Release()
				v.cachePrefetchedImage(result.path, loaded)
			} else {
				result.decoded.Release()
			}
		default:
			return
		}
	}
}

func (v *Viewer) applyAsyncImageLoad(result asyncImageResult) {
	if !v.isCurrentImageLoad(result.slot, result.id) {
		result.decoded.Release()
		return
	}
	v.trackPendingImageLoad(result.slot, 0)
	v.loadingImageName = ""

	if result.err != nil {
		result.decoded.Release()
		if result.slot == asyncImageSlotA {
			v.centerComparisonOnNextImageA = false
		}
		v.loadError = v.localizedImageError(result.err)
		ebiten.SetWindowTitle(windowTitle(v.text("status.load_failed")))
		return
	}

	v.applyDecodedImage(result.slot, result.decoded, result.resetView, result.animateFit, result.activateFit, result.loadFull)
}

func (v *Viewer) applyDecodedImage(slot asyncImageSlot, decoded *imagedata.DecodedImage, resetView, animateFit, activateFit bool, loadFull imageDecodeFunc) {
	loaded := imagedata.NewLoadedPreviewImage(decoded)
	if loaded == nil {
		decoded.Release()
		v.loadError = v.text("error.image_load_failed")
		ebiten.SetWindowTitle(windowTitle(v.text("status.load_failed")))
		return
	}
	decoded.Release()
	v.applyLoadedImage(slot, loaded, resetView, animateFit, activateFit, loadFull)
}

func (v *Viewer) localizedImageError(err error) string {
	switch {
	case errors.Is(err, imagedata.ErrFileTooLarge):
		return v.text("error.image_file_too_large")
	case errors.Is(err, imagedata.ErrTooManyPixels):
		return v.text("error.image_too_many_pixels")
	default:
		// Decoder and operating-system errors are dynamic and not suitable as
		// translation keys. Keep the detail in the debug log and show a stable,
		// localizable message in the UI.
		debugf("image load failed: %v", err)
		return v.text("error.image_load_failed")
	}
}

func (v *Viewer) applyLoadedImage(slot asyncImageSlot, loaded *imagedata.LoadedImage, resetView, animateFit, activateFit bool, loadFull imageDecodeFunc) {

	v.loadError = ""
	loaded.RestartAnimation(time.Now())
	v.pendingHighRes[slot] = nil
	if slot == asyncImageSlotA {
		fromPath := ""
		if v.imageA != nil {
			fromPath = v.imageA.FilePath
		}
		v.startThumbnailAnimation(fromPath, loaded.FilePath, time.Now())
	}
	v.rememberCurrentImageView()
	// Persist the previous image's state when a new image is applied. Changes
	// made while viewing the current image remain in memory until this point
	// or until the application closes.
	_ = saveImageViewStates(v.imageViewStates, v.imageViewStatesDirty)
	loadedKey := imageViewStateKey(loaded.FilePath)
	savedView, hasSavedView := v.imageViewStates[loadedKey]
	sessionView, hasSessionView := v.sessionImageViews[loadedKey]
	restoreSessionView := slot == asyncImageSlotA && resetView && hasSessionView && sessionView.Zoom > 0
	var oldLoaded *imagedata.LoadedImage
	if resetView {
		if hasSavedView {
			v.stopViewAnimation(true)
			v.view = savedView
			v.targetView = savedView
		} else {
			v.view = render.View{}
			v.targetView = v.view
			v.stopViewAnimation(false)
		}
		if restoreSessionView {
			v.view.Zoom = sessionView.Zoom
			v.view.OffsetX = sessionView.OffsetX
			v.view.OffsetY = sessionView.OffsetY
			v.targetView.Zoom = sessionView.Zoom
			v.targetView.OffsetX = sessionView.OffsetX
			v.targetView.OffsetY = sessionView.OffsetY
			// Persisted view states omit fields whose default value is zero.
			// Fit normally fills these fields in, but a session view skips the
			// fit pass, so restore their rendering defaults explicitly.
			if v.view.Alpha <= 0 {
				v.view.Alpha = 1
				v.targetView.Alpha = 1
			}
			if v.view.Gamma <= 0 {
				v.view.Gamma = defaultGamma
				v.targetView.Gamma = defaultGamma
			}
			if v.view.Contrast <= 0 {
				v.view.Contrast = 1
				v.targetView.Contrast = 1
			}
		}
	}

	switch slot {
	case asyncImageSlotA:
		oldLoaded = v.imageA
		v.imageA = loaded
		if v.centerComparisonOnNextImageA {
			v.resetToCenteredVerticalComparison()
			v.centerComparisonOnNextImageA = false
		}
		v.fullscreenZoomRestoreValid = false
		if v.imageB == nil {
			v.mode = displayModeSingleA
		} else {
			// B can finish decoding first when two files are dropped into an
			// empty viewer. Enter comparison as soon as A completes too.
			v.mode = displayModeCompare
		}
		v.circleMaskDiameter = defaultCircleMaskDiameterRatio
		if activateFit && !restoreSessionView {
			v.fitMode = true
			v.pendingResetFit = true
			v.animateInitialFit = animateFit
			v.skipNextFitAnimation = !animateFit
		} else if restoreSessionView {
			// Returning to an image with a session zoom must not trigger the
			// normal fit pass scheduled for newly opened images.
			v.fitMode = false
			v.pendingResetFit = false
			v.animateInitialFit = false
			v.skipNextFitAnimation = false
		}
	case asyncImageSlotB:
		oldLoaded = v.imageB
		v.imageB = loaded
		if v.imageA != nil {
			v.mode = displayModeCompare
		}
	}
	if slot == asyncImageSlotA && oldLoaded != nil {
		// Keep the previous image instantly navigable, but only as a
		// screen-sized GPU texture. The old full texture is released below.
		preview := imagedata.NewLoadedPreviewCopy(oldLoaded, v.previewDimension())
		v.cachePrefetchedImage(oldLoaded.FilePath, preview)
	}
	oldLoaded.Release()
	needsHighResolution := loadFull != nil && !loaded.IsFullResolution()
	if needsHighResolution {
		// Delay the decode itself rather than retaining full CPU pixels during
		// the preview animation.
		v.pendingHighRes[slot] = &pendingHighResImage{
			slot: slot, loaded: loaded, loadFull: loadFull, readyAt: time.Now().Add(250 * time.Millisecond),
		}
	}

	v.resetInteractionForLoadedImage()
	ebiten.SetWindowTitle(windowTitle(loaded.FileName))
	if slot == asyncImageSlotA {
		// Prepare the neighbours during the preview/fit period, without waiting
		// for the much more expensive full-resolution image.
		v.prefetchAdjacentImages()
	}
}

func (v *Viewer) resetInteractionForLoadedImage() {
	v.draggingImage = false
	v.draggingSlider = false
	v.restoreClickPending = false
	// Keep leftMouseDown latched until Update observes the physical button
	// release. Clearing it here can turn one long click into a second click if
	// an asynchronous load completes while the button is still held and the
	// thumbnail strip has already recentered around the new image.
}

func (v *Viewer) isCurrentImageLoad(slot asyncImageSlot, id int) bool {
	switch slot {
	case asyncImageSlotA:
		return id != 0 && id == v.pendingImageLoadAID
	case asyncImageSlotB:
		return id != 0 && id == v.pendingImageLoadBID
	default:
		return false
	}
}

func (v *Viewer) rememberCurrentImageView() {
	if v.imageA == nil || v.imageA.FilePath == "" {
		return
	}
	// targetView contains the final user-requested transform while an
	// animation is in progress, which is the state to restore later.
	// Update runs this every frame: hash the path only when the image changes.
	if v.currentViewKeyPath != v.imageA.FilePath {
		v.currentViewKeyPath = v.imageA.FilePath
		v.currentViewKey = imageViewStateKey(v.imageA.FilePath)
	}
	key := v.currentViewKey
	state := v.targetView
	if v.sessionImageViews == nil {
		v.sessionImageViews = make(map[string]sessionImageView)
	}
	if v.fitMode || state.Zoom <= 0 {
		delete(v.sessionImageViews, key)
	} else {
		v.sessionImageViews[key] = sessionImageView{
			Zoom: state.Zoom, OffsetX: state.OffsetX, OffsetY: state.OffsetY,
		}
	}

	if v.imageViewStates == nil {
		return
	}
	state.Zoom = 0
	state.OffsetX = 0
	state.OffsetY = 0
	if imageViewStateIsDefault(state) {
		if _, exists := v.imageViewStates[key]; exists {
			delete(v.imageViewStates, key)
			v.markImageViewStateDirty(key)
		}
		return
	}
	if previous, exists := v.imageViewStates[key]; exists && viewAlmostEqual(previous, state) {
		return
	}
	v.imageViewStates[key] = state
	v.markImageViewStateDirty(key)
}

func (v *Viewer) markImageViewStateDirty(key string) {
	if v.imageViewStatesDirty == nil {
		v.imageViewStatesDirty = make(map[string]bool)
	}
	v.imageViewStatesDirty[key] = true
}

func imageViewStateIsDefault(state render.View) bool {
	alphaDefault := state.Alpha == 0 || state.Alpha == 1
	gammaDefault := state.Gamma <= 0 || state.Gamma == defaultGamma
	contrastDefault := state.Contrast <= 0 || state.Contrast == 1
	return alphaDefault &&
		!state.FlipHorizontal && !state.FlipVertical && state.Rotation == 0 &&
		state.RotationAngle == 0 && state.MirrorScaleX == 0 && state.MirrorScaleY == 0 &&
		gammaDefault && state.Exposure == 0 && contrastDefault
}

func imageViewStateKey(path string) string {
	absolutePath, err := filepath.Abs(path)
	if err == nil {
		path = absolutePath
	}
	path = filepath.Clean(path)
	// Windows paths are case-insensitive. On Unix-like systems, changing the
	// case would make distinct files such as Photo.jpg and photo.jpg share the
	// same persisted view state.
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	path = strings.ReplaceAll(path, "\\", "/")
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(path))
	return fmt.Sprintf("fnv1a64:%016x", hash.Sum64())
}
