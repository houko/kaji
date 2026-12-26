package company

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// HomeProjectGroupTitle names a group of the project picker.
func HomeProjectGroupTitle(cx *core.Scope, g state.HomeProjectGroup) string {
	switch g.Key {
	case "pinned":
		return locales.ShellPinned(cx)
	case "all":
		return locales.NavProjects(cx)
	case "owner-":
		return locales.HomeOtherProjects(cx)
	}
	return g.Owner
}

// MatchBranches are the branches whose names contain query, whatever its case.
func MatchBranches(branches []string, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	var result []string
	for _, b := range branches {
		if strings.Contains(strings.ToLower(b), q) {
			result = append(result, b)
		}
	}
	return result
}
