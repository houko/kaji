package ports

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceHint lets the scanner match listening processes to their owning workspace.
type WorkspaceHint struct {
	ID  string
	Cwd string
}

type pathArena struct {
	cur []byte
}

func (a *pathArena) join(base, comp string) string {
	if base == "/" {
		need := 1 + len(comp)
		if cap(a.cur)-len(a.cur) < need {
			a.cur = make([]byte, 0, max(2048, need))
		}
		start := len(a.cur)
		a.cur = append(a.cur, '/')
		a.cur = append(a.cur, comp...)
		return unsafe.String(unsafe.SliceData(a.cur[start:]), need)
	}
	need := len(base) + 1 + len(comp)
	if cap(a.cur)-len(a.cur) < need {
		a.cur = make([]byte, 0, max(2048, need))
	}
	start := len(a.cur)
	a.cur = append(a.cur, base...)
	a.cur = append(a.cur, '/')
	a.cur = append(a.cur, comp...)
	return unsafe.String(unsafe.SliceData(a.cur[start:]), need)
}

// workspaceMatcher pre-resolves workspace hint symlinks once and indexes them by resolved path for O(depth) lookups.
type workspaceMatcher struct {
	byCwd    map[string]string
	resolver *symlinkResolver
}

func newWorkspaceMatcher(hints []WorkspaceHint) workspaceMatcher {
	return newWorkspaceMatcherWithCap(hints, len(hints)*2)
}

func newWorkspaceMatcherWithCap(hints []WorkspaceHint, cacheCap int) workspaceMatcher {
	if len(hints) == 0 {
		return workspaceMatcher{}
	}
	res := newSymlinkResolver(cacheCap)
	byCwd := make(map[string]string, len(hints))
	for _, h := range hints {
		if h.Cwd == "" {
			continue
		}
		cleanWS := res.resolve(h.Cwd, true)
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
	// resolve into m.resolver.scratch (zero alloc for leaf non-symlinks); matchResolved only reads the string synchronously.
	return m.matchResolved(m.resolver.resolve(processCwd, false))
}

type symlinkResolver struct {
	cache   map[string]string
	arena   pathArena
	scratch [512]byte
}

func newSymlinkResolver(capHint int) *symlinkResolver {
	return &symlinkResolver{cache: make(map[string]string, max(capHint, 16))}
}

func (r *symlinkResolver) resolve(path string, cacheLeaf bool) string {
	clean := filepath.Clean(path)
	if resolved, ok := r.cache[clean]; ok {
		return resolved
	}
	resolved := resolveSymlinkWithCache(clean, r.cache, &r.arena, &r.scratch, cacheLeaf)
	if cacheLeaf {
		r.cache[clean] = resolved
	}
	return resolved
}

func assignWorkspaces(ports []protocol.ListeningPort, cwds map[int]string, hints []WorkspaceHint) {
	if len(ports) == 0 || len(hints) == 0 || len(cwds) == 0 {
		return
	}
	matcher := newWorkspaceMatcherWithCap(hints, len(hints)*2+16)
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
	if len(in) == 0 {
		return make([]protocol.ListeningPort, 0)
	}
	type portKey struct {
		port int
		pid  int
		idx  int
	}
	var stackKeys [64]portKey
	var keys []portKey
	if len(in) <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]portKey, 0, len(in))
	}
	for i := range in {
		if in[i].Port > 0 {
			keys = append(keys, portKey{port: in[i].Port, pid: in[i].PID, idx: i})
		}
	}
	if len(keys) <= 1 {
		out := make([]protocol.ListeningPort, len(keys))
		if len(keys) == 1 {
			out[0] = in[keys[0].idx]
		}
		return out
	}
	// Sort lightweight 24-byte keys (with original index tiebreaker for stability) instead of swapping full ListeningPort structs.
	slices.SortFunc(keys, func(a, b portKey) int {
		if c := cmp.Compare(a.port, b.port); c != 0 {
			return c
		}
		if c := cmp.Compare(a.pid, b.pid); c != 0 {
			return c
		}
		return cmp.Compare(a.idx, b.idx)
	})
	w := 1
	for i := 1; i < len(keys); i++ {
		if keys[i].port == keys[w-1].port && keys[i].pid == keys[w-1].pid {
			continue
		}
		keys[w] = keys[i]
		w++
	}
	out := make([]protocol.ListeningPort, w)
	for i := range w {
		out[i] = in[keys[i].idx]
	}
	return out
}

// Scan discovers active local TCP listening ports and tags any that belong to known workspaces.
func Scan(ctx context.Context, hints []WorkspaceHint) []protocol.ListeningPort {
	return scanPlatform(ctx, hints)
}
