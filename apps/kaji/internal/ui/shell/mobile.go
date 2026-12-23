package shell

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// mobileShell is the compact layout: the Central Control Room and the other pages of the paired computer over a tab bar. It never mounts the 3D world, whatever the size or orientation.
func mobileShell(cx *core.Scope, app *state.AppState, isCompact func() bool) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	page := func(tab state.MobileTab, content func(*core.Scope) core.Node) core.Node {
		// A page keeps its scroll and input state while another tab shows.
		active, seen := func() bool { return sh.MobileTab() == tab }, false
		return core.View{Style: phone.Fill, StyleFunc: func() core.Style {
			if !active() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{core.Show{When: func() bool { seen = seen || active(); return seen }, Then: content}}}
	}
	settings := func(cx *core.Scope) core.Node {
		dest := func(nav state.NavSection, screen func(*core.Scope, *state.AppState) core.Node) core.Node {
			return core.Show{When: func() bool { return !sh.MoreOpen.Get() && app.ActiveNav.Get().Canonical() == nav }, Then: func(cx *core.Scope) core.Node { return screen(cx, app) }}
		}
		return core.View{Style: phone.Fill, Children: []core.Node{
			core.Show{When: sh.MoreOpen.Get, Then: func(cx *core.Scope) core.Node { return screens.MoreScreen(cx, app) }},
			dest(state.NavFleet, screens.FleetScreen),
			dest(state.NavAutomations, screens.AutomationsScreen),
			dest(state.NavProjects, func(cx *core.Scope, app *state.AppState) core.Node { return screens.ProjectsScreen(cx, app, false) }),
			dest(state.NavSettings, func(cx *core.Scope, app *state.AppState) core.Node { return screens.SettingsScreen(cx, app, false) }),
		}}
	}
	return core.View{TestID: "tabbar", Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		page(state.MobileTabControl, func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavStudio }, Then: func(cx *core.Scope) core.Node { return screens.StudioTerminal(cx, app) }}
		}),
		page(state.MobileTabHome, func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, Children: []core.Node{
				core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node { return screens.PhoneHome(cx, app) }},
				core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return workspace.View{App: app, IsCompact: isCompact}
				}},
			}}
		}),
		page(state.MobileTabSpaces, func(cx *core.Scope) core.Node {
			return core.View{TestID: "spaces-surface", Style: phone.Fill, Children: []core.Node{sidebar.PhoneView(cx, app)}}
		}),
		page(state.MobileTabBots, func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return sh.MobileTab() == state.MobileTabBots }, Then: func(cx *core.Scope) core.Node { return screens.BotsScreen(cx, app) }}
		}),
		page(state.MobileTabSettings, settings),
		phone.OfflineBar(cx, app),
		core.Show{When: func() bool { return !sh.MobileBarHidden() && cx.Env().KeyboardHeight() == 0 }, Then: func(cx *core.Scope) core.Node { return mobileTabBar(cx, app) }},
		screens.PhoneComposer(cx, app), screens.PhoneBotsAdd(cx, app), mobileHosts(cx, app),
	}}
}

// mobileTabBar is the root pages and, in its last column, the compose key.
func mobileTabBar(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	column := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Height: core.Pt(52), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
	waiting := func() int { return len(app.Home.Waiting()) }
	tab := func(id string, icon func() *core.SVG, text func() string, of state.MobileTab, waits bool) core.Node {
		active := func() bool { return sh.MobileTab() == of }
		tint := func() core.Color {
			if active() {
				return colors.Text()
			}
			return colors.Faint()
		}
		style := column
		style.Gap = 2
		return base.Button{Role: core.RoleTab, TestID: id, Selected: active, LabelFunc: func() string {
			if n := waiting(); waits && n > 0 {
				return text() + ", " + locales.InboxNeedsYou(cx) + " " + strconv.Itoa(n)
			}
			return text()
		}, OnPress: func(core.PressEvent) { sh.SelectMobileTab(of) }, Style: style, Children: []core.Node{
			theme.Icon(icon, 22, tint),
			phone.Label(text, phone.TypeTab, tint, 1),
			core.Show{When: func() bool { return waits && !active() && waiting() > 0 }, Then: func(*core.Scope) core.Node {
				return core.View{TestID: id + "-waits", Style: core.Style{Position: core.Absolute, Top: core.Pt(6), Left: core.Pct(50), Margin: core.Edges{Left: 13}, Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4}, StyleFunc: theme.Filled(colors.WaitingFill)}
			}},
		}}
	}
	bots := func() bool { return sh.MobileTab() == state.MobileTabBots }
	off := func() bool { return !phone.Online(app) }
	return core.View{TestID: "tab-bar", Role: core.RoleTabList, LabelFunc: func() string { return locales.AppName(cx) }, Style: core.Style{Direction: core.Row, Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Background(), BorderColors: core.EdgeColors{Top: colors.Line()}}
	}, Children: []core.Node{
		tab("tab-control", lucide.Radio, func() string { return locales.TabControl(cx) }, state.MobileTabControl, true),
		tab("tab-home", lucide.House, func() string { return locales.NavHome(cx) }, state.MobileTabHome, true),
		tab("tab-spaces", lucide.Layers, func() string { return locales.NavSpaces(cx) }, state.MobileTabSpaces, false),
		// Bots has its own tab unless they are turned off in Settings.
		core.Show{When: app.Bots.Enabled, Then: func(cx *core.Scope) core.Node {
			return tab("tab-bots", lucide.Bot, func() string { return locales.BotsSectionTitle(cx) }, state.MobileTabBots, false)
		}},
		base.Button{TestID: "compose-key", Disabled: off, LabelFunc: func() string {
			switch sh.MobileTab() {
			case state.MobileTabControl:
				return locales.PhoneNewOrder(cx)
			case state.MobileTabBots:
				return locales.BotsSectionTitle(cx)
			}
			return locales.NewWorkspace(cx)
		}, OnPress: func(core.PressEvent) { sh.ComposeOpen.Set(true) }, Style: column, StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}}
		}, Children: []core.Node{core.View{Style: core.Style{Width: core.Pt(52), Height: core.Pt(40), CornerRadius: 8, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			if off() {
				return core.Style{Background: colors.Inset()}
			}
			return core.Style{Background: colors.Raised()}
		}, Children: []core.Node{theme.IconOf(func() *core.SVG {
			if bots() {
				return lucide.Plus()
			}
			return lucide.SquarePen()
		}, 21, func() core.Color {
			if off() {
				return colors.Disabled()
			}
			return colors.Text()
		})}}}},
	}}
}

// mobileHosts lists the paired computers over any page, and adds one.
func mobileHosts(cx *core.Scope, app *state.AppState) core.Node {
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
				}}, phone.Hairline(cx, 51)}
			}),
			phone.ActionRow{TestID: "hosts-add", Icon: lucide.Plus, Text: func() string { return locales.PhoneAddComputer(cx) }, Push: true, OnPress: func() { open.Set(false); app.OpenAddHost() }},
		}},
	}}
}

// hostSelection only shows saved computers. Projects and orders appear once the phone has a host, and are always read from that daemon.
func hostSelection(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	any := func() bool { return len(app.Hosts.Get()) > 0 }
	add := func() { app.AddHostOpen.Set(true) }
	return core.View{TestID: "campus-pair", Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		core.View{Style: core.Style{MinHeight: core.Pt(58), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.PhoneComputers(cx) }, Style: phone.TypeTitle, StyleFunc: theme.Colored(colors.Text)},
		}},
		core.Show{When: any, Then: func(cx *core.Scope) core.Node {
			return phone.Column("campus-hosts", core.View{Children: []core.Node{core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
				return core.Group{phone.ActionRow{TestID: "connect-" + item().ID, Icon: lucide.Monitor, Text: func() string { return item().Name }, Value: func() string { return locales.HostConnect(cx) }, Push: true, OnPress: func() { h := item(); go app.ConnectHost(h) }}, phone.Hairline(cx, 51)}
			})}})
		}, Else: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 14, Padding: core.All(32)}), Children: []core.Node{
				theme.Icon(lucide.MonitorSmartphone, 40, colors.Faint),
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
