package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SessionFolderAction says what leads to the worktree of f, which may have a workspace already.
func SessionFolderAction(cx *core.Scope, f state.SessionFolder) string {
	if f.WorkspaceID != "" {
		return locales.SessionFolderGo(cx)
	}
	return locales.SessionFolderOpen(cx)
}
