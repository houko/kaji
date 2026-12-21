//go:build !js

package files

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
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
	entry        protocol.FileEntry
	tier         int
	segmentIndex int
	offset       int
	fuzzy        int
	depth        int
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
	var ranked []rankedEntry
	if _, err := walkWorkspace(context.Background(), absRoot, func(rel string, d os.DirEntry) error {
		r, ok := rankPath(q, rel)
		if !ok {
			return nil
		}
		e := protocol.FileEntry{Name: d.Name(), Path: rel, IsDir: d.IsDir()}
		if info, ierr := d.Info(); ierr == nil {
			e.Size = info.Size()
			e.ModTime = info.ModTime().UTC()
		}
		r.entry = e
		ranked = append(ranked, r)
		return nil
	}); err != nil {
		return nil, err
	}
	sort.Slice(ranked, func(i, j int) bool { return lessRank(ranked[i], ranked[j]) })
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]protocol.FileEntry, len(ranked))
	for i, r := range ranked {
		out[i] = r.entry
	}
	return out, nil
}

// walkWorkspace calls fn with the slash-separated relative path of every entry under absRoot, skipping Git-ignored paths and the directories IsSkippedDir names, the shared walk of filename and content search. It stops after searchMaxVisited entries, reporting capped, and when ctx ends; fn may return filepath.SkipDir or filepath.SkipAll as a WalkDir callback does.
func walkWorkspace(ctx context.Context, absRoot string, fn func(rel string, d os.DirEntry) error) (capped bool, err error) {
	ignored := GitIgnoredPaths(absRoot)
	visited := 0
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
		rel := filepath.ToSlash(strings.TrimPrefix(path, absRoot+string(filepath.Separator)))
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

func rankPath(q, rel string) (rankedEntry, bool) {
	lower := strings.ToLower(rel)
	segments := strings.Split(lower, "/")
	r := rankedEntry{segmentIndex: noMatch, offset: noMatch, fuzzy: noMatch, depth: len(segments)}
	offset := strings.Index(lower, q)
	if offset >= 0 {
		r.offset = offset
	}
	if f, ok := fuzzySubsequence(q, segments[len(segments)-1]); ok {
		r.fuzzy = f
	}
	for tier, match := range []func(string) bool{
		func(seg string) bool { return seg == q },
		func(seg string) bool { return strings.HasPrefix(seg, q) },
		func(seg string) bool { return strings.Contains(seg, q) },
	} {
		for i, seg := range segments {
			if match(seg) {
				r.tier = tier
				r.segmentIndex = i
				return r, true
			}
		}
	}
	if offset >= 0 {
		r.tier = 3
		return r, true
	}
	if r.fuzzy != noMatch {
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
	case a.entry.IsDir != b.entry.IsDir:
		return a.entry.IsDir
	default:
		return a.entry.Path < b.entry.Path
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

// GitIgnoredPaths lists untracked ignored files and directories (directories without their trailing slash), empty outside a Git work tree.
func GitIgnoredPaths(absRoot string) map[string]bool {
	out := make(map[string]bool)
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
	for _, p := range strings.Split(stdout.String(), "\x00") {
		p = strings.TrimSuffix(p, "/")
		if p != "" {
			out[p] = true
		}
	}
	return out
}

// IsSkippedDir reports directory names (dependencies, build output, VCS metadata) that workspace walks never descend into.
func IsSkippedDir(name string) bool { return searchSkippedDirs[name] }
