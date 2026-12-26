package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// RewindSheet is rewindModalDialog on a phone, which /rewind opens. The conversation's own menu has a sheet of the same choices (thread-rewind).
func RewindSheet(cx *core.Scope, app *state.AppState, mode *core.Signal[string]) core.Node {
	choice := func(id string, icon phone.Icon, label func(*core.Scope) string) core.Node {
		return phone.ActionRow{TestID: "rewind-mode-" + id, Icon: icon, Text: func() string { return label(cx) }, Checked: func() bool { return app.Rewind.Mode(mode.Get()) == id }, Disabled: func() bool { return id != "conversation" && app.Rewind.FilesStay() }, OnPress: func() { mode.Set(id) }}
	}
	return phone.Sheet{TestID: "rewind-modal-dialog", Open: func() bool { return app.RewindTargetRow.Get() != nil }, OnClose: func() { app.RewindTargetRow.Set(nil) }, Title: func() string { return locales.PhThreadRewindAsk(cx) }, Children: []core.Node{
		phone.Actions(cx, choice("conversation", lucide.MessagesSquare, locales.RewindModeConversation), choice("files", lucide.Files, locales.RewindModeFiles), choice("both", lucide.RotateCcw, locales.RewindModeBoth)),
		core.Show{When: func() bool {
			return app.Rewind.Result.Get() != nil && (mode.Get() != "conversation" || app.Rewind.FilesStay())
		}, Then: func(cx *core.Scope) core.Node { return sheetPart(workspace.RewindFiles(cx, app)) }},
		sheetEnd(phone.Button{TestID: "rewind-confirm-btn", Kind: phone.Primary, Text: func() string { return locales.RewindConfirmBtn(cx) }, Disabled: func() bool { return !phone.Online(app) }, OnPress: func() {
			row, session := app.RewindTargetRow.GetUntracked(), core.Untracked(cx, app.SelectedSession)
			if row != nil && session != nil {
				app.RewindSessionWithMode(session.ID, row.Sequence, app.Rewind.Mode(mode.GetUntracked()))
			}
		}}),
	}}
}

// ReplaceDraftSheet is replaceDraftDialog on a phone.
func ReplaceDraftSheet(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Chat.PendingReplacement
	return phone.Sheet{TestID: "replace-draft-dialog", Open: func() bool { return pending.Get() != nil }, OnClose: func() { pending.Set(nil) }, Title: func() string { return locales.ComposerReplaceDraftTitle(cx) }, Children: []core.Node{phone.Pad(12,
		confirmText(cx, func() string { return locales.ComposerReplaceDraftDescription(cx) }),
		phone.DangerAction(cx, "replace-draft-confirm", func() string { return locales.ComposerReplaceDraft(cx) }, nil, app.Chat.ConfirmReplacement),
	)}}
}
