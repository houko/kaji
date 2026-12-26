package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
)

func StudioScreen(cx *core.Scope, app *state.AppState, leave func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return core.Untracked(cx, func() core.Node { return screens.StudioGame(cx, app, nil, leave) })
	})
}
