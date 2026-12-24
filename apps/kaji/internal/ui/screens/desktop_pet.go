package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// petSetting is the switch of the desktop pet and, while it is on, the choice of who it is. A pet hidden for now counts as off, so the switch brings it back.
func petSetting(cx *core.Scope, app *state.AppState) core.Node {
	on := func() bool { return app.PetPref.Get() && !app.PetHidden.Get() }
	return core.View{Children: []core.Node{
		motion.FormRow{
			TitleFunc: func() string { return locales.PetTitle(cx) },
			Control: motion.Switch{
				TestID:    "settings-desktop-pet",
				LabelFunc: func() string { return locales.PetTitle(cx) },
				Checked:   on,
				OnChange: func(on bool) {
					app.PetHidden.Set(false)
					if err := app.PetPref.Set(on); err != nil {
						app.NotifyError(err.Error())
					}
				},
			},
		},
		core.Show{When: on, Then: func(cx *core.Scope) core.Node { return petPicker(cx, app) }},
	}}
}

func petPicker(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	choices := core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4, Padding: core.Edges{Left: 6, Right: 6, Bottom: 6}}}
	for _, id := range pet.Characters {
		label := func() string { return pet.CharacterName(cx, id) }
		selected := func() bool { return pet.Character(app.PetCharacter.Get()) == id }
		choices.Children = append(choices.Children, motion.Button{
			TestID: "desktop-pet-character-" + id, LabelFunc: label, Selected: selected,
			OnPress: func(core.PressEvent) {
				if err := app.PetCharacter.Set(id); err != nil {
					app.NotifyError(err.Error())
				}
			},
			Style: core.Style{MinWidth: core.Pt(58), AlignItems: core.AlignCenter, Gap: 4, CornerRadius: 10, Padding: core.All(5)},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: core.RGBA(0x528ff5, .24)}
				}
				return core.Style{}
			},
			Children: []core.Node{motion.Portrait(id, 46), theme.Textf(label, 11, ui.Medium, colors.Text)},
		})
	}
	return choices
}
