package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A move sheet opened before the daemon listed its hosts picks the first online host once one arrives, so its estimate starts without the user choosing again.
func TestSessionMoveSheetPicksAHostThatArrivesLate(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	app := &AppState{Scope: cx, HubHosts: core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil)}
	m := newSessionMoveState(cx, app)

	m.Open("session-1", "", "")
	if got := m.HostID.GetUntracked(); got != "" {
		t.Fatalf("host picked with no hosts listed: %q", got)
	}

	app.HubHosts.Set([]protocol.ConnectedHost{
		{ID: "off", Status: "offline"},
		{ID: "build", Status: "online"},
	})
	if got := m.HostID.GetUntracked(); got != "build" {
		t.Fatalf("host after the list arrived = %q, want the first online host %q", got, "build")
	}

	m.SetHost("off")
	app.HubHosts.Set([]protocol.ConnectedHost{{ID: "off", Status: "offline"}, {ID: "build", Status: "online"}, {ID: "new", Status: "online"}})
	if got := m.HostID.GetUntracked(); got != "off" {
		t.Fatalf("a later host list replaced the user's choice: host = %q, want %q", got, "off")
	}

	m.Close()
	m.HostID.Set("")
	app.HubHosts.Set([]protocol.ConnectedHost{{ID: "build", Status: "online"}})
	if got := m.HostID.GetUntracked(); got != "" {
		t.Fatalf("a closed sheet picked host %q", got)
	}
}
