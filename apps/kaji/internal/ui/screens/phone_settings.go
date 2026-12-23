package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// PhoneSettings is the settings list.
func PhoneSettings(cx *core.Scope, app *state.AppState) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node { return MoreScreen(cx, app) })
}

// PhoneSettingsPage is the page of section id of state.SettingsSections.
func PhoneSettingsPage(cx *core.Scope, app *state.AppState, _ string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node { return SettingsScreen(cx, app, false) })
}

// PhoneSection is one of the computer's own pages: its projects, its automations or the fleet. While ShellUIState.MoreDetailOpen it shows one of them in the list's place.
func PhoneSection(cx *core.Scope, app *state.AppState, nav state.NavSection) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		switch nav {
		case state.NavProjects:
			return ProjectsScreen(cx, app, false)
		case state.NavAutomations:
			return AutomationsScreen(cx, app)
		}
		return FleetScreen(cx, app)
	})
}

// PhoneSettingsDetail is a page a settings page opens, with ShellUIState.OpenPhoneDetail(state.PhoneSettingsDetail, id). Every id it knows has its case here.
func PhoneSettingsDetail(cx *core.Scope, app *state.AppState, _ string) core.Node {
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return phone.PageHeader(cx, func() string { return "" }, phone.Back(cx, app), nil)
	})
}
