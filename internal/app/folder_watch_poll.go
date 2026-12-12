//go:build !windows && !linux

package app

import (
	"os"
	"time"
)

const folderPollInterval = 2 * time.Second

// watchFolderEvents checks the modification time of dir, which changes when
// a file is added, removed or renamed in it. fsnotify is not used here: on
// macOS (kqueue) it would open every file of the folder.
func watchFolderEvents(dir string, events chan<- string, stop <-chan struct{}) {
	last := folderModTime(dir)
	ticker := time.NewTicker(folderPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if modTime := folderModTime(dir); !modTime.Equal(last) {
				last = modTime
				sendFolderEvent(events, "", stop)
			}
		}
	}
}

func folderModTime(dir string) time.Time {
	info, err := os.Stat(dir)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
