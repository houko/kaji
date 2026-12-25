package ports

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceHint lets the scanner match listening processes to their owning workspace.
type WorkspaceHint struct {
	ID  string
	Cwd string
}

// workspaceMatcher pre-resolves workspace hint symlinks once and indexes them by resolved path for O(depth) lookups.
type workspaceMatcher struct {
	byCwd    map[string]string
	resolver *symlinkResolver
}

func newWorkspaceMatcher(hints []WorkspaceHint) workspaceMatcher {
	if len(hints) == 0 {
		return workspaceMatcher{}
	}
	res := newSymlinkResolver(len(hints) * 2)
	byCwd := make(map[string]string, len(hints))
	for _, h := range hints {
		if h.Cwd == "" {
			continue
		}
		cleanWS := res.resolve(h.Cwd)
		if _, exists := byCwd[cleanWS]; !exists {
			byCwd[cleanWS] = h.ID
		}
	}
	return workspaceMatcher{byCwd: byCwd, resolver: res}
}

func (m workspaceMatcher) matchResolved(cleanProc string) string {
	if cleanProc == "" || len(m.byCwd) == 0 {
		return ""
	}
	p := cleanProc
	for {
		if id, ok := m.byCwd[p]; ok {
			return id
		}
		sep := strings.LastIndexByte(p, filepath.Separator)
		if sep <= 0 {
			return ""
		}
		p = p[:sep]
	}
}

func (m workspaceMatcher) match(processCwd string) string {
	if processCwd == "" || len(m.byCwd) == 0 {
		return ""
	}
	return m.matchResolved(m.resolver.resolve(processCwd))
}

type symlinkResolver struct {
	cache map[string]string
}

func newSymlinkResolver(capHint int) *symlinkResolver {
	return &symlinkResolver{cache: make(map[string]string, max(capHint, 16))}
}

func (r *symlinkResolver) resolve(path string) string {
	clean := filepath.Clean(path)
	if resolved, ok := r.cache[clean]; ok {
		return resolved
	}
	resolved := resolveSymlinkWithCache(clean, r.cache)
	r.cache[clean] = resolved
	return resolved
}

func assignWorkspaces(ports []protocol.ListeningPort, cwds map[int]string, hints []WorkspaceHint) {
	if len(ports) == 0 || len(hints) == 0 || len(cwds) == 0 {
		return
	}
	matcher := newWorkspaceMatcher(hints)
	resolvedByCwd := make(map[string]string, len(cwds))
	for i := range ports {
		cwd, ok := cwds[ports[i].PID]
		if !ok {
			continue
		}
		ports[i].Cwd = cwd
		wsID, seen := resolvedByCwd[cwd]
		if !seen {
			wsID = matcher.match(cwd)
			resolvedByCwd[cwd] = wsID
		}
		ports[i].WorkspaceID = wsID
	}
}

// MatchWorkspace finds the deepest workspace path containing processCwd.
func MatchWorkspace(processCwd string, hints []WorkspaceHint) string {
	if processCwd == "" || len(hints) == 0 {
		return ""
	}
	return newWorkspaceMatcher(hints).match(processCwd)
}

// SortAndDedupe normalizes discovered ports in ascending port order.
func SortAndDedupe(in []protocol.ListeningPort) []protocol.ListeningPort {
	seen := make(map[[2]int]bool, len(in))
	out := make([]protocol.ListeningPort, 0, len(in))
	for _, p := range in {
		if p.Port <= 0 {
			continue
		}
		key := [2]int{p.Port, p.PID}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].PID < out[j].PID
	})
	return out
}

// Scan discovers active local TCP listening ports and tags any that belong to known workspaces.
func Scan(ctx context.Context, hints []WorkspaceHint) []protocol.ListeningPort {
	return scanPlatform(ctx, hints)
}
