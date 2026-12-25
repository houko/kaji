//go:build !js

package mobile

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// setActivities gives the working sessions of the seeded workspaces something to do, for three minutes now.
func setActivities(app *nsgotest.App, st *state.AppState, clock func() time.Time, kinds map[string]protocol.ActivityKind) {
	app.Post(func() {
		since := clock().Add(-3*time.Minute - 10*time.Second)
		sessions := slices.Clone(st.Sessions.GetUntracked())
		for i := range sessions {
			if kind, ok := kinds[sessions[i].WorkspaceID]; ok {
				sessions[i].Status, sessions[i].Activity, sessions[i].TurnStartedAt = protocol.SessionStatusRunning, kind, &since
			}
		}
		st.Sessions.Set(sessions)
	})
	app.Settle()
}

// MobileSessionActivity covers the phone's rows of workspaces at work: each says what its session does, and changes with it.
func MobileSessionActivity(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	setActivities(app, st, time.Now, map[string]protocol.ActivityKind{"search": protocol.ActivityTesting, "search-ui": protocol.ActivityWriting, "invoice": protocol.ActivityBuilding, "main": protocol.ActivityWaiting})
	for id, says := range map[string]string{"search": "Running tests", "search-ui": "Writing code", "invoice": "Compiling", "main": "Waiting"} {
		app.WaitFor("id:ws-row-"+id+" >> text:"+says, 3*time.Second)
	}
	app.Screenshot("session-activity/phone")
	setActivities(app, st, time.Now, map[string]protocol.ActivityKind{"search": ""})
	app.WaitFor("id:ws-row-search >> text:Working", 3*time.Second)
}

// DesktopSessionActivity covers the sidebar's rows of workspaces at work: each says what its session does and for how long its turn has run.
func DesktopSessionActivity(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	var clock func() time.Time
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		clock = cx.Now
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	fixture.WaitState(t, app, 8*time.Second, func() bool { return len(st.Providers.GetUntracked()) > 0 })
	app.Settle()
	seedSpaces(app, st, clock, "Mac Studio")
	setActivities(app, st, clock, map[string]protocol.ActivityKind{"search": protocol.ActivityTesting, "relay": protocol.ActivityWriting, "invoice": protocol.ActivityBuilding, "main": protocol.ActivityCommand})
	app.WaitFor("id:sidebar-section-inbox:working", 3*time.Second)
	if !app.Exists("id:ws-row-search") {
		app.Press("id:sidebar-section-inbox:working")
	}
	app.WaitFor("id:ws-row-search", 3*time.Second)
	app.HoverOut()
	app.Settle()
	app.Screenshot("session-activity/sidebar")
	for id, says := range map[string]string{"search": "Running tests", "relay": "Writing code", "invoice": "Compiling", "main": "Running command"} {
		if got := app.WaitFor("id:ws-activity-"+id, 3*time.Second).Text; got != says {
			t.Errorf("the row of %s says %q, want %q", id, got, says)
		}
		if got := app.Find("id:ws-state-" + id).Text; got != "3m" {
			t.Errorf("the row of %s says its turn has run %q, want 3m", id, got)
		}
	}
	// What a session does must not take the room of its workspace's name.
	title := "id:ws-row-relay >> text:relay-reconnect"
	busy := app.Find(title).Frame.Size.Width
	setActivities(app, st, clock, map[string]protocol.ActivityKind{"relay": ""})
	app.WaitForGone("id:ws-activity-relay", 3*time.Second)
	if quiet := app.Find(title).Frame.Size.Width; busy != quiet {
		t.Errorf("the name of a workspace is %v wide while its session writes code, and %v otherwise", busy, quiet)
	}
}
