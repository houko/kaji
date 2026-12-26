package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// titleRegenerateDialog asks before Regenerate title replaces a title the user chose.
func titleRegenerateDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Titles.Pending
	question := func() string {
		if r := pending.Get(); r != nil {
			return locales.TitleRegenerateConfirmTitle(cx, r.Title)
		}
		return ""
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.TitleRegenerateSheet(cx, app, question)
	}
	return motion.AlertDialog{
		TestID:          "title-regenerate-dialog",
		Open:            func() bool { return pending.Get() != nil },
		TitleFunc:       question,
		DescriptionFunc: func() string { return locales.TitleRegenerateConfirmDescription(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				pending.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { pending.Set(nil) },
			},
			{
				TestID:   "title-regenerate-confirm",
				TextFunc: func() string { return locales.TitleRegenerateConfirm(cx) },
				OnPress:  app.Titles.Confirm,
			},
		},
	}
}
