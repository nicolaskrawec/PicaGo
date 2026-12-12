package app

import (
	"path/filepath"
	"slices"
)

// updateFolderWatch keeps a watch on the folder of the displayed photo and
// lists it again when its files change, so photos added, removed or replaced
// while PicaGo is open show up in navigation and in the thumbnail strip.
func (v *Viewer) updateFolderWatch() {
	dir := v.watchedFolder()
	if v.folderWatch != nil && v.folderWatch.dir != dir {
		v.folderWatch.close()
		v.folderWatch = nil
		v.folderRefreshPending = false
	}
	if dir == "" {
		return
	}
	if v.folderWatch == nil {
		v.folderWatch = newFolderWatch(dir)
		return
	}
	if changed, ok := v.folderWatch.take(); ok {
		for _, path := range changed {
			v.forgetCachedImage(path)
		}
		v.folderRefreshPending = true
	}
	// A listing already running (the first one, or a sort change) may have
	// missed the change: list again once it has finished.
	if v.folderRefreshPending && v.navigationScanResults == nil {
		v.folderRefreshPending = false
		v.startNavigationScan(nil, dir, v.currentImageSortMode(dir))
		v.folderRefreshResults = v.navigationScanResults
	}
}

// watchedFolder returns the folder to watch: the one listed for navigation,
// when it is a real folder holding the displayed photo.
func (v *Viewer) watchedFolder() string {
	if v.imageA == nil || v.imageA.FilePath == "" || v.navigationFS != nil || v.navigationDirectory == "" {
		return ""
	}
	if filepath.Dir(v.imageA.FilePath) != v.navigationDirectory {
		return ""
	}
	return v.navigationDirectory
}

// forgetCachedImage drops the thumbnail and the prefetched preview of a file
// that changed on disk, so they are decoded again from the new content.
// Decodes already running for it are discarded when they finish.
func (v *Viewer) forgetCachedImage(path string) {
	if entry := v.thumbnailCache[path]; entry != nil {
		if entry.texture != nil {
			entry.texture.Deallocate()
		}
		delete(v.thumbnailCache, path)
	}
	delete(v.thumbnailFailed, path)
	if v.thumbnailInFlight[path] {
		if v.thumbnailStale == nil {
			v.thumbnailStale = make(map[string]bool)
		}
		v.thumbnailStale[path] = true
	}
	v.removePrefetchedImage(path)
	delete(v.prefetchFailed, path)
	if v.prefetchInFlight[path] {
		if v.prefetchStale == nil {
			v.prefetchStale = make(map[string]bool)
		}
		v.prefetchStale[path] = true
	}
}

// keepCurrentImage keeps the displayed photo in a new listing that no longer
// contains it (it was deleted or renamed), at its previous position, so the
// arrow keys still move to its neighbours.
func keepCurrentImage(previous, images []string, current string) []string {
	if current == "" || slices.Contains(images, current) {
		return images
	}
	index := slices.Index(previous, current)
	if index < 0 {
		return images
	}
	index = min(index, len(images))
	return slices.Insert(slices.Clone(images), index, current)
}
