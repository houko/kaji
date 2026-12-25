//go:build !js

package hosts

import (
	"os"
	"sync"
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

// DaemonCluster checks that Settings > Daemon shows the daemons behind a host's balancer and asks before it drains one or rolls back.
func DaemonCluster(t *testing.T) {
	const drainingPID = 41
	started := time.Now().Add(-26 * time.Hour)
	var mu sync.Mutex
	st := protocol.ClusterStatus{
		BalancerPID: 40,
		Members: []protocol.ClusterMember{
			{PID: drainingPID, Version: "0.1.1.4", State: protocol.ClusterDraining, StartedAt: started, Scripts: 2},
			{PID: os.Getpid(), Version: "0.1.1.5", State: protocol.ClusterActive, Workers: 3},
		},
		Rollout:  &protocol.ClusterRollout{Action: protocol.ClusterUpdate, From: "0.1.1.5", To: "0.1.1.6", State: protocol.RolloutFailed, Error: "cannot read the database", StartedAt: started},
		Update:   &protocol.AutoUpdateStatus{State: protocol.AutoUpdateFailed, Latest: "0.1.1.6"},
		Previous: "0.1.1.4",
	}
	actions := make(chan protocol.ClusterActionRequest, 4)
	d, err := server.Start(server.Options{
		HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0",
		ClusterStatus: func() protocol.ClusterStatus {
			mu.Lock()
			defer mu.Unlock()
			out := st
			out.Members = append([]protocol.ClusterMember(nil), st.Members...)
			return out
		},
		ClusterAction: func(req protocol.ClusterActionRequest) error {
			mu.Lock()
			defer mu.Unlock()
			if req.PID == drainingPID {
				st.Members = st.Members[1:]
			}
			actions <- req
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	var app *state.AppState
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: app}
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	expect := func(want protocol.ClusterActionRequest) {
		t.Helper()
		select {
		case got := <-actions:
			if got != want {
				t.Fatalf("action %+v, want %+v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no action, want %+v", want)
		}
	}

	ui.WaitFor("id:home-surface", 5*time.Second)
	showDemoHostname(ui, app)
	ui.Press("id:nav-settings")
	ui.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(ui, "daemon")
	ui.WaitFor("id:cluster-member-41 >> text:v0.1.1.4", 5*time.Second)
	ui.WaitFor("id:cluster-balancer", 3*time.Second)
	ui.WaitFor("id:cluster-state-41 >> text:Draining", 3*time.Second)
	ui.WaitFor("text:Active", 3*time.Second)
	ui.WaitFor("id:cluster-rollout-state >> text:Failed", 3*time.Second)
	ui.WaitFor("text:The load balancer did not move work to v0.1.1.6: cannot read the database", 3*time.Second)
	ui.ScrollIntoView("id:cluster-updates")
	ui.Settle()
	ui.Screenshot("daemon-cluster")

	// Draining the old daemon stops its scripts, so it asks first.
	ui.Press("id:cluster-drain-41")
	ui.WaitFor("text:This stops the 2 scripts it still runs, and the daemon leaves.", 3*time.Second)
	ui.Settle()
	ui.Screenshot("daemon-cluster-drain")
	ui.Press("id:cluster-confirm-cancel")
	ui.WaitForGone("id:cluster-confirm", 3*time.Second)
	if len(actions) != 0 {
		t.Fatal("a canceled drain reached the daemon")
	}
	ui.Press("id:cluster-drain-41")
	ui.WaitFor("id:cluster-confirm-go", 3*time.Second)
	ui.Press("id:cluster-confirm-go")
	expect(protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: drainingPID})
	ui.WaitForGone("id:cluster-member-41", 5*time.Second)

	ui.WaitUntil(3*time.Second, func() bool { return ui.Enabled("id:cluster-rollback") })
	ui.Press("id:cluster-rollback")
	ui.WaitFor("text:Roll back to v0.1.1.4?", 3*time.Second)
	ui.Settle()
	ui.Screenshot("daemon-cluster-rollback")
	ui.Press("id:cluster-confirm-go")
	expect(protocol.ClusterActionRequest{Action: protocol.ClusterRollBack})

	// An update interrupts nothing and starts at once.
	ui.WaitUntil(3*time.Second, func() bool { return ui.Enabled("id:cluster-update") })
	ui.Press("id:cluster-update")
	expect(protocol.ClusterActionRequest{Action: protocol.ClusterUpdate})
}
