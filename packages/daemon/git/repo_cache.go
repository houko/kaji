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
	topLevel      string
	commonDir     string
	gitDir        string
	dirInRepo     string
	mainRoot      string
	headPath      string
	reftablePath  string
	rootAttrsPath string
	infoAttrsPath string
	configPath    string
	mainHeadPath  string
	worktreesPath string
}

type cachedRepoLayout struct {
	layout              repoLayout
	cwdID               fastFileIdentity
	gitEntryPath        string
	gitEntryID          fastFileIdentity
	gitEntryIsDir       bool
	intermediateDotGits []string
}

const maxCachedLayouts = 1024

type repoLayoutCache struct {
	mu      sync.RWMutex
	entries map[string]*cachedRepoLayout
}

func (c *repoLayoutCache) get(absCwd string) (repoLayout, fastFileIdentity, bool) {
	c.mu.RLock()
	e := c.entries[absCwd]
	c.mu.RUnlock()
	if e == nil {
		return repoLayout{}, fastFileIdentity{}, false
	}
	headID, ok := e.valid(absCwd)
	if !ok {
		c.mu.Lock()
		if c.entries[absCwd] == e {
			delete(c.entries, absCwd)
		}
		c.mu.Unlock()
		return repoLayout{}, fastFileIdentity{}, false
	}
	return e.layout, headID, true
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

// valid verifies that the cached layout still matches the filesystem without spawning git,
// returning the stat identity of headPath so callers can validate HEAD without re-statting.
func (e *cachedRepoLayout) valid(absCwd string) (fastFileIdentity, bool) {
	cwdID := fastStatIdentity(absCwd)
	if !cwdID.sameFile(e.cwdID) {
		return fastFileIdentity{}, false
	}
	gitID, _ := fastLstatIdentity(e.gitEntryPath)
	if !gitID.sameFile(e.gitEntryID) {
		return fastFileIdentity{}, false
	}
	var headID fastFileIdentity
	if e.gitEntryIsDir {
		if !gitID.isDir {
			return fastFileIdentity{}, false
		}
		headID = fastStatIdentity(e.layout.headPath)
		if !headID.exists {
			return fastFileIdentity{}, false
		}
	} else {
		// Linked worktree / submodule .git file: verify size and mtime in case gitdir: was rewritten.
		if gitID.isDir || gitID.size != e.gitEntryID.size || gitID.modNano != e.gitEntryID.modNano {
			return fastFileIdentity{}, false
		}
		headID = fastStatIdentity(e.layout.headPath)
		if !headID.exists {
			return fastFileIdentity{}, false
		}
	}
	// Ensure no intermediate directory between absCwd and topLevel gained a nested .git.
	for _, dotGit := range e.intermediateDotGits {
		if _, notExist := fastLstatIdentity(dotGit); !notExist {
			return fastFileIdentity{}, false
		}
	}
	return headID, true
}

// cleanAbsFast returns cwd without allocating when it is already a clean absolute Unix path.
func cleanAbsFast(cwd string) (string, error) {
	if filepath.Separator == '/' && len(cwd) > 0 && cwd[0] == '/' {
		if len(cwd) == 1 {
			return cwd, nil
		}
		if cwd[len(cwd)-1] != '/' {
			clean := true
			for i := 1; i < len(cwd); i++ {
				if cwd[i] == '/' && cwd[i-1] == '/' {
					clean = false
					break
				}
				if cwd[i] == '.' && cwd[i-1] == '/' {
					if i+1 == len(cwd) || cwd[i+1] == '/' || (cwd[i+1] == '.' && (i+2 == len(cwd) || cwd[i+2] == '/')) {
						clean = false
						break
					}
				}
			}
			if clean {
				return cwd, nil
			}
		}
	}
	return filepath.Abs(cwd)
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
	layout, _, ok := s.repoLayoutWithHeadID(ctx, cwd)
	return layout, ok
}

func (s *Service) repoLayoutWithHeadID(ctx context.Context, cwd string) (repoLayout, fastFileIdentity, bool) {
	if cwd == "" {
		return repoLayout{}, fastFileIdentity{}, false
	}
	if hasGitEnvOverrides() {
		l, ok := probeRepoLayout(ctx, cwd)
		return l, fastFileIdentity{}, ok
	}
	absCwd, err := cleanAbsFast(cwd)
	if err != nil {
		l, ok := probeRepoLayout(ctx, cwd)
		return l, fastFileIdentity{}, ok
	}
	if layout, headID, ok := s.layouts.get(absCwd); ok {
		return layout, headID, true
	}
	// Fast negative path: outside any git repo there is no ".git" in any ancestor.
	if found, insideDotGit := hasAncestorDotGit(absCwd); !found {
		return repoLayout{}, fastFileIdentity{}, false
	} else if insideDotGit {
		l, ok := probeRepoLayout(ctx, cwd)
		return l, fastFileIdentity{}, ok
	}
	layout, ok := probeRepoLayout(ctx, cwd)
	if !ok {
		return repoLayout{}, fastFileIdentity{}, false
	}
	// Build a stat-validated cache entry.
	cwdID := fastStatIdentity(absCwd)
	gitEntryPath := filepath.Join(layout.topLevel, ".git")
	gitEntryID, _ := fastLstatIdentity(gitEntryPath)
	if cwdID.exists && gitEntryID.exists {
		var intermediateDotGits []string
		realCwd := realPath(absCwd)
		realTop := realPath(layout.topLevel)
		for d := realCwd; d != realTop; {
			intermediateDotGits = append(intermediateDotGits, filepath.Join(d, ".git"))
			parent := filepath.Dir(d)
			if parent == d {
				intermediateDotGits = nil
				break
			}
			d = parent
		}
		s.layouts.set(absCwd, &cachedRepoLayout{
			layout:              layout,
			cwdID:               cwdID,
			gitEntryPath:        gitEntryPath,
			gitEntryID:          gitEntryID,
			gitEntryIsDir:       gitEntryID.isDir,
			intermediateDotGits: intermediateDotGits,
		})
	}
	return layout, fastStatIdentity(layout.headPath), true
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
		topLevel:      topLevel,
		commonDir:     commonDir,
		gitDir:        gitDir,
		dirInRepo:     dirInRepo,
		mainRoot:      mainRoot,
		headPath:      filepath.Join(gitDir, "HEAD"),
		reftablePath:  filepath.Join(commonDir, "reftable"),
		rootAttrsPath: filepath.Join(topLevel, ".gitattributes"),
		infoAttrsPath: filepath.Join(commonDir, "info", "attributes"),
		configPath:    filepath.Join(commonDir, "config"),
		mainHeadPath:  filepath.Join(commonDir, "HEAD"),
		worktreesPath: filepath.Join(commonDir, "worktrees"),
	}, true
}

// isFilesRefBackend reports whether the repository uses Git's standard loose/packed-refs files backend.
func isFilesRefBackend(layout repoLayout) bool {
	if layout.commonDir == "" || layout.gitDir == "" {
		return false
	}
	rp := layout.reftablePath
	if rp == "" {
		rp = filepath.Join(layout.commonDir, "reftable")
	}
	return !fastStat(rp).exists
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

func readHeadPath(layout repoLayout) string {
	if layout.headPath != "" {
		return layout.headPath
	}
	return filepath.Join(layout.gitDir, "HEAD")
}

// readDirectCurrentBranch reads HEAD directly from gitDir when the files ref backend is in use.
func readDirectCurrentBranch(layout repoLayout) (branch string, ok bool) {
	if !isFilesRefBackend(layout) {
		return "", false
	}
	var buf [256]byte
	n, readOK, _ := readSmallFile(readHeadPath(layout), buf[:])
	if !readOK {
		return "", false
	}
	s := strings.TrimSpace(string(buf[:n]))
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
	var buf [256]byte
	if n, readOK, notExist := readSmallFile(loose, buf[:]); readOK {
		s := strings.TrimSpace(string(buf[:n]))
		if strings.HasPrefix(s, "ref: ") {
			// Symref: let git resolve it.
			return false, false
		}
		if isHexOID(s) {
			return true, true
		}
		return false, false
	} else if !notExist {
		return false, false
	}
	packedPath := filepath.Join(layout.commonDir, "packed-refs")
	meta := fastStat(packedPath)
	if !meta.exists {
		return false, true
	}
	if meta.size > maxDirectPackedRefsBytes {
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
	var buf [256]byte
	if n, readOK, _ := readSmallFile(filepath.Join(layout.commonDir, "refs", "remotes", "origin", "HEAD"), buf[:]); readOK {
		if branch, cut := strings.CutPrefix(strings.TrimSpace(string(buf[:n])), "ref: refs/remotes/origin/"); cut && branch != "" {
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
	var buf [256]byte
	n, readOK, _ := readSmallFile(readHeadPath(layout), buf[:])
	if !readOK {
		return "", false
	}
	s := strings.TrimSpace(string(buf[:n]))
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

type cachedHeadEntry struct {
	id       fastFileIdentity
	isRef    bool
	refName  string // e.g. "refs/heads/main"
	refPath  string // e.g. "<commonDir>/refs/heads/main"
	branch   string // e.g. "main"
	oid      string // lowercase hex when detached
}

type cachedLooseRefEntry struct {
	id      fastFileIdentity
	isSym   bool
	symRef  string
	oid     string
}

type cachedWTMeta struct {
	metaDir    string
	gitdirPath string
	headPath   string
	wtPathID   fastFileIdentity
	wtPath     string
}

type cachedWTListEntry struct {
	dirID fastFileIdentity
	items []cachedWTMeta
}

var (
	headFileCacheMu  sync.RWMutex
	headFileCache    = make(map[string]cachedHeadEntry, 32)
	looseRefCacheMu  sync.RWMutex
	looseRefCache    = make(map[string]cachedLooseRefEntry, 64)
	wtListCacheMu    sync.RWMutex
	wtListCache      = make(map[string]cachedWTListEntry, 16)
	wtGitdirCacheMu  sync.RWMutex
	wtGitdirCache    = make(map[string]struct {
		id     fastFileIdentity
		wtPath string
	}, 32)
)

func parseHeadEntry(commonDir, headFile string, id fastFileIdentity) (cachedHeadEntry, bool) {
	if id.exists {
		headFileCacheMu.RLock()
		cached, hit := headFileCache[headFile]
		headFileCacheMu.RUnlock()
		if hit && cached.id.sameVersion(id) {
			return cached, true
		}
	}
	var buf [256]byte
	n, readOK, _ := readSmallFile(headFile, buf[:])
	if !readOK {
		return cachedHeadEntry{}, false
	}
	trimmed := bytes.TrimSpace(buf[:n])
	var entry cachedHeadEntry
	entry.id = id
	if target, cut := bytes.CutPrefix(trimmed, []byte("ref: ")); cut {
		target = bytes.TrimSpace(target)
		if !bytes.HasPrefix(target, []byte("refs/")) {
			return cachedHeadEntry{}, false
		}
		refName := string(target)
		entry.isRef = true
		entry.refName = refName
		entry.refPath = filepath.Join(commonDir, filepath.FromSlash(refName))
		if bname, ok := strings.CutPrefix(refName, "refs/heads/"); ok {
			entry.branch = bname
		}
	} else {
		s := string(trimmed)
		if !isHexOID(s) {
			return cachedHeadEntry{}, false
		}
		entry.oid = strings.ToLower(s)
	}
	if id.exists && id.sameVersion(id) {
		headFileCacheMu.Lock()
		if len(headFileCache) >= 256 {
			clear(headFileCache)
		}
		headFileCache[headFile] = entry
		headFileCacheMu.Unlock()
	}
	return entry, true
}

func readLooseRefFileCached(loosePath string) (cachedLooseRefEntry, bool, bool) {
	id, notExist := fastLstatIdentity(loosePath)
	if notExist {
		return cachedLooseRefEntry{}, false, true
	}
	if id.exists && !id.isDir {
		looseRefCacheMu.RLock()
		cached, hit := looseRefCache[loosePath]
		looseRefCacheMu.RUnlock()
		if hit && cached.id.sameVersion(id) {
			return cached, true, false
		}
	}
	var buf [256]byte
	n, readOK, ne := readSmallFile(loosePath, buf[:])
	if !readOK {
		return cachedLooseRefEntry{}, false, ne
	}
	trimmed := bytes.TrimSpace(buf[:n])
	var entry cachedLooseRefEntry
	entry.id = id
	if next, cut := bytes.CutPrefix(trimmed, []byte("ref: ")); cut {
		entry.isSym = true
		entry.symRef = string(bytes.TrimSpace(next))
	} else {
		s := string(trimmed)
		if !isHexOID(s) {
			return cachedLooseRefEntry{}, false, false
		}
		entry.oid = strings.ToLower(s)
	}
	if id.exists && id.sameVersion(id) {
		looseRefCacheMu.Lock()
		if len(looseRefCache) >= 512 {
			clear(looseRefCache)
		}
		looseRefCache[loosePath] = entry
		looseRefCacheMu.Unlock()
	}
	return entry, true, false
}

func readDirectRefOIDAtPath(layout repoLayout, curRef, prejoinedPath string) (string, bool) {
	if !strings.HasPrefix(curRef, "refs/") {
		return "", false
	}
	cur := curRef
	for depth := 0; depth < 4; depth++ {
		loose := prejoinedPath
		if depth > 0 || loose == "" {
			loose = filepath.Join(layout.commonDir, filepath.FromSlash(cur))
		}
		if entry, readOK, notExist := readLooseRefFileCached(loose); readOK {
			if entry.isSym {
				cur = entry.symRef
				if !strings.HasPrefix(cur, "refs/") {
					return "", false
				}
				continue
			}
			return entry.oid, true
		} else if !notExist {
			return "", false
		}
		packedPath := filepath.Join(layout.commonDir, "packed-refs")
		meta := fastStat(packedPath)
		if !meta.exists || meta.size > maxDirectPackedRefsBytes {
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

func readDirectRefOIDUnchecked(layout repoLayout, ref string) (string, bool) {
	return readDirectRefOIDAtPath(layout, ref, "")
}

// readDirectCommitOID resolves a full hex OID, HEAD, full ref, or local branch name directly
// from .git files without spawning git. It returns ok=false for expressions (e.g. HEAD~1),
// short SHAs, or reftable repos so the caller falls back to git.
func readDirectCommitOID(layout repoLayout, ref string) (string, bool) {
	return readDirectCommitOIDWithHeadID(layout, ref, fastFileIdentity{})
}

func readDirectCommitOIDWithHeadID(layout repoLayout, ref string, headID fastFileIdentity) (string, bool) {
	if isHexOID(ref) {
		return strings.ToLower(ref), true
	}
	if !isFilesRefBackend(layout) {
		return "", false
	}
	if ref == "HEAD" {
		hp := readHeadPath(layout)
		if !headID.exists {
			headID = fastStatIdentity(hp)
		}
		entry, ok := parseHeadEntry(layout.commonDir, hp, headID)
		if !ok {
			return "", false
		}
		if entry.isRef {
			return readDirectRefOIDAtPath(layout, entry.refName, entry.refPath)
		}
		return entry.oid, true
	}
	if strings.HasPrefix(ref, "refs/") {
		return readDirectRefOIDUnchecked(layout, ref)
	}
	if strings.ContainsAny(ref, "^~:@{}\\ ") {
		return "", false
	}
	return readDirectRefOIDUnchecked(layout, "refs/heads/"+ref)
}

func readDirectHeadAndBranch(layout repoLayout, headFile string) (headOID, branch string, ok bool) {
	id := fastStatIdentity(headFile)
	entry, ok := parseHeadEntry(layout.commonDir, headFile, id)
	if !ok {
		return "", "", false
	}
	if entry.isRef {
		oid, resolved := readDirectRefOIDAtPath(layout, entry.refName, entry.refPath)
		if !resolved {
			return "", "", false
		}
		return oid, entry.branch, true
	}
	return entry.oid, "", true
}

type bareConfigEntry struct {
	meta fastFileMeta
	bare bool
}

var (
	bareConfigMu    sync.RWMutex
	bareConfigCache = make(map[string]bareConfigEntry, 16)
)

// isBareConfig reports whether commonDir/config explicitly sets bare = true,
// caching the result keyed by the config file's stat metadata.
func isBareConfig(cfgPath string) (bare bool, ok bool) {
	meta := fastStat(cfgPath)
	if !meta.exists {
		return false, false
	}
	bareConfigMu.RLock()
	cached, hit := bareConfigCache[cfgPath]
	bareConfigMu.RUnlock()
	if hit && cached.meta == meta {
		return cached.bare, true
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return false, false
	}
	isBare := false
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
			isBare = true
			break
		}
	}
	bareConfigMu.Lock()
	if len(bareConfigCache) >= 128 {
		clear(bareConfigCache)
	}
	bareConfigCache[cfgPath] = bareConfigEntry{meta: meta, bare: isBare}
	bareConfigMu.Unlock()
	return isBare, true
}

func readWorktreePathCached(gitdirPath string) (string, bool) {
	id := fastStatIdentity(gitdirPath)
	if id.exists && !id.isDir {
		wtGitdirCacheMu.RLock()
		cached, hit := wtGitdirCache[gitdirPath]
		wtGitdirCacheMu.RUnlock()
		if hit && cached.id.sameVersion(id) {
			return cached.wtPath, true
		}
	}
	var gdBuf [512]byte
	n, readOK, _ := readSmallFile(gitdirPath, gdBuf[:])
	if !readOK {
		return "", false
	}
	gd := strings.TrimSpace(string(gdBuf[:n]))
	if !filepath.IsAbs(gd) || filepath.Base(gd) != ".git" {
		return "", false
	}
	wtPath := filepath.Clean(filepath.Dir(gd))
	if id.exists && id.sameVersion(id) {
		wtGitdirCacheMu.Lock()
		if len(wtGitdirCache) >= 256 {
			clear(wtGitdirCache)
		}
		wtGitdirCache[gitdirPath] = struct {
			id     fastFileIdentity
			wtPath string
		}{id: id, wtPath: wtPath}
		wtGitdirCacheMu.Unlock()
	}
	return wtPath, true
}

// readDirectWorktrees reads the worktree list directly from .git metadata when using the
// files ref backend and standard non-bare layout, avoiding spawning `git worktree list`.
// Any unusual layout (bare repo, reftable, unborn HEAD, relative gitdir) returns ok=false
// so the caller falls back to git.
func readDirectWorktrees(layout repoLayout) ([]protocol.WorktreeEntry, bool) {
	if !isFilesRefBackend(layout) || layout.mainRoot == "" || filepath.Base(layout.commonDir) != ".git" {
		return nil, false
	}
	if len(layout.commonDir) != len(layout.mainRoot)+5 || !strings.HasPrefix(layout.commonDir, layout.mainRoot) || layout.commonDir[len(layout.mainRoot)] != filepath.Separator || layout.commonDir[len(layout.mainRoot)+1:] != ".git" {
		if filepath.Clean(layout.commonDir) != filepath.Clean(filepath.Join(layout.mainRoot, ".git")) {
			return nil, false
		}
	}
	cfgPath := layout.configPath
	if cfgPath == "" {
		cfgPath = filepath.Join(layout.commonDir, "config")
	}
	bare, ok := isBareConfig(cfgPath)
	if !ok || bare {
		return nil, false
	}
	mainHeadPath := layout.mainHeadPath
	if mainHeadPath == "" {
		mainHeadPath = filepath.Join(layout.commonDir, "HEAD")
	}
	mainHead, mainBranch, ok := readDirectHeadAndBranch(layout, mainHeadPath)
	if !ok {
		return nil, false
	}
	wtRoot := layout.worktreesPath
	if wtRoot == "" {
		wtRoot = filepath.Join(layout.commonDir, "worktrees")
	}
	dirID, notExist := fastLstatIdentity(wtRoot)
	if notExist {
		return []protocol.WorktreeEntry{{
			Path:   layout.mainRoot,
			Head:   mainHead,
			Branch: mainBranch,
			Main:   true,
		}}, true
	}
	if !dirID.exists || !dirID.isDir {
		return nil, false
	}
	var metas []cachedWTMeta
	wtListCacheMu.RLock()
	cachedList, hit := wtListCache[wtRoot]
	wtListCacheMu.RUnlock()
	if hit && cachedList.dirID.sameDirVersion(dirID) {
		metas = cachedList.items
	} else {
		dirs, err := os.ReadDir(wtRoot)
		if errors.Is(err, fs.ErrNotExist) {
			return []protocol.WorktreeEntry{{
				Path:   layout.mainRoot,
				Head:   mainHead,
				Branch: mainBranch,
				Main:   true,
			}}, true
		}
		if err != nil {
			return nil, false
		}
		metas = make([]cachedWTMeta, 0, len(dirs))
		for _, d := range dirs {
			if !d.IsDir() {
				return nil, false
			}
			metaDir := filepath.Join(wtRoot, d.Name())
			metas = append(metas, cachedWTMeta{
				metaDir:    metaDir,
				gitdirPath: filepath.Join(metaDir, "gitdir"),
				headPath:   filepath.Join(metaDir, "HEAD"),
			})
		}
		if dirID.sameDirVersion(dirID) {
			wtListCacheMu.Lock()
			if len(wtListCache) >= 64 {
				clear(wtListCache)
			}
			wtListCache[wtRoot] = cachedWTListEntry{dirID: dirID, items: metas}
			wtListCacheMu.Unlock()
		}
	}
	entries := make([]protocol.WorktreeEntry, 1, 1+len(metas))
	entries[0] = protocol.WorktreeEntry{
		Path:   layout.mainRoot,
		Head:   mainHead,
		Branch: mainBranch,
		Main:   true,
	}
	for i := range metas {
		wtPath, ok := readWorktreePathCached(metas[i].gitdirPath)
		if !ok {
			return nil, false
		}
		wtHead, wtBranch, ok := readDirectHeadAndBranch(layout, metas[i].headPath)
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
