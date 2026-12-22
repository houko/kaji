package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneBotsAdd is what the compose key opens on the Bots tab: a new bot, a new group, or bots kept in a folder.
func PhoneBotsAdd(cx *core.Scope, app *state.AppState) core.Node {
	open := app.Shell.ComposeOpen
	pick := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	return phone.Sheet{TestID: "bots-add", Open: func() bool { return open.Get() && app.Shell.MobileTab() == state.MobileTabBots }, OnClose: func() { open.Set(false) }, Title: func() string { return locales.BotsSectionTitle(cx) }, NoTitle: true, Children: []core.Node{phone.Actions(cx,
		phone.ActionRow{TestID: "bots-header-new-btn", Icon: lucide.Bot, Text: func() string { return locales.BotsNewBot(cx) }, OnPress: pick(func() { app.Bots.OpenNewBot("templates") })},
		phone.ActionRow{TestID: "bots-header-new-group-btn", Icon: lucide.Users, Text: func() string { return locales.BotsNewGroup(cx) }, OnPress: pick(func() { app.Bots.NewBotGroupOpen.Set(true) })},
		phone.ActionRow{TestID: "bots-header-import-btn", Icon: lucide.FolderInput, Text: func() string { return locales.BotsModalTabImport(cx) }, OnPress: pick(func() { app.Bots.OpenNewBot("import") })},
	)}}
}
