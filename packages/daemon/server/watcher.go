//go:build !js

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/files"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	watchDebounce = 350 * time.Millisecond
	// watchHealthyRescan is the safety rescan for roots whose watcher is healthy, recovering events the platform coalesced or dropped.
	watchHealthyRescan = 30 * time.Second
	// watchDegradedPoll is the status poll for roots whose watcher failed, was capped, or never delivered its canary.
	watchDegradedPoll  = 5 * time.Second
	watchCanaryTimeout = 3 * time.Second
	watchTick          = time.Second
	// watchReadTimeout bounds one status read. A read cut off by it reports nothing, so a large repository on a busy computer needs enough of it.
	watchReadTimeout  = 20 * time.Second
	watchCanaryPrefix = "kaji-watch-canary-"
)

// workspaceWatcher observes workspace trees and their Git metadata (including the real gitdir and common dir of linked worktrees) via fsnotify and emits debounced CheckoutStatus updates whenever files or refs change on disk. Every root also gets a periodic rescan, and roots whose watcher is unavailable (capped tree, failed watch, or a canary event that never arrived) are polled instead.
type workspaceWatcher struct {
	watcher  *fsnotify.Watcher
	git      *git.Service
	onChange func(cwd string, status protocol.CheckoutStatus)
	baseOf   func(root string) string

	mu          sync.Mutex
	roots       map[string]*watchedRoot        // abs workspace root -> state
	budget      int                            // most entries of all roots together (watchBudget)
	used        int                            // entries of all roots
	dirRoots    map[string]map[string]struct{} // watched dir -> roots it belongs to
	dirChildren map[string]map[string]struct{} // parent dir -> watched child dirs (or ancestors thereof)
	timers      map[string]*time.Timer
	inFlight    map[string]bool
	// missed holds the roots that changed while their status was being read; they are read once more.
	missed map[string]bool
	// entries holds the roots in which something was created, removed or renamed since their last report. Those are reported even when Git's answer is the same, as it is in a folder without a repository, for ignored files, and when a change was undone.
	entries    map[string]bool
	lastStatus map[string]string
	// reads bounds how many roots are read at once: at daemon start every root is due.
	reads       chan struct{}
	readTimeout time.Duration
	closed      bool
	stop        chan struct{}
	// onTouch runs after every debounced change of a root, even when its status is unchanged, so live diff subscriptions see edits that keep the same counts.
	onTouch func(root string)
	// onDirty runs as soon as a root may have changed, ahead of the debounce, and again right before its status is read, so what is cached about the root is dropped before a client hears of the change and asks for it.
	onDirty  func(root string)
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

// SetBaseOf registers fn, which names the base branch a root is compared with, or "" for the default branch of its repository.
func (w *workspaceWatcher) SetBaseOf(fn func(root string) string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.baseOf = fn
}

// SetOnDirty registers fn to run whenever a watched root may have changed. It must not block.
func (w *workspaceWatcher) SetOnDirty(fn func(root string)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.onDirty = fn
	w.mu.Unlock()
}

func (w *workspaceWatcher) dirty(root string) {
	w.mu.Lock()
	fn := w.onDirty
	w.mu.Unlock()
	if fn != nil {
		fn(root)
	}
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
					w.scheduleContaining(root)
				}
			}
		}
	}()
}

// scheduleContaining schedules a refresh of every watched root that contains path.
func (w *workspaceWatcher) scheduleContaining(path string) {
	w.mu.Lock()
	var roots []string
	for r := range w.roots {
		if hasPathPrefix(path, r) {
			roots = append(roots, r)
		}
	}
	w.mu.Unlock()
	for _, r := range roots {
		w.scheduleRoot(r)
	}
}

type watchedRoot struct {
	root        string
	gitDir      string
	commonDir   string
	dirs        map[string]int // watched dir -> entries it uses
	entries     int            // watch budget used: directories, plus files on kqueue platforms (watchMaxEntriesPerRoot)
	ready       bool           // setup finished
	degraded    bool
	unwatched   bool   // gave its watches up for the other roots, for good
	canary      string // canary file name awaiting its event, "" when none is pending
	canaryPath  string
	canaryAt    time.Time
	nextRefresh time.Time
	ignored     map[string]bool
	ignoredAt   time.Time
}

func newWorkspaceWatcher(gitSvc *git.Service, onChange func(cwd string, status protocol.CheckoutStatus)) (*workspaceWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	ww := &workspaceWatcher{
		watcher:     w,
		git:         gitSvc,
		onChange:    onChange,
		roots:       make(map[string]*watchedRoot),
		budget:      watchBudget(),
		dirRoots:    make(map[string]map[string]struct{}),
		dirChildren: make(map[string]map[string]struct{}),
		timers:      make(map[string]*time.Timer),
		inFlight:    make(map[string]bool),
		missed:      make(map[string]bool),
		entries:     make(map[string]bool),
		lastStatus:  make(map[string]string),
		reads:       make(chan struct{}, checkoutReads),
		readTimeout: watchReadTimeout,
		stop:        make(chan struct{}),
	}
	go ww.loop()
	go ww.tickLoop()
	return ww, nil
}

// Watch starts observing cwd's tree and Git metadata. Repeated calls for the same root are no-ops.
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
	if _, ok := w.roots[abs]; ok {
		w.mu.Unlock()
		return
	}
	wr := &watchedRoot{root: abs, dirs: make(map[string]int), nextRefresh: time.Now().Add(watchHealthyRescan)}
	w.roots[abs] = wr
	w.mu.Unlock()
	// Walking a large tree and asking Git for its directories takes a while; daemon start and checkout status requests must not wait for it.
	go w.setup(wr)
}

// setup resolves the Git directories, installs the recursive watches, and starts the delivery canary.
func (w *workspaceWatcher) setup(wr *watchedRoot) {
	abs := wr.root
	gitDir, commonDir := resolveGitDirs(abs)
	w.mu.Lock()
	wr.gitDir, wr.commonDir = gitDir, commonDir
	w.mu.Unlock()
	ignored := files.GitIgnoredPaths(abs)
	w.mu.Lock()
	wr.ignored, wr.ignoredAt = ignored, time.Now()
	w.mu.Unlock()

	ok := w.addTree(wr, abs, ignored)
	if wr.gitDir != "" {
		ok = w.addDir(wr, wr.gitDir) && ok
		if wr.commonDir != "" && wr.commonDir != wr.gitDir {
			ok = w.addDir(wr, wr.commonDir) && ok
		}
		refsRoot := filepath.Join(wr.commonDir, "refs", "heads")
		if wr.commonDir == "" {
			refsRoot = filepath.Join(wr.gitDir, "refs", "heads")
		}
		ok = w.addTree(wr, refsRoot, nil) && ok
	}

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	wr.ready = true
	if !ok {
		w.markDegradedLocked(wr)
	}
	canaryDir := wr.gitDir
	if canaryDir == "" {
		canaryDir = abs
	}
	if !wr.degraded {
		wr.canary = watchCanaryPrefix + uuid.NewString()[:8]
		wr.canaryPath = filepath.Join(canaryDir, wr.canary)
		wr.canaryAt = time.Now()
	}
	canaryPath := wr.canaryPath
	w.mu.Unlock()

	// What changed while the watches were being installed gave no event.
	w.scheduleRoot(abs)

	// Verify the watch round-trips: an event for a throwaway file inside the watched Git directory (or root) must arrive, otherwise the platform watcher is not delivering and the root is polled. The file stays until its event arrives or the deadline passes, because kqueue reports a directory entry only if it still exists when the directory is rescanned.
	if canaryPath != "" {
		if err := os.WriteFile(canaryPath, nil, 0o600); err != nil {
			w.mu.Lock()
			wr.canary, wr.canaryPath = "", ""
			w.markDegradedLocked(wr)
			w.mu.Unlock()
			return
		}
		// Close may have swept canaries before this one reached the disk.
		w.mu.Lock()
		closed := w.closed
		w.mu.Unlock()
		if closed {
			_ = os.Remove(canaryPath)
		}
	}
}

// addTree watches dir and every descendant directory that is neither a skipped dependency/build directory nor Git-ignored. It returns false when a watch failed or the budget of the root or of all roots ran out, in which case the root is polled instead; a larger tree would otherwise exhaust file descriptors or inotify watches.
func (w *workspaceWatcher) addTree(wr *watchedRoot, dir string, ignored map[string]bool) bool {
	ok := true
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != dir {
			if files.IsSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			if ignored != nil {
				if rel, rerr := filepath.Rel(wr.root, path); rerr == nil && ignored[filepath.ToSlash(rel)] {
					return filepath.SkipDir
				}
			}
		}
		if !w.addDir(wr, path) {
			ok = false
			return filepath.SkipAll
		}
		return nil
	})
	return ok
}

func (w *workspaceWatcher) addDir(wr *watchedRoot, dir string) bool {
	w.mu.Lock()
	_, watched := wr.dirs[dir]
	stopped := w.closed || wr.unwatched
	w.mu.Unlock()
	if stopped || watched {
		return !stopped
	}
	if files.WatchOpensDatabase(dir) {
		// The rest of the tree is still watched. A workspace in Kaji's home itself is polled.
		return dir != wr.root
	}
	cost := watchCost(dir)
	w.mu.Lock()
	if _, ok := wr.dirs[dir]; ok {
		w.mu.Unlock()
		return true
	}
	if wr.entries+cost > watchMaxEntriesPerRoot {
		w.mu.Unlock()
		return false
	}
	if w.used+cost > w.budget {
		w.unwatchLocked(wr)
		w.mu.Unlock()
		return false
	}
	// Other roots are set up and give up their watches at the same time, so this one is entered before it opens anything.
	wr.dirs[dir] = cost
	wr.entries += cost
	w.used += cost
	set := w.dirRoots[dir]
	if set == nil {
		set = make(map[string]struct{})
		w.dirRoots[dir] = set
	}
	set[wr.root] = struct{}{}
	w.mu.Unlock()
	err := w.watcher.Add(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case wr.unwatched:
		if len(w.dirRoots[dir]) == 0 {
			_ = w.watcher.Remove(dir)
		}
		return false
	case errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE):
		w.unwatchLocked(wr)
		return false
	case err != nil:
		w.releaseLocked(wr, dir)
		return false
	}
	w.indexDirLocked(wr, dir)
	return true
}

// releaseLocked ends wr's watch on dir. It is needed after a failed Add too: kqueue keeps the files it opened before it failed.
func (w *workspaceWatcher) releaseLocked(wr *watchedRoot, dir string) {
	wr.entries -= wr.dirs[dir]
	w.used -= wr.dirs[dir]
	delete(wr.dirs, dir)
	delete(w.dirRoots[dir], wr.root)
	if len(w.dirRoots[dir]) == 0 {
		delete(w.dirRoots, dir)
		_ = w.watcher.Remove(dir)
	}
}

// unwatchLocked gives up every watch of wr, which is polled from then on. A root that does not fit makes room for the others this way: with a part of every tree watched, all of them would need the poll.
func (w *workspaceWatcher) unwatchLocked(wr *watchedRoot) {
	wr.unwatched = true
	for dir := range wr.dirs {
		w.releaseLocked(wr, dir)
	}
}

func (w *workspaceWatcher) indexDirLocked(wr *watchedRoot, dir string) {
	if w.dirChildren == nil {
		w.dirChildren = make(map[string]map[string]struct{})
	}
	cur := dir
	for {
		if cur == wr.root || (wr.gitDir != "" && cur == wr.gitDir) || (wr.commonDir != "" && cur == wr.commonDir) {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		children := w.dirChildren[parent]
		if children == nil {
			children = make(map[string]struct{})
			w.dirChildren[parent] = children
		}
		_, already := children[cur]
		children[cur] = struct{}{}
		if already {
			break
		}
		cur = parent
	}
}

func (w *workspaceWatcher) markDegradedLocked(wr *watchedRoot) {
	if wr.degraded {
		return
	}
	wr.degraded = true
	wr.nextRefresh = time.Now().Add(watchDegradedPoll)
}

// resolveGitDirs returns the absolute gitdir and common dir for cwd. For a linked worktree, .git is a file pointing at <common>/worktrees/<name>, which holds HEAD and index while refs live in the common dir.
func resolveGitDirs(cwd string) (gitDir, commonDir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	cmd.Dir = cwd
	if out, err := cmd.Output(); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) == 2 {
			return filepath.Clean(lines[0]), filepath.Clean(lines[1])
		}
	}
	// Older Git without --path-format, or git missing: read the .git entry directly.
	dotGit := filepath.Join(cwd, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return "", ""
	}
	if info.IsDir() {
		return dotGit, dotGit
	}
	f, err := os.Open(dotGit)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return "", ""
	}
	line := strings.TrimSpace(sc.Text())
	if !strings.HasPrefix(line, "gitdir:") {
		return "", ""
	}
	gitDir = strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(cwd, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	commonDir = gitDir
	if b, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		c := strings.TrimSpace(string(b))
		if !filepath.IsAbs(c) {
			c = filepath.Join(gitDir, c)
		}
		commonDir = filepath.Clean(c)
	}
	return gitDir, commonDir
}

func (w *workspaceWatcher) loop() {
	for {
		select {
		case ev, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(ev)
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			// Queue overflow or a broken watch: events may be lost, so refresh every root now.
			w.mu.Lock()
			roots := make([]string, 0, len(w.roots))
			for r := range w.roots {
				roots = append(roots, r)
			}
			w.mu.Unlock()
			for _, r := range roots {
				w.scheduleRoot(r)
			}
		}
	}
}

func (w *workspaceWatcher) handleEvent(ev fsnotify.Event) {
	base := filepath.Base(ev.Name)
	if strings.HasPrefix(base, watchCanaryPrefix) {
		var done string
		w.mu.Lock()
		for _, wr := range w.roots {
			if wr.canary == base {
				done = wr.canaryPath
				wr.canary, wr.canaryPath = "", ""
			}
		}
		w.mu.Unlock()
		if done != "" {
			_ = os.Remove(done)
		}
		return
	}
	// Ignore pure chmod events and transient git/editor lock files to avoid self-triggering loops.
	if ev.Op == fsnotify.Chmod || shouldIgnoreWatchPath(ev.Name) {
		return
	}
	roots := w.rootsFor(ev.Name)
	if len(roots) == 0 {
		return
	}
	// Invalidate cached gitignore paths when .gitignore changes.
	if base == ".gitignore" {
		w.mu.Lock()
		for _, r := range roots {
			if wr := w.roots[r]; wr != nil {
				wr.ignoredAt = time.Time{}
			}
		}
		w.mu.Unlock()
	}
	// A directory created inside a workspace tree gets watched too, so edits in new folders refresh status.
	if ev.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() && !files.IsSkippedDir(base) {
			for _, r := range roots {
				w.mu.Lock()
				wr := w.roots[r]
				var ignored map[string]bool
				needIgnored := false
				if wr != nil && hasPathPrefix(ev.Name, wr.root) {
					if time.Since(wr.ignoredAt) > 5*time.Second {
						needIgnored = true
					} else {
						ignored = wr.ignored
					}
				}
				w.mu.Unlock()
				if wr != nil && hasPathPrefix(ev.Name, wr.root) {
					if needIgnored {
						ignored = files.GitIgnoredPaths(wr.root)
						w.mu.Lock()
						wr.ignored, wr.ignoredAt = ignored, time.Now()
						w.mu.Unlock()
					}
					if !w.addTree(wr, ev.Name, ignored) {
						w.mu.Lock()
						w.markDegradedLocked(wr)
						w.mu.Unlock()
					}
				}
			}
		}
	}
	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		w.forgetDir(ev.Name)
	}
	if ev.Op&(fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
		w.mu.Lock()
		for _, r := range roots {
			if wr := w.roots[r]; wr != nil && hasPathPrefix(ev.Name, r) && !wr.gitPath(ev.Name) {
				w.entries[r] = true
			}
		}
		w.mu.Unlock()
	}
	for _, r := range roots {
		w.scheduleRoot(r)
	}
}

// gitPath reports whether path is the root's .git or in its Git directories, whose files come and go with every Git command.
func (wr *watchedRoot) gitPath(path string) bool {
	return hasPathPrefix(path, filepath.Join(wr.root, ".git")) || wr.gitDir != "" && hasPathPrefix(path, wr.gitDir) || wr.commonDir != "" && hasPathPrefix(path, wr.commonDir)
}

func (w *workspaceWatcher) rootsFor(path string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s1 := w.dirRoots[path]
	s2 := w.dirRoots[filepath.Dir(path)]
	if len(s1) == 0 && len(s2) == 0 {
		return nil
	}
	if len(s1) == 0 {
		out := make([]string, 0, len(s2))
		for r := range s2 {
			out = append(out, r)
		}
		return out
	}
	if len(s2) == 0 {
		out := make([]string, 0, len(s1))
		for r := range s1 {
			out = append(out, r)
		}
		return out
	}
	out := make([]string, 0, len(s1)+len(s2))
	for r := range s1 {
		out = append(out, r)
	}
	for r := range s2 {
		if _, dup := s1[r]; !dup {
			out = append(out, r)
		}
	}
	return out
}

// forgetDir drops bookkeeping for a removed or renamed watched directory and everything below it; the kernel watch is already gone.
func (w *workspaceWatcher) forgetDir(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, isWatched := w.dirRoots[path]
	_, hasChildren := w.dirChildren[path]
	if !isWatched && !hasChildren {
		return
	}
	parent := filepath.Dir(path)
	if parent != path {
		if siblings := w.dirChildren[parent]; siblings != nil {
			delete(siblings, path)
			if len(siblings) == 0 {
				delete(w.dirChildren, parent)
			}
		}
	}
	stack := []string{path}
	for len(stack) > 0 {
		n := len(stack) - 1
		dir := stack[n]
		stack = stack[:n]
		if children := w.dirChildren[dir]; children != nil {
			for child := range children {
				stack = append(stack, child)
			}
			delete(w.dirChildren, dir)
		}
		if set, ok := w.dirRoots[dir]; ok {
			for r := range set {
				if wr := w.roots[r]; wr != nil {
					wr.entries -= wr.dirs[dir]
					w.used -= wr.dirs[dir]
					delete(wr.dirs, dir)
				}
			}
			delete(w.dirRoots, dir)
			_ = w.watcher.Remove(dir)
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

// tickLoop runs safety rescans, degraded polling, and canary deadlines.
func (w *workspaceWatcher) tickLoop() {
	t := time.NewTicker(watchTick)
	defer t.Stop()
	for {
		select {
		case <-w.stop:
			return
		case now := <-t.C:
			var due, expired []string
			w.mu.Lock()
			for r, wr := range w.roots {
				if wr.canary != "" && now.Sub(wr.canaryAt) > watchCanaryTimeout {
					expired = append(expired, wr.canaryPath)
					wr.canary, wr.canaryPath = "", ""
					w.markDegradedLocked(wr)
				}
				if now.After(wr.nextRefresh) {
					interval := watchHealthyRescan
					if wr.degraded {
						interval = watchDegradedPoll
					}
					wr.nextRefresh = now.Add(interval)
					due = append(due, r)
				}
			}
			w.mu.Unlock()
			for _, p := range expired {
				_ = os.Remove(p)
			}
			for _, r := range due {
				w.scheduleRoot(r)
			}
		}
	}
}

func (w *workspaceWatcher) scheduleRoot(root string) {
	w.dirty(root)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if t, ok := w.timers[root]; ok {
		t.Reset(watchDebounce)
		return
	}
	w.timers[root] = time.AfterFunc(watchDebounce, func() { w.refresh(root) })
}

func (w *workspaceWatcher) refresh(root string) {
	w.mu.Lock()
	delete(w.timers, root)
	if w.closed || w.onChange == nil {
		w.mu.Unlock()
		return
	}
	if w.inFlight[root] {
		w.missed[root] = true
		w.mu.Unlock()
		return
	}
	w.inFlight[root] = true
	moved := w.entries[root]
	delete(w.entries, root)
	onTouch := w.onTouch
	w.mu.Unlock()
	if onTouch != nil {
		go onTouch(root)
	}

	defer func() {
		w.mu.Lock()
		delete(w.inFlight, root)
		again := w.missed[root]
		delete(w.missed, root)
		w.mu.Unlock()
		if again {
			w.scheduleRoot(root)
		}
	}()

	st, err := w.read(root)
	if err != nil {
		// Nothing is known of what changed: the last report stands until the next rescan.
		if moved {
			w.mu.Lock()
			w.entries[root] = true
			w.mu.Unlock()
		}
		return
	}

	// Deduplicate identical snapshots (ignoring UpdatedAt) so benign FS touches and safety rescans never spam clients.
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

	if closed || prev == sig && !moved {
		return
	}
	w.onChange(root, st)
}

func (w *workspaceWatcher) read(root string) (protocol.CheckoutStatus, error) {
	select {
	case w.reads <- struct{}{}:
	case <-w.stop:
		return protocol.CheckoutStatus{}, context.Canceled
	}
	defer func() { <-w.reads }()
	ctx, cancel := context.WithTimeout(context.Background(), w.readTimeout)
	defer cancel()
	w.dirty(root)
	w.mu.Lock()
	baseOf := w.baseOf
	w.mu.Unlock()
	base := ""
	if baseOf != nil {
		base = baseOf(root)
	}
	return w.git.ReadStatus(ctx, root, base)
}

// hasPathPrefix reports whether path is root or inside it.
func hasPathPrefix(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isDegraded reports whether root is being polled instead of watched.
func (w *workspaceWatcher) isDegraded(root string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	wr := w.roots[root]
	return wr != nil && wr.degraded
}

func (w *workspaceWatcher) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.timers = nil
	close(w.stop)
	if w.stopPoll != nil {
		close(w.stopPoll)
	}
	var canaries []string
	for _, wr := range w.roots {
		if wr.canaryPath != "" {
			canaries = append(canaries, wr.canaryPath)
		}
	}
	w.mu.Unlock()
	_ = w.watcher.Close()
	for _, p := range canaries {
		_ = os.Remove(p)
	}
}
