// Package mobile is the compact layout of the app: its own navigation and the screens to see, approve, dispatch and be notified from a phone. It stands on what it shares with the desktop layout, including state and hostview. Only the layout selector imports mobile.
package mobile

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	mobilepages "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/pages"
	spaceui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/spaces"
	threadui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile/thread"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// Shell is the compact layout of the active host: four root tabs, the pages pushed over them (state.PhoneRoute) and what opens over any page. It never mounts the 3D world, whatever the size or orientation. Every page keeps clear of the safe area and the keyboard itself (phone.TabPage, phone.PushPage).
func Shell(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveHostID.Get() == "" }, Then: func(cx *core.Scope) core.Node { return mobilepages.PhoneNoHost(cx, app) }, Else: func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			app.ActiveHostID.Get()
			return core.Untracked(cx, func() core.Node { return hostShell(cx, app) })
		})
	}}
}

func hostShell(cx *core.Scope, app *state.AppState) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	company := mobilepages.NewPhoneStudio(cx, app)
	// The zero route is the root.
	routes := func() []state.PhoneRoute { return append([]state.PhoneRoute{{}}, sh.PhoneRoutes()...) }
	nav := base.NewNav(cx, core.Untracked(cx, routes)...)
	cx.Effect(func() {
		to := routes()
		cx.Untrack(func() { nav.SetRoutesKeeping(state.PhoneRoute.Same, to...) })
	})

	// Back closes what the tab has open in its own place, then goes from another tab to Control, where it is the system's. The pages over a tab are the stack's to pop.
	levels := map[state.MobileTab]*phone.Levels{}
	open := func() bool {
		l := levels[sh.MobileTab()]
		return l != nil && l.Open()
	}
	cx.OnBackPressWith(func() bool {
		if l := levels[core.Untracked(cx, sh.MobileTab)]; l != nil && l.Back(cx) {
			return true
		}
		return sh.MobileBack()
	}, core.BackOptions{Takes: func() bool {
		return core.Untracked(cx, func() bool { return len(sh.PhoneRoutes()) == 0 && (open() || sh.MobileBackTakes()) })
	}})

	tab := func(id state.MobileTab, content func(*core.Scope) core.Node) core.Node {
		// A page keeps its scroll and input state while another tab shows.
		active, seen := func() bool { return sh.MobileTab() == id }, false
		return core.View{Style: phone.Fill, StyleFunc: func() core.Style {
			if !active() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{core.Show{When: func() bool { seen = seen || active(); return seen }, Then: func(cx *core.Scope) core.Node {
			levels[id] = phone.ProvideLevels(cx, false)
			return content(cx)
		}}}}
	}
	root := func(cx *core.Scope) core.Node {
		return core.View{TestID: "tabbar", Style: phone.Fill, Children: []core.Node{
			tab(state.MobileTabControl, func(cx *core.Scope) core.Node { return mobilepages.PhoneControl(cx, app, company) }),
			tab(state.MobileTabSpaces, func(cx *core.Scope) core.Node { return spaceui.PhoneSpaces(cx, app) }),
			tab(state.MobileTabHosts, func(cx *core.Scope) core.Node { return hostsTab(cx, app) }),
			tab(state.MobileTabTeam, func(cx *core.Scope) core.Node { return mobilepages.PhoneTeam(cx, app, company) }),
			core.Show{When: func() bool { return cx.Env().KeyboardHeight() == 0 }, Then: func(cx *core.Scope) core.Node { return tabBar(cx, app) }},
		}}
	}
	return core.View{Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		nav.Stack(phone.Fill, func(cx *core.Scope, r state.PhoneRoute, _ func() int) base.NavPage {
			p := base.NavPage{HeaderHidden: true, Style: phone.Fill, StyleFunc: theme.Filled(colors.Background)}
			if r.Page == "" {
				p.Children = []core.Node{root(cx)}
				return p
			}
			l := phone.ProvideLevels(cx, true)
			// A page of one of the computer's sections shows a detail in its list's place, which goes first too.
			held := func() bool { return l.Open() || r.Page == state.PhoneSection && sh.PhonePartOpen() }
			p.NoPopOnBackFunc, p.NoPopOnSwipeFunc = held, held
			// The stack asks NoPopOnBackFunc after this has run, so the level closes once the press is over: https://github.com/nsgo-dev/nsgo/issues/5478
			p.OnBackPress = func() {
				if core.Untracked(cx, held) {
					cx.Post(func() {
						if !l.Back(cx) {
							sh.MobileBack()
						}
					})
				}
			}
			p.OnDismiss = func() { sh.PhonePopped(r) }
			p.Children = []core.Node{page(cx, app, company, r)}
			return p
		}),
		mobilepages.PhoneCompose(cx, app, company), mobilepages.PhoneHosts(cx, app),
	}}
}

// page is the page of route r. Each brings its header and its insets.
func page(cx *core.Scope, app *state.AppState, company *orderui.PhoneStudio, r state.PhoneRoute) core.Node {
	switch r.Page {
	case state.PhoneThread:
		return threadui.PhoneView(cx, app)
	case state.PhonePane:
		return threadui.PhonePane(cx, app, state.PaneKind(r.ID))
	case state.PhoneThreadDetail:
		return threadui.PhoneThreadDetail(cx, app, r.ID)
	case state.PhoneContact:
		return mobilepages.PhoneContact(cx, app, company, r.ID)
	case state.PhoneOrders:
		return mobilepages.PhoneOrders(cx, app, company)
	case state.PhoneOrder:
		return mobilepages.PhoneOrder(cx, app, company, r.ID)
	case state.PhoneBot:
		return mobilepages.PhoneBot(cx, app, r.ID)
	case state.PhoneGroup:
		return mobilepages.PhoneGroup(cx, app, r.ID)
	case state.PhoneTeamDetail:
		return mobilepages.PhoneTeamDetail(cx, app, company, r.ID)
	case state.PhoneSettings:
		return mobilepages.PhoneSettings(cx, app)
	case state.PhoneSettingsPage:
		return mobilepages.PhoneSettingsPage(cx, app, r.ID)
	case state.PhoneSection:
		return mobilepages.PhoneSection(cx, app, state.NavSection(r.ID))
	case state.PhoneHost:
		return hostPage(cx, app, r.ID)
	case state.PhoneNotifications:
		return notificationsPage(cx, app)
	case state.PhoneSettingsDetail:
		return mobilepages.PhoneSettingsDetail(cx, app, r.ID)
	}
	return mobilepages.PhoneUsage(cx, app)
}

// tabBar is the root pages and the compose key.
func tabBar(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	tab := func(id string, icon phone.Icon, text func(*core.Scope) string, of state.MobileTab) phone.Tab {
		return phone.Tab{TestID: id, Icon: icon, Text: func() string { return text(cx) }, Selected: func() bool { return sh.MobileTab() == of }, OnPress: func() { sh.SelectMobileTab(of) }}
	}
	control := tab("tab-control", lucide.MessagesSquare, locales.TabControl, state.MobileTabControl)
	control.Waits = app.Control.Waiting
	hosts := tab("tab-hosts", lucide.Server, locales.SettingsHosts, state.MobileTabHosts)
	hosts.Waits = func() int {
		if app.Resources.Notice() != nil {
			return 1
		}
		return 0
	}
	return phone.TabBar(cx,
		phone.IconButton{TestID: "compose-key", Label: func() string { return locales.PhoneNewConversation(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { sh.OpenCompose(state.ComposeTarget{}) }},
		control,
		tab("tab-spaces", lucide.Layers, locales.NavSpaces, state.MobileTabSpaces),
		hosts,
		tab("tab-team", lucide.UsersRound, locales.PhoneTeam, state.MobileTabTeam),
	)
}
