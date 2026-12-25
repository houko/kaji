package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// settingsChatDisplay is Paseo's chat settings section (screens/settings/chat/chat-section.tsx): how much of a session's work the chat shows, and the prompt outline rail.
func settingsChatDisplay(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: func() string { return locales.ChatDetailLevelTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "chat.display", motion.FormRow{
				TitleFunc:  func() string { return locales.ChatDisplayLabel(cx) },
				DetailFunc: func() string { return locales.ChatDisplayDescription(cx) },
				Control: motion.Select[string]{
					TestID:   "settings-chat-display-select",
					Value:    func() string { return string(chatview.ParseDisplay(app.Chat.Display.Get())) },
					OnChange: func(v string) { _ = app.Chat.Display.Set(v) },
					Options: []ui.Option[string]{
						{Value: string(chatview.DisplayFull), Label: locales.ChatDisplayFull(cx)},
						{Value: string(chatview.DisplayCollapseToolCalls), Label: locales.ChatDisplayCollapseToolCalls(cx)},
						{Value: string(chatview.DisplayCollapseTurns), Label: locales.ChatDisplayCollapseTurns(cx)},
					},
				},
			}),
			settingItem(cx, app, "chat.outline", motion.FormRow{
				TitleFunc:  func() string { return locales.ChatOutlineTitle(cx) },
				DetailFunc: func() string { return locales.ChatOutlineDescription(cx) },
				Control: motion.Switch{
					TestID:   "settings-chat-outline-switch",
					Checked:  app.Chat.OutlineEnabled.Get,
					OnChange: func(v bool) { _ = app.Chat.OutlineEnabled.Set(v) },
				},
			}),
		},
	}
}
