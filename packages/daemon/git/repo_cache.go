//go:build !js

package git

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// repoLayout holds the static path layout of a git work tree resolved from a single `git rev-parse` call.
type repoLayout struct {
	topLevel  string
	commonDir string
	gitDir    string
	dirInRepo string
	mainRoot  string
}

type cachedRepoLayout struct {
	layout        repoLayout
	cwdInfo       os.FileInfo
	gitEntryPath  string
	gitEntryInfo  os.FileInfo
	gitEntryIsDir bool
	intermediates []string
}

const maxCachedLayouts = 1024

type repoLayoutCache struct {
	mu      sync.RWMutex
	entries map[string]*cachedRepoLayout
}

func (c *repoLayoutCache) get(absCwd string) (repoLayout, bool) {
	c.mu.RLock()
	e := c.entries[absCwd]
	c.mu.RUnlock()
	if e == nil {
		return repoLayout{}, false
	}
	if !e.valid(absCwd) {
		c.mu.Lock()
		if c.entries[absCwd] == e {
			delete(c.entries, absCwd)
		}
		c.mu.Unlock()
		return repoLayout{}, false
	}
	return e.layout, true
}

func (c *repoLayoutCache) set(absCwd string, e *cachedRepoLayout) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*cachedRepoLayout)
	} else if len(c.entries) >= maxCachedLayouts {
		clear(c.entries)
	}
	c.entries[absCwd] = e
	c.mu.Unlock()
}

// valid verifies that the cached layout still matches the filesystem without spawning git.
func (e *cachedRepoLayout) valid(absCwd string) bool {
	cwdInfo, err := os.Stat(absCwd)
	if err != nil || !os.SameFile(cwdInfo, e.cwdInfo) {
		return false
	}
	gitInfo, err := os.Lstat(e.gitEntryPath)
	if err != nil || !os.SameFile(gitInfo, e.gitEntryInfo) {
		return false
	}
	if e.gitEntryIsDir {
		if !gitInfo.IsDir() {
			return false
		}
		if _, err := os.Stat(filepath.Join(e.layout.gitDir, "HEAD")); err != nil {
			return false
		}
	} else {
		// Linked worktree / submodule .git file: verify size and mtime in case gitdir: was rewritten.
		if gitInfo.IsDir() || gitInfo.Size() != e.gitEntryInfo.Size() || !gitInfo.ModTime().Equal(e.gitEntryInfo.ModTime()) {
			return false
		}
		if _, err := os.Stat(filepath.Join(e.layout.gitDir, "HEAD")); err != nil {
			return false
		}
	}
	// Ensure no intermediate directory between absCwd and topLevel gained a nested .git.
	for _, dir := range e.intermediates {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	return true
}

func hasGitEnvOverrides() bool {
	return os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" || os.Getenv("GIT_CEILING_DIRECTORIES") != ""
}

// hasAncestorDotGit reports whether absCwd or any ancestor directory has a ".git" entry,
// and whether any path segment itself is ".git".
func hasAncestorDotGit(absCwd string) (found bool, insideDotGit bool) {
	dir := filepath.Clean(absCwd)
	for {
		if filepath.Base(dir) == ".git" {
			return true, true
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true, false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false, false
		}
		dir = parent
	}
}

func (s *Service) repoLayout(ctx context.Context, cwd string) (repoLayout, bool) {
	if cwd == "" {
		return repoLayout{}, false
	}
	if hasGitEnvOverrides() {
		return probeRepoLayout(ctx, cwd)
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return probeRepoLayout(ctx, cwd)
	}
	if layout, ok := s.layouts.get(absCwd); ok {
		return layout, true
	}
	// Fast negative path: outside any git repo there is no ".git" in any ancestor.
	if found, insideDotGit := hasAncestorDotGit(absCwd); !found {
		return repoLayout{}, false
	} else if insideDotGit {
		return probeRepoLayout(ctx, cwd)
	}
	layout, ok := probeRepoLayout(ctx, cwd)
	if !ok {
		return repoLayout{}, false
	}
	// Build a stat-validated cache entry.
	cwdInfo, err1 := os.Stat(absCwd)
	gitEntryPath := filepath.Join(layout.topLevel, ".git")
	gitEntryInfo, err2 := os.Lstat(gitEntryPath)
	if err1 == nil && err2 == nil {
		var intermediates []string
		realCwd := realPath(absCwd)
		realTop := realPath(layout.topLevel)
		for d := realCwd; d != realTop; {
			intermediates = append(intermediates, d)
			parent := filepath.Dir(d)
			if parent == d {
				intermediates = nil
				break
			}
			d = parent
		}
		s.layouts.set(absCwd, &cachedRepoLayout{
			layout:        layout,
			cwdInfo:       cwdInfo,
			gitEntryPath:  gitEntryPath,
			gitEntryInfo:  gitEntryInfo,
			gitEntryIsDir: gitEntryInfo.IsDir(),
			intermediates: intermediates,
		})
	}
	return layout, true
}

func probeRepoLayout(ctx context.Context, cwd string) (repoLayout, bool) {
	out, err := runGit(ctx, cwd, "rev-parse", "--is-inside-work-tree", "--show-toplevel", "--show-prefix", "--path-format=absolute", "--git-common-dir", "--git-dir")
	if err != nil {
		return repoLayout{}, false
	}
	out = strings.TrimSuffix(out, "\n")
	lines := strings.Split(out, "\n")
	if len(lines) < 5 || strings.TrimSpace(lines[0]) != "true" {
		return repoLayout{}, false
	}
	topLevel := filepath.Clean(strings.TrimSpace(lines[1]))
	dirInRepo := strings.TrimSuffix(strings.TrimSuffix(lines[2], "\r"), "/")
	commonDir := filepath.Clean(strings.TrimSpace(lines[3]))
	gitDir := filepath.Clean(strings.TrimSpace(lines[4]))
	mainRoot := topLevel
	if filepath.Base(commonDir) == ".git" {
		mainRoot = filepath.Dir(commonDir)
	}
	return repoLayout{
		topLevel:  topLevel,
		commonDir: commonDir,
		gitDir:    gitDir,
		dirInRepo: dirInRepo,
		mainRoot:  mainRoot,
	}, true
}

// isFilesRefBackend reports whether the repository uses Git's standard loose/packed-refs files backend.
func isFilesRefBackend(layout repoLayout) bool {
	if layout.commonDir == "" || layout.gitDir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(layout.commonDir, "reftable")); err == nil {
		return false
	}
	return true
}

func isHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// readDirectCurrentBranch reads HEAD directly from gitDir when the files ref backend is in use.
func readDirectCurrentBranch(layout repoLayout) (branch string, ok bool) {
	if !isFilesRefBackend(layout) {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(layout.gitDir, "HEAD"))
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if name, cut := strings.CutPrefix(s, "ref: refs/heads/"); cut {
		return name, true
	}
	if isHexOID(s) {
		return "", true
	}
	return "", false
}

// maxDirectPackedRefsBytes caps reading packed-refs directly in Go; larger files fall back to git.
const maxDirectPackedRefsBytes = 2 << 20

// readDirectRefExists checks whether ref (e.g. "refs/heads/main") resolves to an object in the files backend.
func readDirectRefExists(layout repoLayout, ref string) (exists bool, ok bool) {
	if !isFilesRefBackend(layout) || !strings.HasPrefix(ref, "refs/") {
		return false, false
	}
	loose := filepath.Join(layout.commonDir, filepath.FromSlash(ref))
	if b, err := os.ReadFile(loose); err == nil {
		s := strings.TrimSpace(string(b))
		if strings.HasPrefix(s, "ref: ") {
			// Symref: let git resolve it.
			return false, false
		}
		if isHexOID(s) {
			return true, true
		}
		return false, false
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, false
	}
	packedPath := filepath.Join(layout.commonDir, "packed-refs")
	info, err := os.Stat(packedPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, true
	}
	if err != nil || info.Size() > maxDirectPackedRefsBytes {
		return false, false
	}
	data, err := os.ReadFile(packedPath)
	if err != nil {
		return false, false
	}
	target := []byte(" " + ref)
	for len(data) > 0 {
		line := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 || line[0] == '#' || line[0] == '^' {
			continue
		}
		if bytes.HasSuffix(line, target) && len(line) > len(target) {
			oidPart := line[:len(line)-len(target)]
			if isHexOID(string(oidPart)) {
				return true, true
			}
		}
	}
	return false, true
}

// readDirectDefaultBranch resolves DefaultBranch directly from .git refs when using the files backend.
func readDirectDefaultBranch(layout repoLayout) (string, bool) {
	if !isFilesRefBackend(layout) {
		return "", false
	}
	// 1. refs/remotes/origin/HEAD (symrefs are always loose in the files backend).
	if b, err := os.ReadFile(filepath.Join(layout.commonDir, "refs", "remotes", "origin", "HEAD")); err == nil {
		if branch, cut := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: refs/remotes/origin/"); cut && branch != "" {
			return branch, true
		}
	}
	// 2. refs/heads/main, then refs/heads/master.
	for _, candidate := range []string{"main", "master"} {
		exists, ok := readDirectRefExists(layout, "refs/heads/"+candidate)
		if !ok {
			return "", false
		}
		if exists {
			return candidate, true
		}
	}
	// 3. Current branch.
	if branch, ok := readDirectCurrentBranch(layout); ok && branch != "" {
		return branch, true
	}
	return "", false
}

// readDirectHeadOrEmptyTree resolves headOrEmptyTree without spawning git when using the files backend.
func readDirectHeadOrEmptyTree(layout repoLayout) (string, bool) {
	if !isFilesRefBackend(layout) {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(layout.gitDir, "HEAD"))
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if ref, cut := strings.CutPrefix(s, "ref: "); cut {
		exists, ok := readDirectRefExists(layout, ref)
		if !ok {
			return "", false
		}
		if exists {
			return "HEAD", true
		}
		return emptyTreeObjectID, true
	}
	if isHexOID(s) {
		return "HEAD", true
	}
	return "", false
}

// readDirectRefOID resolves ref (e.g. "refs/heads/main") to its lowercase hex OID in the files backend.
func readDirectRefOID(layout repoLayout, ref string) (string, bool) {
	if !isFilesRefBackend(layout) {
		return "", false
	}
	return readDirectRefOIDUnchecked(layout, ref)
}

func readDirectRefOIDUnchecked(layout repoLayout, ref string) (string, bool) {
	if !strings.HasPrefix(ref, "refs/") {
		return "", false
	}
	cur := ref
	for depth := 0; depth < 4; depth++ {
		loose := filepath.Join(layout.commonDir, filepath.FromSlash(cur))
		if b, err := os.ReadFile(loose); err == nil {
			s := strings.TrimSpace(string(b))
			if next, cut := strings.CutPrefix(s, "ref: "); cut {
				cur = strings.TrimSpace(next)
				if !strings.HasPrefix(cur, "refs/") {
					return "", false
				}
				continue
			}
			if isHexOID(s) {
				return strings.ToLower(s), true
			}
			return "", false
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		packedPath := filepath.Join(layout.commonDir, "packed-refs")
		info, err := os.Stat(packedPath)
		if err != nil || info.Size() > maxDirectPackedRefsBytes {
			return "", false
		}
		data, err := os.ReadFile(packedPath)
		if err != nil {
			return "", false
		}
		target := []byte(" " + cur)
		for len(data) > 0 {
			line := data
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				line, data = data[:i], data[i+1:]
			} else {
				data = nil
			}
			line = bytes.TrimSuffix(line, []byte("\r"))
			if len(line) == 0 || line[0] == '#' || line[0] == '^' {
				continue
			}
			if bytes.HasSuffix(line, target) && len(line) > len(target) {
				oid := string(line[:len(line)-len(target)])
				if isHexOID(oid) {
					return strings.ToLower(oid), true
				}
			}
		}
		return "", false
	}
	return "", false
}

// readDirectCommitOID resolves a full hex OID, HEAD, full ref, or local branch name directly
// from .git files without spawning git. It returns ok=false for expressions (e.g. HEAD~1),
// short SHAs, or reftable repos so the caller falls back to git.
func readDirectCommitOID(layout repoLayout, ref string) (string, bool) {
	if isHexOID(ref) {
		return strings.ToLower(ref), true
	}
	if !isFilesRefBackend(layout) {
		return "", false
	}
	if ref == "HEAD" {
		b, err := os.ReadFile(filepath.Join(layout.gitDir, "HEAD"))
		if err != nil {
			return "", false
		}
		s := strings.TrimSpace(string(b))
		if target, cut := strings.CutPrefix(s, "ref: "); cut {
			return readDirectRefOID(layout, strings.TrimSpace(target))
		}
		if isHexOID(s) {
			return strings.ToLower(s), true
		}
		return "", false
	}
	if strings.HasPrefix(ref, "refs/") {
		return readDirectRefOID(layout, ref)
	}
	if strings.ContainsAny(ref, "^~:@{}\\ ") {
		return "", false
	}
	return readDirectRefOID(layout, "refs/heads/"+ref)
}

func readDirectHeadAndBranch(layout repoLayout, headFile string) (headOID, branch string, ok bool) {
	b, err := os.ReadFile(headFile)
	if err != nil {
		return "", "", false
	}
	s := strings.TrimSpace(string(b))
	if target, cut := strings.CutPrefix(s, "ref: "); cut {
		target = strings.TrimSpace(target)
		oid, resolved := readDirectRefOIDUnchecked(layout, target)
		if !resolved {
			return "", "", false
		}
		if bname, isHead := strings.CutPrefix(target, "refs/heads/"); isHead {
			return oid, bname, true
		}
		return oid, "", true
	}
	if isHexOID(s) {
		return strings.ToLower(s), "", true
	}
	return "", "", false
}

// isBareConfig reports whether commonDir/config explicitly sets bare = true.
func isBareConfig(commonDir string) (bare bool, ok bool) {
	b, err := os.ReadFile(filepath.Join(commonDir, "config"))
	if err != nil {
		return false, false
	}
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			b = nil
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 || trimmed[0] == '#' || trimmed[0] == ';' || trimmed[0] == '[' {
			continue
		}
		k, v, hasEq := bytes.Cut(trimmed, []byte("="))
		if !hasEq {
			continue
		}
		if bytes.EqualFold(bytes.TrimSpace(k), []byte("bare")) && bytes.EqualFold(bytes.TrimSpace(v), []byte("true")) {
			return true, true
		}
	}
	return false, true
}

// readDirectWorktrees reads the worktree list directly from .git metadata when using the
// files ref backend and standard non-bare layout, avoiding spawning `git worktree list`.
// Any unusual layout (bare repo, reftable, unborn HEAD, relative gitdir) returns ok=false
// so the caller falls back to git.
func readDirectWorktrees(layout repoLayout) ([]protocol.WorktreeEntry, bool) {
	if !isFilesRefBackend(layout) || layout.mainRoot == "" || filepath.Base(layout.commonDir) != ".git" {
		return nil, false
	}
	if filepath.Clean(layout.commonDir) != filepath.Clean(filepath.Join(layout.mainRoot, ".git")) {
		return nil, false
	}
	bare, ok := isBareConfig(layout.commonDir)
	if !ok || bare {
		return nil, false
	}
	mainHead, mainBranch, ok := readDirectHeadAndBranch(layout, filepath.Join(layout.commonDir, "HEAD"))
	if !ok {
		return nil, false
	}
	entries := []protocol.WorktreeEntry{{
		Path:   layout.mainRoot,
		Head:   mainHead,
		Branch: mainBranch,
		Main:   true,
	}}
	wtRoot := filepath.Join(layout.commonDir, "worktrees")
	dirs, err := os.ReadDir(wtRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return entries, true
	}
	if err != nil {
		return nil, false
	}
	for _, d := range dirs {
		if !d.IsDir() {
			return nil, false
		}
		metaDir := filepath.Join(wtRoot, d.Name())
		gdBytes, err := os.ReadFile(filepath.Join(metaDir, "gitdir"))
		if err != nil {
			return nil, false
		}
		gd := strings.TrimSpace(string(gdBytes))
		if !filepath.IsAbs(gd) || filepath.Base(gd) != ".git" {
			return nil, false
		}
		wtPath := filepath.Clean(filepath.Dir(gd))
		wtHead, wtBranch, ok := readDirectHeadAndBranch(layout, filepath.Join(metaDir, "HEAD"))
		if !ok {
			return nil, false
		}
		entries = append(entries, protocol.WorktreeEntry{
			Path:   wtPath,
			Head:   wtHead,
			Branch: wtBranch,
		})
	}
	return entries, true
}

const (
	maxOIDPairCacheEntries = 512
	maxBlobCacheEntries    = 256
	maxBlobCacheBytes      = 16 << 20
)

type oidPairKey struct {
	commonDir string
	a         string
	b         string
}

type oidPairEntry struct {
	key oidPairKey
	val string
	ok  bool
}

// oidPairCache is a bounded LRU cache for immutable functions of two commit OIDs (merge-base).
type oidPairCache struct {
	mu      sync.Mutex
	entries map[oidPairKey]*list.Element
	lru     *list.List
}

func (c *oidPairCache) get(commonDir, a, b string) (string, bool, bool) {
	if a > b {
		a, b = b, a
	}
	key := oidPairKey{commonDir: commonDir, a: a, b: b}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return "", false, false
	}
	elem := c.entries[key]
	if elem == nil {
		return "", false, false
	}
	c.lru.MoveToFront(elem)
	e := elem.Value.(*oidPairEntry)
	return e.val, e.ok, true
}

func (c *oidPairCache) set(commonDir, a, b, val string, ok bool) {
	if a > b {
		a, b = b, a
	}
	key := oidPairKey{commonDir: commonDir, a: a, b: b}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[oidPairKey]*list.Element, 32)
		c.lru = list.New()
	}
	if elem, exists := c.entries[key]; exists {
		e := elem.Value.(*oidPairEntry)
		e.val, e.ok = val, ok
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(&oidPairEntry{key: key, val: val, ok: ok})
	c.entries[key] = elem
	for len(c.entries) > maxOIDPairCacheEntries {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*oidPairEntry).key)
	}
}

type ancestorEntry struct {
	key oidPairKey
	val bool
}

// ancestorCache is a bounded LRU cache for immutable IsAncestor(a, b) on full commit OIDs.
type ancestorCache struct {
	mu      sync.Mutex
	entries map[oidPairKey]*list.Element
	lru     *list.List
}

func (c *ancestorCache) get(commonDir, anc, desc string) (bool, bool) {
	key := oidPairKey{commonDir: commonDir, a: anc, b: desc}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return false, false
	}
	elem := c.entries[key]
	if elem == nil {
		return false, false
	}
	c.lru.MoveToFront(elem)
	return elem.Value.(*ancestorEntry).val, true
}

func (c *ancestorCache) set(commonDir, anc, desc string, val bool) {
	key := oidPairKey{commonDir: commonDir, a: anc, b: desc}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[oidPairKey]*list.Element, 32)
		c.lru = list.New()
	}
	if elem, exists := c.entries[key]; exists {
		elem.Value.(*ancestorEntry).val = val
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(&ancestorEntry{key: key, val: val})
	c.entries[key] = elem
	for len(c.entries) > maxOIDPairCacheEntries {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*ancestorEntry).key)
	}
}

type blobCacheKey struct {
	commonDir string
	oid       string
}

type blobCacheEntry struct {
	key   blobCacheKey
	blob  batchedBlob
	bytes int
}

// blobObjectCache is a bounded LRU cache for immutable content-addressed git blobs keyed by (commonDir, hexOID).
type blobObjectCache struct {
	mu         sync.Mutex
	entries    map[blobCacheKey]*list.Element
	lru        *list.List
	totalBytes int
}

func (c *blobObjectCache) get(commonDir, oid string) (batchedBlob, bool) {
	if commonDir == "" || !isHexOID(oid) {
		return batchedBlob{}, false
	}
	key := blobCacheKey{commonDir: commonDir, oid: oid}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return batchedBlob{}, false
	}
	elem := c.entries[key]
	if elem == nil {
		return batchedBlob{}, false
	}
	c.lru.MoveToFront(elem)
	return elem.Value.(*blobCacheEntry).blob, true
}

func (c *blobObjectCache) set(commonDir, oid string, blob batchedBlob) {
	if commonDir == "" || !isHexOID(oid) || !blob.found {
		return
	}
	sz := len(blob.content) + len(blob.headerSample) + 64
	if sz > maxBlobCacheBytes/4 {
		return
	}
	key := blobCacheKey{commonDir: commonDir, oid: oid}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[blobCacheKey]*list.Element, 64)
		c.lru = list.New()
	}
	if elem, exists := c.entries[key]; exists {
		e := elem.Value.(*blobCacheEntry)
		c.totalBytes -= e.bytes
		e.blob = blob
		e.bytes = sz
		c.totalBytes += sz
		c.lru.MoveToFront(elem)
	} else {
		elem := c.lru.PushFront(&blobCacheEntry{key: key, blob: blob, bytes: sz})
		c.entries[key] = elem
		c.totalBytes += sz
	}
	for len(c.entries) > maxBlobCacheEntries || (c.totalBytes > maxBlobCacheBytes && len(c.entries) > 1) {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		evicted := oldest.Value.(*blobCacheEntry)
		delete(c.entries, evicted.key)
		c.totalBytes -= evicted.bytes
	}
}
