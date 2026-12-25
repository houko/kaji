//go:build !js

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Every host's waits count whatever host Home's list is narrowed to, each host knows its own, and a host out of reach waits on nobody.
func TestHostAttention(t *testing.T) {
	waiting := func(ws string) ([]protocol.Workspace, []protocol.SessionSnapshot) {
		return []protocol.Workspace{{ID: ws, Title: ws}}, []protocol.SessionSnapshot{{ID: "session-" + ws, WorkspaceID: ws, Status: protocol.SessionStatusError, AttentionRequired: true, AttentionReason: protocol.AttentionError}}
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	active := s.ActiveHostID.GetUntracked()
	remoteWS, remoteSessions := waiting("deploy")
	set := func(status RemoteHostStatus) {
		s.RemoteSessions.Set(map[string]RemoteHost{
			"build": {ID: "build", Name: "Build", Status: status, Workspaces: remoteWS, Sessions: remoteSessions},
			"quiet": {ID: "quiet", Name: "Quiet", Status: RemoteOnline},
		})
		app.Settle()
	}
	set(RemoteOnline)
	hw := HostWorkspace{HostID: "build", Workspace: remoteWS[0]}

	for _, filter := range []string{"", active, "quiet"} {
		_ = s.Home.HostFilter.Set(filter)
		app.Settle()
		if n := len(s.Home.Waiting()); n != 1 {
			t.Errorf("host filter %q: %d waiting, want 1", filter, n)
		}
		if kind, ok := s.Home.HostWaits("build"); !ok || kind != AttentionFailed {
			t.Errorf("host filter %q: build waits %v %v, want failed", filter, kind, ok)
		}
	}
	for _, id := range []string{active, "quiet"} {
		if _, ok := s.Home.HostWaits(id); ok {
			t.Errorf("host %q waits, though nothing on it does", id)
		}
	}
	if n := len(s.Home.shown.Get()); n != 0 {
		t.Errorf("Home's list shows %d workspaces of other hosts than the one it is narrowed to", n)
	}
	if kind, offline := s.HostWorkspaceAttention(hw); kind != AttentionFailed || offline {
		t.Errorf("remote workspace = %v, offline %v", kind, offline)
	}

	set(RemoteOffline)
	if _, ok := s.Home.HostWaits("build"); ok {
		t.Error("a host out of reach still waits")
	}
	if kind, offline := s.HostWorkspaceAttention(hw); kind != AttentionFailed || !offline {
		t.Errorf("remote workspace of a host out of reach = %v, offline %v", kind, offline)
	}
}
