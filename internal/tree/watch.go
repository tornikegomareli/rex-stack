package tree

import (
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fsnotify/fsnotify"
)

// changedMsg says that files changed, for example because an agent wrote them.
type changedMsg struct{}

// watcher watches the open folders and the repository's .git folder.
type watcher struct {
	w    *fsnotify.Watcher
	dirs map[string]bool
}

func newWatcher(send func(tea.Msg)) *watcher {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil
	}
	var mu sync.Mutex
	var timer *time.Timer
	go func() {
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if ev.Op == fsnotify.Chmod {
					continue
				}
				// One refresh for a burst of changes.
				mu.Lock()
				if timer == nil {
					timer = time.AfterFunc(200*time.Millisecond, func() {
						mu.Lock()
						timer = nil
						mu.Unlock()
						send(changedMsg{})
					})
				}
				mu.Unlock()
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()
	return &watcher{w: w, dirs: map[string]bool{}}
}

// set watches these folders and stops watching the others.
func (w *watcher) set(dirs []string) {
	if w == nil {
		return
	}
	want := map[string]bool{}
	for _, d := range dirs {
		want[d] = true
		if !w.dirs[d] && w.w.Add(d) == nil {
			w.dirs[d] = true
		}
	}
	for d := range w.dirs {
		if !want[d] {
			w.w.Remove(d)
			delete(w.dirs, d)
		}
	}
}

func (w *watcher) close() {
	if w != nil {
		w.w.Close()
	}
}
