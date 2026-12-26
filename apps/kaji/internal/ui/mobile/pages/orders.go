package pages

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
)

// PhoneOrders is the page of the company's missions, with its operations.
func PhoneOrders(cx *core.Scope, _ *state.AppState, s *orderui.PhoneStudio) core.Node {
	return phone.ListPage(cx, s.Orders.Page)
}

// PhoneOrder is the page of a mission, the one ShellUIState.StudioOrder names.
func PhoneOrder(cx *core.Scope, _ *state.AppState, s *orderui.PhoneStudio, _ string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node { return s.Orders.Order(cx) })
}
