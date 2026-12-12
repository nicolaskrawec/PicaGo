package app

import (
	"sync"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	imagedata "github.com/nicolaskrawec/PicaGo/internal/image"
)

const (
	// A burst of notifications, such as a copy of many photos, becomes one
	// refresh once the folder has been quiet for folderWatchQuietDelay, or
	// every folderWatchMaxDelay while a long copy goes on.
	folderWatchQuietDelay = 300 * time.Millisecond
	folderWatchMaxDelay   = 2 * time.Second
)

// folderWatch reports changes to the files of one directory. The
// notifications come from watchFolderEvents, which is platform specific.
type folderWatch struct {
	dir      string
	stop     chan struct{}
	stopOnce sync.Once

	mu      sync.Mutex
	changed map[string]struct{}
	pending bool
}

func newFolderWatch(dir string) *folderWatch {
	w := &folderWatch{
		dir:     dir,
		stop:    make(chan struct{}),
		changed: make(map[string]struct{}),
	}
	events := make(chan string, 64)
	go w.batch(events)
	go watchFolderEvents(dir, events, w.stop)
	return w
}

func (w *folderWatch) close() {
	w.stopOnce.Do(func() { close(w.stop) })
}

// take reports whether the folder changed since the last call, with the
// paths known to have changed (created, written, removed or renamed).
func (w *folderWatch) take() ([]string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.pending {
		return nil, false
	}
	w.pending = false
	paths := make([]string, 0, len(w.changed))
	for path := range w.changed {
		paths = append(paths, path)
	}
	clear(w.changed)
	return paths, true
}

// batch receives the raw notifications. An empty path means that something
// changed without knowing what, for example after an overflow.
func (w *folderWatch) batch(events <-chan string) {
	var quiet, deadline *time.Timer
	var quietC, deadlineC <-chan time.Time
	stopTimers := func() {
		if quiet != nil {
			quiet.Stop()
			deadline.Stop()
		}
		quietC, deadlineC = nil, nil
	}
	publish := func() {
		stopTimers()
		w.mu.Lock()
		w.pending = true
		w.mu.Unlock()
		ebiten.ScheduleFrame()
	}
	for {
		select {
		case <-w.stop:
			stopTimers()
			return
		case path := <-events:
			if path != "" && !imagedata.IsSupportedFile(path) {
				continue
			}
			if path != "" {
				w.mu.Lock()
				w.changed[path] = struct{}{}
				w.mu.Unlock()
			}
			if quietC == nil {
				quiet = time.NewTimer(folderWatchQuietDelay)
				deadline = time.NewTimer(folderWatchMaxDelay)
				quietC, deadlineC = quiet.C, deadline.C
			} else {
				quiet.Reset(folderWatchQuietDelay)
			}
		case <-quietC:
			publish()
		case <-deadlineC:
			publish()
		}
	}
}

func sendFolderEvent(events chan<- string, path string, stop <-chan struct{}) {
	select {
	case events <- path:
	case <-stop:
	}
}
