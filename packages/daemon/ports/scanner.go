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

// workspaceMatcher pre-resolves workspace hint symlinks once so matching many listening processes avoids O(ports * workspaces) EvalSymlinks syscalls.
type workspaceMatcher struct {
	hints []WorkspaceHint
}

func newWorkspaceMatcher(hints []WorkspaceHint) workspaceMatcher {
	if len(hints) == 0 {
		return workspaceMatcher{}
	}
	resolved := make([]WorkspaceHint, 0, len(hints))
	for _, h := range hints {
		if h.Cwd == "" {
			continue
		}
		cleanWS := filepath.Clean(h.Cwd)
		if r, err := filepath.EvalSymlinks(cleanWS); err == nil {
			cleanWS = r
		}
		resolved = append(resolved, WorkspaceHint{ID: h.ID, Cwd: cleanWS})
	}
	return workspaceMatcher{hints: resolved}
}

func (m workspaceMatcher) matchResolved(cleanProc string) string {
	if cleanProc == "" || len(m.hints) == 0 {
		return ""
	}
	bestID := ""
	bestLen := 0
	for _, h := range m.hints {
		ws := h.Cwd
		if cleanProc == ws || (len(cleanProc) > len(ws) && cleanProc[len(ws)] == filepath.Separator && strings.HasPrefix(cleanProc, ws)) {
			if len(ws) > bestLen {
				bestLen = len(ws)
				bestID = h.ID
			}
		}
	}
	return bestID
}

func (m workspaceMatcher) match(processCwd string) string {
	if processCwd == "" || len(m.hints) == 0 {
		return ""
	}
	cleanProc := filepath.Clean(processCwd)
	if r, err := filepath.EvalSymlinks(cleanProc); err == nil {
		cleanProc = r
	}
	return m.matchResolved(cleanProc)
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
