package screens

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// MoreScreen is the compact layout's More: every destination and host action the tab bar has no room for, each with its name. Fleet, Automations, Projects and Settings open in its place, the rest as dialogs over it.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	// A row that opens a page in More's place ends in a chevron; one that opens a dialog over More has none.
	item := func(testID string, icon func() *core.SVG, label func() string, run func(), pushes bool) core.Node {
		children := []core.Node{
			ui.Icon(icon, 18, colors.Muted),
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 15, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
		}
		if pushes {
			children = append(children, ui.Icon(lucide.ChevronRight, 14, colors.Faint))
		}
		return base.Button{
			TestID:    testID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { run() },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(0, 16), MinHeight: core.Pt(ui.RowHeight + 8)},
			StyleFunc: func() core.Style {
				return core.Style{Color: colors.Text(), Active: &core.Style{Background: colors.Now().Selection}, FocusVisible: ui.FocusRing(cx, -2)}
			},
			Children: children,
		}
	}
	open := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	separator := core.View{Style: core.Style{Height: core.Pt(1), Margin: core.Symmetric(6, 16)}, StyleFunc: ui.Filled(colors.Line)}
	return core.View{
		TestID: "more-surface",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Ellipsis, func() string { return locales.NavMore(cx) }, nil),
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						TestID: "more-list",
						Style:  core.Style{Padding: core.Symmetric(6, 0)},
						Children: []core.Node{
							core.Show{
								When: app.Bots.Enabled,
								Then: func(cx *core.Scope) core.Node {
									return item("more-bots", lucide.Bot, func() string { return locales.BotsSectionTitle(cx) }, open(state.NavBotHub), true)
								},
							},
							item("more-fleet", lucide.LayoutGrid, func() string { return locales.NavFleet(cx) }, open(state.NavFleet), true),
							item("more-automations", lucide.Timer, func() string { return locales.NavAutomations(cx) }, open(state.NavAutomations), true),
							item("more-projects", lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, open(state.NavProjects), true),
							item("more-usage", lucide.Gauge, func() string { return locales.NavUsage(cx) }, func() { app.UsageOpen.Set(true) }, false),
							item("more-settings", lucide.Settings, func() string { return locales.NavSettings(cx) }, open(state.NavSettings), true),
							separator,
							item("more-pair", lucide.QrCode, func() string { return locales.HostPair(cx) }, func() { app.PairDialogOpen.Set(true) }, false),
							item("more-add-host", lucide.Server, func() string { return locales.HostAdd(cx) }, func() { app.AddHostOpen.Set(true) }, false),
						},
					},
				},
			},
		},
	}
}
