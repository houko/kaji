package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneTeam is the Team tab.
func PhoneTeam(cx *core.Scope, app *state.AppState, _ *PhoneStudio) core.Node {
	return phone.TabPage(cx, func(cx *core.Scope) core.Node {
		// An open bot or group has a page of its own over this one.
		return core.Show{When: func() bool { return app.Bots.Enabled() && !app.Bots.DetailOpen() }, Then: func(cx *core.Scope) core.Node { return BotsScreen(cx, app) }, Else: func(cx *core.Scope) core.Node {
			return phone.TabHeader(cx, app, func() string { return locales.PhoneTeam(cx) }, nil)
		}}
	})
}

// PhoneBot is the page of the selected bot, whose ID is id.
func PhoneBot(cx *core.Scope, app *state.AppState, _ string) core.Node { return phoneBots(cx, app) }

// PhoneGroup is the page of the selected bot group, whose ID is id.
func PhoneGroup(cx *core.Scope, app *state.AppState, _ string) core.Node { return phoneBots(cx, app) }

func phoneBots(cx *core.Scope, app *state.AppState) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		// The host may not have sent it yet, or it may be gone.
		known := func() bool { return app.Bots.SelectedBot() != nil || app.Bots.SelectedGroup() != nil }
		return core.Show{When: known, Then: func(cx *core.Scope) core.Node { return BotsScreen(cx, app) }, Else: func(cx *core.Scope) core.Node {
			return phone.PageHeader(cx, func() string { return locales.BotsSectionTitle(cx) }, phone.Back(cx, app), nil)
		}}
	})
}

// phoneBotsAdd is a new bot, a new group, or bots kept in a folder.
func phoneBotsAdd(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	pick := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	title := func() string { return locales.BotsSectionTitle(cx) }
	return core.Group{
		phone.IconButton{TestID: "bots-add-open", Icon: lucide.Plus, Label: func() string { return locales.BotsNewBot(cx) }, OnPress: func() { open.Set(true) }},
		phone.Sheet{TestID: "bots-add", Open: open.Get, OnClose: func() { open.Set(false) }, Title: title, NoTitle: true, Children: []core.Node{phone.Actions(cx,
			phone.ActionRow{TestID: "bots-header-new-btn", Icon: lucide.Bot, Text: func() string { return locales.BotsNewBot(cx) }, OnPress: pick(func() { app.Bots.OpenNewBot("templates") })},
			phone.ActionRow{TestID: "bots-header-new-group-btn", Icon: lucide.Users, Text: func() string { return locales.BotsNewGroup(cx) }, OnPress: pick(func() { app.Bots.NewBotGroupOpen.Set(true) })},
			phone.ActionRow{TestID: "bots-header-import-btn", Icon: lucide.FolderInput, Text: func() string { return locales.BotsModalTabImport(cx) }, OnPress: pick(func() { app.Bots.OpenNewBot("import") })},
		)}},
	}
}

// PhoneTeamDetail is a page of the company's own, opened with ShellUIState.OpenPhoneDetail(state.PhoneTeamDetail, id). Every id it knows has its case here.
func PhoneTeamDetail(cx *core.Scope, app *state.AppState, _ *PhoneStudio, _ string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return phone.PageHeader(cx, func() string { return "" }, phone.Back(cx, app), nil)
	})
}
