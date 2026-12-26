package screens

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The pages PhoneSettingsDetail knows besides a choice's (settingsChoicePage): a group of sections and a paired computer.
const (
	settingsGroupPage = "group:"
	settingsHostPage  = "host:"
)

// PhoneSettings is the settings list: the computers, what the sessions use, the computer's own pages and settings, then the app's. Search finds a single setting in any of them.
func PhoneSettings(cx *core.Scope, app *state.AppState) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node { return MoreScreen(cx, app) })
}

// PhoneSettingsPage is the page of section id of state.SettingsSections.
func PhoneSettingsPage(cx *core.Scope, app *state.AppState, _ string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		motion.Look.Provide(cx, settingsLook(app))
		return SettingsScreen(cx, app, false)
	})
}

// PhoneSection is one of the computer's own pages: its projects, its automations or the fleet. While ShellUIState.MoreDetailOpen it shows one of them in the list's place.
func PhoneSection(cx *core.Scope, app *state.AppState, nav state.NavSection) core.Node {
	if nav == state.NavProjects {
		return phone.ListPage(cx, func(cx *core.Scope) core.Node {
			motion.Look.Provide(cx, settingsLook(app))
			return ProjectsScreen(cx, app, false)
		})
	}
	return phone.PushPage(cx, func(cx *core.Scope) core.Node {
		if nav == state.NavAutomations {
			return AutomationsScreen(cx, app)
		}
		return FleetScreen(cx, app)
	})
}

// PhoneSettingsDetail is a page a settings page opens, with ShellUIState.OpenPhoneDetail(state.PhoneSettingsDetail, id). Every id it knows has its case here.
func PhoneSettingsDetail(cx *core.Scope, app *state.AppState, id string) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		if choice, ok := strings.CutPrefix(id, settingsChoicePage); ok {
			return settingsChoiceScreen(cx, app, choice)
		}
		if host, ok := strings.CutPrefix(id, settingsHostPage); ok {
			return settingsHostScreen(cx, app, host)
		}
		return settingsGroupScreen(cx, app, state.SettingsGroup(strings.TrimPrefix(id, settingsGroupPage)))
	})
}

func settingsOpenDetail(app *state.AppState, id string) {
	app.Shell.OpenPhoneDetail(state.PhoneSettingsDetail, id)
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
		}, Else: func(cx *core.Scope) core.Node { return settingsList(cx, app) }},
	}}
}

// openSettingsPage shows a section of state.SettingsSections over the list.
func openSettingsPage(app *state.AppState, id string) {
	app.SettingsSection.Set(id)
	app.Shell.OpenMoreDestination(state.NavSettings)
	app.Shell.MoreDetailOpen.Set(true)
}

// settingsRunning counts the automations and workflows at work (tracked).
func settingsRunning(app *state.AppState) int {
	n := app.ScheduleRuntime.Get().SlotsInUse
	for _, r := range app.WorkflowRuns.Get() {
		if r.Status == "running" {
			n++
		}
	}
	return n
}

func settingsReady(app *state.AppState) int {
	n := 0
	for _, p := range app.Providers.Get() {
		if p.Enabled && p.Status == protocol.ProviderStatusReady {
			n++
		}
	}
	return n
}

// settingsCount is text with n, or nothing while there is none.
func settingsCount(n func() int, text func(int) string) func() string {
	return func() string {
		if v := n(); v > 0 {
			return text(v)
		}
		return ""
	}
}

func settingsList(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	dest := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	group := func(g state.SettingsGroup, icon phone.Icon, value func() string) core.Node {
		return settingsLine{TestID: "settings-group-" + string(g), Icon: icon, Title: func() string { return settingsPhoneGroup(cx, g) }, Value: value, Push: true, OnPress: func() { settingsOpenDetail(app, settingsGroupPage+string(g)) }}
	}
	computer := []core.Node{
		settingsLine{TestID: "more-projects", Icon: lucide.FolderGit2, Title: func() string { return locales.NavProjects(cx) }, Value: settingsCount(func() int { return len(app.Projects.Get()) }, strconv.Itoa), Push: true, OnPress: dest(state.NavProjects)},
		settingsLine{TestID: "more-automations", Icon: lucide.Timer, Title: func() string { return locales.NavAutomations(cx) }, Value: settingsCount(func() int { return settingsRunning(app) }, func(n int) string { return locales.PhSettingsRunning(cx, n) }), Push: true, OnPress: dest(state.NavAutomations)},
		settingsLine{TestID: "more-remote-desktop", Icon: lucide.AppWindow, Title: func() string { return locales.NavRemoteDesktop(cx) }, Push: true, OnPress: app.RemoteDesktop.Show},
		group(state.SettingsGroupSessions, lucide.Bot, settingsCount(func() int { return settingsReady(app) }, func(n int) string { return locales.PhSettingsReady(cx, n) })),
		group(state.SettingsGroupCode, lucide.Braces, nil),
		group(state.SettingsGroupConnections, lucide.Network, nil),
	}
	var own []core.Node
	for _, sec := range state.SettingsSections {
		if sec.Group == "" || sec.Group == state.SettingsGroupGeneral {
			own = append(own, settingsNav(cx, app, sec))
		}
	}
	cards := []core.Node{settingsComputers(cx, app), settingsUsageCard(cx, app), phone.Card(cx, "", computer...)}
	if app.Cloudflare != nil {
		cards = append(cards, phone.Card(cx, "", settingsLine{TestID: "more-cloudflare", Icon: lucide.Cloud, Title: func() string { return "Cloudflare" }, Push: true, OnPress: app.Cloudflare.Show}))
	}
	list := phone.Column("more-scroll", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 2}}, Children: append(cards, phone.Card(cx, "", own...))})
	return core.View{TestID: "more-list", Style: phone.Fill, Children: []core.Node{list}}
}

// settingsSectionShown reports whether the settings have the section id here (tracked): keyboard shortcuts are only for a window with a keyboard.
func settingsSectionShown(cx *core.Scope, id string) bool {
	idiom := cx.Env().Idiom()
	return id != state.SettingsShortcuts || idiom == core.IdiomDesktop || idiom == core.IdiomMac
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
	case "general.launch-at-login":
		return startsAtLogin(cx)
	case "appearance.code-font":
		return hasCodeFonts(cx)
	case "general.enter-to-send", "appearance.interface-size", "hosts.pair", "hosts.directory-sync", "hub.directory-sync":
		return !settingsOnTouch(cx)
	case "daemon.cli", "daemon.service", "daemon.keep-running", "daemon.manage-built-in", "daemon.quit-guard", "daemon.keep-awake", "daemon.running-work", "daemon.update-restarts":
		return settingsLocalDaemon(cx)
	}
	return !strings.HasPrefix(id, "terminal.") || !settingsOnTouch(cx)
}

// settingsNav is the row that opens a section.
func settingsNav(cx *core.Scope, app *state.AppState, sec state.SettingsSectionDef) core.Node {
	v := settingsSectionViews[sec.ID]
	row := settingsLine{TestID: "settings-nav-" + sec.ID, Icon: v.icon, Title: func() string { return v.label(cx) }, Push: true, OnPress: func() { openSettingsPage(app, sec.ID) }}
	switch sec.ID {
	case state.SettingsAppearance:
		row.Value = func() string { return appearanceName(cx, app.AppearancePref.Get()) }
	case state.SettingsShortcuts:
		return core.Show{When: func() bool { return settingsSectionShown(cx, sec.ID) }, Then: func(*core.Scope) core.Node { return row }}
	}
	return row
}

func settingsPhoneGroup(cx *core.Scope, g state.SettingsGroup) string {
	switch g {
	case state.SettingsGroupSessions:
		return locales.PhSettingsSessions(cx)
	case state.SettingsGroupCode:
		return locales.PhSettingsCode(cx)
	}
	return locales.PhSettingsConnection(cx)
}

// settingsGroupScreen lists the sections of a group.
func settingsGroupScreen(cx *core.Scope, app *state.AppState, g state.SettingsGroup) core.Node {
	var rows []core.Node
	for _, sec := range state.SettingsSections {
		if sec.Group == g {
			rows = append(rows, settingsNav(cx, app, sec))
		}
	}
	return core.View{TestID: "settings-group", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return settingsPhoneGroup(cx, g) }, phone.Back(cx, app), nil),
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
			label, group, icon := SettingsSectionInfo(cx, sec)
			path := label
			if group != "" && group != label {
				path = group + " › " + label
			} else {
				group = ""
			}
			paths[sec.ID], icons[sec.ID] = path, icon
			if !settingsSectionShown(cx, sec.ID) {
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
			return settingsLine{TestID: "settings-result-" + id, Icon: icons[id], Title: func() string { return item().Label }, Detail: func() string { return item().Description }, OnPress: func() { app.OpenSetting(id) }}
		})))
	}}
}

// appearanceName is the chosen appearance by name.
func appearanceName(cx *core.Scope, pref string) string {
	switch pref {
	case "light":
		return locales.SettingsThemeLight(cx)
	case "dark":
		return locales.SettingsThemeDark(cx)
	}
	return locales.SettingsThemeSystem(cx)
}
