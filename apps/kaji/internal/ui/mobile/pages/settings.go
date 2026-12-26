package pages

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// PhoneSettings is the settings list: the computers, what the sessions use, the computer's own pages and settings, then the app's. Search finds a single setting in any of them.
func PhoneSettings(cx *core.Scope, app *state.AppState) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node { return MoreScreen(cx, app) })
}

// PhoneSettingsPage is the page of section id of state.SettingsSections.
func PhoneSettingsPage(cx *core.Scope, app *state.AppState, _ string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		motion.Look.Provide(cx, settingsLook(app))
		return screens.SettingsScreen(cx, app, false)
	})
}

// PhoneSection is one of the computer's own pages: its projects, its automations or the fleet. While ShellUIState.MoreDetailOpen it shows one of them in the list's place.
func PhoneSection(cx *core.Scope, app *state.AppState, nav state.NavSection) core.Node {
	if nav == state.NavProjects {
		return phone.ListPage(cx, func(cx *core.Scope) core.Node {
			motion.Look.Provide(cx, settingsLook(app))
			return screens.ProjectsScreen(cx, app, false)
		})
	}
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		if nav == state.NavAutomations {
			return screens.AutomationsScreen(cx, app)
		}
		return screens.FleetScreen(cx, app)
	})
}

// PhoneSettingsDetail is a page a settings page opens, with ShellUIState.OpenPhoneDetail(state.PhoneSettingsDetail, id). Every id it knows has its case here.
func PhoneSettingsDetail(cx *core.Scope, app *state.AppState, id string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		if choice, ok := strings.CutPrefix(id, settingsChoicePage); ok {
			return settingsChoiceScreen(cx, app, choice)
		}
		if host, ok := strings.CutPrefix(id, prefsui.SettingsHostPage); ok {
			return settingsHostScreen(cx, app, host)
		}
		return settingsGroupScreen(cx, app, state.SettingsGroup(strings.TrimPrefix(id, prefsui.SettingsGroupPage)))
	})
}

// MoreScreen is the list PhoneSettings opens on, under its header and the search.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	searching := core.NewSignal(cx, false)
	query := core.NewSignal(cx, "")
	phone.InPage(cx, searching.Get, func() {
		searching.Set(false)
		query.Set("")
	})
	return core.View{TestID: "more-surface", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.NavSettings(cx) }, phone.Back(cx, app), core.Show{When: func() bool { return !searching.Get() }, Then: func(*core.Scope) core.Node {
			return phone.IconButton{TestID: "settings-search-toggle", Icon: lucide.Search, Label: func() string { return locales.SidebarSearch(cx) }, OnPress: func() { searching.Set(true) }}
		}}),
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			return core.Group{settingsSearchField(cx, "settings-search", query.Get, query.Set, true), settingsResults(cx, app, query.Get)}
		}, Else: func(cx *core.Scope) core.Node { return prefsui.SettingsList(cx, app, screens.SettingsSectionInfo) }},
	}}
}

// settingShown reports whether the page of its section has the setting id of state.SettingsIndex in the phone's layout (tracked), so that the search leads to no page without it. Rows that wait for a computer or for something to choose count as shown.
func settingShown(cx *core.Scope, app *state.AppState, id string) bool {
	if !app.HasSetting(id) {
		return false
	}
	switch id {
	case "appearance.desktop-pet":
		return pet.Available(cx)
	case "appearance.theme", "appearance.workspace-tabs", "appearance.chat-width", "chat.display", "chat.outline":
		// settingsBesideList leaves these out.
		return false
	case "general.launch-at-login", "general.start-hidden":
		return screens.StartsAtLogin(cx)
	case "appearance.code-font":
		return screens.HasCodeFonts(cx)
	case "general.enter-to-send", "hosts.pair", "hosts.directory-sync", "hub.directory-sync":
		return !screens.SettingsOnTouch(cx)
	case "daemon.home", "daemon.cli", "daemon.service", "daemon.keep-running", "daemon.manage-built-in", "daemon.quit-guard", "daemon.keep-awake", "daemon.running-work", "daemon.update-restarts":
		return screens.SettingsLocalDaemon(cx)
	}
	return !strings.HasPrefix(id, "terminal.") || !screens.SettingsOnTouch(cx)
}

// settingsGroupScreen lists the sections of a group.
func settingsGroupScreen(cx *core.Scope, app *state.AppState, g state.SettingsGroup) core.Node {
	var rows []core.Node
	for _, sec := range state.SettingsSections {
		if sec.Group == g {
			rows = append(rows, prefsui.SettingsNav(cx, app, sec, screens.SettingsSectionInfo))
		}
	}
	return core.View{TestID: "settings-group", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return prefsui.SettingsPhoneGroup(cx, g) }, phone.Back(cx, app), nil),
		phone.Column("settings-group-list", core.View{Style: core.Style{Padding: core.Edges{Top: 2}}, Children: []core.Node{phone.Card(cx, "", rows...)}}),
	}}
}

// settingsResults are the sections and settings a query finds, by their names in the app's language and the words of state.SettingsIndex.
func settingsResults(cx *core.Scope, app *state.AppState, query func() string) core.Node {
	icons := map[string]phone.Icon{}
	items := core.NewMemoFunc(cx, func() []base.CommandItem {
		var out []base.CommandItem
		paths := map[string]string{}
		for _, sec := range state.SettingsSections {
			label, group, icon := screens.SettingsSectionInfo(cx, sec)
			path := label
			if group != "" && group != label {
				path = group + " › " + label
			} else {
				group = ""
			}
			paths[sec.ID], icons[sec.ID] = path, icon
			if !prefsui.SettingsSectionShown(cx, sec.ID) {
				continue
			}
			out = append(out, base.CommandItem{ID: sec.ID, Label: label, Description: group})
		}
		words := locales.For(cx)
		for _, e := range state.SettingsIndex {
			if !settingShown(cx, app, e.ID) {
				continue
			}
			icons[e.ID] = icons[e.Section]
			out = append(out, base.CommandItem{ID: e.ID, Label: e.Title(words), Description: paths[e.Section], Keywords: e.Keywords})
		}
		return out
	}, nil)
	found := core.NewMemoFunc(cx, func() []base.CommandItem {
		if strings.TrimSpace(query()) == "" {
			return nil
		}
		return slices.Clip(base.FilterCommands(items.Get(), query()))
	}, nil)
	return core.Show{When: func() bool { return len(found.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return strings.TrimSpace(query()) != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "settings-search-empty", Children: []core.Node{phone.EmptyList(cx, lucide.Search, func() string { return locales.CommandNoResults(cx) })}}
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return phone.Column("settings-search-results", phone.Card(cx, "", core.Each(found.Get, func(i base.CommandItem) string { return i.ID }, func(cx *core.Scope, item func() base.CommandItem, _ func() int) core.Node {
			id := item().ID
			return prefsui.SettingsLine{TestID: "settings-result-" + id, Icon: icons[id], Title: func() string { return item().Label }, Detail: func() string { return item().Description }, OnPress: func() { app.OpenSetting(id) }}
		})))
	}}
}
