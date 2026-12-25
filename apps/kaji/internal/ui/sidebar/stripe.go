package sidebar

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolStripe remains reachable when the workspace tree is collapsed. The home badge counts pending decisions without taking any action on them.
func ToolStripe(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	count := func() int { return app.Home.WaitingCount() }
	homeLabel := func() string {
		if n := count(); n > 0 {
			return locales.NavHome(cx) + ", " + strconv.Itoa(n)
		}
		return locales.NavHome(cx)
	}
	home := motion.Button{
		TestID: "nav-home", LabelFunc: homeLabel, Selected: app.HomeShown,
		Tooltip: core.Text{ContentFunc: shortcuts.Tooltip(cx, app, "nav.home")},
		OnPress: func(core.PressEvent) { app.Home.Show(false) },
		Style:   core.Style{Width: core.Pt(34), Height: core.Pt(34), CornerRadius: 17, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: func() core.Style {
			if app.HomeShown() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{
			theme.KajiMark{Size: 19, TestID: "sidebar-brand-mark"},
			core.Show{When: func() bool { return count() > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID: "nav-home-count", ContentFunc: func() string { return strconv.Itoa(count()) },
					Style: core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0), FontSize: 10, FontWeight: core.FontWeightBold, Padding: core.Symmetric(1, 3), CornerRadius: 7},
					StyleFunc: func() core.Style {
						return core.Style{Background: colors.Inset(), Color: theme.AttentionColor(state.AttentionPermission, cx.Dark(), colors.Faint())}
					}}
			}},
		},
	}
	destination := func(id string, icon func() *core.SVG, name func(*core.Scope) string, nav state.NavSection, shortcut string) core.Node {
		label := func() string { return name(cx) }
		tip := label
		if shortcut != "" {
			tip = shortcuts.Tooltip(cx, app, shortcut)
		}
		selected := func() bool { return app.ActiveNav.Get() == nav }
		// The crest sits in a Dynamic so an icon that follows app state, such as the Studio's, redraws when it changes.
		return motion.Button{TestID: id, LabelFunc: label, Selected: selected, Tooltip: core.Text{ContentFunc: tip},
			Style:    core.Style{CornerRadius: 20, Padding: core.All(1), Hover: &core.Style{Background: core.RGBA(0xffda90, .25)}},
			OnPress:  func(core.PressEvent) { app.ActiveNav.Set(nav) },
			Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node { return motion.Crest(icon, 35, selected) })},
		}
	}
	// The Studio shows a gamepad for a game studio and an office building for the host's other company types; an unknown type reads as a game studio, as it does in the office.
	studioIcon := func() *core.SVG {
		kind := app.StudioCompany.Profile.Get().Kind
		if _, known := protocol.StudioKindSpecs[kind]; known && kind != protocol.StudioKindGame {
			return lucide.Building()
		}
		return lucide.Gamepad2()
	}
	return core.View{
		TestID: "tool-stripe",
		Style:  core.Style{Width: core.Pt(45), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 0), Borders: core.Edges{Right: 1}, Gap: 4},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Right: colors.Border()}}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Width: core.Pt(44)},
				Children: []core.Node{
					core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							home,
							motion.IconButton{
								TestID: "rail-search", Icon: lucide.Search, Size: 34, IconSize: 18,
								LabelFunc: func() string { return locales.SearchEverywhere(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "command-center.toggle"),
								OnPress: func() { app.CommandOpen.Set(true) },
							},
							core.View{Style: core.Style{Width: core.Pt(23), Height: core.Pt(1), Margin: core.Symmetric(4, 0)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }},
							destination("rail-projects", lucide.BookOpen, locales.NavProjects, state.NavProjects, ""),
							destination("nav-studio", studioIcon, locales.NavStudio, state.NavStudio, ""),
							destination("nav-fleet", lucide.Telescope, locales.NavFleet, state.NavFleet, "nav.fleet"),
							destination("rail-bots", lucide.Crown, locales.BotsSectionTitle, state.NavBotHub, ""),
							destination("nav-automations", lucide.Timer, locales.NavAutomations, state.NavAutomations, ""),
							moreMenu(cx, app, func() bool { return true }, func() {}, true),
						}},
				}},
			core.Show{When: app.DockAvailable, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{
					TestID: "rail-terminal", Icon: lucide.SquareTerminal, Size: 34, IconSize: 18,
					LabelFunc: func() string { return locales.TerminalToolWindow(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "terminal.dock"), Selected: app.DockVisible,
					OnPress: func() { sh.ToggleTerminalDock() },
				}
			}},
			motion.IconButton{
				TestID: "rail-focus", Icon: lucide.Maximize, Size: 34, IconSize: 18,
				LabelFunc: func() string { return locales.ShellFocusMode(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "view.toggle.focus"),
				Selected: sh.FocusMode.Get, OnPress: sh.ToggleFocusMode,
			},
			destination("nav-settings", lucide.Radio, locales.NavSettings, state.NavSettings, "settings.open"),
		}}
}
