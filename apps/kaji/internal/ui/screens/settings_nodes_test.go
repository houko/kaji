//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The phone's Hosts page lists saved and linked daemons once each, and tells one that is offline from one whose link failed.
func TestPhoneNodes(t *testing.T) {
	app, s := startHosts(t, []state.HostEntry{{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"}}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.SettingsSection.Set(state.SettingsHosts)
		s.Shell.MoreDetailOpen.Set(true)
		return PhoneSettingsPage(cx, s, state.SettingsHosts)
	})
	s.HubHosts.Set([]protocol.ConnectedHost{
		{ID: "b", Name: "build", Status: "offline", Version: "0.1.0", Error: "connection lost"},
		{ID: "c", Name: "cloud", Status: "error", Error: "serverId changed"},
		{ID: "d", Name: "gone", Status: "offline", Disabled: true},
	})
	app.Resize(320, 720)
	app.Settle()
	for _, sel := range []string{
		"id:settings-node-a >> text:Offline",
		"id:settings-node-b >> text:Offline",
		"id:settings-node-b >> text:/v0.1.0/",
		"id:settings-node-c >> text:Failed",
		"id:settings-node-c >> text:/serverId changed/",
	} {
		if !app.Exists(sel) {
			t.Errorf("no %s", sel)
		}
	}
	if app.Exists("id:settings-node-d") {
		t.Error("a disabled link is listed")
	}
	f := app.Find("id:settings-node-c").WindowFrame()
	if f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320 {
		t.Errorf("the row leaves the screen: %+v", f)
	}
	app.Screenshot("nodes/phone")
}

// A computer that turns tasks away for its taints names them.
func TestPlacementWordsNameTaintsAndLabels(t *testing.T) {
	_, s := startHosts(t, nil, func(*core.Scope, *state.AppState) core.Node { return core.View{} })
	load := &protocol.HostLoad{Caps: protocol.PlacementConfig{Taints: []string{"ci", "team=web"}}}
	for reason, want := range map[string]string{
		protocol.PlacementTaint:  "Only tasks that tolerate the taints ci, team=web",
		protocol.PlacementLabels: "No automatic tasks: lacks a label the task needs",
	} {
		got := core.Untracked(s.Scope, func() string {
			return hostview.PlacementWords(s.Scope, protocol.PlacementHost{Reason: reason, Load: load})
		})
		if got != want {
			t.Errorf("%s reads %q, want %q", reason, got, want)
		}
	}
}
