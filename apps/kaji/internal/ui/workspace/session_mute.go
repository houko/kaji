package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sessionMutedGlyph marks a muted session's tab with a bell-off icon.
func sessionMutedGlyph(cx *core.Scope, item func() protocol.SessionSnapshot) core.Node {
	return core.Show{
		When: func() bool { return item().IsMuted(time.Now()) },
		Then: func(cx *core.Scope) core.Node {
			return shellkit.MutedGlyph(cx, "session-muted-"+item().ID, func() *time.Time { return item().MutedUntil })
		},
	}
}

// sessionMuteMenu is the session tab menu's mute entry: it silences this session alone while its workspace keeps notifying (Alma tab mute).
func sessionMuteMenu(cx *core.Scope, app *state.AppState, item func() protocol.SessionSnapshot) core.Node {
	id := core.Untracked(cx, item).ID
	return shellkit.MuteMenu(cx, "session-tab-mute-"+id,
		func() bool { return item().IsMuted(time.Now()) },
		func(muted bool, until *time.Time) { app.SetSessionMute(id, muted, until) })
}
