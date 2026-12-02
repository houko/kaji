//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

	mu         sync.Mutex
	watched    map[string]struct{} // abs workspace root -> watched
	timers     map[string]*time.Timer
	inFlight   map[string]bool
	lastStatus map[string]string
	closed     bool
	// onTouch runs after every debounced change of a root, even when its status is unchanged, so live diff subscriptions see edits that keep the same counts.
	onTouch  func(root string)
	stopPoll chan struct{}
}

// prPollInterval is how often checkouts with an open PR are re-read, so a merge on the forge is noticed without local file changes (Paseo keeps forge metadata fresh with a poll for the same reason).
const prPollInterval = time.Minute

// SetOnTouch registers fn to run after every debounced change of a watched root.
func (w *workspaceWatcher) SetOnTouch(fn func(root string)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.onTouch = fn
	w.mu.Unlock()
}

// StartPoll refreshes the roots returned by roots every interval until the watcher closes.
func (w *workspaceWatcher) StartPoll(interval time.Duration, roots func() []string) {
	if w == nil || roots == nil {
		return
	}
	w.mu.Lock()
	if w.closed || w.stopPoll != nil {
		w.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	w.stopPoll = stop
	w.mu.Unlock()
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				for _, root := range roots() {
					w.scheduleRefresh(root)
				}
			}
		}
	}()
}

func newWorkspaceWatcher(gitSvc *git.Service, onChange func(cwd string, status protocol.CheckoutStatus)) (*workspaceWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ww := &workspaceWatcher{
		watcher:    w,
		git:        gitSvc,
		onChange:   onChange,
		watched:    make(map[string]struct{}),
		timers:     make(map[string]*time.Timer),
		inFlight:   make(map[string]bool),
		lastStatus: make(map[string]string),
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
			// Ignore pure chmod events and transient git/editor lock files to avoid self-triggering loops.
			if ev.Op == fsnotify.Chmod || shouldIgnoreWatchPath(ev.Name) {
				continue
			}
			w.scheduleRefresh(ev.Name)
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

func shouldIgnoreWatchPath(path string) bool {
	base := filepath.Base(path)
	if base == "" {
		return true
	}
	if strings.HasSuffix(base, ".lock") || strings.HasSuffix(base, ".tmp") || strings.HasSuffix(base, ".swp") || strings.HasSuffix(base, "~") {
		return true
	}
	return false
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
		t.Reset(350 * time.Millisecond)
		return
	}
	w.timers[root] = time.AfterFunc(350*time.Millisecond, func() {
		w.mu.Lock()
		delete(w.timers, root)
		if w.closed || w.onChange == nil || w.inFlight[root] {
			w.mu.Unlock()
			return
		}
		w.inFlight[root] = true
		onTouch := w.onTouch
		w.mu.Unlock()
		if onTouch != nil {
			go onTouch(root)
		}

		defer func() {
			w.mu.Lock()
			delete(w.inFlight, root)
			w.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st := w.git.Status(ctx, root, "")

		// Deduplicate identical snapshots (ignoring UpdatedAt) so benign FS touches never spam clients.
		norm := st
		norm.UpdatedAt = time.Time{}
		if norm.PullRequest != nil {
			pr := *norm.PullRequest
			pr.UpdatedAt = time.Time{}
			norm.PullRequest = &pr
		}
		sigBytes, _ := json.Marshal(norm)
		sig := string(sigBytes)

		w.mu.Lock()
		closed := w.closed
		prev := w.lastStatus[root]
		if !closed && prev != sig {
			w.lastStatus[root] = sig
		}
		w.mu.Unlock()

		if closed || prev == sig {
			return
		}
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
	if w.stopPoll != nil {
		close(w.stopPoll)
	}
	w.mu.Unlock()
	_ = w.watcher.Close()
}
