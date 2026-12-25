//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/cluster"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const clusterHelperEnv = "CLUSTER_TEST_HELPER_DAEMON"

// runClusterHelper stands in for the kaji CLI: the balancer, its daemons and their terminal workers. Its file name carries its version.
func runClusterHelper(args []string) int {
	server.Version = strings.TrimPrefix(filepath.Base(os.Args[0]), "kaji-")
	if server.Version == "broken" {
		return 3
	}
	var listen string
	var member MemberFlags
	run := &cobra.Command{Use: "run", RunE: func(*cobra.Command, []string) error {
		if member.Base != "" {
			return RunDaemonMember(member, listen, false, nil)
		}
		return RunDaemon(listen, false, false, "")
	}}
	run.Flags().StringVar(&cmdutil.FlagHome, "home", "", "")
	run.Flags().StringVar(&listen, "listen", "", "")
	member.Register(run.Flags())
	daemon := &cobra.Command{Use: "daemon"}
	daemon.AddCommand(run)
	root := &cobra.Command{Use: "kaji", SilenceUsage: true}
	root.AddCommand(daemon, toolcmd.NewPTYWorkerCmd())
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		return 1
	}
	return 0
}

func connectTo(t *testing.T, ctx context.Context, home string) (*client.Client, control.Instance) {
	t.Helper()
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy {
		t.Fatalf("find the daemon: %+v, %v, %v", inst, ok, err)
	}
	cl, err := devrelease.Connect(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl, inst
}

// A newer daemon takes over from one with a script and a terminal, and both go on.
func TestDaemonTakesOverBesideRunningWork(t *testing.T) {
	v1, v2, broken := makeSwapTestBinaries(t)
	t.Setenv(clusterHelperEnv, "1")
	// Releases have four numbers.
	release := func(binary, version string) string {
		path := filepath.Join(filepath.Dir(binary), "kaji-"+version)
		if err := os.Link(binary, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	v3 := release(v2, "0.3.0.0")
	v1, v2 = release(v1, "0.1.0.0"), release(v2, "0.2.0.0")
	// Short enough for sockets inside it.
	home, err := os.MkdirTemp("/tmp", "kaji-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = control.Stop(home, control.StopOptions{Timeout: 20 * time.Second, Force: true})
		_ = os.RemoveAll(home)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	started, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if started.Instance.BalancerPID == 0 || started.Instance.BalancerPID == started.Instance.PID {
		t.Fatalf("no balancer: %+v", started.Instance)
	}
	cl, first := connectTo(t, ctx, home)
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: \"echo up; sleep 300\"\n  - id: api\n    command: \"sleep 300\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	script, err := cl.StartScript(ctx, ws.Workspace.ID, cwd, "dev")
	if err != nil {
		t.Fatal(err)
	}
	term, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.Workspace.ID, Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}

	sockets, _ := filepath.Glob(filepath.Join(home, "cluster", "*-balancer.ctl"))
	if len(sockets) != 1 {
		t.Fatalf("balancer sockets: %v", sockets)
	}
	balancer := cluster.NewClient(sockets[0])

	// The demo provider's turn runs in the daemon itself, so nothing may take over from it.
	a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	for b, err := cl.DaemonBusy(ctx); err != nil || !b.Busy; b, err = cl.DaemonBusy(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	target := devrelease.DaemonTarget{Binary: v2, Version: "0.2.0.0"}
	var busy *cluster.BusyError
	if err := balancer.Replace(ctx, protocol.ClusterUpdate, target); !errors.As(err, &busy) {
		t.Fatalf("replace a busy daemon: %v", err)
	}
	if b, err := cl.DaemonBusy(ctx); err != nil || b.PreparingRestart {
		t.Fatalf("the busy daemon does not go on: %+v, %v", b, err)
	}
	if err := cl.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}

	// Whoever looks for the daemon meanwhile finds it.
	replaced, missed := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(missed)
		for {
			if inst, ok, err := control.Find(home); err != nil || !ok || !inst.Healthy {
				missed <- fmt.Errorf("found %+v, %v, %v", inst, ok, err)
				return
			}
			select {
			case <-replaced:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	err = balancer.Replace(ctx, protocol.ClusterUpdate, target)
	close(replaced)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-missed; err != nil {
		t.Fatal(err)
	}
	cl, second := connectTo(t, ctx, home)
	if second.Version != "0.2.0.0" || second.ListenAddr != first.ListenAddr || second.BalancerPID != first.BalancerPID || second.PID == first.PID {
		t.Fatalf("after the takeover: %+v, before: %+v", second, first)
	}
	st, err := balancer.Status(ctx)
	if err != nil || len(st.Members) != 2 || st.Members[0].State != cluster.StateDraining || st.Members[1].State != cluster.StateActive {
		t.Fatalf("members %+v, %v", st, err)
	}
	scriptNow := func(id string) protocol.ScriptStatus {
		t.Helper()
		list, _, err := cl.ListScripts(ctx, ws.Workspace.ID, cwd)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range list {
			if st.ScriptID == id {
				return st
			}
		}
		t.Fatalf("no script %s in %+v", id, list)
		return protocol.ScriptStatus{}
	}
	if got := scriptNow("dev"); !got.Running || got.PID != script.PID || !strings.Contains(got.OutputTail, "up") {
		t.Fatalf("script after the takeover: %+v, was %+v", got, script)
	}
	terms, err := cl.ListTerminals(ctx, ws.Workspace.ID)
	if err != nil || len(terms) != 1 || terms[0].ID != term.ID {
		t.Fatalf("terminals after the takeover: %+v, %v", terms, err)
	}
	if v, bin, ok := devrelease.SelectedDaemon(home); !ok || v != "0.2.0.0" || bin != v2 {
		t.Fatalf("selected %s %s %v", v, bin, ok)
	}

	// A daemon that cannot start changes nothing.
	if err := balancer.Replace(ctx, protocol.ClusterUpdate, devrelease.DaemonTarget{Binary: broken}); err == nil {
		t.Fatal("a broken daemon took over")
	}
	if _, now := connectTo(t, ctx, home); now.PID != second.PID {
		t.Fatalf("daemon %d was replaced by %d", second.PID, now.PID)
	}

	// The next version rolls in the same way, while the first one still drains.
	api, err := cl.StartScript(ctx, ws.Workspace.ID, cwd, "api")
	if err != nil {
		t.Fatal(err)
	}
	if err := balancer.Replace(ctx, protocol.ClusterUpdate, devrelease.DaemonTarget{Binary: v3, Version: "0.3.0.0"}); err != nil {
		t.Fatal(err)
	}
	cl, _ = connectTo(t, ctx, home)
	members := func() string {
		t.Helper()
		st, err := balancer.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range st.Members {
			out = append(out, m.Version+" "+m.State)
		}
		return strings.Join(out, ", ")
	}
	if got := members(); got != "0.1.0.0 draining, 0.2.0.0 draining, 0.3.0.0 active" {
		t.Fatal(got)
	}
	if dev, now := scriptNow("dev"), scriptNow("api"); !dev.Running || dev.PID != script.PID || !now.Running || now.PID != api.PID {
		t.Fatalf("scripts after the second takeover: %+v, %+v", dev, now)
	}
	if terms, err := cl.ListTerminals(ctx, ws.Workspace.ID); err != nil || len(terms) != 1 || terms[0].ID != term.ID {
		t.Fatalf("terminals after the second takeover: %+v, %v", terms, err)
	}

	// The active daemon tells about all of them. A rollback rolls the previous version in, and auto-update skips the one it replaced.
	if st, err := cl.ClusterStatus(ctx); err != nil || len(st.Members) != 3 || st.Members[0].Scripts != 1 || st.Members[1].Scripts != 1 || st.Members[2].Terminals != 1 || st.Members[2].Workers != 1 || st.Previous != "0.2.0.0" {
		t.Fatalf("status %+v, %v", st, err)
	}
	if err := cl.ClusterAction(ctx, protocol.ClusterActionRequest{Action: protocol.ClusterUpdate}); err == nil || !strings.Contains(err.Error(), "official releases") {
		t.Fatalf("update a build that is not a release: %v", err)
	}
	rolledOut := func(req protocol.ClusterActionRequest, want string) {
		t.Helper()
		if err := cl.ClusterAction(ctx, req); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
			st, err := balancer.Status(ctx)
			if err == nil && st.Rollout.Action == req.Action && st.Rollout.State != protocol.RolloutRunning {
				if st.Rollout.State != protocol.RolloutDone || st.Rollout.To != want {
					t.Fatalf("rollout %+v", st.Rollout)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("status %+v, %v", st, err)
			}
		}
		cl, _ = connectTo(t, ctx, home)
	}
	rolledOut(protocol.ClusterActionRequest{Action: protocol.ClusterRollBack}, "0.2.0.0")
	if data, err := os.ReadFile(filepath.Join(home, "auto-update.json")); err != nil || !strings.Contains(string(data), "0.3.0.0") {
		t.Fatalf("skipped release: %s, %v", data, err)
	}
	st, err = cl.ClusterStatus(ctx)
	if err != nil || st.Previous != "" {
		t.Fatalf("a rollback can be rolled back: %+v, %v", st, err)
	}
	rolledOut(protocol.ClusterActionRequest{Action: protocol.ClusterDrain, PID: st.Members[len(st.Members)-1].PID}, "0.2.0.0")
	if dev := scriptNow("dev"); !dev.Running || dev.PID != script.PID {
		t.Fatalf("script after two more takeovers: %+v", dev)
	}

	// Each drained daemon is removed when its script ends, which the newest one stops.
	for _, step := range []struct{ script, left string }{{"dev", "0.2.0.0 draining, 0.2.0.0 active"}, {"api", "0.2.0.0 active"}} {
		if err := cl.StopScript(ctx, ws.Workspace.ID, "", step.script); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(30 * time.Second); members() != step.left || scriptNow(step.script).Running; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("after %s stopped: %s", step.script, members())
			}
		}
	}

	// The daemons have no way to the workers without the balancer. When it is killed they end, and the terminal goes on for the next one.
	_, last := connectTo(t, ctx, home)
	if err := syscall.Kill(last.BalancerPID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); syscall.Kill(last.PID, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a daemon outlived its balancer")
		}
	}
	if _, err := control.Start(control.StartOptions{Home: home, Binary: v2, Args: []string{"--listen", first.ListenAddr}, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	cl, _ = connectTo(t, ctx, home)
	if terms, err := cl.ListTerminals(ctx, ws.Workspace.ID); err != nil || len(terms) != 1 || terms[0].ID != term.ID || !terms[0].Active {
		t.Fatalf("terminals after the balancer was killed: %+v, %v", terms, err)
	}

	if err := devrelease.Shutdown(home, false); err != nil {
		t.Fatal(err)
	}
	if inst, ok, err := control.Find(home); ok || err != nil {
		t.Fatalf("found %+v after the daemon stopped, %v", inst, err)
	}
	ln, err := net.Listen("tcp", first.ListenAddr)
	if err != nil {
		t.Fatal(fmt.Errorf("the address is still taken after the daemon stopped: %w", err))
	}
	_ = ln.Close()
}
