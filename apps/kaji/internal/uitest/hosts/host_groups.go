//go:build !js

package hosts

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHostGroups starts the app beside two saved computers, one with workspaces and one without, and returns the IDs of the workspaces.
func startHostGroups(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState, []string) {
	t.Helper()
	local, build, spare := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	var ids []string
	cl := fixture.DialTestDaemon(t, build)
	for _, title := range []string{"Retry failed invoices", "Cursor pagination"} {
		res, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Workspace.ID)
	}
	saved, err := json.Marshal([]state.HostEntry{{ID: "build", Name: "Build Server", URL: build.WSURL(), Color: "amber"}, {ID: "attic", Name: "Attic", URL: spare.WSURL(), Color: "sky"}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, append([]nsgotest.Option{fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)})}, opts...)...)
	return app, st, ids
}

// HostGroups has each other computer as a group of the sidebar with its workspaces, which folds, and starts a workspace on one from the button beside its name, also on one that has none yet. What was typed for the computer it leaves is there again on the way back.
func HostGroups(t *testing.T) {
	app, st, ids := startHostGroups(t, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	const build, attic = "id:sidebar-host-build", "id:sidebar-host-attic"
	app.WaitFor(build+" >> id:host-ws-row-build-"+ids[0], 15*time.Second)
	app.WaitFor(build+" >> id:host-ws-row-build-"+ids[1], 3*time.Second)
	app.WaitFor(attic, 15*time.Second)
	if app.Find(attic).Frame.Origin.Y >= app.Find(build).Frame.Origin.Y {
		t.Fatal("the computers are not listed by name")
	}
	app.Settle()
	app.Screenshot("host-groups/sidebar")

	app.Press("id:sidebar-host-toggle-build")
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Press("id:sidebar-host-toggle-build")
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)

	// With many computers those the user has not folded or opened show only their name.
	app.Post(func() {
		st.Hosts.Set(append(slices.Clone(st.Hosts.GetUntracked()), state.HostEntry{ID: "lab", Name: "Lab", URL: "ws://127.0.0.1:1/ws"}))
	})
	app.Settle()
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Post(func() { _ = st.Shell.CollapsedSections.Set(nil) })
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.WaitFor("id:sidebar-host-status-build", 3*time.Second)
	app.Settle()
	app.Screenshot("host-groups/folded")
	app.Press("id:sidebar-host-toggle-build")
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)

	const typed = "Look into the failed invoices"
	app.Post(func() { st.Home.SetDraft(typed) })
	app.Press("id:sidebar-host-new-attic")
	app.WaitFor("id:new-workspace-dialog", 15*time.Second)
	if draft := fixture.ReadState(app, st.Home.Draft); draft != "" {
		t.Fatalf("the task for the other computer came along: %q", draft)
	}
	if host := fixture.ReadState(app, st.ActiveHostID.GetUntracked); host != "attic" {
		t.Fatalf("the dialog starts a workspace on %q", host)
	}
	// The computer that was active is a group of its own now.
	app.WaitFor("id:sidebar-host-local", 15*time.Second)
	app.WaitForGone(attic, 3*time.Second)
	app.Settle()
	app.Screenshot("host-groups/new-workspace")

	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	app.Press("id:sidebar-host-new-local")
	app.WaitFor("id:new-workspace-dialog", 15*time.Second)
	if draft := fixture.ReadState(app, st.Home.Draft); draft != typed {
		t.Fatalf("back on the first computer its task is %q", draft)
	}
}

// HostGroupsPhone is HostGroups on a phone's Spaces page, where the button starts a session.
func HostGroupsPhone(t *testing.T) {
	app, st, ids := startHostGroups(t, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-host-build >> id:host-ws-row-build-"+ids[0], 15*time.Second)
	app.WaitFor("id:sidebar-host-attic", 15*time.Second)
	app.Settle()
	app.Screenshot("host-groups/phone")

	app.Press("id:sidebar-host-toggle-build")
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Press("id:sidebar-host-new-build")
	app.WaitFor("id:compose", 15*time.Second)
	if host := fixture.ReadState(app, st.ActiveHostID.GetUntracked); host != "build" {
		t.Fatalf("the session starts on %q", host)
	}
}
