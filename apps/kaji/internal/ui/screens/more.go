package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// MoreScreen is the compact layout's More: every destination and host action the tab bar has no room for, each with its name. Fleet, Automations, Projects and Settings open in its place, the rest as dialogs over it.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	// Grouped rows as the phone's Settings draws them: the pages More opens, then the host actions, which open dialogs over it.
	item := func(testID string, icon func() *core.SVG, label func() string, run func()) core.Node {
		return ui.FormRow{TestID: testID, Icon: icon, TitleFunc: label, OnPress: run}
	}
	open := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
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
						Style:  core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: 32, Left: 16}, Gap: 24},
						Children: []core.Node{
							ui.FormSection{Children: []core.Node{
								core.Show{
									When: app.Bots.Enabled,
									Then: func(cx *core.Scope) core.Node {
										return item("more-bots", lucide.Bot, func() string { return locales.BotsSectionTitle(cx) }, open(state.NavBotHub))
									},
								},
								item("more-fleet", lucide.LayoutGrid, func() string { return locales.NavFleet(cx) }, open(state.NavFleet)),
								item("more-automations", lucide.Timer, func() string { return locales.NavAutomations(cx) }, open(state.NavAutomations)),
								item("more-projects", lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, open(state.NavProjects)),
								item("more-usage", lucide.Gauge, func() string { return locales.NavUsage(cx) }, func() { app.UsageOpen.Set(true) }),
								item("more-settings", lucide.Settings, func() string { return locales.NavSettings(cx) }, open(state.NavSettings)),
							}},
							ui.FormSection{Children: []core.Node{
								item("more-pair", lucide.QrCode, func() string { return locales.HostPair(cx) }, func() { app.PairDialogOpen.Set(true) }),
								item("more-add-host", lucide.Server, func() string { return locales.HostAdd(cx) }, func() { app.AddHostOpen.Set(true) }),
							}},
						},
					},
				},
			},
		},
	}
}
