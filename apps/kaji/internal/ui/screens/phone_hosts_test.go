//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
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

// Pairing another device and copying folders are for the computer itself, and neither a page nor the search offers them on a phone.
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
	app, _ = startHosts(t, nil, MoreScreen)
	app.Press("id:settings-search-toggle")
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

// Pairing a computer again needs the computer, so removing it asks first.
func TestPhoneAsksBeforeRemovingAComputer(t *testing.T) {
	app, s := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		return PhoneSettingsDetail(cx, s, settingsHostPage+"a")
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
		return PhoneSettingsDetail(cx, s, settingsHostPage+"a")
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
	app, _ := startSettings(t, state.SettingsModels)
	field := app.Find("id:settings-auto-compact-instructions").WindowFrame()
	if field.Origin.X != 32 || field.Size.Width != 320-2*32 {
		t.Errorf("the field is %v wide at %v, want all of the card", field.Size.Width, field.Origin.X)
	}
}
