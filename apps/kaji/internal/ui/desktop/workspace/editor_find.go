package workspace

import (
	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

func newEditorFind(cx *core.Scope, app *state.AppState) *workspace.EditorFind {
	f := &workspace.EditorFind{Cx: cx, App: app, Ref: &editor.Ref{}, Field: &core.Ref{}, Current: core.NewSignal(cx, -1)}
	f.Total = core.NewMemo(cx, func() int {
		if !app.PaneFindOpen.Get() {
			return 0
		}
		// The editor reports its count late in a long file and stops at 10,000.
		return countCaseInsensitiveMatches(app.OpenFileContent.Get(), workspace.FindQuery(app))
	})
	open := app.PaneFindOpen.GetUntracked()
	cx.Effect(func() {
		if now := app.PaneFindOpen.Get(); now != open {
			open = now
			// Posted so the bar is there, or gone.
			cx.Post(f.Toggled)
		}
	})
	return f
}
