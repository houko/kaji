//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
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
