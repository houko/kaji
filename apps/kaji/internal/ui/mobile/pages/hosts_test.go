//go:build !js

package pages

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHosts mounts a page of a phone that has paired hosts and is connected to none.
func startHosts(t *testing.T, hosts []state.HostEntry, page func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		s.CompactLayout.Set(true)
		s.Hosts.Set(hosts)
		return core.View{Style: phone.Fill, Children: []core.Node{page(cx, s)}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()
	return app, s
}

// Computers of one name are told apart by their address. One whose name is its own has no address in the row.
func TestHostsOfOneNameShowTheirAddress(t *testing.T) {
	app, _ := startHosts(t, []state.HostEntry{
		{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"},
		{ID: "b", Name: "studio", URL: "ws://100.64.0.2:6767/ws", Transport: protocol.SessionTransportTailscale},
		{ID: "c", Name: "laptop", URL: "ws://192.168.1.30:6767/ws"},
	}, PhoneNoHost)
	for id, address := range map[string]string{"a": "192.168.1.20:6767", "b": "100.64.0.2:6767"} {
		if !app.Exists("id:connect-" + id + " >> text:/" + address + "/") {
			t.Errorf("the row of %s does not show %s", id, address)
		}
	}
	if app.Exists("id:connect-c >> text:/192/") {
		t.Error("a computer with a name of its own shows its address")
	}
}

// Another computer is offline since it stopped answering, however long it had answered before.
func TestAnotherComputerIsOfflineSinceItWasLost(t *testing.T) {
	host := state.HostEntry{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}
	app, s := startHosts(t, []state.HostEntry{host}, func(*core.Scope, *state.AppState) core.Node { return core.View{} })
	now := time.Date(2026, 12, 24, 21, 0, 0, 0, time.UTC)
	listed, lost := time.Date(2026, 12, 24, 9, 10, 0, 0, time.UTC), time.Date(2026, 12, 24, 17, 40, 0, 0, time.UTC)
	words := func(remote state.RemoteHost) string {
		app.Post(func() { s.RemoteSessions.Set(map[string]state.RemoteHost{"a": remote}) })
		app.Settle()
		return core.Untracked(s.Scope, func() string { return hostview.Words(s.Scope, s, host, now) })
	}
	since := func(at time.Time) string {
		return locales.PhSettingsOff(s.Scope, hostview.Since(s.Scope, at, now))
	}
	if got := words(state.RemoteHost{ID: "a", Status: state.RemoteOffline, Fetched: listed, Lost: lost}); got != since(lost) {
		t.Errorf("a computer lost at 17:40 is %q", got)
	}
	if got := words(state.RemoteHost{ID: "a", Status: state.RemoteOffline, Fetched: listed}); got != locales.HomeHostOffline(s.Scope) {
		t.Errorf("a computer lost at an unknown time is %q", got)
	}
	// It is not offline before the first try has failed.
	app.Post(func() { s.DialingHosts.Set(map[string]bool{"a": true}) })
	if got := words(state.RemoteHost{ID: "a", Status: state.RemoteOffline, Fetched: listed, Lost: lost}); got != locales.PhSettingsConnecting(s.Scope) {
		t.Errorf("a computer that is dialed is %q", got)
	}
}

// Pairing another device, copying folders and sending with Return are for the computer itself, and neither a page nor the search offers them on a phone.
func TestPhoneSettingsLeaveOutDesktopTools(t *testing.T) {
	section := func(id string) *nsgotest.App {
		app, _ := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
			s.SettingsSection.Set(id)
			s.Shell.MoreDetailOpen.Set(true)
			return PhoneSettingsPage(cx, s, id)
		})
		if !app.Exists("id:settings-page-" + id) {
			t.Fatalf("the page %s did not open", id)
		}
		return app
	}
	app := section(state.SettingsHosts)
	if !app.Exists("id:settings-add-host") || app.Exists("id:settings-pair") || app.Exists("id:settings-item-hosts.directory-sync") {
		t.Error("the page of the computers offers what belongs on the computer")
	}
	app = section(state.SettingsTunnels)
	if !app.Exists("id:settings-item-hub.add-host") || app.Exists("id:settings-item-hub.directory-sync") {
		t.Error("the page of the hub offers the folder sync")
	}
	if len(section(state.SettingsGeneral).QueryMounted("id:settings-item-general.enter-to-send")) > 0 {
		t.Error("General offers to send with Return, which starts a new line on a phone")
	}
	if app = section(state.SettingsAppearance); len(app.QueryMounted("id:settings-item-appearance.interface-size")) == 0 || len(app.QueryMounted("id:settings-item-appearance.code-size")) == 0 {
		t.Error("Appearance leaves out the interface size or the code size")
	}
	if len(app.QueryMounted("id:settings-item-appearance.code-font")) > 0 {
		t.Error("Appearance offers a font for code, though a phone does not tell its fonts")
	}
	app, _ = startHosts(t, nil, MoreScreen)
	app.Press("id:settings-search-toggle")
	app.Type("id:settings-search", "zoom")
	app.Settle()
	if !app.Exists("id:settings-result-appearance.interface-size") {
		t.Error("the search misses the interface size")
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "newline")
	app.Settle()
	if app.Exists("id:settings-result-general.enter-to-send") {
		t.Error("the search finds sending with Return")
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "sync")
	app.Settle()
	if app.Exists("id:settings-result-hosts.directory-sync") || app.Exists("id:settings-result-hub.directory-sync") {
		t.Error("the search finds the folder sync")
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "pair")
	app.Settle()
	if app.Exists("id:settings-result-hosts.pair") {
		t.Error("the search finds the pairing code")
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "tab row")
	app.Settle()
	if app.Exists("id:settings-result-appearance.workspace-tabs") {
		t.Error("the search finds the workspace tab row, which the page leaves out")
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "theme")
	app.Settle()
	if app.Exists("id:settings-result-appearance.theme") || !app.Exists("id:settings-result-appearance.color-theme") {
		t.Error("the search for a theme does not lead to the grid of themes alone")
	}
}

// searchSettings opens the search over MoreScreen and returns whether a query lists the setting or section id.
func searchSettings(app *nsgotest.App) func(query, id string) bool {
	app.Press("id:settings-search-toggle")
	return func(query, id string) bool {
		app.Clear("id:settings-search")
		app.Type("id:settings-search", query)
		app.Settle()
		return len(app.QueryMounted("id:settings-result-"+id)) > 0
	}
}

// A phone has no terminal settings, no daemon of its own, no login and no keys to record, and its Return key only starts a new line, so its search leads to none of them. A narrow window on a computer has them all.
func TestPhoneSearchLeavesOutTheComputersOwnSettings(t *testing.T) {
	queries := map[string]string{"terminal.font-size": "terminal", state.SettingsShortcuts: "shortcut", "daemon.service": "login", "daemon.quit-guard": "quit", "daemon.cli": "command line", "general.enter-to-send": "newline", "general.launch-at-login": "startup"}
	app, _ := startHosts(t, nil, MoreScreen)
	onPhone := searchSettings(app)
	for id, query := range queries {
		if onPhone(query, id) {
			t.Errorf("searching %q on a phone finds %s", query, id)
		}
	}
	narrow := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.CompactLayout.Set(true)
		return core.View{Style: phone.Fill, Children: []core.Node{MoreScreen(cx, s)}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	narrow.Settle()
	onComputer := searchSettings(narrow)
	for id, query := range queries {
		if !onComputer(query, id) {
			t.Errorf("searching %q in a narrow window on a computer misses %s", query, id)
		}
	}
}

// A phone's conversation folds its finished turns by itself, has no outline and is as wide as the screen, and a phone does not tell its fonts, so none of these is a setting there.
func TestPhoneLeavesOutTheChatDisplay(t *testing.T) {
	page, _ := startSettings(t, state.SettingsAppearance)
	more, _ := startHosts(t, nil, MoreScreen)
	finds := searchSettings(more)
	for id, query := range map[string]string{"chat.display": "collapse", "chat.outline": "outline", "appearance.chat-width": "chat width", "appearance.code-font": "code font"} {
		if len(page.QueryMounted("id:settings-item-"+id)) > 0 {
			t.Errorf("Appearance shows %s", id)
		}
		if finds(query, id) {
			t.Errorf("searching %q finds %s", query, id)
		}
	}
}

// The search knows a setting by the name its page shows, in the app's language.
func TestPhoneSearchInJapanese(t *testing.T) {
	app, _ := startHosts(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		cx.SetLocale("ja")
		return MoreScreen(cx, s)
	})
	name := locales.In("ja").DaemonHostMachine()
	if finds := searchSettings(app); !finds(name, "daemon.host-machine") || !app.Exists("id:settings-result-daemon.host-machine >> text:"+name) {
		t.Errorf("searching %q does not find the setting under that name", name)
	}
}

// Every setting the search finds has its row on the page the result opens.
func TestPhoneSearchFindsOnlyWhatItsPagesShow(t *testing.T) {
	// These rows wait for a connected computer, or for a choice or data that brings them up.
	waits := func(id string) bool {
		return strings.HasPrefix(id, "access.") || strings.HasPrefix(id, "tunnels.") || strings.HasPrefix(id, "daemon.placement") || slices.Contains([]string{"daemon.cluster", "appearance.plugin-theme", "notifications.volume", "metadata.model", "backup-models.add", "general.failed-checks", "cleanup.inactive-action", "about.licenses", "daemon.proxy", "daemon.storage", "skills.repository", "worktrees.folder", "prompts.quick-replies", "metadata.suggest-replies"}, id)
	}
	more, _ := startHosts(t, nil, MoreScreen)
	finds := searchSettings(more)
	en := locales.In("en")
	found := 0
	for _, sec := range state.SettingsSections {
		app, s := startHosts(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
			s.SettingsSection.Set(sec.ID)
			s.Shell.MoreDetailOpen.Set(true)
			return PhoneSettingsPage(cx, s, sec.ID)
		})
		for _, e := range state.SettingsIndex {
			if e.Section != sec.ID || waits(e.ID) || !finds(e.Title(en), e.ID) {
				continue
			}
			found++
			app.Post(func() { s.OpenSetting(e.ID) })
			app.Settle()
			if len(app.QueryMounted("id:settings-item-"+e.ID)) == 0 {
				t.Errorf("the search finds %s, which its page %s does not have", e.ID, sec.ID)
			}
		}
	}
	if found < 50 {
		t.Errorf("the search found only %d settings by their names", found)
	}
}

// Pairing a computer again needs the computer, so removing it asks first.
func TestPhoneAsksBeforeRemovingAComputer(t *testing.T) {
	app, s := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		return PhoneSettingsDetail(cx, s, prefsui.SettingsHostPage+"a")
	})
	app.Press("id:settings-host-remove")
	app.WaitFor("id:settings-host-remove-confirm", time.Second)
	if len(s.Hosts.GetUntracked()) != 1 {
		t.Fatal("the computer was removed without asking")
	}
	app.Press("id:settings-host-remove-cancel")
	app.WaitForGone("id:settings-host-remove-confirm", time.Second)
	if len(s.Hosts.GetUntracked()) != 1 {
		t.Fatal("cancelling removed the computer")
	}
	app.Press("id:settings-host-remove")
	app.WaitFor("id:settings-host-remove-confirm", time.Second)
	app.Press("id:settings-host-remove-confirm")
	app.WaitUntil(time.Second, func() bool { return len(s.Hosts.GetUntracked()) == 0 })
}

// A computer that no longer takes the phone's credential is not said to be asleep.
func TestRefusedComputerAsksForPairing(t *testing.T) {
	app, s := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.ActiveHostID.Set("a")
		s.ConnStatus.Set("error")
		return PhoneSettingsDetail(cx, s, prefsui.SettingsHostPage+"a")
	})
	app.WaitFor("id:settings-host >> text:/does not answer/", time.Second)
	app.Post(func() { s.RefusedHostID.Set("a") })
	app.WaitFor("id:settings-host >> text:Pair studio again", time.Second)
	if app.Exists("text:/does not answer/") || !app.Exists("id:settings-host-pair") || app.Exists("id:settings-host-connect") {
		t.Error("the page still offers to reconnect")
	}
}

// startSettings opens a section of the settings as its page at 320 points.
func startSettings(t *testing.T, section string) (*nsgotest.App, *state.AppState) {
	t.Helper()
	app, s := startHosts(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SettingsSection.Set(section)
		s.Shell.MoreDetailOpen.Set(true)
		return PhoneSettingsPage(cx, s, section)
	})
	app.Resize(320, 720)
	app.Settle()
	return app, s
}

func TestPhoneThemesFillTwoColumns(t *testing.T) {
	app, s := startSettings(t, state.SettingsAppearance)
	_ = s.AppearancePref.Set("dark")
	app.Settle()
	picker := app.Find("id:theme-picker").WindowFrame()
	cards := app.Query("id:theme-picker >> role:button")
	if len(cards) < 4 || picker.Size.Width < 250 {
		t.Fatalf("%d cards in %v points", len(cards), picker.Size.Width)
	}
	for i, c := range cards {
		f := c.WindowFrame()
		at := picker.Origin.X + core.Points(i%2)*(picker.Size.Width+8)/2
		if want := (picker.Size.Width - 8) / 2; f.Size.Width < want-1 || f.Size.Width > want+1 || f.Origin.X < at-1 || f.Origin.X > at+1 {
			t.Errorf("%s is %v wide at %v, want %v at %v", c.Props.TestID, f.Size.Width, f.Origin.X, want, at)
		}
	}
	chosen, plain := app.Find("id:theme-choice-dark").Style, app.Find("id:theme-choice-light").Style
	if chosen.Background != plain.Background || chosen.BorderColor == plain.BorderColor {
		t.Errorf("the chosen theme differs by more or less than its ring: %+v and %+v", chosen, plain)
	}
}

func TestPhoneInstructionsFillTheCard(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app, s := startSettings(t, state.SettingsModels)
	app.Post(func() {
		if err := s.AddHostFromPairing(d.WSURL(), "studio"); err != nil {
			t.Error(err)
		}
	})
	app.WaitFor("id:settings-auto-compact-instructions", 10*time.Second)
	field := app.Find("id:settings-auto-compact-instructions").WindowFrame()
	if field.Origin.X != 32 || field.Size.Width != 320-2*32 {
		t.Errorf("the field is %v wide at %v, want all of the card", field.Size.Width, field.Origin.X)
	}
}

// A computer whose settings were not read shows a dash in each row and why, and no row opens a choice.
func TestPhoneSettingsOfAnUnreadComputer(t *testing.T) {
	app, _ := startSettings(t, state.SettingsModels)
	row := "id:settings-row-limits.turn-cost"
	app.WaitFor(row+" >> text:—", time.Second)
	if app.Exists("id:settings-limits-turn-cost") {
		t.Error("an unread limit opens its choices")
	}
	if n := len(app.Query("id:settings-host-notice")); n != 1 {
		t.Errorf("%d lines say why, want one", n)
	}
	if app.Enabled("id:settings-metadata-instructions") {
		t.Error("the instructions of an unread computer take text")
	}
}
