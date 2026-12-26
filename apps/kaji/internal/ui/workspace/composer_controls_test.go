//go:build !js && !android

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComposerSaysWhatReturnDoes(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		always := func() bool { return true }
		return dragdrop.Area{Children: []core.Node{ComposerDock(cx, s, nil, always, always, nil)}}
	}, nsgotest.Size(900, 400), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	levels := []protocol.AgentSelectOption{{ID: "low", Label: "Low"}, {ID: "high", Label: "High"}}
	modes := []protocol.SessionMode{{ID: "default", Label: "Ask first"}}
	app.Post(func() {
		s.Providers.Set([]protocol.ProviderSnapshotEntry{
			{Provider: "steers", Label: "Harbor", Enabled: true, Steers: true, Modes: modes, Models: []protocol.AgentModelDefinition{
				{ID: "deep", Label: "Deep", ThinkingOptions: levels}, {ID: "one", Label: "One", ThinkingOptions: levels[:1]}, {ID: "plain", Label: "Plain"}}},
			{Provider: "queues", Label: "Quay", Enabled: true, Modes: modes},
		})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Harbor", Cwd: "/work"}})
		s.SelectedWorkspaceID.Set("w")
		s.ComposerProvider.Set("steers")
		s.ComposerMode.Set("default")
		s.ComposerModel.Set("deep")
		s.ComposerThinking.Set("high")
	})
	says := func(want string) {
		t.Helper()
		app.Settle()
		if got := app.Find("id:session-composer-input").Input.Placeholder; got != want {
			t.Errorf("the composer says %q, want %q", got, want)
		}
	}
	agent := func(provider string, status protocol.SessionStatus, asks ...protocol.SessionPermissionRequest) {
		app.Post(func() {
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Provider: provider, Status: status, PendingPermissions: asks}})
		})
	}

	const idle, queues = "Ask a session to work on this workspace...", "↩ queues a message for after this turn"
	says(idle)
	app.Post(func() { s.SelectedSessionID.Set("a") })
	agent("steers", protocol.SessionStatusIdle)
	says(idle)
	agent("steers", protocol.SessionStatusRunning)
	says("↩ queues a message, ⌘↩ steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "mod+shift+j") })
	says("↩ queues a message, ⇧⌘J steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "") })
	says(queues)
	app.Post(func() { s.Shell.ResetShortcut("composer.send.alternate") })
	agent("queues", protocol.SessionStatusRunning)
	says(queues)
	// With "Press Enter to send" off, Return starts a line, and the text names the key that sends.
	app.Post(func() { _ = s.EnterToSend.Set(false) })
	says("⌘↩ queues a message for after this turn")
	agent("steers", protocol.SessionStatusRunning)
	says("⌘↩ steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "") })
	says(idle)
	app.Post(func() { s.Shell.ResetShortcut("composer.send.alternate"); _ = s.EnterToSend.Set(true) })
	agent("steers", protocol.SessionStatusRunning, protocol.SessionPermissionRequest{ID: "p", SessionID: "a", ToolName: "Bash"})
	says("Type a reason and send to deny")

	for _, tc := range []struct{ model, thinking, want string }{
		{"deep", "high", "Harbor · Deep · High · Ask first"},
		{"deep", "", "Harbor · Deep · Ask first"},
		{"one", "low", "Harbor · One · Ask first"},
		{"plain", "high", "Harbor · Plain · Ask first"},
	} {
		app.Post(func() { s.ComposerModel.Set(tc.model); s.ComposerThinking.Set(tc.thinking) })
		app.Settle()
		if got := app.Find("id:composer-config-face >> text:/^Harbor/").Text; got != tc.want {
			t.Errorf("model %s, thinking %q: the chip says %q, want %q", tc.model, tc.thinking, got, tc.want)
		}
	}
}
