package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// loopDialog asks what ends the loop that /loop starts in a session.
func loopDialog(cx *core.Scope, app *state.AppState) core.Node {
	form := formdata.NewLoopForm(cx, app)
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.LoopSheet(cx, form)
	}
	field := func(id string, label func() string, value *core.Signal[string], placeholder func() string, valid func() bool) core.Node {
		in := motion.Input{TestID: id, Value: value.Get, OnChange: value.Set, LabelFunc: label, PlaceholderFunc: placeholder, OnSubmit: func(string) {
			if core.Untracked(cx, form.Ready) {
				form.Start()
			}
		}}
		if valid != nil {
			in.Invalid = func() bool { return !valid() }
		}
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{formdata.ModalField(cx, label, "", in)}}
	}
	return motion.Dialog{
		TestID:    "loop-dialog",
		Open:      form.Open,
		TitleFunc: func() string { return locales.LoopTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.LeaveLoopDialog()
			}
		},
		Children: []core.Node{core.View{
			Style: core.Style{Gap: 12, MinWidth: core.Pt(420)},
			Children: []core.Node{
				formdata.ModalField(cx, func() string { return locales.SchedulesPrompt(cx) }, "",
					motion.Input{TestID: "loop-prompt", Multiline: true, Value: form.Prompt.Get, OnChange: form.Prompt.Set, LabelFunc: func() string { return locales.SchedulesPrompt(cx) }}),
				core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: []core.Node{
					field("loop-every", func() string { return locales.SchedulesInterval(cx) }, form.Every, func() string { return "10m" }, form.EveryValid),
					field("loop-runs", func() string { return locales.SchedulesMaxRuns(cx) }, form.Runs, nil, form.RunsValid),
					field("loop-for", func() string { return locales.LoopFor(cx) }, form.Lasts, func() string { return "2h" }, form.LastsValid),
				}},
				field("loop-until", func() string { return locales.SchedulesUntil(cx) }, form.Until, func() string { return locales.LoopUntilExample(cx) }, nil),
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
					Children: []core.Node{
						motion.Action{TestID: "loop-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: app.LeaveLoopDialog},
						motion.Action{TestID: "loop-start", TextFunc: func() string { return locales.LoopStart(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: func() bool { return !form.Ready() }, OnPress: form.Start},
					},
				},
			},
		}},
	}
}
