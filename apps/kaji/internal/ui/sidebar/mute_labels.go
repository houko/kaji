package sidebar

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rowMuteMenu is the row menu's mute entry for the workspace.
func rowMuteMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	id := core.Untracked(cx, item).ID
	return shellkit.MuteMenu(cx, "ws-menu-mute-"+id,
		func() bool { return item().IsMuted(time.Now()) },
		func(muted bool, until *time.Time) { app.SetWorkspaceMute(id, muted, until) })
}
