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

// MatchWorkspace finds the deepest workspace path containing processCwd.
func MatchWorkspace(processCwd string, hints []WorkspaceHint) string {
	if processCwd == "" || len(hints) == 0 {
		return ""
	}
	cleanProc := filepath.Clean(processCwd)
	if resolved, err := filepath.EvalSymlinks(cleanProc); err == nil {
		cleanProc = resolved
	}
	bestID := ""
	bestLen := 0
	for _, h := range hints {
		if h.Cwd == "" {
			continue
		}
		cleanWS := filepath.Clean(h.Cwd)
		if resolved, err := filepath.EvalSymlinks(cleanWS); err == nil {
			cleanWS = resolved
		}
		if cleanProc == cleanWS || strings.HasPrefix(cleanProc, cleanWS+string(filepath.Separator)) {
			if len(cleanWS) > bestLen {
				bestLen = len(cleanWS)
				bestID = h.ID
			}
		}
	}
	return bestID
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
