//go:build (darwin || linux) && !js

package autoreview

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const maxResolvedDirCache = 1024

type dirCheck struct {
	path string
	dev  uint64
	ino  uint64
	mode uint32
}

type cachedDirEntry struct {
	resolved string
	checks   []dirCheck
}

type cachedRootEntry struct {
	resolved string
	dev      uint64
	ino      uint64
	mode     uint32
}

type resolvedDirCache struct {
	mu      sync.RWMutex
	entries map[string]*cachedDirEntry
	roots   map[string]*cachedRootEntry
}

var dirCache resolvedDirCache

func (c *resolvedDirCache) get(dir string) (string, bool) {
	c.mu.RLock()
	e := c.entries[dir]
	c.mu.RUnlock()
	if e == nil {
		return "", false
	}
	if !e.valid() {
		c.mu.Lock()
		if c.entries[dir] == e {
			delete(c.entries, dir)
		}
		c.mu.Unlock()
		return "", false
	}
	return e.resolved, true
}

func (c *resolvedDirCache) set(dir string, e *cachedDirEntry) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*cachedDirEntry, 32)
	} else if len(c.entries) >= maxResolvedDirCache {
		clear(c.entries)
	}
	c.entries[dir] = e
	c.mu.Unlock()
}

func (c *resolvedDirCache) getRoot(cleanRoot string) (string, bool) {
	c.mu.RLock()
	e := c.roots[cleanRoot]
	c.mu.RUnlock()
	if e == nil {
		return "", false
	}
	var st unix.Stat_t
	if err := unix.Lstat(cleanRoot, &st); err != nil ||
		uint64(st.Dev) != e.dev || uint64(st.Ino) != e.ino || uint32(st.Mode&unix.S_IFMT) != e.mode {
		c.mu.Lock()
		if c.roots[cleanRoot] == e {
			delete(c.roots, cleanRoot)
		}
		c.mu.Unlock()
		return "", false
	}
	if e.resolved != cleanRoot {
		var rst unix.Stat_t
		if err := unix.Stat(e.resolved, &rst); err != nil ||
			uint64(rst.Dev) != e.dev || uint64(rst.Ino) != e.ino {
			c.mu.Lock()
			if c.roots[cleanRoot] == e {
				delete(c.roots, cleanRoot)
			}
			c.mu.Unlock()
			return "", false
		}
	}
	return e.resolved, true
}

func (c *resolvedDirCache) setRoot(cleanRoot, resolved string, st *unix.Stat_t) {
	c.mu.Lock()
	if c.roots == nil {
		c.roots = make(map[string]*cachedRootEntry, 16)
	} else if len(c.roots) >= maxResolvedDirCache {
		clear(c.roots)
	}
	c.roots[cleanRoot] = &cachedRootEntry{
		resolved: resolved,
		dev:      uint64(st.Dev),
		ino:      uint64(st.Ino),
		mode:     uint32(st.Mode & unix.S_IFMT),
	}
	c.mu.Unlock()
}

// resolveRootCached resolves a clean absolute root directory, validating its inode on cache hit.
func resolveRootCached(cleanRoot string) string {
	if resolved, ok := dirCache.getRoot(cleanRoot); ok {
		return resolved
	}
	var st unix.Stat_t
	if err := unix.Lstat(cleanRoot, &st); err == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
		if resolved, err := filepath.EvalSymlinks(cleanRoot); err == nil {
			dirCache.setRoot(cleanRoot, resolved, &st)
			return resolved
		}
	}
	return resolvePathFallback(cleanRoot)
}

// resolvePathWithinRoot resolves p relative to a single root without re-walking system ancestors above root.
// If p is syntactically inside root and every path component strictly below root is a verified non-symlink
// (via unix.Lstat), then by induction resolvePath(p) == resolvedRoot + rel. Any symlink below root falls
// back to full resolvePath(p).
func resolvePathWithinRoot(cleanP, cleanRoot string) (realP, realRoot string, ok bool) {
	if len(cleanP) == 0 || cleanP[0] != '/' || len(cleanRoot) == 0 || cleanRoot[0] != '/' {
		return "", "", false
	}
	if !pathWithinCleanAbs(cleanRoot, cleanP) {
		return "", "", false
	}
	// Require exact prefix match on the raw bytes so case-different spellings fall back to EvalSymlinks.
	if !strings.HasPrefix(cleanP, cleanRoot) {
		return "", "", false
	}
	realRoot = resolveRootCached(cleanRoot)
	if len(cleanP) == len(cleanRoot) {
		return realRoot, realRoot, true
	}
	// Walk every path component strictly below cleanRoot using lstat to guarantee none is a symlink.
	pos := len(cleanRoot)
	if cleanRoot != "/" {
		pos++ // skip '/'
	}
	var st unix.Stat_t
	for pos < len(cleanP) {
		slash := strings.IndexByte(cleanP[pos:], '/')
		var end int
		isLeaf := slash < 0
		if isLeaf {
			end = len(cleanP)
		} else {
			end = pos + slash
		}
		err := unix.Lstat(cleanP[:end], &st)
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				// Non-existent suffix: no symlink exists at or below this component.
				break
			}
			return "", "", false
		}
		ftype := st.Mode & unix.S_IFMT
		if ftype == unix.S_IFLNK {
			return "", "", false
		}
		if !isLeaf && ftype != unix.S_IFDIR {
			return "", "", false
		}
		if isLeaf {
			break
		}
		pos = end + 1
	}
	if realRoot == cleanRoot {
		return cleanP, realRoot, true
	}
	suffix := cleanP[len(cleanRoot):]
	if realRoot == "/" && len(suffix) > 0 && suffix[0] == '/' {
		return suffix, realRoot, true
	}
	return realRoot + suffix, realRoot, true
}

// valid verifies that every directory along the cached path still has the same
// device, inode, and file type (so replacing any component with a symlink or
// moving an ancestor directory invalidates the entry immediately).
func (e *cachedDirEntry) valid() bool {
	var st unix.Stat_t
	for i := range e.checks {
		ch := &e.checks[i]
		if err := unix.Lstat(ch.path, &st); err != nil {
			return false
		}
		if uint64(st.Dev) != ch.dev || uint64(st.Ino) != ch.ino || uint32(st.Mode&unix.S_IFMT) != ch.mode {
			return false
		}
	}
	return true
}

func buildDirChecks(cleanDir string) ([]dirCheck, bool) {
	if cleanDir == "" || cleanDir[0] != '/' {
		return nil, false
	}
	var checks []dirCheck
	var st unix.Stat_t
	// Walk from deepest component up to "/", recording every component's lstat identity.
	cur := cleanDir
	for {
		if err := unix.Lstat(cur, &st); err != nil {
			return nil, false
		}
		checks = append(checks, dirCheck{
			path: cur,
			dev:  uint64(st.Dev),
			ino:  uint64(st.Ino),
			mode: uint32(st.Mode & unix.S_IFMT),
		})
		if cur == "/" {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return checks, true
}

// resolvePathPlatform resolves symlinks in the longest existing prefix of a clean path,
// using a stat-validated directory cache to avoid repeated filepath.EvalSymlinks walks.
func resolvePathPlatform(p string) string {
	if p == "" || p[0] != '/' {
		return resolvePathFallback(p)
	}
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err == nil {
		ftype := st.Mode & unix.S_IFMT
		if ftype == unix.S_IFDIR {
			if resolved, ok := dirCache.get(p); ok {
				return resolved
			}
			resolved, err := filepath.EvalSymlinks(p)
			if err != nil {
				return resolvePathFallback(p)
			}
			if checks, ok := buildDirChecks(p); ok {
				dirCache.set(p, &cachedDirEntry{resolved: resolved, checks: checks})
			}
			return resolved
		}
		if ftype != unix.S_IFLNK {
			// Regular file (or non-symlink node): canonical path is resolve(dir) + "/" + base.
			dir := filepath.Dir(p)
			base := filepath.Base(p)
			resolvedDir := resolveExistingDir(dir)
			if resolvedDir == "/" {
				return "/" + base
			}
			return resolvedDir + "/" + base
		}
		// Leaf itself is a symlink: resolve through EvalSymlinks.
		return resolvePathFallback(p)
	}

	// Path does not exist yet: walk up to the longest existing directory prefix.
	rest := filepath.Base(p)
	cur := filepath.Dir(p)
	for cur != "/" && cur != "." {
		if err := unix.Lstat(cur, &st); err == nil {
			ftype := st.Mode & unix.S_IFMT
			if ftype == unix.S_IFDIR {
				resolvedDir := resolveExistingDir(cur)
				return resolvedDir + "/" + rest
			}
			// Existing non-dir (e.g. symlink): let fallback resolve it.
			resolved := resolvePathFallback(cur)
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Base(cur) + "/" + rest
		cur = parent
	}
	return resolvePathFallback(p)
}

func resolveExistingDir(dir string) string {
	if resolved, ok := dirCache.get(dir); ok {
		return resolved
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return resolvePathFallback(dir)
	}
	if checks, ok := buildDirChecks(dir); ok {
		dirCache.set(dir, &cachedDirEntry{resolved: resolved, checks: checks})
	}
	return resolved
}
