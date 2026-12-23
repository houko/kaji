package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneHosts lists the paired computers over any page while ShellUIState.HostsOpen, and adds one.
func PhoneHosts(cx *core.Scope, app *state.AppState) core.Node {
	open := app.Shell.HostsOpen
	return phone.Sheet{TestID: "hosts-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: func() string { return locales.PhoneComputers(cx) }, Children: []core.Node{
		core.View{Children: []core.Node{
			core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
				current := func() bool { return item().ID == app.ActiveHostID.Get() }
				return core.Group{phone.ActionRow{TestID: "home-host-" + item().ID, Icon: lucide.Monitor, Text: func() string {
					if name := item().Name; name != "" {
						return name
					}
					return item().ID
				}, Value: func() string {
					if current() && !phone.Online(app) {
						return locales.HomeHostOffline(cx)
					}
					return ""
				}, Checked: current, OnPress: func() {
					h := item()
					open.Set(false)
					if h.ID != app.ActiveHostID.GetUntracked() {
						go app.ConnectHost(h)
					}
				}}, phone.Hairline(cx, 50)}
			}),
			phone.ActionRow{TestID: "hosts-add", Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, Push: true, OnPress: func() { open.Set(false); app.OpenAddHost() }},
		}},
	}}
}

// PhoneNoHost is the phone without a computer it reads from: the saved ones, and what pairs another.
func PhoneNoHost(cx *core.Scope, app *state.AppState) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node { return hostSelection(cx, app) })
}

func hostSelection(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	any := func() bool { return len(app.Hosts.Get()) > 0 }
	add := func() { app.AddHostOpen.Set(true) }
	return core.View{TestID: "campus-pair", Style: phone.Fill, StyleFunc: ui.Filled(colors.Background), Children: []core.Node{
		core.View{Style: core.Style{MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.PhoneComputers(cx) }, Style: phone.TypeTitle, StyleFunc: ui.Colored(colors.Text)},
		}},
		core.Show{When: any, Then: func(cx *core.Scope) core.Node {
			return phone.Column("campus-hosts", core.View{Children: []core.Node{core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
				return core.Group{phone.ActionRow{TestID: "connect-" + item().ID, Icon: lucide.Monitor, Text: func() string { return item().Name }, Value: func() string { return locales.HostConnect(cx) }, Push: true, OnPress: func() { h := item(); go app.ConnectHost(h) }}, phone.Hairline(cx, 50)}
			})}})
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 14, Padding: core.All(32)}), Children: []core.Node{
				ui.Icon(lucide.MonitorSmartphone, 40, colors.Faint),
				phone.Label(func() string { return locales.StudioOnHost(cx) }, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(300)}), colors.Muted, 0),
			}}
		}},
		core.View{Style: core.Style{Gap: 8, Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset, Bottom: 16}, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Show{When: cx.Env().CanScanCode, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					phone.Button{TestID: "campus-scan-host", Kind: phone.Primary, Icon: lucide.QrCode, Text: func() string { return locales.SettingsPairingScan(cx) }, OnPress: app.OpenAddHost},
					phone.Button{TestID: "campus-add-host", Icon: lucide.Link, Text: func() string { return locales.HostMethodPairing(cx) }, OnPress: add},
				}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "campus-add-host", Kind: phone.Primary, Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, OnPress: add}
			}},
		}},
	}}
}
