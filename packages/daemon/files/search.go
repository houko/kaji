//go:build !js

package files

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	searchDefaultLimit = 50
	searchMaxLimit     = 200
	// searchMaxVisited bounds one walk so a huge repository answers quickly instead of scanning every file.
	searchMaxVisited = 60000
)

// searchSkippedDirs are build output and dependency trees that workspace search never descends into (Paseo IGNORED_DIRECTORY_NAMES).
var searchSkippedDirs = map[string]bool{
	".git": true, "node_modules": true, ".nsgo": true, "venv": true, "env": true, "virtualenv": true,
	"dist": true, "build": true, "target": true, "out": true, "coverage": true, "vendor": true, "__pycache__": true,
}

type rankedEntry struct {
	name         string
	rel          string
	absPath      string
	isDir        bool
	tier         int
	segmentIndex int
	offset       int
	fuzzy        int
	depth        int
}

type walkedEntry struct {
	rel       string
	absPath   string
	name      string
	isDir     bool
	isRegular bool
}

type cachedWalkEntry struct {
	rel       string
	absPath   string
	lowerRel  string
	name      string
	baseStart int
	depth     int
	baseMask  uint64
	isDir     bool
	isRegular bool
}

var searchCharMaskBit = func() [256]uint64 {
	var t [256]uint64
	for i := range 256 {
		switch {
		case i >= 'a' && i <= 'z':
			t[i] = uint64(1) << uint(i-'a')
		case i >= '0' && i <= '9':
			t[i] = uint64(1) << uint(26+i-'0')
		case i == '_':
			t[i] = uint64(1) << 36
		case i == '-':
			t[i] = uint64(1) << 37
		case i == '.':
			t[i] = uint64(1) << 38
		default:
			t[i] = uint64(1) << uint(39+(i%25))
		}
	}
	return t
}()

func stringCharMask(s string) uint64 {
	var m uint64
	for i := 0; i < len(s); i++ {
		m |= searchCharMaskBit[s[i]]
	}
	return m
}

type cachedRegularFile struct {
	rel     string
	absPath string
}

type walkDirStamp struct {
	path    string
	modNano int64
	size    int64
}

type walkFileStamp struct {
	path    string
	exists  bool
	modNano int64
	size    int64
}

type cachedWorkspaceWalk struct {
	entries      []cachedWalkEntry
	regularFiles []cachedRegularFile
	capped       bool
	dirStamps    []walkDirStamp
	fileStamps   []walkFileStamp
	gitEnvKey    string
}

const maxCachedWorkspaces = 16

type workspaceWalkCache struct {
	mu      sync.RWMutex
	entries map[string]*cachedWorkspaceWalk
}

func currentGitEnvKey() string {
	g1 := os.Getenv("GIT_DIR")
	g2 := os.Getenv("GIT_WORK_TREE")
	g3 := os.Getenv("GIT_CEILING_DIRECTORIES")
	if g1 == "" && g2 == "" && g3 == "" {
		return "\x00\x00"
	}
	return g1 + "\x00" + g2 + "\x00" + g3
}

func validateStampsRange(c *cachedWorkspaceWalk, invalid *atomic.Bool, from, to int) {
	nFiles := len(c.fileStamps)
	for idx := from; idx < to; idx++ {
		if invalid.Load() {
			return
		}
		if idx < nFiles {
			fs := &c.fileStamps[idx]
			meta := fastStat(fs.path)
			if meta.exists != fs.exists || (fs.exists && (meta.modNano != fs.modNano || meta.size != fs.size)) {
				invalid.Store(true)
				return
			}
		} else {
			ds := &c.dirStamps[idx-nFiles]
			meta := fastStat(ds.path)
			if !meta.exists || !meta.isDir || meta.modNano != ds.modNano || meta.size != ds.size {
				invalid.Store(true)
				return
			}
		}
	}
}

func validateStampsWorker(wg *sync.WaitGroup, c *cachedWorkspaceWalk, invalid *atomic.Bool, from, to int) {
	defer wg.Done()
	validateStampsRange(c, invalid, from, to)
}

func (c *cachedWorkspaceWalk) valid(gitEnvKey string) bool {
	if c.gitEnvKey != gitEnvKey {
		return false
	}
	total := len(c.fileStamps) + len(c.dirStamps)
	if total >= 32 && runtime.GOMAXPROCS(0) > 1 {
		workers := 4
		if total >= 64 {
			workers = min(max(runtime.GOMAXPROCS(0), 2), 8)
		}
		var invalid atomic.Bool
		var wg sync.WaitGroup
		chunk := (total + workers - 1) / workers
		for w := 1; w < workers; w++ {
			start := w * chunk
			if start >= total {
				break
			}
			end := min(start+chunk, total)
			wg.Add(1)
			go validateStampsWorker(&wg, c, &invalid, start, end)
		}
		validateStampsRange(c, &invalid, 0, min(chunk, total))
		wg.Wait()
		return !invalid.Load()
	}
	for i := range c.fileStamps {
		fs := &c.fileStamps[i]
		meta := fastStat(fs.path)
		if meta.exists != fs.exists {
			return false
		}
		if fs.exists && (meta.modNano != fs.modNano || meta.size != fs.size) {
			return false
		}
	}
	for i := range c.dirStamps {
		ds := &c.dirStamps[i]
		meta := fastStat(ds.path)
		if !meta.exists || !meta.isDir || meta.modNano != ds.modNano || meta.size != ds.size {
			return false
		}
	}
	return true
}

func (w *workspaceWalkCache) get(absRoot string) (*cachedWorkspaceWalk, bool) {
	w.mu.RLock()
	entry := w.entries[absRoot]
	w.mu.RUnlock()
	if entry == nil {
		return nil, false
	}
	if !entry.valid(currentGitEnvKey()) {
		w.mu.Lock()
		if w.entries[absRoot] == entry {
			delete(w.entries, absRoot)
		}
		w.mu.Unlock()
		return nil, false
	}
	return entry, true
}

func (w *workspaceWalkCache) set(absRoot string, entry *cachedWorkspaceWalk) {
	w.mu.Lock()
	if w.entries == nil {
		w.entries = make(map[string]*cachedWorkspaceWalk)
	} else if len(w.entries) >= maxCachedWorkspaces {
		clear(w.entries)
	}
	w.entries[absRoot] = entry
	w.mu.Unlock()
}

func (w *workspaceWalkCache) invalidate(absDir string) {
	w.mu.Lock()
	for root := range w.entries {
		if within(root, absDir) || within(absDir, root) {
			delete(w.entries, root)
		}
	}
	w.mu.Unlock()
}

func asciiLowerString(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func ancestorIgnoreStamps(absRoot string) []walkFileStamp {
	var stamps []walkFileStamp
	addStamp := func(p string) {
		meta := fastStat(p)
		stamps = append(stamps, walkFileStamp{
			path:    p,
			exists:  meta.exists,
			modNano: meta.modNano,
			size:    meta.size,
		})
	}
	dir := filepath.Clean(absRoot)
	for {
		gitPath := filepath.Join(dir, ".git")
		gitMeta := fastStat(gitPath)
		stamps = append(stamps, walkFileStamp{
			path:    gitPath,
			exists:  gitMeta.exists,
			modNano: gitMeta.modNano,
			size:    gitMeta.size,
		})
		if gitMeta.exists && gitMeta.isDir {
			addStamp(filepath.Join(gitPath, "info", "exclude"))
		}
		addStamp(filepath.Join(dir, ".gitignore"))
		// Git stops looking for .git and .gitignore once it reaches the repository working-tree root.
		if gitMeta.exists {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return stamps
}

func (s *Service) cachedWorkspaceEntries(ctx context.Context, absRoot string) (*cachedWorkspaceWalk, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := s.walkCache.get(absRoot); ok {
		return cached, nil
	}
	gitEnvKey := currentGitEnvKey()
	fileStamps := ancestorIgnoreStamps(absRoot)
	buckets, dirStamps, ignoreStamps, capped, err := collectWorkspaceEntriesStamped(ctx, absRoot)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, b := range buckets {
		total += len(b)
	}
	entries := make([]cachedWalkEntry, 0, total)
	regularFiles := make([]cachedRegularFile, 0, total)
	for _, b := range buckets {
		for _, item := range b {
			lower := asciiLowerString(item.rel)
			baseStart := 0
			depth := 1
			for i := 0; i < len(lower); i++ {
				if lower[i] == '/' {
					depth++
					baseStart = i + 1
				}
			}
			entries = append(entries, cachedWalkEntry{
				rel:       item.rel,
				absPath:   item.absPath,
				lowerRel:  lower,
				name:      item.name,
				baseStart: baseStart,
				depth:     depth,
				baseMask:  stringCharMask(lower[baseStart:]),
				isDir:     item.isDir,
				isRegular: item.isRegular,
			})
			if !item.isDir && item.isRegular {
				regularFiles = append(regularFiles, cachedRegularFile{
					rel:     item.rel,
					absPath: item.absPath,
				})
			}
		}
	}
	fileStamps = append(fileStamps, ignoreStamps...)
	walk := &cachedWorkspaceWalk{
		entries:      entries,
		regularFiles: regularFiles,
		capped:       capped,
		dirStamps:    dirStamps,
		fileStamps:   fileStamps,
		gitEnvKey:    gitEnvKey,
	}
	// Only cache complete (non-canceled) walks.
	if ctx.Err() == nil {
		s.walkCache.set(absRoot, walk)
	}
	return walk, nil
}

// Search walks the whole workspace and returns entries matching query, ranked the way Paseo ranks workspace file suggestions: an exact path segment, then a segment prefix, a segment substring, a path substring and finally a fuzzy subsequence of the name; ties go to the earlier segment, the earlier offset, the tighter fuzzy match, the shallower path and directories first. Git-ignored paths are skipped.
func (s *Service) Search(root, query string, limit int) ([]protocol.FileEntry, error) {
	if limit <= 0 {
		limit = searchDefaultLimit
	}
	if limit > searchMaxLimit {
		limit = searchMaxLimit
	}
	absRoot, err := resolveSafe(root, ".")
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return []protocol.FileEntry{}, nil
	}

	walk, err := s.cachedWorkspaceEntries(context.Background(), absRoot)
	if err != nil {
		return nil, err
	}

	var rankedStack [64]rankedEntry
	var ranked []rankedEntry
	if limit <= len(rankedStack) {
		ranked = rankedStack[:0]
	} else {
		ranked = make([]rankedEntry, 0, min(limit, len(walk.entries)))
	}
	heapBuilt := false
	siftDownWorst := func(i int) {
		n := len(ranked)
		for {
			left := 2*i + 1
			if left >= n {
				break
			}
			worst := left
			if right := left + 1; right < n && lessRank(ranked[worst], ranked[right]) {
				worst = right
			}
			if !lessRank(ranked[i], ranked[worst]) {
				break
			}
			ranked[i], ranked[worst] = ranked[worst], ranked[i]
			i = worst
		}
	}
	qHasSlash := strings.IndexByte(q, '/') >= 0
	qMask := stringCharMask(q)
	extra := false
	rank := func(item *cachedWalkEntry) {
		var bound rankedEntry
		if heapBuilt {
			bound = ranked[0]
		}
		r, ok := rankCachedEntry(q, qHasSlash, qMask, item, heapBuilt, bound)
		if !ok {
			return
		}
		r.name = item.name
		r.rel = item.rel
		r.absPath = item.absPath
		r.isDir = item.isDir
		if extra {
			r.rel = filepath.ToSlash(item.absPath)
		}
		if len(ranked) < limit {
			ranked = append(ranked, r)
			if len(ranked) == limit {
				for j := len(ranked)/2 - 1; j >= 0; j-- {
					siftDownWorst(j)
				}
				heapBuilt = true
			}
			return
		}
		if lessRank(r, ranked[0]) {
			ranked[0] = r
			siftDownWorst(0)
		}
	}
	for i := range walk.entries {
		rank(&walk.entries[i])
	}
	// The further folders of the workspace compete with its own for the same places.
	extra = true
	for _, dir := range s.searchDirs(root) {
		walk, err := s.cachedWorkspaceEntries(context.Background(), dir)
		if err != nil {
			continue
		}
		for i := range walk.entries {
			rank(&walk.entries[i])
		}
	}
	slices.SortFunc(ranked, func(a, b rankedEntry) int {
		if lessRank(a, b) {
			return -1
		}
		if lessRank(b, a) {
			return 1
		}
		return 0
	})
	out := make([]protocol.FileEntry, len(ranked))
	if len(ranked) >= 16 && runtime.GOMAXPROCS(0) > 1 {
		workers := min(4, runtime.GOMAXPROCS(0))
		chunk := (len(ranked) + workers - 1) / workers
		var wg sync.WaitGroup
		for w := 1; w < workers; w++ {
			start := w * chunk
			if start >= len(ranked) {
				break
			}
			end := min(start+chunk, len(ranked))
			wg.Add(1)
			go statRankedWorker(&wg, ranked, out, start, end)
		}
		statRankedRange(ranked, out, 0, min(chunk, len(ranked)))
		wg.Wait()
	} else {
		statRankedRange(ranked, out, 0, len(ranked))
	}
	return out, nil
}

func statRankedWorker(wg *sync.WaitGroup, ranked []rankedEntry, out []protocol.FileEntry, from, to int) {
	defer wg.Done()
	statRankedRange(ranked, out, from, to)
}

func statRankedRange(ranked []rankedEntry, out []protocol.FileEntry, from, to int) {
	for i := from; i < to; i++ {
		r := &ranked[i]
		e := protocol.FileEntry{Name: r.name, Path: r.rel, IsDir: r.isDir}
		if meta := fastLstat(r.absPath); meta.exists {
			e.Size = meta.size
			e.ModTime = time.Unix(0, meta.modNano).UTC()
		}
		out[i] = e
	}
}

// collectWorkspaceEntriesStamped walks absRoot in parallel across top-level directories while preserving exact
// lexicographical WalkDir order across the returned buckets, skipping IsSkippedDir and GitIgnoredPaths, and
// collecting directory and .gitignore stat stamps for immediate cache invalidation.
func collectWorkspaceEntriesStamped(ctx context.Context, absRoot string) ([][]walkedEntry, []walkDirStamp, []walkFileStamp, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, false, err
	}
	rootMeta := fastStat(absRoot)
	topEntries, err := os.ReadDir(absRoot)
	if err != nil {
		return nil, nil, nil, false, err
	}
	ignored := GitIgnoredPaths(absRoot)
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, false, err
	}

	buckets := make([][]walkedEntry, len(topEntries))
	dirBuckets := make([][]walkDirStamp, len(topEntries))
	ignBuckets := make([][]walkFileStamp, len(topEntries))
	var (
		visited atomic.Int64
		capped  atomic.Bool
		ctxErr  atomic.Pointer[error]
	)
	recordCtxErr := func(e error) {
		if e != nil {
			ctxErr.CompareAndSwap(nil, &e)
		}
	}

	workers := min(max(runtime.GOMAXPROCS(0), 2), 8)
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup

	var walkSubtree func(absDir, relPrefix string, depth int, dst *[]walkedEntry, dStamps *[]walkDirStamp, iStamps *[]walkFileStamp)
	walkSubtree = func(absDir, relPrefix string, depth int, dst *[]walkedEntry, dStamps *[]walkDirStamp, iStamps *[]walkFileStamp) {
		if capped.Load() || ctx.Err() != nil {
			recordCtxErr(ctx.Err())
			return
		}
		if dm := fastStat(absDir); dm.exists && dm.isDir {
			*dStamps = append(*dStamps, walkDirStamp{path: absDir, modNano: dm.modNano, size: dm.size})
		}
		entries, rerr := os.ReadDir(absDir)
		if rerr != nil {
			return
		}
		// At depth 1 (e.g. packages/* in a monorepo), fan out subdirectories in parallel while
		// keeping deterministic lexicographical order via per-entry child buckets.
		if depth == 1 && len(entries) > 1 {
			childBuckets := make([][]walkedEntry, len(entries))
			childDirs := make([][]walkDirStamp, len(entries))
			childIgns := make([][]walkFileStamp, len(entries))
			var childWg sync.WaitGroup
			for i, d := range entries {
				if i&63 == 0 && ctx.Err() != nil {
					recordCtxErr(ctx.Err())
					break
				}
				if visited.Add(1) > searchMaxVisited {
					capped.Store(true)
					break
				}
				name := d.Name()
				isDir := d.IsDir()
				if isDir && IsSkippedDir(name) {
					continue
				}
				rel := relPrefix + name
				if len(ignored) > 0 && ignored[rel] {
					continue
				}
				if isDir {
					subAbs := joinChildPath(absDir, name)
					childBuckets[i] = append(childBuckets[i], walkedEntry{rel: rel, absPath: subAbs, name: name, isDir: true})
					subPrefix := rel + "/"
					idx := i
					select {
					case sem <- struct{}{}:
						childWg.Add(1)
						go func() {
							defer func() {
								<-sem
								childWg.Done()
							}()
							walkSubtree(subAbs, subPrefix, depth+1, &childBuckets[idx], &childDirs[idx], &childIgns[idx])
						}()
					default:
						walkSubtree(subAbs, subPrefix, depth+1, &childBuckets[idx], &childDirs[idx], &childIgns[idx])
					}
				} else {
					p := joinChildPath(absDir, name)
					if name == ".gitignore" {
						if fm := fastStat(p); fm.exists {
							childIgns[i] = append(childIgns[i], walkFileStamp{path: p, exists: true, modNano: fm.modNano, size: fm.size})
						}
					}
					childBuckets[i] = append(childBuckets[i], walkedEntry{rel: rel, absPath: p, name: name, isRegular: d.Type().IsRegular()})
				}
			}
			childWg.Wait()
			for i := range childBuckets {
				*dst = append(*dst, childBuckets[i]...)
				*dStamps = append(*dStamps, childDirs[i]...)
				*iStamps = append(*iStamps, childIgns[i]...)
			}
			return
		}

		for i, d := range entries {
			if i&63 == 0 && ctx.Err() != nil {
				recordCtxErr(ctx.Err())
				return
			}
			if visited.Add(1) > searchMaxVisited {
				capped.Store(true)
				return
			}
			name := d.Name()
			isDir := d.IsDir()
			if isDir && IsSkippedDir(name) {
				continue
			}
			rel := relPrefix + name
			if len(ignored) > 0 && ignored[rel] {
				continue
			}
			if isDir {
				subAbs := joinChildPath(absDir, name)
				*dst = append(*dst, walkedEntry{rel: rel, absPath: subAbs, name: name, isDir: true})
				walkSubtree(subAbs, rel+"/", depth+1, dst, dStamps, iStamps)
				if capped.Load() {
					return
				}
			} else {
				p := joinChildPath(absDir, name)
				if name == ".gitignore" {
					if fm := fastStat(p); fm.exists {
						*iStamps = append(*iStamps, walkFileStamp{path: p, exists: true, modNano: fm.modNano, size: fm.size})
					}
				}
				*dst = append(*dst, walkedEntry{rel: rel, absPath: p, name: name, isRegular: d.Type().IsRegular()})
			}
		}
	}

	for i, d := range topEntries {
		if err := ctx.Err(); err != nil {
			recordCtxErr(err)
			break
		}
		if visited.Add(1) > searchMaxVisited {
			capped.Store(true)
			break
		}
		name := d.Name()
		isDir := d.IsDir()
		if isDir && IsSkippedDir(name) {
			continue
		}
		if len(ignored) > 0 && ignored[name] {
			continue
		}
		if isDir {
			subAbs := joinChildPath(absRoot, name)
			buckets[i] = append(buckets[i], walkedEntry{rel: name, absPath: subAbs, name: name, isDir: true})
			subPrefix := name + "/"
			idx := i
			select {
			case sem <- struct{}{}:
				wg.Add(1)
				go func() {
					defer func() {
						<-sem
						wg.Done()
					}()
					walkSubtree(subAbs, subPrefix, 1, &buckets[idx], &dirBuckets[idx], &ignBuckets[idx])
				}()
			default:
				walkSubtree(subAbs, subPrefix, 1, &buckets[idx], &dirBuckets[idx], &ignBuckets[idx])
			}
		} else {
			buckets[i] = append(buckets[i], walkedEntry{rel: name, absPath: joinChildPath(absRoot, name), name: name, isRegular: d.Type().IsRegular()})
		}
	}
	wg.Wait()
	if ep := ctxErr.Load(); ep != nil {
		return nil, nil, nil, false, *ep
	}
	dirCount := 1
	ignCount := 0
	for i := range dirBuckets {
		dirCount += len(dirBuckets[i])
		ignCount += len(ignBuckets[i])
	}
	allDirs := make([]walkDirStamp, 0, dirCount)
	if rootMeta.exists && rootMeta.isDir {
		allDirs = append(allDirs, walkDirStamp{path: absRoot, modNano: rootMeta.modNano, size: rootMeta.size})
	}
	allIgns := make([]walkFileStamp, 0, ignCount)
	for i := range dirBuckets {
		allDirs = append(allDirs, dirBuckets[i]...)
		allIgns = append(allIgns, ignBuckets[i]...)
	}
	return buckets, allDirs, allIgns, capped.Load(), nil
}

// walkWorkspace calls fn with the slash-separated relative path of every entry under absRoot, skipping Git-ignored paths and the directories IsSkippedDir names, the shared walk of filename and content search. It stops after searchMaxVisited entries, reporting capped, and when ctx ends; fn may return filepath.SkipDir or filepath.SkipAll as a WalkDir callback does.
func walkWorkspace(ctx context.Context, absRoot string, fn func(rel string, d os.DirEntry) error) (capped bool, err error) {
	ignored := GitIgnoredPaths(absRoot)
	visited := 0
	prefix := absRoot + string(filepath.Separator)
	err = filepath.WalkDir(absRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == absRoot {
				return err
			}
			return nil
		}
		if path == absRoot {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		visited++
		if visited > searchMaxVisited {
			capped = true
			return filepath.SkipAll
		}
		rel := filepath.ToSlash(strings.TrimPrefix(path, prefix))
		if d.IsDir() && IsSkippedDir(d.Name()) {
			return filepath.SkipDir
		}
		if ignored[rel] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		return fn(rel, d)
	})
	return capped, err
}

const noMatch = 1 << 30

func rankCachedEntry(q string, qHasSlash bool, qMask uint64, item *cachedWalkEntry, hasBound bool, bound rankedEntry) (rankedEntry, bool) {
	lower := item.lowerRel
	r := rankedEntry{segmentIndex: noMatch, offset: noMatch, fuzzy: noMatch, depth: item.depth}
	var offset int
	if len(q) == 1 {
		offset = strings.IndexByte(lower, q[0])
	} else {
		offset = strings.Index(lower, q)
	}
	if offset < 0 {
		// Cannot match tiers 0..3; only tier 4 (fuzzy basename subsequence) is possible.
		if hasBound && bound.tier < 4 {
			return r, false
		}
		if item.baseMask&qMask != qMask {
			return r, false
		}
		base := lower[item.baseStart:]
		if len(base) < len(q) || strings.IndexByte(base, q[0]) < 0 {
			return r, false
		}
		f, ok := fuzzySubsequence(q, base)
		if !ok {
			return r, false
		}
		r.tier = 4
		r.fuzzy = f
		return r, true
	}
	r.offset = offset

	if qHasSlash {
		r.tier = 3
		if hasBound && (3 > bound.tier || (3 == bound.tier && (noMatch > bound.segmentIndex || (noMatch == bound.segmentIndex && offset > bound.offset)))) {
			return r, false
		}
		if item.baseMask&qMask == qMask {
			if f, ok := fuzzySubsequence(q, lower[item.baseStart:]); ok {
				r.fuzzy = f
			}
		}
		return r, true
	}

	// Scan only segments that actually contain q by jumping between occurrences via SIMD strings.Index.
	t0Idx, t1Idx, t2Idx := noMatch, noMatch, noMatch
	pos := offset
	segStart := strings.LastIndexByte(lower[:pos], '/') + 1
	segIdx := 0
	if segStart > 0 {
		segIdx = strings.Count(lower[:segStart], "/")
	}
	for {
		segEnd := len(lower)
		if sl := strings.IndexByte(lower[segStart:], '/'); sl >= 0 {
			segEnd = segStart + sl
		}
		seg := lower[segStart:segEnd]
		if len(seg) == len(q) {
			t0Idx = segIdx
			break
		}
		if t1Idx == noMatch && strings.HasPrefix(seg, q) {
			t1Idx = segIdx
		} else if t2Idx == noMatch {
			t2Idx = segIdx
		}
		if segEnd >= len(lower) {
			break
		}
		var next int
		if len(q) == 1 {
			next = strings.IndexByte(lower[segEnd+1:], q[0])
		} else {
			next = strings.Index(lower[segEnd+1:], q)
		}
		if next < 0 {
			break
		}
		nextPos := segEnd + 1 + next
		nextSegStart := segEnd + 1
		if sl := strings.LastIndexByte(lower[segEnd+1:nextPos], '/'); sl >= 0 {
			nextSegStart = segEnd + 1 + sl + 1
		}
		segIdx += 1 + strings.Count(lower[segEnd+1:nextSegStart], "/")
		segStart = nextSegStart
	}

	switch {
	case t0Idx != noMatch:
		r.tier = 0
		r.segmentIndex = t0Idx
	case t1Idx != noMatch:
		r.tier = 1
		r.segmentIndex = t1Idx
	case t2Idx != noMatch:
		r.tier = 2
		r.segmentIndex = t2Idx
	default:
		r.tier = 3
	}

	// If top-K heap is full and this entry already loses on (tier, segmentIndex, offset), skip fuzzySubsequence.
	if hasBound {
		if r.tier > bound.tier {
			return r, false
		}
		if r.tier == bound.tier {
			if r.segmentIndex > bound.segmentIndex {
				return r, false
			}
			if r.segmentIndex == bound.segmentIndex && r.offset > bound.offset {
				return r, false
			}
		}
	}
	if item.baseMask&qMask == qMask {
		if f, ok := fuzzySubsequence(q, lower[item.baseStart:]); ok {
			r.fuzzy = f
		}
	}
	return r, true
}

func rankPath(q, rel string) (rankedEntry, bool) {
	return rankPathLower(q, asciiLowerString(rel))
}

func rankPathLower(q, lower string) (rankedEntry, bool) {
	r := rankedEntry{segmentIndex: noMatch, offset: noMatch, fuzzy: noMatch}
	offset := strings.Index(lower, q)
	if offset >= 0 {
		r.offset = offset
	}

	t0Idx, t1Idx, t2Idx := noMatch, noMatch, noMatch
	depth := 0
	lastSegStart := 0
	start := 0
	for i := 0; i <= len(lower); i++ {
		if i < len(lower) && lower[i] != '/' {
			continue
		}
		seg := lower[start:i]
		if t0Idx == noMatch && seg == q {
			t0Idx = depth
		} else if t1Idx == noMatch && strings.HasPrefix(seg, q) {
			t1Idx = depth
		} else if t2Idx == noMatch && strings.Contains(seg, q) {
			t2Idx = depth
		}
		lastSegStart = start
		depth++
		start = i + 1
	}
	r.depth = depth

	if f, ok := fuzzySubsequence(q, lower[lastSegStart:]); ok {
		r.fuzzy = f
	}

	switch {
	case t0Idx != noMatch:
		r.tier = 0
		r.segmentIndex = t0Idx
		return r, true
	case t1Idx != noMatch:
		r.tier = 1
		r.segmentIndex = t1Idx
		return r, true
	case t2Idx != noMatch:
		r.tier = 2
		r.segmentIndex = t2Idx
		return r, true
	case offset >= 0:
		r.tier = 3
		return r, true
	case r.fuzzy != noMatch:
		r.tier = 4
		return r, true
	}
	return r, false
}

func lessRank(a, b rankedEntry) bool {
	switch {
	case a.tier != b.tier:
		return a.tier < b.tier
	case a.segmentIndex != b.segmentIndex:
		return a.segmentIndex < b.segmentIndex
	case a.offset != b.offset:
		return a.offset < b.offset
	case a.fuzzy != b.fuzzy:
		return a.fuzzy < b.fuzzy
	case a.depth != b.depth:
		return a.depth < b.depth
	case a.isDir != b.isDir:
		return a.isDir
	default:
		return a.rel < b.rel
	}
}

// fuzzySubsequence scores query as a subsequence of candidate: the first match offset plus the gaps between matched characters, lower being tighter.
func fuzzySubsequence(q, candidate string) (int, bool) {
	qi, first, prev, gaps := 0, -1, -1, 0
	for i := 0; i < len(candidate) && qi < len(q); i++ {
		if candidate[i] != q[qi] {
			continue
		}
		if first < 0 {
			first = i
		}
		if prev >= 0 {
			gaps += i - prev - 1
		}
		prev = i
		qi++
	}
	if qi == len(q) && first >= 0 {
		return first + gaps, true
	}
	return 0, false
}

func hasAncestorDotGit(absRoot string) bool {
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return true
	}
	dir := filepath.Clean(absRoot)
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// GitIgnoredPaths lists untracked ignored files and directories (directories without their trailing slash), empty outside a Git work tree.
func GitIgnoredPaths(absRoot string) map[string]bool {
	out := make(map[string]bool)
	if !hasAncestorDotGit(absRoot) {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-o", "-i", "--directory", "--exclude-standard", "-z")
	cmd.Dir = absRoot
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return out
	}
	for p := range strings.SplitSeq(stdout.String(), "\x00") {
		p = strings.TrimSuffix(p, "/")
		if p != "" {
			out[p] = true
		}
	}
	return out
}

// IsSkippedDir reports directory names (dependencies, build output, VCS metadata) that workspace walks never descend into.
func IsSkippedDir(name string) bool { return searchSkippedDirs[name] }

func joinChildPath(dir, name string) string {
	if len(dir) > 0 && dir[len(dir)-1] == filepath.Separator {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}
