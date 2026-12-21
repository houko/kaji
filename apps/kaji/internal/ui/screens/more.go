package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// The field radio sends each channel to the paired host and keeps the native mobile back stack.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	item := func(testID, model string, label func() string, run func()) core.Node {
		return motion.Button{TestID: testID, LabelFunc: label, OnPress: func(core.PressEvent) { run() },
			Style: core.Style{Width: core.Pct(32), AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(6, 2), CornerRadius: 16, Hover: &core.Style{Background: core.RGBA(0x52decc, .14)}, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x5ac6d9, .23), core.Transparent)}},
			Children: []core.Node{
				motion.Miniature(model, 86, 56),
				core.Text{ContentFunc: label, Style: core.Style{TextAlign: core.TextAlignCenter, FontSize: 12, Color: motion.Gilt(), FontWeight: core.FontWeightSemibold}},
			}}
	}
	open := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	groups := []core.Node{
		core.View{TestID: "radio-channels", Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Padding: core.All(8), Background: motion.Deep(), CornerRadius: 22}, Children: []core.Node{motion.Sky(motion.Gilt),
			item("more-usage", "star", func() string { return locales.NavUsage(cx) }, func() { app.UsageOpen.Set(true) }),
			item("more-remote-desktop", "pane-terminal", func() string { return locales.NavRemoteDesktop(cx) }, app.RemoteDesktop.Show),
			item("more-projects", "archive", func() string { return locales.NavProjects(cx) }, open(state.NavProjects)),
			item("more-studio", "product", func() string { return locales.StudioRemote(cx) }, open(state.NavStudio)),
			item("more-fleet", "observatory", func() string { return locales.NavFleet(cx) }, open(state.NavFleet)),
			item("more-automations", "mill", func() string { return locales.NavAutomations(cx) }, open(state.NavAutomations)),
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
