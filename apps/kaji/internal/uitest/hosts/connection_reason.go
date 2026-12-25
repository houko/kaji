//go:build !js

package hosts

import (
	"context"
	"net/url"
	"os"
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

// ConnectionReason covers a host that stops answering: the chat and the host menu say why and offer another try, both forget it once the host answers, and a host that revoked this device offers to pair again instead.
func ConnectionReason(t *testing.T) {
	home := t.TempDir()
	start := func(addr string) *server.Daemon {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: addr})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	host := start("127.0.0.1:0")
	addr, err := url.Parse(host.WSURL())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "release-notes-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cl := fixture.DialTestDaemon(t, host)
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release notes", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Release notes"}, InitialPrompt: "Say hello"})
	if err != nil || ws.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	// Its row moves to another group when the turn ends, away from under a press.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		a, err := cl.GetSession(ctx, ws.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status == protocol.SessionStatusIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the turn is still %s", a.Status)
		}
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: host.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, fixture.FocusingViews(), nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:session-conversation", 8*time.Second)

	// The app tries again by itself for a moment before the drop counts as a failure.
	host.Close()
	app.WaitFor("id:timeline-sync-status", 10*time.Second)
	app.Settle()
	app.Screenshot("connection-reason/01-reconnecting")
	app.FastForward(10 * time.Second)
	app.WaitFor("id:timeline-sync-problem", 20*time.Second)
	app.WaitFor("id:timeline-sync-retry >> text:Retry", 3*time.Second)
	app.Settle()
	app.Screenshot("connection-reason/02-chat")
	app.Press("id:timeline-sync-problem")
	app.Settle()
	app.Screenshot("connection-reason/03-whole-reason")
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-problem", 3*time.Second)
	app.Settle()
	app.Screenshot("connection-reason/04-host-menu")

	start(addr.Host)
	app.Press("id:host-menu-retry")
	fixture.WaitState(t, app, 20*time.Second, func() bool { return st.ConnStatus.Get() == "connected" })
	app.WaitForGone("id:timeline-sync-problem", 5*time.Second)
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-local", 3*time.Second)
	app.WaitForGone("id:host-menu-problem", 3*time.Second)
	app.Press("id:btn-host-status")
	app.WaitForGone("id:host-menu-local", 3*time.Second)

	// Only pairing brings back a host that revoked this device.
	other := startRemoteHost(t, "billing-api")
	inv, err := other.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		if err := st.AddHostFromPairing(inv.Link, "Build Server"); err != nil {
			t.Error(err)
		}
	})
	fixture.WaitState(t, app, 10*time.Second, func() bool {
		return st.ActiveHostID.Get() == inv.Offer.ServerID && st.ConnStatus.Get() == "connected"
	})
	principal := fixture.ReadState(app, func() string { return st.ServerInfo.Get().Access.PrincipalID })
	if err := fixture.DialTestDaemon(t, other).RevokePrincipal(ctx, principal); err != nil {
		t.Fatal(err)
	}
	fixture.WaitState(t, app, 10*time.Second, st.ActiveHostNeedsPairing)
	app.Press("id:btn-host-status")
	app.WaitFor("id:host-menu-retry >> text:Pair", 5*time.Second)
	app.Settle()
	app.Screenshot("connection-reason/05-pair-again")
	app.Press("id:host-menu-retry")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
}
