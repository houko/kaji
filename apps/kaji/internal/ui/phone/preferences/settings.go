package preferences

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The pages PhoneSettingsDetail knows besides a choice's (settingsChoicePage): a group of sections and a paired computer.
const (
	SettingsGroupPage = "group:"
	SettingsHostPage  = "host:"
)

func SettingsOpenDetail(app *state.AppState, id string) {
	app.Shell.OpenPhoneDetail(state.PhoneSettingsDetail, id)
}

// OpenSettingsPage shows a section of state.SettingsSections over the list.
func OpenSettingsPage(app *state.AppState, id string) {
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

func SettingsList(cx *core.Scope, app *state.AppState, info func(*core.Scope, state.SettingsSectionDef) (string, string, func() *core.SVG)) core.Node {
	sh := app.Shell
	dest := func(nav state.NavSection) func() { return func() { sh.OpenMoreDestination(nav) } }
	group := func(g state.SettingsGroup, icon phone.Icon, value func() string) core.Node {
		return SettingsLine{TestID: "settings-group-" + string(g), Icon: icon, Title: func() string { return SettingsPhoneGroup(cx, g) }, Value: value, Push: true, OnPress: func() { SettingsOpenDetail(app, SettingsGroupPage+string(g)) }}
	}
	computer := []core.Node{
		SettingsLine{TestID: "more-projects", Icon: lucide.FolderGit2, Title: func() string { return locales.NavProjects(cx) }, Value: settingsCount(func() int { return len(app.Projects.Get()) }, strconv.Itoa), Push: true, OnPress: dest(state.NavProjects)},
		SettingsLine{TestID: "more-automations", Icon: lucide.Timer, Title: func() string { return locales.NavAutomations(cx) }, Value: settingsCount(func() int { return settingsRunning(app) }, func(n int) string { return locales.PhSettingsRunning(cx, n) }), Push: true, OnPress: dest(state.NavAutomations)},
		SettingsLine{TestID: "more-remote-desktop", Icon: lucide.AppWindow, Title: func() string { return locales.NavRemoteDesktop(cx) }, Push: true, OnPress: app.RemoteDesktop.Show},
		group(state.SettingsGroupSessions, lucide.Bot, settingsCount(func() int { return settingsReady(app) }, func(n int) string { return locales.PhSettingsReady(cx, n) })),
		group(state.SettingsGroupCode, lucide.Braces, nil),
		group(state.SettingsGroupConnections, lucide.Network, nil),
	}
	var own []core.Node
	for _, sec := range state.SettingsSections {
		if sec.Group == "" || sec.Group == state.SettingsGroupGeneral {
			own = append(own, SettingsNav(cx, app, sec, info))
		}
	}
	cards := []core.Node{SettingsComputers(cx, app), settingsUsageCard(cx, app), phone.Card(cx, "", computer...)}
	if app.Cloudflare != nil {
		cards = append(cards, phone.Card(cx, "", SettingsLine{TestID: "more-cloudflare", Icon: lucide.Cloud, Title: func() string { return "Cloudflare" }, Push: true, OnPress: app.Cloudflare.Show}))
	}
	list := phone.Column("more-scroll", core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Top: 2}}, Children: append(cards, phone.Card(cx, "", own...))})
	return core.View{TestID: "more-list", Style: phone.Fill, Children: []core.Node{list}}
}

// SettingsSectionShown reports whether the settings have the section id here (tracked): keyboard shortcuts are only for a window with a keyboard.
func SettingsSectionShown(cx *core.Scope, id string) bool {
	idiom := cx.Env().Idiom()
	return id != state.SettingsShortcuts || idiom == core.IdiomDesktop || idiom == core.IdiomMac
}

// SettingsNav is the row that opens a section.
func SettingsNav(cx *core.Scope, app *state.AppState, sec state.SettingsSectionDef, info func(*core.Scope, state.SettingsSectionDef) (string, string, func() *core.SVG)) core.Node {
	_, _, icon := info(cx, sec)
	row := SettingsLine{TestID: "settings-nav-" + sec.ID, Icon: icon, Title: func() string { label, _, _ := info(cx, sec); return label }, Push: true, OnPress: func() { OpenSettingsPage(app, sec.ID) }}
	switch sec.ID {
	case state.SettingsAppearance:
		row.Value = func() string { return appearanceName(cx, app.AppearancePref.Get()) }
	case state.SettingsShortcuts:
		return core.Show{When: func() bool { return SettingsSectionShown(cx, sec.ID) }, Then: func(*core.Scope) core.Node { return row }}
	}
	return row
}

func SettingsPhoneGroup(cx *core.Scope, g state.SettingsGroup) string {
	switch g {
	case state.SettingsGroupSessions:
		return locales.PhSettingsSessions(cx)
	case state.SettingsGroupCode:
		return locales.PhSettingsCode(cx)
	}
	return locales.PhSettingsConnection(cx)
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
