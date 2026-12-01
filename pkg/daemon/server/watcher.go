//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/yldm/kaji/pkg/daemon/git"
	"github.com/yldm/kaji/pkg/protocol"
)

// workspaceWatcher observes workspace roots and .git metadata via fsnotify and emits
// debounced CheckoutStatus updates whenever files or git refs change on disk.
type workspaceWatcher struct {
	watcher  *fsnotify.Watcher
	git      *git.Service
	onChange func(cwd string, status protocol.CheckoutStatus)

	mu      sync.Mutex
	watched map[string]struct{} // abs workspace root -> watched
	timers  map[string]*time.Timer
	closed  bool
}

func newWorkspaceWatcher(gitSvc *git.Service, onChange func(cwd string, status protocol.CheckoutStatus)) (*workspaceWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ww := &workspaceWatcher{
		watcher:  w,
		git:      gitSvc,
		onChange: onChange,
		watched:  make(map[string]struct{}),
		timers:   make(map[string]*time.Timer),
	}
	go ww.loop()
	return ww, nil
}

func (w *workspaceWatcher) Watch(cwd string) {
	if w == nil || cwd == "" {
		return
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if _, ok := w.watched[abs]; ok {
		w.mu.Unlock()
		return
	}
	w.watched[abs] = struct{}{}
	w.mu.Unlock()

	_ = w.watcher.Add(abs)
	gitDir := filepath.Join(abs, ".git")
	if info, err := os.Stat(gitDir); err == nil && info.IsDir() {
		_ = w.watcher.Add(gitDir)
		_ = w.watcher.Add(filepath.Join(gitDir, "refs", "heads"))
	}
}

func (w *workspaceWatcher) loop() {
	for {
		select {
		case ev, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.scheduleRefresh(ev.Name)
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

func (w *workspaceWatcher) scheduleRefresh(changedPath string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	var root string
	for r := range w.watched {
		if changedPath == r || filepath.Dir(changedPath) == r || hasPathPrefix(changedPath, r) {
			root = r
			break
		}
	}
	if root == "" {
		return
	}
	if t, ok := w.timers[root]; ok {
		t.Reset(300 * time.Millisecond)
		return
	}
	w.timers[root] = time.AfterFunc(300*time.Millisecond, func() {
		w.mu.Lock()
		delete(w.timers, root)
		closed := w.closed
		w.mu.Unlock()
		if closed || w.onChange == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st := w.git.Status(ctx, root, "")
		w.onChange(root, st)
	})
}

func hasPathPrefix(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && len(rel) > 0 && rel[0] != '.' || rel == ".git" || len(rel) > 5 && rel[:5] == ".git"+string(filepath.Separator)
}

func (w *workspaceWatcher) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.timers = nil
	w.mu.Unlock()
	_ = w.watcher.Close()
}
