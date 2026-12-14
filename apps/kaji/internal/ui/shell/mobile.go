package shell

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// mobileShell is the compact (phone) layout: Home, Spaces, Bots and Settings under the platform's tab bar (UITabBar on iOS, the bottom navigation on Android, a drawn bar elsewhere). Home holds the workspace that opens from any tab, which hides the bar; Settings holds its list, which also opens Usage, Projects, Fleet and Automations, and the pages it opens. New work starts from the ＋ in Home's and Spaces' headers, as a compose button, rather than from a tab.
func mobileShell(cx *core.Scope, app *state.AppState, isCompact func() bool) core.Node {
	needsYou := func() mobile.TabBadge {
		if n := len(app.Home.Waiting()); n > 0 {
			return mobile.TabBadge{Text: strconv.Itoa(n)}
		}
		return mobile.TabBadge{}
	}
	fill := core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	// Bots has its own tab unless they are turned off in Settings; the bar is built again when that changes.
	return core.Show{
		When: app.Bots.Enabled,
		Then: func(cx *core.Scope) core.Node { return mobileTabShell(cx, app, isCompact, needsYou, fill, true) },
		Else: func(cx *core.Scope) core.Node { return mobileTabShell(cx, app, isCompact, needsYou, fill, false) },
	}
}

// mobileTabShell is the tab bar and its pages, with or without Bots.
func mobileTabShell(cx *core.Scope, app *state.AppState, isCompact func() bool, needsYou func() mobile.TabBadge, fill core.Style, bots bool) core.Node {
	sh := app.Shell
	tabs := []state.MobileTab{state.MobileTabHome, state.MobileTabSpaces, state.MobileTabBots, state.MobileTabSettings}
	if !bots {
		tabs = slices.Delete(tabs, 2, 3)
	}
	selected := func() int { return slices.Index(tabs, sh.MobileTab()) }
	shellTabs := []ui.ShellTab{
		{
			TestID: "tab-home", TextFunc: func() string { return locales.NavHome(cx) }, Icon: lucide.House, SystemIcon: "house", Badge: needsYou,
			Content: func(cx *core.Scope) core.Node {
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node { return screens.HomeScreen(cx, app) }},
					core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
						return workspace.View{App: app, IsCompact: isCompact}
					}},
				}}
			},
		},
		{
			TestID: "tab-spaces", TextFunc: func() string { return locales.NavSpaces(cx) }, Icon: lucide.LayoutList, SystemIcon: "square.stack",
			Content: func(cx *core.Scope) core.Node { return mobileSpaces(app) },
		},
		{
			TestID: "tab-bots", TextFunc: func() string { return locales.BotsSectionTitle(cx) }, Icon: lucide.Bot, SystemIcon: "bubble.left.and.bubble.right",
			Content: func(cx *core.Scope) core.Node {
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: func() bool { return sh.MobileTab() == state.MobileTabBots }, Then: func(cx *core.Scope) core.Node { return screens.BotsScreen(cx, app) }},
				}}
			},
		},
		{
			TestID: "tab-settings", TextFunc: func() string { return locales.NavSettings(cx) }, Icon: lucide.Settings, SystemIcon: "gearshape",
			Content: func(cx *core.Scope) core.Node {
				dest := func(nav state.NavSection, screen func(*core.Scope, *state.AppState) core.Node) core.Node {
					return core.Show{When: func() bool { return !sh.MoreOpen.Get() && app.ActiveNav.Get().Canonical() == nav }, Then: func(cx *core.Scope) core.Node { return screen(cx, app) }}
				}
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: sh.MoreOpen.Get, Then: func(cx *core.Scope) core.Node { return screens.MoreScreen(cx, app) }},
					dest(state.NavStudio, screens.StudioTerminal),
					dest(state.NavFleet, screens.FleetScreen),
					dest(state.NavAutomations, screens.AutomationsScreen),
					dest(state.NavProjects, screens.ProjectsScreen),
					dest(state.NavSettings, screens.SettingsScreen),
				}}
			},
		},
	}
	if !bots {
		shellTabs = slices.Delete(shellTabs, 2, 3)
	}
	return ui.TabShell{
		TestID:    "tabbar",
		LabelFunc: func() string { return locales.AppName(cx) },
		Selected:  selected,
		OnChange:  func(i int) { sh.SelectMobileTab(tabs[i]) },
		BarHidden: sh.MobileBarHidden,
		Tabs:      shellTabs,
	}
}

// mobileSpaces is the compact layout's Spaces page: the sidebar's workspace list in full, which makes way for whatever a row or destination in it opens.
func mobileSpaces(app *state.AppState) core.Node {
	return core.View{
		TestID: "spaces-surface",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			sidebar.View{App: app, OnDismiss: func() { app.SidebarOpen.Set(false) }, Compact: true},
		},
	}
}
