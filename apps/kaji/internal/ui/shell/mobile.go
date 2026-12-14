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

// hostSelection only shows saved computers. Projects and orders appear once
// the terminal has a host, and are always read from that daemon.
func hostSelection(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{TestID: "campus-pair", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Background: ocean}, Children: []core.Node{
		core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.All(30), Gap: 16, AlignItems: core.AlignCenter}, Children: []core.Node{
				ui.Icon(lucide.Radio, 52, mint),
				ui.Textf(func() string { return locales.CampusField(cx) }, 22, ui.Semibold, amber),
				core.Text{ContentFunc: func() string { return locales.StudioOnHost(cx) }, Style: core.Style{TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(380), Color: ivory(), FontSize: 14}},
				core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
					return badge("connect-"+item().ID, lucide.Monitor, func() string { return locales.HostConnect(cx) + "  ·  " + item().Name }, false, func() { h := item(); go app.ConnectHost(h) })
				}),
				badge("campus-add-host", lucide.Plus, func() string { return locales.HostAdd(cx) }, true, func() { app.AddHostOpen.Set(true) }),
			}},
		}},
	}}
}

// The radio has no camera, walking controls or local world. Its three
// channels operate the same party draft, host commissions and reports.
func (j *journey) fieldRadio(cx *core.Scope) core.Node {
	a, p := j.app, j.party
	p.game = state.NewStudio(cx, a)
	channel := func() location { return place(j.here.Get()) }
	guide := func() visitor { return j.guide(channel()) }
	return core.View{TestID: "field-radio", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Background: ocean, Padding: core.Symmetric(12, 16), Gap: 14}, Children: []core.Node{
		core.View{TestID: "campus-ribbon", Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
			ui.Icon(lucide.Radio, 24, func() core.Color {
				if a.ConnStatus.Get() == "connected" {
					return mint()
				}
				return amber()
			}),
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				ui.Textf(func() string { return locales.CampusField(cx) }, 12, ui.Medium, mint),
				core.Text{ContentFunc: a.ActiveHostName, Style: core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, Color: ivory()}, MaxLines: 1},
			}},
			badge("radio-tools", lucide.Hammer, func() string { return locales.SkyTools(cx) }, false, func() { a.Shell.SelectMobileTab(state.MobileTabHome); j.setJournal(true) }),
		}},
		core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 16, Padding: core.Symmetric(10, 6)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
					ui.Icon(lucide.Crown, 17, amber), ui.Textf(func() string { return "CEO    " + strconv.Itoa(j.xp()) + " XP" }, 14, ui.Medium, amber),
					core.View{Style: core.Style{FlexGrow: 1}},
					ui.Textf(func() string { return locales.StudioHistory(cx) + "   " + strconv.Itoa(len(p.game.Items())) }, 13, ui.Medium, mint),
				}},
				ui.Textf(func() string { return "◆   " + channel().title(cx) + "     /     " + guide().name }, 18, ui.Semibold, ivory),
				core.Text{ContentFunc: func() string { return guide().line }, Style: core.Style{FontSize: 15, Color: ivory()}},
				core.Show{When: p.writing.Get, Then: j.scroll, Else: func(cx *core.Scope) core.Node {
					return dialogueChoices("radio-choice-", guide, core.Style{Gap: 10})
				}},
				ui.Textf(func() string { return locales.StudioOnHost(cx) }, 12, ui.Regular, mint),
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceAround, Gap: 6}, Children: []core.Node{
			orb("radio-gate", lucide.Compass, func() string { return locales.SkyContract(cx) }, 46, false, func() { j.travel(state.NavHome) }),
			orb("radio-log", lucide.Telescope, func() string { return locales.SkyReport(cx) }, 46, false, func() { p.report.Set(""); j.travel(state.NavFleet) }),
			badge("radio-studio", lucide.Crown, func() string { return locales.CampusOrders(cx) }, true, func() { a.SidebarOpen.Set(false); a.Shell.OpenMoreDestination(state.NavStudio); j.setJournal(true) }),
		}},
	}}
}
