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

// Agent references from the sidebar (Alma: drag a thread into the composer to mention it, Copy thread as link): a workspace row stands for its agent (state.WorkspaceAgentID).

// rowAgent returns the agent a workspace row stands for and its title.
func rowAgent(app *state.AppState, item func() protocol.Workspace) (string, string) {
	id := app.WorkspaceAgentID(item().ID)
	for _, a := range app.Agents.Get() {
		if a.ID == id {
			return id, a.Title
		}
	}
	return "", ""
}

// agentRefMenuItems are the row menu's Reference in prompt, which mentions the row's agent in the composer on screen, and Copy agent link.
func agentRefMenuItems(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, idx *sidebarIndex) core.Node {
	wsID := core.Untracked(cx, item).ID
	agentID := core.NewMemo(cx, func() string {
		return idx.summaryFor(wsID).rowAgentID
	}).Get
	return core.Show{
		When: func() bool { return agentID() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.Group([]core.Node{
				motion.MenuItem{
					TestID:   "ws-menu-reference-" + wsID,
					Icon:     lucide.AtSign,
					TextFunc: func() string { return locales.ComposerReferenceAgent(cx) },
					Disabled: func() bool { return agentID() == app.SelectedAgentID.Get() },
					OnSelect: func() { app.MentionAgent(core.Untracked(cx, agentID)) },
				},
				motion.MenuItem{
					TestID:   "ws-menu-copy-agent-link-" + wsID,
					Icon:     lucide.Link,
					TextFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
					OnSelect: func() { app.CopyAgentLink(core.Untracked(cx, agentID)) },
				},
			})
		},
	}
}

// agentDragSource lets a workspace row be dragged onto the composer, which mentions the row's agent, or onto the chat's right edge, which opens the workspace in the agent split. A short movement keeps the row's press.
func agentDragSource(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, idx *sidebarIndex, row core.Node) core.Node {
	wsID := core.Untracked(cx, item).ID
	return dragdrop.Source{
		View: core.View{
			TestID:    "ws-drag-" + wsID,
			LabelFunc: func() string { return item().Title },
			Style:     core.Style{MinWidth: core.Pt(0)},
			Children:  []core.Node{row},
		},
		Data: func() any {
			st := idx.summaryFor(wsID)
			return state.AgentRefDrag{AgentID: st.rowAgentID, Title: st.rowAgentTitle, WorkspaceID: wsID}
		},
		Preview: func(data any) core.Node {
			ref, _ := data.(state.AgentRefDrag)
			if ref.AgentID == "" {
				return splitDragPreview(cx, item().Title)
			}
			return agentDragPreview(ref.Title)
		},
	}
}

func agentDragPreview(title string) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID:    "agent-drag-preview",
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 999, BorderWidth: 1},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
			Children: []core.Node{
				theme.Icon(lucide.Bot, 12, colors.Muted),
				core.Text{Content: "@" + title, MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(240)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
			},
		}
	})
}
