//go:build !js

package hosts

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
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

// fakeBalancer stands in for the load balancer of a daemon.
type fakeBalancer struct {
	mu      sync.Mutex
	st      protocol.ClusterStatus
	actions chan protocol.ClusterActionRequest
}

func (b *fakeBalancer) status() protocol.ClusterStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.st
	out.Members = slices.Clone(b.st.Members)
	return out
}

func (b *fakeBalancer) change(edit func(*protocol.ClusterStatus)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	edit(&b.st)
}

func (b *fakeBalancer) act(req protocol.ClusterActionRequest) error {
	b.change(func(st *protocol.ClusterStatus) {
		st.Members = slices.DeleteFunc(st.Members, func(m protocol.ClusterMember) bool {
			return req.Action == protocol.ClusterDrain && m.PID == req.PID && m.State == protocol.ClusterDraining
		})
	})
	b.actions <- req
	return nil
}

// startNodesCluster runs the app on a daemon without a load balancer that links to one behind a balancer. A third is saved in the app only.
func startNodesCluster(t *testing.T, w, h core.Points, idiom core.Idiom, appearance string) (app *nsgotest.App, balancer *fakeBalancer, card string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	start := func(cpu float64, b *fakeBalancer) *server.Daemon {
		opts := server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), uint64(24<<30)
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
		}}
		if b != nil {
			opts.ClusterStatus, opts.ClusterAction = b.status, b.act
		}
		d, err := server.Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	started := time.Now().Add(-26 * time.Hour)
	balancer = &fakeBalancer{actions: make(chan protocol.ClusterActionRequest, 4), st: protocol.ClusterStatus{
		BalancerPID: 40,
		Members: []protocol.ClusterMember{
			{PID: 41, Version: "0.1.1.4", State: protocol.ClusterDraining, StartedAt: started, Scripts: 2},
			{PID: os.Getpid(), Version: "0.1.1.5", State: protocol.ClusterActive, Workers: 3},
		},
		Rollout:  &protocol.ClusterRollout{Action: protocol.ClusterUpdate, From: "0.1.1.4", To: "0.1.1.5", State: protocol.RolloutDone, StartedAt: started},
		Update:   &protocol.AutoUpdateStatus{State: protocol.AutoUpdateCurrent, Latest: "0.1.1.5"},
		Previous: "0.1.1.4",
	}}
	laptop, build, spare := start(96, nil), start(12, balancer), start(20, nil)
	link, err := fixture.DialTestDaemon(t, laptop).AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal([]state.HostEntry{{ID: "spare", Name: "Spare", URL: spare.WSURL()}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: laptop.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: appearance})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)}))
	app.Settle()
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings") || app.Exists("id:tab-bar")
	})
	if idiom == core.IdiomPhone {
		fixture.PressMobileTab(app, "tab-settings")
	} else {
		app.Press("id:nav-settings")
		app.WaitFor("id:screen-settings", 5*time.Second)
	}
	fixture.SelectSettingsSection(app, "hosts")
	return app, balancer, "settings-node-" + link.ID
}

// NodesCluster checks that the Hosts cards show the daemons behind a computer's load balancer, follow them live, and ask before they drain, update or roll back.
func NodesCluster(t *testing.T) {
	for _, appearance := range []string{"dark", "light"} {
		t.Run(appearance, func(t *testing.T) {
			app, balancer, card := startNodesCluster(t, 1280, 1000, core.IdiomDesktop, appearance)
			// The clock of a test stands still, so each step moves it to the next refresh.
			until := func(what string, cond func() bool) {
				t.Helper()
				deadline := time.Now().Add(20 * time.Second)
				delay := 2 * time.Millisecond
				for !cond() {
					if time.Now().After(deadline) {
						t.Fatalf("%s: not in time\n%s", what, app.Dump())
					}
					app.Advance(time.Second)
					app.Settle()
					time.Sleep(delay)
					delay = fixture.NextPollDelay(delay, 20*time.Millisecond)
				}
			}
			shows := func(sel string) {
				t.Helper()
				until(sel, func() bool { return app.Exists(sel) })
			}
			expect := func(want protocol.ClusterActionRequest) {
				t.Helper()
				select {
				case got := <-balancer.actions:
					if got != want {
						t.Fatalf("action %+v, want %+v", got, want)
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("no action, want %+v", want)
				}
			}
			cluster := "id:" + card + "-cluster"
			active := strconv.Itoa(os.Getpid())
			shows(cluster + "-state-41 >> text:Draining")
			shows(cluster + "-state-" + active + " >> text:Active")
			shows("id:" + card + "-placement >> text:Next task goes here")
			shows("id:" + card + "-placement >> text:/CPU 80%, memory 85%/")
			shows("text:No automatic tasks: no CPU left below 80%")
			shows("id:settings-node-spare-placement >> text:No automatic tasks: not linked to the current computer")
			shows("id:settings-node-spare-placement >> text:0 of 8 sessions")
			if app.Exists("id:settings-node-spare-cluster") {
				t.Error("a daemon without a load balancer shows one")
			}
			app.ScrollIntoView(cluster + "-updates")
			app.Settle()
			app.Screenshot("nodes-cluster/desktop-" + appearance)

			// A canceled question changes nothing.
			app.Press(cluster + "-drain-41")
			app.WaitFor("text:Drain the daemon with PID 41 on Build Server?", 3*time.Second)
			app.WaitFor("text:This stops the 2 scripts it still runs, and the daemon leaves.", 3*time.Second)
			app.Settle()
			app.Screenshot("nodes-cluster/drain-" + appearance)
			app.Press("id:settings-nodes-confirm-cancel")
			app.WaitForGone("id:settings-nodes-confirm", 3*time.Second)
			if len(balancer.actions) != 0 {
				t.Fatal("a canceled drain reached the daemon")
			}
			app.Press(cluster + "-drain-41")
			app.WaitFor("id:settings-nodes-confirm-go", 3*time.Second)
			app.Press("id:settings-nodes-confirm-go")
			expect(protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: 41})
			until("the drained daemon leaves", func() bool { return !app.Exists(cluster + "-member-41") })

			until("roll back is possible", func() bool { return app.Enabled(cluster + "-rollback") })
			app.Press(cluster + "-rollback")
			app.WaitFor("text:Roll back Build Server to v0.1.1.4?", 3*time.Second)
			app.Press("id:settings-nodes-confirm-go")
			expect(protocol.ClusterActionRequest{Action: protocol.ClusterRollBack})

			until("an update is possible", func() bool { return app.Enabled(cluster + "-update") })
			app.Press(cluster + "-update")
			app.WaitFor("text:Update the daemon on Build Server now?", 3*time.Second)
			app.Settle()
			app.Screenshot("nodes-cluster/update-" + appearance)
			app.Press("id:settings-nodes-confirm-go")
			expect(protocol.ClusterActionRequest{Action: protocol.ClusterUpdate})

			// A rollout that someone else started shows up by itself and holds the actions.
			balancer.change(func(st *protocol.ClusterStatus) {
				st.Rollout = &protocol.ClusterRollout{Action: protocol.ClusterUpdate, From: "0.1.1.5", To: "0.1.1.6", State: protocol.RolloutRunning, StartedAt: time.Now()}
				st.Members = append(st.Members, protocol.ClusterMember{PID: 77, Version: "0.1.1.6", State: protocol.ClusterStandby, StartedAt: time.Now()})
			})
			shows(cluster + "-rollout-state >> text:Updating")
			shows(cluster + "-member-77")
			if app.Enabled(cluster+"-rollback") || app.Enabled(cluster+"-drain-"+active) || app.Exists(cluster+"-drain-77") {
				t.Error("the actions are open during a rollout")
			}
			app.Settle()
			app.Screenshot("nodes-cluster/rolling-" + appearance)

			// A question about a daemon that leaves meanwhile goes away.
			balancer.change(func(st *protocol.ClusterStatus) {
				st.Rollout.State = protocol.RolloutDone
				st.Members[1].State = protocol.ClusterDraining
			})
			until("the new daemon can be drained", func() bool { return app.Exists(cluster + "-drain-77") })
			app.Press(cluster + "-drain-77")
			app.WaitFor("id:settings-nodes-confirm", 3*time.Second)
			balancer.change(func(st *protocol.ClusterStatus) { st.Members = st.Members[:1] })
			until("the question goes away", func() bool { return !app.Exists("id:settings-nodes-confirm") })
		})
	}
}

// NodesClusterPhone checks that the card's daemons and their actions fit a narrow phone.
func NodesClusterPhone(t *testing.T) {
	app, _, card := startNodesCluster(t, 390, 844, core.IdiomPhone, "dark")
	cluster, limits := "id:"+card+"-cluster", "id:"+card+"-placement >> text:/^Limits/"
	// The load of a linked computer can come later than its daemons.
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists(cluster+"-state-41") && app.Exists(limits)
	})
	for _, width := range []core.Points{390, 320} {
		app.Resize(width, 844)
		app.ScrollIntoView(cluster + "-updates")
		app.Settle()
		for _, id := range []string{"-drain-41", "-rollback", "-update"} {
			if f := app.Find(cluster + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
				t.Errorf("%s leaves a screen %v wide: %+v", id, width, f)
			}
		}
		box, line := app.Find("id:"+card).WindowFrame(), app.Find(limits).WindowFrame()
		if line.Origin.X+line.Size.Width > box.Origin.X+box.Size.Width {
			t.Errorf("the limits %+v leave the card %+v on a screen %v wide", line, box, width)
		}
		app.Screenshot("nodes-cluster/phone-" + strconv.Itoa(int(width)))
	}
}
