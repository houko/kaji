package shell

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// The radio channels belong to the paired computer. A terminal never starts a local world, even when the phone rotates or the OS resizes it.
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
	type channel struct {
		TestID   string
		TextFunc func() string
		Icon     func() *core.SVG
		Badge    func() mobile.TabBadge
		Content  func(*core.Scope) core.Node
	}
	shellTabs := []channel{
		{
			TestID: "tab-home", TextFunc: func() string { return locales.NavHome(cx) }, Icon: lucide.Compass, Badge: needsYou,
			Content: func(cx *core.Scope) core.Node {
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: app.HomeShown, Then: func(cx *core.Scope) core.Node { return screens.HomeScreen(cx, app, true) }},
					core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
						return workspace.View{App: app, IsCompact: isCompact}
					}},
				}}
			},
		},
		{
			TestID: "tab-spaces", TextFunc: func() string { return locales.NavSpaces(cx) }, Icon: lucide.Layers,
			Content: func(cx *core.Scope) core.Node { return mobileSpaces(app) },
		},
		{
			TestID: "tab-bots", TextFunc: func() string { return locales.BotsSectionTitle(cx) }, Icon: lucide.Crown,
			Content: func(cx *core.Scope) core.Node {
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: func() bool { return sh.MobileTab() == state.MobileTabBots }, Then: func(cx *core.Scope) core.Node { return screens.BotsScreen(cx, app) }},
				}}
			},
		},
		{
			TestID: "tab-settings", TextFunc: func() string { return locales.NavSettings(cx) }, Icon: lucide.Radio,
			Content: func(cx *core.Scope) core.Node {
				dest := func(nav state.NavSection, screen func(*core.Scope, *state.AppState) core.Node) core.Node {
					return core.Show{When: func() bool { return !sh.MoreOpen.Get() && app.ActiveNav.Get().Canonical() == nav }, Then: func(cx *core.Scope) core.Node { return screen(cx, app) }}
				}
				return core.View{Style: fill, Children: []core.Node{
					core.Show{When: sh.MoreOpen.Get, Then: func(cx *core.Scope) core.Node { return screens.MoreScreen(cx, app) }},
					dest(state.NavStudio, screens.StudioTerminal),
					dest(state.NavFleet, screens.FleetScreen),
					dest(state.NavAutomations, screens.AutomationsScreen),
					dest(state.NavProjects, func(cx *core.Scope, app *state.AppState) core.Node { return screens.ProjectsScreen(cx, app, false) }),
					dest(state.NavSettings, func(cx *core.Scope, app *state.AppState) core.Node { return screens.SettingsScreen(cx, app, false) }),
				}}
			},
		},
	}
	if !bots {
		shellTabs = slices.Delete(shellTabs, 2, 3)
	}
	// Keep a channel's scroll and input state when tuning to another one. The radio owns its controls on both native phones and compact desktops.
	sections := []core.Node{motion.Sky(mint)}
	var keys []core.Node
	for i, tab := range shellTabs {
		active := func() bool { return selected() == i }
		seen := false
		sections = append(sections, core.View{Style: fill, StyleFunc: func() core.Style {
			if !active() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{core.Show{When: func() bool { seen = seen || active(); return seen }, Then: tab.Content}}})
		keys = append(keys, motion.Button{Role: core.RoleTab, TestID: tab.TestID, LabelFunc: tab.TextFunc, Selected: active,
			OnPress: func(core.PressEvent) { sh.SelectMobileTab(tabs[i]) },
			Style:   core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(50), Gap: 3, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 16},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: core.RGBA(0x64d3be, .14)}
				}
				return core.Style{}
			},
			Children: []core.Node{
				motion.Crest(tab.Icon, 29, active),
				core.Text{ContentFunc: tab.TextFunc, MaxLines: 1, Style: core.Style{FontWeight: core.FontWeightSemibold, FontSize: 11}, StyleFunc: func() core.Style {
					if active() {
						return core.Style{Color: amber()}
					}
					return core.Style{Color: ivory()}
				}},
				core.Show{When: func() bool { return tab.Badge != nil && tab.Badge().Text != "" }, Then: func(*core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return tab.Badge().Text }, Style: core.Style{Position: core.Absolute, Top: core.Pt(1), Right: core.Pt(8), FontSize: 11, CornerRadius: 10, Color: ocean, Background: amber(), Padding: core.Symmetric(2, 5)}}
				}},
			},
		})
	}
	sections = append(sections, core.Show{When: func() bool { return !sh.MobileBarHidden() && cx.Env().KeyboardHeight() == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "tab-bar", Role: core.RoleTabList, LabelFunc: func() string { return locales.CampusField(cx) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 8), Gap: 4, Background: ocean, Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: core.RGB(0xb29762)}, FlexShrink: core.NoShrink}, Children: keys}
	}})
	return core.View{TestID: "tabbar", Style: fill, StyleFunc: ui.Filled(ui.ColorsOf(cx).Background), Children: sections}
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
		motion.Sky(mint), core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.All(30), Gap: 16, AlignItems: core.AlignCenter}, Children: []core.Node{
				motion.Miniature("relay", 220, 138),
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
	channel := func() location { return place(j.here.Get()) }
	guide := func() visitor { return j.guide(channel()) }
	return core.View{TestID: "field-radio", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Background: ocean, Padding: core.Symmetric(12, 16), Gap: 14}, Children: []core.Node{
		motion.Backdrop("harbor", core.RGBA(0x09132a, .85), core.RGBA(0x10233f, .48), core.RGBA(0x0b152e, .88), ocean),
		motion.Sky(mint), core.View{TestID: "campus-ribbon", Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
			motion.Crest(lucide.Radio, 46, func() bool { return a.ConnStatus.Get() == "connected" }),
			core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				ui.Textf(func() string { return locales.CampusField(cx) }, 12, ui.Medium, mint),
				core.Text{ContentFunc: a.ActiveHostName, Style: core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, Color: ivory()}, MaxLines: 1},
			}},
			j.gearKey("radio-pack", 38), badge("radio-tools", lucide.Hammer, func() string { return locales.SkyTools(cx) }, false, func() { a.Shell.SelectMobileTab(state.MobileTabHome); j.setJournal(true) }),
		}},
		core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			core.View{Style: core.Style{Gap: 16, Padding: core.Symmetric(10, 6)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
					motion.Portrait("ceo", 32), ui.Textf(func() string { return "CEO    " + strconv.Itoa(j.xp()) + " XP" }, 14, ui.Medium, amber),
					core.View{Style: core.Style{FlexGrow: 1}},
					ui.Textf(func() string { return locales.StudioHistory(cx) + "   " + strconv.Itoa(len(p.game.Items())) }, 13, ui.Medium, mint),
				}},
				j.hotbar(cx), core.View{TestID: "radio-transmission", Style: core.Style{CornerRadius: 12, Overflow: core.Hidden, Gap: 12, Padding: core.All(18), BorderWidth: 1, BorderColor: core.RGB(0xd7b377), Background: core.RGBA(0x111c34, .95)}, Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Height: core.Pt(min(272, cx.Env().Window().Height*.32)), Overflow: core.Hidden, PointerEvents: core.PointerEventsNone}, Children: []core.Node{
							motion.Backdrop(channel().guide, core.Transparent, core.Transparent, core.RGBA(0x111c34, .23), core.RGB(0x111c34)),
						}}
					}),
					motion.Trim(),
					core.View{Style: core.Style{Gap: 4}, StyleFunc: func() core.Style { return core.Style{Margin: core.Edges{Top: min(213, cx.Env().Window().Height*.25)}} }, Children: []core.Node{
						ui.Textf(func() string { return channel().title(cx) }, 13, ui.Medium, mint), ui.Textf(func() string { return guide().name }, 23, ui.Semibold, amber),
					}},
					core.Text{ContentFunc: func() string { return guide().line }, Style: core.Style{FontSize: 15, Color: ivory()}},
				}},
				core.Show{When: p.writing.Get, Then: j.scroll, Else: func(cx *core.Scope) core.Node {
					return dialogueChoices("radio-choice-", guide, core.Style{Gap: 10})
				}},
				ui.Textf(func() string { return locales.StudioOnHost(cx) }, 12, ui.Regular, mint),
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceAround, Gap: 6}, Children: []core.Node{
			orb("radio-gate", lucide.Compass, func() string { return locales.SkyContract(cx) }, 46, false, func() { j.travel(state.NavHome) }),
			orb("radio-city", lucide.BuildingComplex, func() string { return locales.CityTitle(cx) }, 46, false, func() { j.outing.Set(downtown) }),
			orb("radio-beach", lucide.TreePalm, func() string { return locales.BeachTitle(cx) }, 46, false, func() { j.outing.Set(coast) }),
			orb("radio-log", lucide.Telescope, func() string { return locales.SkyReport(cx) }, 46, false, func() { p.report.Set(""); j.travel(state.NavFleet) }),
			badge("radio-studio", lucide.Crown, func() string { return locales.CampusOrders(cx) }, true, func() { a.SidebarOpen.Set(false); a.Shell.OpenMoreDestination(state.NavStudio); j.setJournal(true) }),
		}},
	}}
}
