//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/cluster"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRolloutAppliesABuildThroughTheLoadBalancer(t *testing.T) {
	base, other, broken := makeSwapTestBinaries(t)
	t.Setenv(clusterHelperEnv, "1")
	// Each version has bytes of its own, by which a node tells whether it has the build.
	release := func(version string) string {
		data, err := os.ReadFile(other)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(filepath.Dir(base), "kaji-"+version)
		if err := os.WriteFile(path, append(data, version...), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	home, err := os.MkdirTemp("/tmp", "kaji-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = control.Stop(home, control.StopOptions{Timeout: 20 * time.Second, Force: true})
		_ = os.RemoveAll(home)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	options := func(binary, version string) rollout.ApplyOptions {
		sum, err := devrelease.Digest(binary)
		if err != nil {
			t.Fatal(err)
		}
		return rollout.ApplyOptions{Home: home, Binary: binary, Version: version, SHA256: sum, Soak: time.Second}
	}
	expect := func(o rollout.ApplyOptions, want rollout.Outcome, version, detail string) {
		t.Helper()
		got := rollout.Apply(ctx, o)
		if got.Outcome != want || !strings.Contains(got.Detail, detail) {
			t.Fatalf("%s: got %+v, want %s (%s)", o.Version, got, want, detail)
		}
		if version != "" {
			if _, inst := connectTo(t, ctx, home); inst.Version != version {
				t.Fatalf("%s runs after %+v, want %s", inst.Version, got, version)
			}
		}
	}

	first, second := release("0.1.0.0"), options(release("0.2.0.0"), "0.2.0.0")
	expect(second, rollout.Skipped, "", "no daemon")
	if _, err := control.Start(control.StartOptions{Home: home, Binary: first, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	damaged := second
	damaged.SHA256 = strings.Repeat("0", 64)
	expect(damaged, rollout.Failed, "0.1.0.0", "damaged")
	expect(second, rollout.Rolled, "0.2.0.0", "")
	expect(second, rollout.Current, "0.2.0.0", "")
	expect(options(first, "0.1.0.0"), rollout.Current, "0.2.0.0", "newer")
	expect(options(broken, "0.3.0.0"), rollout.Failed, "0.2.0.0", "")
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel.Current.Repo != backendrelease.Repository || sel.Current.Version != "0.2.0.0" {
		t.Fatalf("selection %+v, %v", sel, err)
	}

	// during applies a build and sends sig to its daemon once that has taken over.
	during := func(o rollout.ApplyOptions, sig syscall.Signal, then func(control.Instance)) rollout.Result {
		t.Helper()
		done := make(chan rollout.Result, 1)
		go func() { done <- rollout.Apply(ctx, o) }()
		for {
			if inst, ok, err := control.Find(home); err == nil && ok && inst.Version == o.Version {
				if err := syscall.Kill(inst.PID, sig); err != nil {
					t.Fatal(err)
				}
				then(inst)
				return <-done
			}
			select {
			case res := <-done:
				t.Fatalf("%+v before its daemon was seen", res)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	// A crash while it is watched: the balancer goes back, and the build is not offered again unasked.
	crashing := options(release("0.4.0.0"), "0.4.0.0")
	crashing.Soak = 30 * time.Second
	if got := during(crashing, syscall.SIGKILL, func(control.Instance) {}); got.Outcome != rollout.Failed || got.From != "0.2.0.0" || !strings.Contains(got.Detail, "went back") {
		t.Fatalf("a crash: %+v", got)
	}
	expect(crashing, rollout.Failed, "0.2.0.0", "went back")
	crashing.Retry, crashing.Soak = true, time.Second
	expect(crashing, rollout.Rolled, "0.4.0.0", "")

	// A daemon that hangs does not crash, so the balancer keeps it, and Apply goes back.
	hanging := options(release("0.5.0.0"), "0.5.0.0")
	hanging.Soak = 5 * time.Second
	// It wakes up when it is asked to drain, or the balancer would wait a minute before it ends it.
	wake := func(inst control.Instance) {
		balancer, err := cluster.Find(ctx, home, inst.BalancerPID)
		if err != nil {
			t.Fatal(err)
		}
		for {
			if st, err := balancer.Status(ctx); err == nil && st.Rollout != nil && st.Rollout.Action == protocol.ClusterRollBack {
				_ = syscall.Kill(inst.PID, syscall.SIGCONT)
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("Apply did not go back")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	if got := during(hanging, syscall.SIGSTOP, wake); got.Outcome != rollout.Failed || got.Version != "0.4.0.0" || !strings.Contains(got.Detail, "went back to 0.4.0.0") {
		t.Fatalf("a hanging daemon: %+v", got)
	}

	// What somebody selected by hand stays.
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		t.Fatal(err)
	}
	sel.Current.Repo = "/a/checkout"
	if err := devrelease.SaveDaemonSelection(home, sel); err != nil {
		t.Fatal(err)
	}
	pinned := options(release("0.6.0.0"), "0.6.0.0")
	expect(pinned, rollout.Skipped, "0.4.0.0", "by hand")
	pinned.ReplacePinned = true
	expect(pinned, rollout.Rolled, "0.6.0.0", "")
}

func TestServiceStartsTheRolledOutBuild(t *testing.T) {
	home, version, channel := t.TempDir(), server.Version, server.Channel
	t.Cleanup(func() { server.Version, server.Channel = version, channel })
	server.Channel = server.ChannelRelease
	bin := filepath.Join(home, "kaji-cli")
	if err := os.WriteFile(bin, []byte("x"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum, err := devrelease.Digest(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		running, selected, repo string
		want                    bool
	}{
		{"0.2.0.135", "0.2.0.136-dev.1", rollout.Repo, true},
		{"0.2.0.136", "0.2.0.136-dev.1", rollout.Repo, false},
		{"0.2.0.137", "0.2.0.136-dev.1", rollout.Repo, false},
		{"0.2.0.135", "0.2.0.136-dev.1", "/a/checkout", false},
		{"0.2.0.135", "0.2.0.136", backendrelease.Repository, true},
	} {
		server.Version = tt.running
		if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: bin, SHA256: sum, Version: tt.selected, Repo: tt.repo}); err != nil {
			t.Fatal(err)
		}
		if got := newerRelease(home); (got != "") != tt.want {
			t.Errorf("%s with %s of %s selected: %q", tt.running, tt.selected, tt.repo, got)
		}
	}
}
