package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Session references from the sidebar (Alma: drag a thread into the composer to mention it, Copy thread as link): a workspace row stands for its session (state.WorkspaceSessionID).

// rowSession returns the session a workspace row stands for and its title.
func rowSession(app *state.AppState, item func() protocol.Workspace) (string, string) {
	id := app.WorkspaceSessionID(item().ID)
	for _, a := range app.Sessions.Get() {
		if a.ID == id {
			return id, a.Title
		}
	}
	return "", ""
}

// sessionRefMenuItems are the row menu's Reference in prompt, which mentions the row's session in the composer on screen, and Copy session link.
func sessionRefMenuItems(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, summary func() WsSessionSummary, idx *SidebarIndex) core.Node {
	wsID := core.Untracked(cx, item).ID
	sessionID := core.NewMemo(cx, func() string {
		return summary().RowSessionID
	}).Get
	return core.Show{
		When: func() bool { return sessionID() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.Group([]core.Node{
				motion.MenuItem{
					TestID:   "ws-menu-reference-" + wsID,
					Icon:     lucide.AtSign,
					TextFunc: func() string { return locales.ComposerReferenceSession(cx) },
					Disabled: func() bool { return idx.isSelectedSession(sessionID()) },
					OnSelect: func() { app.MentionSession(core.Untracked(cx, sessionID)) },
				},
				motion.MenuItem{
					TestID:   "ws-menu-copy-session-link-" + wsID,
					Icon:     lucide.Link,
					TextFunc: func() string { return locales.ComposerCopySessionLink(cx) },
					OnSelect: func() { app.CopySessionLink(core.Untracked(cx, sessionID)) },
				},
			})
		},
	}
}
