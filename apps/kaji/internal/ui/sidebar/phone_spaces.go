package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// PhoneSpaces is the Spaces tab.
func PhoneSpaces(cx *core.Scope, app *state.AppState) core.Node {
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "spaces-surface", Style: phone.Fill, Children: []core.Node{PhoneView(cx, app)}}
	})
}
