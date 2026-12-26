//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-deployer"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/deploy/deploytest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The plan the panel applies is one around the client's, and both list what was done.
func TestFailedDeployNamesItsChangesOnce(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	target := &deployTarget{&deploytest.Target{
		Changes: []deployer.Change{{Action: deployer.Update, Resource: "container/web"}, {Action: deployer.Create, Resource: "route/web"}},
		Apply: func(_ context.Context, emit func(deployer.Event)) error {
			emit(deployer.Event{Change: 0, Done: true})
			return deployer.ErrUnhealthy
		},
	}, &DeployView{scope: cx}}
	p, err := target.Plan(t.Context(), deployer.App{Name: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(t.Context(), nil); !errors.Is(err, deployer.ErrUnhealthy) || err.Error() != deployer.ErrUnhealthy.Error()+" (already done: update container/web)" {
		t.Fatalf("the apply = %v", err)
	}
}

func TestQuitCountsDeploys(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{
		Scope:        cx,
		ActiveHostID: core.NewSignal(cx, "local"),
		Lifecycle:    &DaemonLifecycle{Mode: core.NewSignal(cx, string(localdaemon.ModeManaged)), Updates: &DaemonUpdates{Busy: core.NewSignalFunc(cx, protocol.DaemonBusy{Deploys: 1}, nil)}},
	}
	s.Deploys = &DeployState{app: s, views: core.NewSignalFunc(cx, []*DeployView(nil), nil)}
	if n := s.DeploysStoppedByQuit(); n != 1 {
		t.Fatalf("%d deploys, want 1", n)
	}
	s.Lifecycle.keep = true
	if n := s.DeploysStoppedByQuit(); n != 0 {
		t.Fatalf("%d deploys with a daemon that keeps running", n)
	}
	s.Lifecycle.keep = false
	s.ActiveHostID.Set("studio")
	if n := s.DeploysStoppedByQuit(); n != 0 {
		t.Fatalf("%d deploys of another host", n)
	}
}

func TestDeployPaneAvailability(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{
		Scope:               cx,
		SelectedWorkspaceID: core.NewSignal(cx, "ws"),
		ServerInfo:          core.NewSignal(cx, protocol.ServerInfoPayload{Features: protocol.ServerFeatures{Deploy: true}, Access: &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}}}),
	}
	if !s.DeployPaneAvailable() {
		t.Fatal("no Deploy tab where the daemon deploys")
	}
	full := s.ServerInfo.GetUntracked()
	for name, change := range map[string]func(){
		"an older daemon": func() { info := full; info.Features.Deploy = false; s.ServerInfo.Set(info) },
		"a viewer": func() {
			info := full
			info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead}}
			s.ServerInfo.Set(info)
		},
		"no workspace": func() { s.SelectedWorkspaceID.Set("") },
	} {
		change()
		if s.DeployPaneAvailable() {
			t.Errorf("%s has a Deploy tab", name)
		}
		s.ServerInfo.Set(full)
		s.SelectedWorkspaceID.Set("ws")
	}
	if !ToolPane(PaneDeploy) {
		t.Error("the Deploy tab cannot be closed or restored")
	}
}
