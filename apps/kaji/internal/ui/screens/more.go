package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// MoreScreen is the phone's Settings: the computer's other pages and the settings about it, then the settings of the app itself. Search finds a single setting in any of them.
func MoreScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	searching := core.NewSignal(cx, false)
	query := core.NewSignal(cx, "")
	stop := func() bool {
		if !searching.GetUntracked() {
			return false
		}
		searching.Set(false)
		query.Set("")
		return true
	}
	cx.OnBackPressWith(stop, core.BackOptions{Takes: searching.GetUntracked})
	search := func() string { return locales.SidebarSearch(cx) }
	return core.View{TestID: "more-surface", Style: phone.Fill, Children: []core.Node{
		phone.PageHeader(cx, func() string { return locales.NavSettings(cx) }, func() {
			if !stop() {
				app.Shell.MobileBack()
			}
		}, core.Show{When: func() bool { return !searching.Get() }, Then: func(*core.Scope) core.Node {
			return phone.IconButton{TestID: "settings-search-toggle", Icon: lucide.Search, Label: search, OnPress: func() { searching.Set(true) }}
		}}),
		core.Show{When: searching.Get, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				core.View{Style: core.Style{Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 8}, FlexShrink: core.NoShrink, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}, Children: []core.Node{
					ui.Input{TestID: "settings-search", Value: query.Get, OnChange: query.Set, PlaceholderFunc: search, LabelFunc: search, AutoFocus: true, Style: core.Style{MinHeight: core.Pt(phone.Target), FontSize: 16}},
				}},
				settingsResults(cx, app, query.Get),
			}
		}, Else: func(cx *core.Scope) core.Node { return settingsList(cx, app) }},
	}, StyleFunc: theme.Filled(colors.Background)}
}

// openSettingsPage shows a section of state.SettingsSections over the list.
func openSettingsPage(app *state.AppState, id string) {
	app.SettingsSection.Set(id)
	app.Shell.OpenMoreDestination(state.NavSettings)
	app.Shell.MoreDetailOpen.Set(true)
}

// settingsList is the list the phone's Settings opens on. A group unfolds its sections in place, which costs no more taps than a page of them and keeps the list in view.
func settingsList(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	page := func(id string, icon phone.Icon, text func() string, run func()) core.Node {
		return phone.SettingsRow{ActionRow: phone.ActionRow{TestID: id, Icon: icon, Text: text, Push: true, OnPress: run}}
	}
	dest := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	computer := []core.Node{
		page("more-projects", lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, dest(state.NavProjects)),
		page("more-automations", lucide.Timer, func() string { return locales.NavAutomations(cx) }, dest(state.NavAutomations)),
		page("more-fleet", lucide.Telescope, func() string { return locales.NavFleet(cx) }, dest(state.NavFleet)),
		page("more-remote-desktop", lucide.Monitor, func() string { return locales.NavRemoteDesktop(cx) }, app.RemoteDesktop.Show),
		page("more-usage", lucide.ChartColumn, func() string { return locales.NavUsage(cx) }, func() { app.UsageOpen.Set(true) }),
	}
	keyboard := func() bool {
		idiom := cx.Env().Idiom()
		return idiom == core.IdiomDesktop || idiom == core.IdiomMac
	}
	// Back from a section's page finds its group still open.
	expanded := core.NewSignal(cx, state.SettingsGroup(""))
	for _, sec := range state.SettingsSections {
		if sec.ID == app.SettingsSection.GetUntracked() {
			expanded.Set(sec.Group)
		}
	}
	var own []core.Node
	var previous state.SettingsGroup
	groupIcon := func(g state.SettingsGroup) phone.Icon {
		if g == state.SettingsGroupAgents {
			// Providers and Bots under it have the bot.
			return lucide.SquareTerminal
		}
		return settingsGroupIcon(g)
	}
	for _, sec := range state.SettingsSections {
		v, g := settingsSectionViews[sec.ID], sec.Group
		row := phone.SettingsRow{ActionRow: phone.ActionRow{TestID: "settings-nav-" + sec.ID, Icon: v.icon, Text: func() string { return v.label(cx) }, Push: true, OnPress: func() { openSettingsPage(app, sec.ID) }}}
		switch {
		case sec.ID == state.SettingsAppearance:
			row.Value = func() string { return appearanceName(cx, app.AppearancePref.Get()) }
			own = append(own, row)
		case sec.ID == state.SettingsShortcuts:
			own = append(own, core.Show{When: keyboard, Then: func(*core.Scope) core.Node { return row }})
		case g == "" || g == state.SettingsGroupGeneral:
			own = append(own, row)
		default:
			open := func() bool { return expanded.Get() == g }
			if g != previous {
				previous = g
				computer = append(computer, phone.SettingsRow{Open: open, ActionRow: phone.ActionRow{TestID: "settings-group-" + string(g), Icon: groupIcon(g), Text: func() string { return settingsGroupLabel(cx, g) }, OnPress: func() {
					expanded.Update(func(was state.SettingsGroup) state.SettingsGroup {
						if was == g {
							return ""
						}
						return g
					})
				}}})
			}
			row.Icon, row.Leading = nil, phone.NoIcon()
			computer = append(computer, core.Show{When: open, Then: func(*core.Scope) core.Node { return row }})
		}
	}
	list := phone.Column("more-scroll",
		phone.SectionHeader(cx, func() string { return phone.HostName(app) }, nil),
		phone.Actions(cx, computer...),
		core.View{Style: core.Style{Height: core.Pt(8)}},
		phone.SectionHeader(cx, func() string { return locales.PhoneApp(cx) }, nil),
		phone.Actions(cx, own...),
	)
	return core.View{TestID: "more-list", Style: phone.Fill, Children: []core.Node{list}}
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
			out = append(out, base.CommandItem{ID: sec.ID, Label: label, Description: group})
		}
		words := locales.For(cx)
		for _, e := range state.SettingsIndex {
			if e.ID == "about.local-update" && app.LocalUpdate == nil {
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
		return base.FilterCommands(items.Get(), query())
	}, nil)
	return core.Show{When: func() bool { return len(found.Get()) == 0 && strings.TrimSpace(query()) != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "settings-search-empty", Style: core.Style{Padding: core.Symmetric(12, phone.Inset)}, Children: []core.Node{phone.Label(func() string { return locales.CommandNoResults(cx) }, phone.TypeBody, phone.ColorsOf(cx).Muted, 0)}}
	}, Else: func(cx *core.Scope) core.Node {
		return phone.Column("settings-search-results", core.View{Children: []core.Node{core.Each(found.Get, func(i base.CommandItem) string { return i.ID }, func(cx *core.Scope, item func() base.CommandItem, _ func() int) core.Node {
			id := item().ID
			row := phone.Row{TestID: "settings-result-" + id, Avatar: phone.Avatar{Name: func() string { return item().Label }, Logo: icons[id]}, Title: func() string { return item().Label }, OnPress: func() { app.OpenSetting(id) }}
			if item().Description != "" {
				row.Detail = func() string { return item().Description }
			}
			return phone.Lined(cx, row)
		})}})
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
