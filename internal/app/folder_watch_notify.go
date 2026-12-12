//go:build windows || linux

package app

import "github.com/fsnotify/fsnotify"

// watchFolderEvents relays the system's notifications for dir
// (ReadDirectoryChangesW on Windows, inotify on Linux) until stop is closed.
func watchFolderEvents(dir string, events chan<- string, stop <-chan struct{}) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		debugf("folder watch: %v", err)
		return
	}
	defer watcher.Close()
	if err := watcher.Add(dir); err != nil {
		debugf("folder watch %q: %v", dir, err)
		return
	}
	for {
		select {
		case <-stop:
			return
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			if event.Op == fsnotify.Chmod {
				continue
			}
			sendFolderEvent(events, event.Name, stop)
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			// Notifications were lost (overflow): list the folder again.
			debugf("folder watch %q: %v", dir, err)
			sendFolderEvent(events, "", stop)
		}
	}
}
