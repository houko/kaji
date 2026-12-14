package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// MoreScreen is the root of the compact layout's Settings tab: Usage, Projects, Fleet and Automations, then Settings' own sections, as the phone's Settings draws grouped rows. Each opens in the list's place, with back to it; Usage opens as a sheet.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	item := func(testID string, icon func() *core.SVG, label func() string, run func()) core.Node {
		return motion.FormRow{TestID: testID, Icon: icon, TitleFunc: label, OnPress: run}
	}
	open := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	groups := []core.Node{
		ui.FormSection{DividerInset: motion.FormDivider, Children: []core.Node{
			item("more-usage", lucide.Gauge, func() string { return locales.NavUsage(cx) }, func() { app.UsageOpen.Set(true) }),
			item("more-remote-desktop", lucide.Monitor, func() string { return locales.NavRemoteDesktop(cx) }, app.RemoteDesktop.Show),
			item("more-projects", lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, open(state.NavProjects)),
			item("more-studio", lucide.Radio, func() string { return locales.StudioRemote(cx) }, open(state.NavStudio)),
			item("more-fleet", lucide.LayoutGrid, func() string { return locales.NavFleet(cx) }, open(state.NavFleet)),
			item("more-automations", lucide.Timer, func() string { return locales.NavAutomations(cx) }, open(state.NavAutomations)),
		}},
	}
	groups = append(groups, settingsPhoneGroups(cx, func(id string) {
		app.SettingsSection.Set(id)
		sh.OpenMoreDestination(state.NavSettings)
		sh.MoreDetailOpen.Set(true)
	})...)
	return core.View{
		TestID: "more-surface",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Settings, func() string { return locales.NavSettings(cx) }, nil),
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						TestID:   "more-list",
						Style:    core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: 32, Left: 16}, Gap: 20},
						Children: groups,
					},
				},
			},
		},
	}
}
