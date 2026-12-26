package sidebar

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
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
		return summary().rowSessionID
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

// sessionDragSource lets a workspace row be dragged onto the composer, which mentions the row's session, or onto the chat's right edge, which opens the workspace in the session split. A short movement keeps the row's press.
func sessionDragSource(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, summary func() WsSessionSummary, dragging func(bool), row core.Node) core.Node {
	wsID := core.Untracked(cx, item).ID
	return dragdrop.Source{
		View: core.View{
			TestID:    "ws-drag-" + wsID,
			LabelFunc: func() string { return item().Title },
			Style:     core.Style{MinWidth: core.Pt(0)},
			Children:  []core.Node{row},
		},
		OnStart: func(any) { dragging(true) },
		OnEnd:   func(dragdrop.Result) { dragging(false) },
		Data: func() any {
			st := summary()
			return state.SessionRefDrag{SessionID: st.rowSessionID, Title: st.rowSessionTitle, WorkspaceID: wsID}
		},
		Preview: func(data any) core.Node {
			ref, _ := data.(state.SessionRefDrag)
			if ref.SessionID == "" {
				return splitDragPreview(cx, item().Title)
			}
			return sessionDragPreview(ref.Title)
		},
	}
}

func sessionDragPreview(title string) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID:    "session-drag-preview",
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 999, BorderWidth: 1},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
			Children: []core.Node{
				theme.Icon(lucide.Bot, 12, colors.Muted),
				core.Text{Content: "@" + title, MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(240)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			},
		}
	})
}
