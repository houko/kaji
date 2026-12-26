//go:build !js

package thread

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	deskworkspace "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestHeaderLeavesTheRequestToItsCard has the header offer deliveries only: what the session waits for is answered in its card, which the shortcut selects without answering, and a running session is stopped from the composer unless that shows no Stop.
func TestHeaderLeavesTheRequestToItsCard(t *testing.T) {
	s, host := startLive(t, nil, deskworkspace.DesktopHeader)
	app := s.state
	app.CompactLayout.Set(false)
	app.ActivePane.Set(state.PaneDiff)
	app.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: "/work", IsGitRepo: true, Branch: "fix", Dirty: true})
	turn := func(status protocol.SessionStatus, permissions []protocol.SessionPermissionRequest, questions []protocol.SessionQuestionRequest) {
		app.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
			a := all[0]
			a.Status, a.PendingPermissions, a.PendingQuestions = status, permissions, questions
			// Another session of the workspace has waited longer, so its card is the one on show.
			other := protocol.SessionSnapshot{ID: "b", WorkspaceID: "w", Cwd: "/work", Provider: "claude", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "other", SessionID: "b", ToolName: "Bash"}}}
			return []protocol.SessionSnapshot{a, other}
		})
		s.Settle()
	}
	button := func(when string, want bool) {
		t.Helper()
		if got := s.Exists("id:ship-primary"); got != want {
			t.Errorf("%s: the header has a primary button: %v, want %v", when, got, want)
		}
		if !s.Exists("id:ship-menu") {
			t.Errorf("%s: the header lost its menu", when)
		}
	}
	selects := func(key string) {
		t.Helper()
		app.Ship.PressPrimary.Set(true)
		s.Settle()
		card, _, _ := app.Slot.Current()
		if card.Key != key || !app.Shell.FocusAttentionSlot.Get() || app.ActivePane.Get() != state.PaneDiff {
			t.Errorf("the shortcut shows card %q over %s, asked for the focus: %v; want %q over the review", card.Key, app.ActivePane.Get(), app.Shell.FocusAttentionSlot.Get(), key)
		}
		app.Shell.FocusAttentionSlot.Set(false)
	}
	permission := []protocol.SessionPermissionRequest{{ID: "mine", SessionID: "a", ToolName: "Bash", CreatedAt: time.Now()}}
	question := []protocol.SessionQuestionRequest{{ID: "mine", SessionID: "a", CreatedAt: time.Now()}}

	turn(protocol.SessionStatusIdle, nil, nil)
	button("at rest", true)
	turn(protocol.SessionStatusRunning, permission, nil)
	button("a permission waits", false)
	selects("permission:mine")
	turn(protocol.SessionStatusRunning, nil, question)
	button("a question waits", false)
	selects("question:mine")
	if n := host.count(protocol.MsgPermissionRespReq); n != 0 {
		t.Errorf("the shortcut answered %d requests", n)
	}

	turn(protocol.SessionStatusRunning, nil, nil)
	button("running", false)
	app.ActivePane.Set(state.PaneDesign)
	s.Settle()
	button("running over the design pane, which has no composer", true)
	app.ActivePane.Set(state.PaneDiff)
	app.ComposerDraft.Set("And the tests")
	s.Settle()
	button("running with a draft, for which the composer shows Send", true)
	app.ComposerDraft.Set("")

	turn(protocol.SessionStatusRunning, permission, nil)
	app.Scope.Post(func() {
		app.Ship.Run(state.ShipCommit, 5*time.Second, func(context.Context, *client.Client, protocol.Workspace, func(state.ShipStage)) (state.ShipResult, error) {
			return state.ShipResult{}, errors.New("the hook failed")
		})
	})
	s.WaitUntil(5*time.Second, func() bool { return core.Untracked(app.Scope, app.Ship.Current).Phase == state.ShipFailed })
	s.Settle()
	button("a delivery failed while a permission waits", true)
}
