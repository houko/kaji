package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// PhoneStudio is the active host's company for the phone's pages: its roster, its missions and what is being written to them. The shell makes one for each host and keeps it while pages come and go.
type PhoneStudio struct {
	control *controlPhone
	orders  ordersPage
}

// NewPhoneStudio reads the active host's company for the lifetime of cx.
func NewPhoneStudio(cx *core.Scope, app *state.AppState) *PhoneStudio {
	s := &PhoneStudio{}
	studioGame(cx, app, s, nil)
	return s
}

// PhoneControl is the Control tab.
func PhoneControl(cx *core.Scope, _ *state.AppState, s *PhoneStudio) core.Node {
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "control-room-surface", Style: phone.Fill, Children: []core.Node{s.control.header(cx), s.control.list(cx)}}
	})
}
