package workspace

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// composerDropTarget makes the composer take a session dragged from the sidebar as a mention, tinted while the session is over it. The sidebar row menu's Reference in prompt does the same from the keyboard.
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
			ref, ok := data.(state.SessionRefDrag)
			return ok && ref.SessionID != "" && ref.SessionID != app.SelectedSessionID.GetUntracked()
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if ref, ok := e.Data.(state.SessionRefDrag); ok {
				app.MentionSession(ref.SessionID)
			}
		},
	}
}
