package workspace

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentMutedGlyph marks a muted agent's tab with a bell-off icon.
func agentMutedGlyph(cx *core.Scope, item func() protocol.AgentSnapshot) core.Node {
	return core.Show{
		When: func() bool { return item().IsMuted(time.Now()) },
		Then: func(cx *core.Scope) core.Node {
			return shellkit.MutedGlyph(cx, "agent-muted-"+item().ID, func() *time.Time { return item().MutedUntil })
		},
	}
}

// agentMuteMenu is the agent tab menu's mute entry: it silences this agent alone while its workspace keeps notifying (Alma tab mute).
func agentMuteMenu(cx *core.Scope, app *state.AppState, item func() protocol.AgentSnapshot) core.Node {
	id := core.Untracked(cx, item).ID
	return shellkit.MuteMenu(cx, "agent-tab-mute-"+id,
		func() bool { return item().IsMuted(time.Now()) },
		func(muted bool, until *time.Time) { app.SetAgentMute(id, muted, until) })
}
