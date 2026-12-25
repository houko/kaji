package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// ReturnKey says what Return does in a composer: the "Press Enter to send" setting decides on a desktop, and a software keyboard's Return always starts a line.
func ReturnKey(cx *core.Scope, app *state.AppState) func() core.SubmitBehavior {
	return func() core.SubmitBehavior {
		if cx.Env().Desktop() && app.EnterToSend.Get() {
			return core.SubmitBehaviorSubmit
		}
		return core.SubmitBehaviorNewline
	}
}
