package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// resourceEndDialog confirms ending a session, terminal or script from the pressure notice or the Resources tab (Orca resource-usage-kill-dialog).
func resourceEndDialog(cx *core.Scope, app *state.AppState) core.Node {
	res := app.Resources
	title := func() string {
		if u := res.EndTarget.Get(); u != nil {
			return locales.ResourcesEndTitle(cx, u.Name)
		}
		return ""
	}
	description := func() string {
		u := res.EndTarget.Get()
		if u == nil {
			return ""
		}
		switch u.Kind {
		case protocol.ResourceKindTerminal:
			return locales.ResourcesEndTerminal(cx)
		case protocol.ResourceKindScript:
			return locales.ResourcesEndScript(cx)
		}
		return locales.ResourcesEndSession(cx)
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ResourceEndSheet(cx, app, title, description)
	}
	return motion.AlertDialog{
		TestID:          "resource-end-dialog",
		Open:            func() bool { return res.EndTarget.Get() != nil },
		TitleFunc:       title,
		DescriptionFunc: description,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				res.EndTarget.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { res.EndTarget.Set(nil) },
			},
			{
				TestID:   "resource-end-confirm",
				TextFunc: func() string { return locales.ResourcesEnd(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress:  res.End,
			},
		},
	}
}
