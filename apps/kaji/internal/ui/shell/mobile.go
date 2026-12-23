package shell

import (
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

// mobileShell is the compact layout of the active host: three root tabs, the pages pushed over them (state.PhoneRoute) and what opens over any page. It never mounts the 3D world, whatever the size or orientation. Every page keeps clear of the safe area and the keyboard itself (phone.TabPage, phone.PushPage).
func mobileShell(cx *core.Scope, app *state.AppState) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return core.Untracked(cx, func() core.Node { return mobileHost(cx, app) })
	})
}

func mobileHost(cx *core.Scope, app *state.AppState) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	company := screens.NewPhoneStudio(cx, app)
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
			tab(state.MobileTabControl, func(cx *core.Scope) core.Node { return screens.PhoneControl(cx, app, company) }),
			tab(state.MobileTabSpaces, func(cx *core.Scope) core.Node { return sidebar.PhoneSpaces(cx, app) }),
			tab(state.MobileTabTeam, func(cx *core.Scope) core.Node { return screens.PhoneTeam(cx, app, company) }),
			core.Show{When: func() bool { return cx.Env().KeyboardHeight() == 0 }, Then: func(cx *core.Scope) core.Node { return mobileTabBar(cx, app) }},
		}}
	}
	return core.View{Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		nav.Stack(phone.Fill, func(cx *core.Scope, r state.PhoneRoute, _ func() int) base.NavPage {
			page := base.NavPage{HeaderHidden: true, Style: phone.Fill, StyleFunc: theme.Filled(colors.Background)}
			if r.Page == "" {
				page.Children = []core.Node{root(cx)}
				return page
			}
			l := phone.ProvideLevels(cx, true)
			// A page of one of the computer's sections shows a detail in its list's place, which goes first too.
			held := func() bool { return l.Open() || r.Page == state.PhoneSection && sh.PhonePartOpen() }
			page.NoPopOnBackFunc, page.NoPopOnSwipeFunc = held, held
			// The stack asks NoPopOnBackFunc after this has run, so the level closes once the press is over: https://github.com/nsgo-dev/nsgo/issues/5478
			page.OnBackPress = func() {
				if core.Untracked(cx, held) {
					cx.Post(func() {
						if !l.Back(cx) {
							sh.MobileBack()
						}
					})
				}
			}
			page.OnDismiss = func() { sh.PhonePopped(r) }
			page.Children = []core.Node{mobilePage(cx, app, company, r)}
			return page
		}),
		screens.PhoneCompose(cx, app, company), screens.PhoneHosts(cx, app),
	}}
}

// mobilePage is the page of route r. Each brings its header and its insets.
func mobilePage(cx *core.Scope, app *state.AppState, company *screens.PhoneStudio, r state.PhoneRoute) core.Node {
	switch r.Page {
	case state.PhoneThread:
		return workspace.PhoneView(cx, app)
	case state.PhonePane:
		return workspace.PhonePane(cx, app, state.PaneKind(r.ID))
	case state.PhoneThreadDetail:
		return workspace.PhoneThreadDetail(cx, app, r.ID)
	case state.PhoneContact:
		return screens.PhoneContact(cx, app, company, r.ID)
	case state.PhoneOrders:
		return screens.PhoneOrders(cx, app, company)
	case state.PhoneOrder:
		return screens.PhoneOrder(cx, app, company, r.ID)
	case state.PhoneBot:
		return screens.PhoneBot(cx, app, r.ID)
	case state.PhoneGroup:
		return screens.PhoneGroup(cx, app, r.ID)
	case state.PhoneTeamDetail:
		return screens.PhoneTeamDetail(cx, app, company, r.ID)
	case state.PhoneSettings:
		return screens.PhoneSettings(cx, app)
	case state.PhoneSettingsPage:
		return screens.PhoneSettingsPage(cx, app, r.ID)
	case state.PhoneSection:
		return screens.PhoneSection(cx, app, state.NavSection(r.ID))
	case state.PhoneSettingsDetail:
		return screens.PhoneSettingsDetail(cx, app, r.ID)
	}
	return screens.PhoneUsage(cx, app)
}

// mobileTabBar is the root pages and the compose key.
func mobileTabBar(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	tab := func(id string, icon phone.Icon, text func(*core.Scope) string, of state.MobileTab) phone.Tab {
		return phone.Tab{TestID: id, Icon: icon, Text: func() string { return text(cx) }, Selected: func() bool { return sh.MobileTab() == of }, OnPress: func() { sh.SelectMobileTab(of) }}
	}
	control := tab("tab-control", lucide.MessagesSquare, locales.TabControl, state.MobileTabControl)
	control.Waits = app.Control.Waiting
	return phone.TabBar(cx,
		phone.IconButton{TestID: "compose-key", Label: func() string { return locales.PhoneNewConversation(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { sh.OpenCompose(state.ComposeTarget{}) }},
		control,
		tab("tab-spaces", lucide.Layers, locales.NavSpaces, state.MobileTabSpaces),
		tab("tab-team", lucide.UsersRound, locales.PhoneTeam, state.MobileTabTeam),
	)
}
