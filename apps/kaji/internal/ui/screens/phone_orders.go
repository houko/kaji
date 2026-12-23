package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// PhoneOrders is the page of the company's missions, with its operations.
func PhoneOrders(cx *core.Scope, _ *state.AppState, s *PhoneStudio) core.Node {
	return phone.PushPage(cx, s.orders.page)
}

// PhoneOrder is the page of a mission, the one ShellUIState.StudioOrder names.
func PhoneOrder(cx *core.Scope, _ *state.AppState, s *PhoneStudio, _ string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node { return s.orders.order(cx) })
}
