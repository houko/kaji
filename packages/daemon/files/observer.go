//go:build !js

package files

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	observerDebounce     = 60 * time.Millisecond
	observerPollInterval = 5 * time.Second
)

// Observer watches individual workspace files (Paseo FileObserver): it watches each observed file's parent directory, re-stats the file after a short debounce when an event names it, and notifies listeners only when the file's version fingerprint changes. Files whose directory cannot be watched fall back to polling.
type Observer struct {
	svc          *Service
	debounce     time.Duration
	pollInterval time.Duration

	mu       sync.Mutex
	watcher  *fsnotify.Watcher
	dirs     map[string]int // watched directory -> observed files inside it
	observed map[string]*observedFile
	nextID   uint64
	closed   bool
}

type observedFile struct {
	target      string
	root        string
	rel         string
	listeners   map[uint64]func(protocol.FileVersion)
	fingerprint string
	watchedDir  string
	timer       *time.Timer
	pollStop    chan struct{}
}

// WatchOpensDatabase reports whether a watch on dir would open Kaji's own database (see store.OwnFile): kqueue, which fsnotify uses on macOS and the BSDs, opens every file of a watched folder, and closes them with the watch.
func WatchOpensDatabase(dir string) bool {
	return runtime.GOOS != "linux" && runtime.GOOS != "windows" && store.OwnFile(filepath.Join(dir, "kaji.db"))
}

// NewObserver creates a file observer; Close releases its watcher and timers.
func NewObserver(svc *Service) *Observer {
	o := &Observer{
		svc:          svc,
		debounce:     observerDebounce,
		pollInterval: observerPollInterval,
		dirs:         make(map[string]int),
		observed:     make(map[string]*observedFile),
	}
	if w, err := fsnotify.NewWatcher(); err == nil {
		o.watcher = w
		go o.loop(w)
	}
	return o
}

func versionFingerprint(v protocol.FileVersion) string {
	if v.Status != protocol.FileVersionReady {
		return v.Status
	}
	return v.Status + ":" + v.Revision
}

// Subscribe observes root/rel and calls listener with each new version until the returned unsubscribe runs. The initial version is returned rather than delivered. Listeners run on observer goroutines and must not block.
func (o *Observer) Subscribe(root, rel string, listener func(protocol.FileVersion)) (protocol.FileVersion, func(), error) {
	_, target, err := o.svc.resolve(root, rel)
	if err != nil {
		return protocol.FileVersion{}, nil, err
	}
	initial := o.svc.Version(root, rel)

	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return protocol.FileVersion{}, nil, errors.New("file observer closed")
	}
	obs := o.observed[target]
	stale := false
	if obs == nil {
		obs = &observedFile{
			target:      target,
			root:        root,
			rel:         rel,
			listeners:   make(map[uint64]func(protocol.FileVersion)),
			fingerprint: versionFingerprint(initial),
		}
		o.observed[target] = obs
		o.startWatchingLocked(obs)
	} else {
		// Existing listeners are tracked by obs.fingerprint; overwriting it with this newer read would swallow a change they have not been told about yet, so let a restat deliver it to everyone instead.
		stale = versionFingerprint(initial) != obs.fingerprint
	}
	o.nextID++
	id := o.nextID
	obs.listeners[id] = listener
	o.mu.Unlock()
	if stale {
		o.scheduleRestat(obs)
	}

	var once sync.Once
	return initial, func() {
		once.Do(func() {
			o.mu.Lock()
			defer o.mu.Unlock()
			delete(obs.listeners, id)
			if len(obs.listeners) == 0 && o.observed[target] == obs {
				o.stopWatchingLocked(obs)
				delete(o.observed, target)
			}
		})
	}, nil
}

// Count returns how many files are currently observed.
func (o *Observer) Count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.observed)
}

func (o *Observer) startWatchingLocked(obs *observedFile) {
	dir := filepath.Dir(obs.target)
	if o.watcher != nil && !WatchOpensDatabase(dir) {
		if o.dirs[dir] > 0 {
			o.dirs[dir]++
			obs.watchedDir = dir
			return
		}
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			if err := o.watcher.Add(dir); err == nil {
				o.dirs[dir] = 1
				obs.watchedDir = dir
				return
			}
		}
	}
	o.startPollingLocked(obs)
}

func (o *Observer) startPollingLocked(obs *observedFile) {
	if obs.pollStop != nil {
		return
	}
	stop := make(chan struct{})
	obs.pollStop = stop
	interval := o.pollInterval
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				o.restat(obs)
			}
		}
	}()
}

func (o *Observer) stopWatchingLocked(obs *observedFile) {
	if obs.watchedDir != "" {
		o.releaseDirLocked(obs.watchedDir)
		obs.watchedDir = ""
	}
	if obs.timer != nil {
		obs.timer.Stop()
		obs.timer = nil
	}
	if obs.pollStop != nil {
		close(obs.pollStop)
		obs.pollStop = nil
	}
}

func (o *Observer) releaseDirLocked(dir string) {
	o.dirs[dir]--
	if o.dirs[dir] <= 0 {
		delete(o.dirs, dir)
		if o.watcher != nil {
			_ = o.watcher.Remove(dir)
		}
	}
}

func (o *Observer) loop(w *fsnotify.Watcher) {
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			o.handleEvent(ev)
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
			// A watcher error (queue overflow) may have dropped events: re-check every observed file.
			o.mu.Lock()
			all := make([]*observedFile, 0, len(o.observed))
			for _, obs := range o.observed {
				all = append(all, obs)
			}
			o.mu.Unlock()
			for _, obs := range all {
				o.scheduleRestat(obs)
			}
		}
	}
}

func (o *Observer) handleEvent(ev fsnotify.Event) {
	clean := filepath.Clean(ev.Name)
	o.mu.Lock()
	var hits []*observedFile
	if obs := o.observed[clean]; obs != nil {
		hits = append(hits, obs)
	}
	if o.dirs[clean] > 0 && ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		// The watched directory itself was removed or renamed: every file in it may be gone, and the watch is dead, so poll until the files come back.
		for _, obs := range o.observed {
			if obs.watchedDir == clean {
				hits = append(hits, obs)
				o.releaseDirLocked(clean)
				obs.watchedDir = ""
				o.startPollingLocked(obs)
			}
		}
	}
	o.mu.Unlock()
	for _, obs := range hits {
		o.scheduleRestat(obs)
	}
}

func (o *Observer) scheduleRestat(obs *observedFile) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || o.observed[obs.target] != obs {
		return
	}
	if obs.timer != nil {
		obs.timer.Reset(o.debounce)
		return
	}
	obs.timer = time.AfterFunc(o.debounce, func() {
		o.mu.Lock()
		obs.timer = nil
		o.mu.Unlock()
		o.restat(obs)
	})
}

func (o *Observer) restat(obs *observedFile) {
	o.mu.Lock()
	if o.closed || o.observed[obs.target] != obs {
		o.mu.Unlock()
		return
	}
	root, rel := obs.root, obs.rel
	o.mu.Unlock()

	version := o.svc.Version(root, rel)
	fp := versionFingerprint(version)

	o.mu.Lock()
	if o.closed || o.observed[obs.target] != obs {
		o.mu.Unlock()
		return
	}
	// A polled file whose directory exists again goes back to native watching, even when its content came back unchanged (a directory renamed away and back keeps mtimes).
	if obs.pollStop != nil && obs.watchedDir == "" && o.watcher != nil && version.Status == protocol.FileVersionReady {
		close(obs.pollStop)
		obs.pollStop = nil
		o.startWatchingLocked(obs)
	}
	if fp == obs.fingerprint {
		o.mu.Unlock()
		return
	}
	obs.fingerprint = fp
	listeners := make([]func(protocol.FileVersion), 0, len(obs.listeners))
	for _, l := range obs.listeners {
		listeners = append(listeners, l)
	}
	o.mu.Unlock()

	for _, l := range listeners {
		l(version)
	}
}

// Close stops every observation.
func (o *Observer) Close() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	for _, obs := range o.observed {
		o.stopWatchingLocked(obs)
	}
	o.observed = make(map[string]*observedFile)
	w := o.watcher
	o.mu.Unlock()
	if w != nil {
		_ = w.Close()
	}
}
