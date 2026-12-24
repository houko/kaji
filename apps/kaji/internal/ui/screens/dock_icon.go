package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/appicon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func dockIconPicker(cx *core.Scope, app *state.AppState) core.Node {
	if !appicon.Supported {
		return core.Group{}
	}
	colors, compact := ui.ColorsOf(cx), motion.Look.Use(cx) != nil
	box := core.Style{Width: core.Pt(54), AlignItems: core.AlignCenter, CornerRadius: 10, Padding: core.All(3)}
	if compact {
		box.BorderWidth, box.Padding = 1.5, core.All(1.5)
	}
	names := [len(appicon.Names)]func(*core.Scope) string{locales.DockIconIce, locales.DockIconMint, locales.DockIconSunset, locales.DockIconIris, locales.DockIconMidnight, locales.DockIconClassic}
	choices := core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4}}
	for i, id := range appicon.Names {
		label := func() string { return names[i](cx) }
		selected := func() bool { return appicon.Name(app.DockIcon.Get()) == id }
		choices.Children = append(choices.Children, motion.Button{
			TestID: "dock-icon-" + id, LabelFunc: label, Selected: selected,
			OnPress: func(core.PressEvent) {
				if !selected() {
					if err := app.DockIcon.Set(id); err != nil {
						app.NotifyError(err.Error())
					}
				}
			},
			Style: box,
			StyleFunc: func() core.Style {
				switch {
				case compact && selected():
					return core.Style{BorderColor: colors.Accent()}
				case compact:
					return core.Style{BorderColor: core.Transparent}
				case selected():
					return core.Style{Background: core.RGBA(0x528ff5, .24)}
				}
				return core.Style{}
			},
			Children: []core.Node{
				core.Image{Source: core.ImageSource{Data: appicon.PNG(id)}, ResizeMode: core.Contain, Style: core.Style{Width: core.Pt(46), Height: core.Pt(46)}},
				theme.Textf(label, 11, ui.Medium, colors.Text),
			},
		})
	}
	return core.View{Style: core.Style{Gap: 5, Padding: core.All(6)}, Children: []core.Node{
		theme.Textf(func() string { return locales.DockIconTitle(cx) }, 13, ui.Semibold, colors.Text), choices,
	}}
}
