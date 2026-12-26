package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sentActions are what can be done with a message the user sent. Changing it and sending it again need the composer of its session on screen.
func sentActions(cx *core.Scope, app *state.AppState, sessionID func() string, itemFn func() protocol.TimelineRow) []replyAction {
	composed := func() bool {
		id := sessionID()
		return id != "" && (id == app.SelectedSessionID.Get() || app.SplitPane.Get() == state.PaneSessionChat && id == app.SplitSessionID.Get())
	}
	return []replyAction{
		{id: "copy", icon: lucide.Copy, label: locales.SessionCopyMessage, shown: func() bool { return itemFn().Item.Text != "" }, run: func() {
			cx.SetClipboard(state.SentText(itemFn()))
			app.NotifyInfo(locales.MessageCopied(cx))
		}},
		{id: "edit", icon: lucide.Pencil, label: locales.MessageEdit, shown: composed, run: func() {
			id := core.Untracked(cx, sessionID)
			app.Chat.EditMessage(id, itemFn())
			if id == app.SelectedSessionID.GetUntracked() {
				app.Shell.FocusComposer.Set(true)
			}
		}},
		{id: "resend", icon: lucide.RotateCw, label: locales.MessageResend, shown: composed, run: func() {
			r := itemFn()
			app.ResendMessage(state.MessageResend{SessionID: core.Untracked(cx, sessionID), Seq: r.Sequence, Text: state.SentText(r), Attachments: r.Item.Attachments})
		}},
		// The link opens the prompt as a new draft (T3 Code "Copy prompt link" on sent messages).
		{id: "copy-prompt-link", icon: lucide.Link, label: locales.ComposerCopyPromptLink, shown: func() bool { return itemFn().Item.Text != "" }, run: func() {
			cx.SetClipboard(app.MessagePromptLink(core.Untracked(cx, sessionID), itemFn().Item.Text))
			app.NotifyInfo(locales.ComposerPromptLinkCopied(cx))
		}},
	}
}

// sentHead stands above a sent message: who sent it and, while the pointer is on the message, when, with the actions its menu has as well. The line is as high without them, so nothing moves.
func sentHead(cx *core.Scope, itemFn func() protocol.TimelineRow, actions []replyAction, hovered func() bool) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
		core.Show{When: hovered, Then: func(cx *core.Scope) core.Node {
			buttons := make([]core.Node, 0, len(actions))
			for _, a := range actions {
				buttons = append(buttons, a.button(cx, "sent-"))
			}
			return core.View{TestID: "sent-actions", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: append([]core.Node{
				core.Show{When: func() bool { return !itemFn().Timestamp.IsZero() }, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "sent-time", ContentFunc: func() string { return phoneWhen(cx, itemFn().Timestamp) }, MaxLines: 1, Style: core.Style{FontSize: 11, FontVariant: core.FontTabularNums, Margin: core.Edges{Right: 4}}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
				}},
			}, buttons...)}
		}},
		motion.Portrait("ceo", 32),
	}}
}

// messageEditing says above a composer that it changes a sent message, and what sending does.
func messageEditing(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	return core.Show{When: func() bool { return app.Chat.EditingMessage(sessionID()) }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{TestID: "message-editing", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 10}}, Children: []core.Node{
			theme.Icon(lucide.Pencil, 13, colors.Muted),
			core.Text{ContentFunc: func() string { return locales.MessageEditing(cx) }, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "message-edit-cancel", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { app.Chat.CancelEdit(core.Untracked(cx, sessionID)) }},
		}}
	}}
}
