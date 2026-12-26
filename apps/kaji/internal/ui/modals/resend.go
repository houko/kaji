package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// resendDialog asks before a message replaces an earlier one, which stops the running turn or takes later messages out of the conversation.
func resendDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Chat.PendingResend
	closeDialog := func() { pending.Set(nil) }
	return motion.AlertDialog{
		TestID:    "resend-dialog",
		Open:      func() bool { return pending.Get() != nil },
		TitleFunc: func() string { return locales.MessageResendTitle(cx) },
		DescriptionFunc: func() string {
			if r := pending.Get(); r != nil {
				if a := app.Session(r.SessionID); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
					return locales.MessageResendRunning(cx)
				}
			}
			return locales.MessageResendDescription(cx)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: closeDialog},
			{TestID: "resend-confirm", TextFunc: func() string { return locales.SessionSend(cx) }, OnPress: app.ConfirmResend},
		},
	}
}
