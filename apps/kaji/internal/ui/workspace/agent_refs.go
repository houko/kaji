package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// agentRefSuggestions is how many agents the composer's @ suggestions show.
const agentRefSuggestions = 8

// agentRefSuggestion is an @ suggestion row for an agent: its workspace, or its host for an agent on a connected host, with archived agents marked.
func agentRefSuggestion(cx *core.Scope, a state.AgentRefCandidate) chat.Suggestion {
	icon, detail := lucide.Bot, a.Detail
	if a.Remote {
		icon = lucide.Server
	}
	if a.Archived {
		if !a.Remote {
			icon = lucide.Archive
		}
		detail = locales.ComposerAgentRefArchived(cx)
		if a.Detail != "" {
			detail += " · " + a.Detail
		}
	}
	return chat.Suggestion{
		SuggestItem: base.SuggestItem{
			ID:     "agent:" + a.Ref,
			Label:  "@" + a.Title,
			Detail: detail,
			Insert: state.AgentMention(a.Ref) + " ",
		},
		Icon: icon,
	}
}

// composerDropTarget makes the composer take an agent dragged from the sidebar as a mention, tinted while the agent is over it. The sidebar row menu's Reference in prompt does the same from the keyboard.
func composerDropTarget(cx *core.Scope, app *state.AppState, view core.View) core.Node {
	colors := ui.ColorsOf(cx)
	over := core.NewSignal(cx, false)
	view.TestID = "composer-drop"
	style := view.StyleFunc
	view.StyleFunc = func() core.Style {
		var st core.Style
		if style != nil {
			st = style()
		}
		if over.Get() {
			st.CornerRadius = 14
			st.Background = ui.Alpha(colors.Accent(), 0.12)
		}
		return st
	}
	return dragdrop.Target{
		View: view,
		Accept: func(data any) bool {
			ref, ok := data.(state.AgentRefDrag)
			return ok && ref.AgentID != "" && ref.AgentID != app.SelectedAgentID.GetUntracked()
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if ref, ok := e.Data.(state.AgentRefDrag); ok {
				app.MentionAgent(ref.AgentID)
			}
		},
	}
}
