package app

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	imagedata "github.com/nicolaskrawec/PicaGo/internal/image"
)

type imageSortMode int

const (
	imageSortByNameAscending imageSortMode = iota
	imageSortByNameDescending
	imageSortByModificationDateAscending
	imageSortByModificationDateDescending
	imageSortByCreationDateAscending
	imageSortByCreationDateDescending
	imageSortByCaptureDateAscending
	imageSortByCaptureDateDescending
	imageSortModeCount
)

type navigationImage struct {
	path         string
	name         string
	modifiedTime time.Time
	createdTime  time.Time
	captureTime  time.Time
}

func (mode imageSortMode) configValue() string {
	switch mode {
	case imageSortByNameDescending:
		return "nameDescending"
	case imageSortByModificationDateAscending:
		return "modificationDateAscending"
	case imageSortByModificationDateDescending:
		return "modificationDateDescending"
	case imageSortByCreationDateAscending:
		return "creationDateAscending"
	case imageSortByCreationDateDescending:
		return "creationDateDescending"
	case imageSortByCaptureDateAscending:
		return "captureDateAscending"
	case imageSortByCaptureDateDescending:
		return "captureDateDescending"
	default:
		return "nameAscending"
	}
}

func imageSortModeFromConfig(value string) imageSortMode {
	switch value {
	case "nameDescending":
		return imageSortByNameDescending
	case "modificationDateAscending":
		return imageSortByModificationDateAscending
	case "modificationDateDescending":
		return imageSortByModificationDateDescending
	case "creationDateAscending":
		return imageSortByCreationDateAscending
	case "creationDateDescending":
		return imageSortByCreationDateDescending
	case "captureDateAscending":
		return imageSortByCaptureDateAscending
	case "captureDateDescending":
		return imageSortByCaptureDateDescending
	default:
		return imageSortByNameAscending
	}
}

func (mode imageSortMode) translationKey() string {
	switch mode {
	case imageSortByNameDescending:
		return "sort.name_descending"
	case imageSortByModificationDateAscending:
		return "sort.modification_date_ascending"
	case imageSortByModificationDateDescending:
		return "sort.modification_date_descending"
	case imageSortByCreationDateAscending:
		return "sort.creation_date_ascending"
	case imageSortByCreationDateDescending:
		return "sort.creation_date_descending"
	case imageSortByCaptureDateAscending:
		return "sort.capture_date_ascending"
	case imageSortByCaptureDateDescending:
		return "sort.capture_date_descending"
	default:
		return "sort.name_ascending"
	}
}

func sortNavigationImages(images []navigationImage, mode imageSortMode) {
	sort.SliceStable(images, func(i, j int) bool {
		left, right := images[i], images[j]
		switch mode {
		case imageSortByCaptureDateAscending, imageSortByCaptureDateDescending:
			if left.captureTime.IsZero() != right.captureTime.IsZero() {
				return !left.captureTime.IsZero()
			}
			if !left.captureTime.Equal(right.captureTime) {
				if mode == imageSortByCaptureDateDescending {
					return left.captureTime.After(right.captureTime)
				}
				return left.captureTime.Before(right.captureTime)
			}
		case imageSortByNameDescending:
			return compareNatural(left.name, right.name) > 0
		case imageSortByModificationDateAscending:
			if !left.modifiedTime.Equal(right.modifiedTime) {
				return left.modifiedTime.Before(right.modifiedTime)
			}
		case imageSortByModificationDateDescending:
			if !left.modifiedTime.Equal(right.modifiedTime) {
				return left.modifiedTime.After(right.modifiedTime)
			}
		case imageSortByCreationDateAscending:
			if !left.createdTime.Equal(right.createdTime) {
				return left.createdTime.Before(right.createdTime)
			}
		case imageSortByCreationDateDescending:
			if !left.createdTime.Equal(right.createdTime) {
				return left.createdTime.After(right.createdTime)
			}
		}
		return compareNatural(left.name, right.name) < 0
	})
}

func (v *Viewer) currentImageSortMode(dir string) imageSortMode {
	return v.folderSortModes[folderSettingsKey(dir)]
}

func (v *Viewer) cycleImageSort() {
	if v.imageA == nil || v.imageA.FilePath == "" {
		return
	}
	dir := filepath.Dir(v.imageA.FilePath)
	mode := (v.currentImageSortMode(dir) + 1) % imageSortModeCount
	if v.folderSortModes == nil {
		v.folderSortModes = make(map[string]imageSortMode)
	}
	if mode == imageSortByNameAscending {
		delete(v.folderSortModes, folderSettingsKey(dir))
	} else {
		v.folderSortModes[folderSettingsKey(dir)] = mode
	}
	_ = saveFolderSortMode(folderSettingsKey(dir), mode)

	// Keep the existing order usable while metadata is scanned in the background.
	var fsys fs.FS
	if v.isDroppedFolderPath(v.imageA.FilePath) {
		fsys = v.navigationFS
		dir = v.navigationDirectory
	}
	v.startNavigationScan(fsys, dir, mode)
	v.showCenterInfo("notification.sort", v.text(mode.translationKey()))
}

func (v *Viewer) loadAdjacentImage(step int) error {
	if v.imageA == nil || v.imageA.FilePath == "" || step == 0 {
		return nil
	}

	images, currentIndex, err := v.navigationImagePaths(v.imageA.FilePath)
	if err != nil {
		return err
	}

	nextIndex := currentIndex + step
	if currentIndex < 0 || nextIndex < 0 || nextIndex >= len(images) {
		if v.navigationScanResults != nil {
			// The folder is still being listed (only the opened image is
			// known yet). Apply the key press once the listing arrives
			// instead of silently ignoring it.
			v.pendingNavigationStep += step
		}
		return nil
	}

	nextPath := images[nextIndex]
	v.loadNavigationImage(nextPath)
	return nil
}

func (v *Viewer) loadNextSlideshowImage() error {
	images, currentIndex, err := v.navigationImagePathsForSlideshow()
	if err != nil || len(images) < 2 || currentIndex < 0 {
		return err
	}
	v.loadNavigationImage(images[(currentIndex+1)%len(images)])
	return nil
}

func (v *Viewer) navigationImagePathsForSlideshow() ([]string, int, error) {
	if v.imageA == nil || v.imageA.FilePath == "" {
		return nil, -1, nil
	}
	return v.navigationImagePaths(v.imageA.FilePath)
}

func (v *Viewer) loadNavigationImage(nextPath string) {
	droppedFS := v.droppedFolderFSForPath(nextPath)
	if loaded := v.takePrefetchedImage(nextPath); loaded != nil {
		// Invalidate an older asynchronous navigation result before applying
		// the cached image immediately.
		v.trackPendingImageLoad(asyncImageSlotA, 0)
		v.loadingImageName = ""
		v.applyLoadedImage(asyncImageSlotA, loaded, true, false, true, func() (*imagedata.DecodedImage, error) {
			if droppedFS != nil {
				return imagedata.DecodeFS(droppedFS, nextPath)
			}
			return imagedata.DecodeFile(nextPath)
		})
		return
	}

	if v.prefetchInFlight[nextPath] {
		// Reuse the decode already running for this neighbour. Starting another
		// foreground decode would read and decompress the same JPEG twice.
		v.nextImageLoadID++
		v.trackPendingImageLoad(asyncImageSlotA, v.nextImageLoadID)
		v.pendingPrefetchPath = nextPath
		v.pendingHighRes[asyncImageSlotA] = nil
		v.loadingImageName = filepath.Base(nextPath)
		v.loadError = ""
		ebiten.SetWindowTitle(windowTitle(v.message("status.loading", v.loadingImageName)))
		return
	}

	if droppedFS != nil {
		v.startAsyncImageFSLoad(droppedFS, nextPath, asyncImageSlotA, true, false)
	} else {
		v.startAsyncImageFileLoad(nextPath, asyncImageSlotA, true, false)
	}
}

// openDroppedFolder lists a dropped folder in the background and opens its
// first image once the listing is ready. Reading a large or network folder
// on the main thread would freeze the window. A nil fsys means dir is a real
// path on disk.
func (v *Viewer) openDroppedFolder(fsys fs.FS, dir string, animate bool) {
	mode := v.currentImageSortMode(dir)
	// Date sorts read file metadata, and capture-date sorting opens every
	// file. List by name first so the first image appears quickly; the
	// configured order is applied by a second scan.
	initialMode := mode
	if mode != imageSortByNameAscending && mode != imageSortByNameDescending {
		initialMode = imageSortByNameAscending
	}
	v.navigationDirectory = dir
	v.navigationImages = nil
	v.navigationFS = fsys
	v.startNavigationScan(fsys, dir, initialMode)
	v.droppedFolderOpen = &droppedFolderOpenRequest{
		results: v.navigationScanResults, fsys: fsys, dir: dir, mode: mode, initialMode: initialMode, animate: animate,
	}
}

// droppedFolderOpenRequest remembers which scan must open the first image of
// a dropped folder. Any newer scan (another drop or another folder) replaces
// the scan channel, and the request is then ignored.
type droppedFolderOpenRequest struct {
	results     chan navigationScanResult
	fsys        fs.FS
	dir         string
	mode        imageSortMode
	initialMode imageSortMode
	animate     bool
}

func (v *Viewer) clearDroppedFolderNavigation() {
	v.cancelNavigationScan()
	v.droppedFolderOpen = nil
	v.navigationFS = nil
	v.navigationDirectory = ""
	v.navigationImages = nil
}

func (v *Viewer) isDroppedFolderPath(path string) bool {
	if v.navigationFS == nil {
		return false
	}
	for _, candidate := range v.navigationImages {
		if candidate == path {
			return true
		}
	}
	return false
}

func (v *Viewer) droppedFolderFSForPath(path string) fs.FS {
	if v.isDroppedFolderPath(path) {
		return v.navigationFS
	}
	return nil
}

func (v *Viewer) navigationImagePaths(filePath string) ([]string, int, error) {
	if v.isDroppedFolderPath(filePath) {
		for index, path := range v.navigationImages {
			if path == filePath {
				return v.navigationImages, index, nil
			}
		}
	}
	dir := filepath.Dir(filePath)
	currentName := filepath.Base(filePath)

	if v.navigationDirectory == "" || v.navigationDirectory != dir {
		v.navigationFS = nil
		v.navigationDirectory = dir
		v.navigationImages = []string{filePath}
		v.startNavigationScan(nil, dir, v.currentImageSortMode(dir))
	}

	currentIndex := -1
	for index, path := range v.navigationImages {
		if filepath.Base(path) == currentName {
			currentIndex = index
		}
	}
	return v.navigationImages, currentIndex, nil
}

func (v *Viewer) prefetchAdjacentImages() {
	if v.imageA == nil || v.imageA.FilePath == "" {
		return
	}

	images, currentIndex, err := v.navigationImagePaths(v.imageA.FilePath)
	if err != nil || currentIndex < 0 {
		return
	}

	wanted := make(map[string]bool, prefetchedImageCacheLimit)
	paths := make([]string, 0, prefetchedImageCacheLimit)
	for _, offset := range []int{1, -1, 2, -2} {
		index := currentIndex + offset
		if index >= 0 && index < len(images) {
			wanted[images[index]] = true
			paths = append(paths, images[index])
		}
	}

	// Drop entries that belonged to the previous position before inserting
	// new ones. This prevents FIFO eviction from removing the new previous or
	// next image while stale entries are still in the cache.
	for _, path := range append([]string(nil), v.prefetchOrder...) {
		if !wanted[path] {
			v.removePrefetchedImage(path)
		}
	}

	for path := range v.prefetchFailed {
		if !wanted[path] {
			delete(v.prefetchFailed, path)
		}
	}
	for _, path := range paths {
		v.startPrefetch(path)
	}
}

func (v *Viewer) startPrefetch(path string) {
	if _, ok := v.prefetchedImages[path]; ok || v.prefetchInFlight[path] || v.prefetchFailed[path] {
		return
	}
	// A neighbour preview costs a few hundred milliseconds; a thumbnail a few
	// milliseconds. While visible thumbnails are missing, prefetching keeps to
	// one decoder so the strip fills without waiting for it.
	if len(v.prefetchInFlight) >= 1 && v.visibleThumbnailsMissing() {
		return
	}
	if !v.tryBackgroundDecode() {
		return
	}
	v.prefetchInFlight[path] = true
	maxDimension := v.previewDimension()
	droppedFS := v.droppedFolderFSForPath(path)
	go func() {
		var decoded *imagedata.DecodedImage
		var err error
		if droppedFS != nil {
			decoded, err = imagedata.DecodeFSForPrefetch(droppedFS, path, maxDimension)
		} else {
			decoded, err = imagedata.DecodeFileForPrefetch(path, maxDimension)
		}
		v.releaseBackgroundDecode()
		v.prefetchResults <- prefetchedImageResult{path: path, decoded: decoded, err: err}
		ebiten.ScheduleFrame()
	}()
}

func (v *Viewer) cachePrefetchedImage(path string, loaded *imagedata.LoadedImage) {
	if loaded == nil {
		return
	}
	if !v.isWantedPrefetchPath(path) {
		loaded.Release()
		return
	}
	if _, exists := v.prefetchedImages[path]; exists {
		loaded.Release()
		return
	}
	if len(v.prefetchOrder) >= prefetchedImageCacheLimit {
		oldest := v.prefetchOrder[0]
		v.prefetchOrder = v.prefetchOrder[1:]
		v.prefetchedImages[oldest].Release()
		delete(v.prefetchedImages, oldest)
	}
	v.prefetchedImages[path] = loaded
	v.prefetchOrder = append(v.prefetchOrder, path)
}

func (v *Viewer) isWantedPrefetchPath(path string) bool {
	if v.imageA == nil || v.imageA.FilePath == "" {
		return false
	}
	images, currentIndex, err := v.navigationImagePaths(v.imageA.FilePath)
	if err != nil || currentIndex < 0 {
		return false
	}
	for _, offset := range []int{-2, -1, 1, 2} {
		index := currentIndex + offset
		if index >= 0 && index < len(images) && images[index] == path {
			return true
		}
	}
	return false
}

func (v *Viewer) removePrefetchedImage(path string) {
	loaded := v.prefetchedImages[path]
	if loaded != nil {
		loaded.Release()
		delete(v.prefetchedImages, path)
	}
	for i, cachedPath := range v.prefetchOrder {
		if cachedPath == path {
			v.prefetchOrder = append(v.prefetchOrder[:i], v.prefetchOrder[i+1:]...)
			break
		}
	}
}

func (v *Viewer) takePrefetchedImage(path string) *imagedata.LoadedImage {
	loaded := v.prefetchedImages[path]
	if loaded == nil {
		return nil
	}
	delete(v.prefetchedImages, path)
	for i, cachedPath := range v.prefetchOrder {
		if cachedPath == path {
			v.prefetchOrder = append(v.prefetchOrder[:i], v.prefetchOrder[i+1:]...)
			break
		}
	}
	return loaded
}

// Each request has its own buffered result channel. Replaced requests cannot
// publish into the current request, even if an OS read finishes after cancellation.
type navigationScanResult struct {
	images []string
	err    error
}

func (v *Viewer) cancelNavigationScan() {
	v.pendingNavigationStep = 0
	if v.navigationScanCancel != nil {
		v.navigationScanCancel()
	}
	v.navigationScanCancel = nil
	v.navigationScanResults = nil
}

func (v *Viewer) startNavigationScan(fsys fs.FS, dir string, mode imageSortMode) {
	v.cancelNavigationScan()
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan navigationScanResult, 1)
	v.navigationScanCancel = cancel
	v.navigationScanResults = results
	go func() {
		images, err := scanNavigationImages(ctx, fsys, dir, mode)
		if ctx.Err() != nil {
			return
		}
		results <- navigationScanResult{images: images, err: err}
		ebiten.ScheduleFrame()
	}()
}

func (v *Viewer) collectNavigationScan() {
	request := v.droppedFolderOpen
	if request != nil && request.results != v.navigationScanResults {
		// A newer scan superseded the dropped folder before it was listed.
		v.droppedFolderOpen = nil
		request = nil
	}
	select {
	case result := <-v.navigationScanResults:
		refresh := v.folderRefreshResults == v.navigationScanResults
		v.folderRefreshResults = nil
		pendingStep := v.pendingNavigationStep
		v.cancelNavigationScan()
		if request != nil {
			v.droppedFolderOpen = nil
		}
		if result.err != nil {
			if request != nil {
				v.clearDroppedFolderNavigation()
			}
			return
		}
		images := result.images
		if refresh && v.imageA != nil {
			images = keepCurrentImage(v.navigationImages, images, v.imageA.FilePath)
		}
		v.navigationImages = images
		v.stopThumbnailAnimation()
		if request != nil && len(result.images) > 0 {
			if request.fsys == nil {
				v.startAsyncImageFileLoad(result.images[0], asyncImageSlotA, true, request.animate)
			} else {
				v.startAsyncImageFSLoad(request.fsys, result.images[0], asyncImageSlotA, true, request.animate)
			}
			if request.mode != request.initialMode {
				v.startNavigationScan(request.fsys, request.dir, request.mode)
			}
			return
		}
		if pendingStep != 0 {
			_ = v.loadAdjacentImage(pendingStep)
		}
	default:
	}
}

func scanNavigationImages(ctx context.Context, fsys fs.FS, dir string, mode imageSortMode) ([]string, error) {
	var entries []fs.DirEntry
	var err error
	if fsys == nil {
		entries, err = os.ReadDir(dir)
	} else {
		entries, err = fs.ReadDir(fsys, dir)
	}
	if err != nil {
		return nil, err
	}
	items := make([]navigationImage, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if entry.IsDir() || !imagedata.IsSupportedFile(entry.Name()) {
			continue
		}
		item := navigationImage{name: entry.Name(), path: filepath.Join(dir, entry.Name())}
		if fsys != nil {
			item.path = path.Join(dir, entry.Name())
		}
		switch mode {
		case imageSortByModificationDateAscending, imageSortByModificationDateDescending,
			imageSortByCreationDateAscending, imageSortByCreationDateDescending:
			if info, err := entry.Info(); err == nil {
				item.modifiedTime = info.ModTime()
				if fsys == nil && (mode == imageSortByCreationDateAscending || mode == imageSortByCreationDateDescending) {
					item.createdTime = fileCreationTime(item.path, info)
				}
			}
		case imageSortByCaptureDateAscending, imageSortByCaptureDateDescending:
			var file fs.File
			if fsys == nil {
				file, err = os.Open(item.path)
			} else {
				file, err = fsys.Open(item.path)
			}
			if err == nil {
				item.captureTime = imagedata.ReadCaptureTime(file, item.path)
				_ = file.Close()
			}
		}
		items = append(items, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sortNavigationImages(items, mode)
	images := make([]string, len(items))
	for i, item := range items {
		images[i] = item.path
	}
	return images, nil
}
