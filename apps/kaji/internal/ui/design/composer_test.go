//go:build !js

package design

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A rebuilt composer drops the caret and the press in progress.
func TestComposerSurvivesProviderRefresh(t *testing.T) {
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/tmp/project"}})
		app.SelectedWorkspaceID.Set("ws-1")
		return Pane(cx, app)
	}, nsgotest.Size(900, 700))
	ui.Settle()
	ui.Type("id:design-brief", "Weekend hiking guide")
	brief, submit := ui.Find("id:design-brief").ID, ui.Find("id:design-submit").ID

	app.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "team", Extends: "claude"}})
	ui.Settle()
	app.ComposerProvider.Set("team")
	ui.Settle()

	if got := ui.Find("id:design-brief"); got.ID != brief || !got.Focused {
		t.Fatalf("the brief was rebuilt: view %d then %d, focused %v", brief, got.ID, got.Focused)
	}
	if got := ui.Find("id:design-submit").ID; got != submit {
		t.Fatalf("the submit button was rebuilt: view %d then %d", submit, got)
	}
}
