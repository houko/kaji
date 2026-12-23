package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneUsage is the page of what the agents use: quotas, tokens and spend, and the memory and CPU of what runs.
func PhoneUsage(cx *core.Scope, app *state.AppState) core.Node {
	tab := app.Resources.UsageTab
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return core.View{TestID: "usage-modal", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, func() string { return locales.UsageTitle(cx) }, phone.Back(cx, app),
				phone.IconButton{TestID: "usage-refresh-btn", Icon: lucide.RefreshCw, Label: func() string { return locales.UsageRefresh(cx) }, OnPress: func() { refreshUsage(app) }}),
			phone.Column("screen-usage", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
				core.View{TestID: "usage-tabs", Children: []core.Node{phone.Segments(cx, "usage-tab-", []string{state.UsageTabQuotas, state.UsageTabResources}, func(v string) string {
					if v == state.UsageTabResources {
						return locales.UsageTabResources(cx)
					}
					return locales.UsageTabQuotas(cx)
				}, func(v string) string { return v }, tab.Get, func(v string) { tab.Set(v) })}},
				core.Show{When: func() bool { return tab.Get() == state.UsageTabResources }, Then: func(cx *core.Scope) core.Node { return usageview.Resources(cx, app) }, Else: func(cx *core.Scope) core.Node { return usageQuotas(cx, app) }},
			}}),
		}}
	})
}
