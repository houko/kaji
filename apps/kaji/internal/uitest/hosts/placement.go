//go:build !js

package hosts

import (
	"context"
	"path/filepath"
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

// AutomaticPlacement starts a task from Home on a busy computer that is connected to an idle one: the task goes to the idle one, the app stays where it is and says where the task went. The Hosts cards tell the load and what holds each computer back, and the Daemon settings change its limits.
func AutomaticPlacement(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	origin := filepath.Join(home, "shop.git")
	fixture.RunGitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)
	start := func(name string, cpu float64) (*server.Daemon, protocol.Project) {
		repo := filepath.Join(home, name, "shop")
		fixture.RunGitT(t, home, "clone", "--quiet", origin, repo)
		if name == "laptop" {
			fixture.RunGitT(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "Start")
			fixture.RunGitT(t, repo, "push", "--quiet", "origin", "main")
		}
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), uint64(24<<30)
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		p, err := fixture.DialTestDaemon(t, d).CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
		if err != nil {
			t.Fatal(err)
		}
		return d, p
	}
	laptop, _ := start("laptop", 96)
	build, _ := start("build", 12)
	cl := fixture.DialTestDaemon(t, laptop)
	link, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: laptop.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings")
	})
	app.Key("mod+8")
	app.WaitFor("id:home-dispatch-input", 10*time.Second)

	app.Press("id:home-host")
	app.WaitFor("id:home-host-automatic", 10*time.Second)
	app.Press("id:home-host-automatic")
	app.WaitFor("id:home-host-face >> text:Automatic", 3*time.Second)
	if !app.Find("id:home-worktree").Props.Checked {
		t.Error("an automatic task has no worktree of its own")
	}
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.Type("id:home-dispatch-input", "Say hello")
	app.Settle()
	app.Screenshot("placement/home")
	app.Focus("id:home-dispatch-input")
	app.Key("enter")
	app.WaitFor("text:Started on Build Server", 20*time.Second)
	if !app.Exists("id:home-dispatch-input") {
		t.Error("the app left the computer that places the tasks")
	}
	app.Screenshot("placement/started")
	if list, err := fixture.DialTestDaemon(t, build).ListWorkspaces(ctx, true); err != nil || len(list) != 1 || list[0].Kind != protocol.WorkspaceKindWorktree {
		t.Errorf("the build server has %+v, %v", list, err)
	}
	if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
		t.Errorf("the laptop has %d workspaces, %v", len(list), err)
	}

	// A task that works in the folder itself stays here, and so does one whose computer was chosen.
	app.Press("id:home-worktree")
	app.WaitForGone("id:home-host-face >> text:Automatic", 3*time.Second)
	app.Press("id:home-worktree")
	app.WaitFor("id:home-host-face >> text:Automatic", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	fixture.SelectSettingsSection(app, "hosts")
	says := func(id, want string) {
		t.Helper()
		app.WaitUntil(15*time.Second, func() bool {
			app.Advance(time.Second)
			return app.Exists("id:"+id) && app.Find("id:"+id).Text == want
		})
	}
	says("settings-node-"+link.ID+"-placement-state", "Next task goes here")
	app.WaitFor("text:No automatic tasks: no CPU left below 80%", 10*time.Second)
	app.WaitFor("id:settings-node-"+link.ID+"-placement >> text:0 of 8 sessions", 5*time.Second)
	app.WaitFor("id:settings-node-"+link.ID+"-placement >> text:Room for ", 5*time.Second)
	app.Settle()
	app.Screenshot("placement/hosts")

	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-placement-sessions", 5*time.Second)
	app.ScrollIntoView("id:settings-placement-disk")
	app.Press("id:settings-placement-sessions")
	app.Press("id:settings-placement-sessions-2")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.Placement.MaxSessions == 2 && !cfg.Placement.Disabled
	})
	list := func(id, text string, saved func(protocol.PlacementConfig) bool) {
		t.Helper()
		app.ScrollIntoView("id:" + id)
		app.Focus("id:" + id)
		app.Clear("id:" + id)
		app.Type("id:"+id, text)
		app.Key("enter")
		app.WaitUntil(5*time.Second, func() bool {
			cfg, err := cl.GetDaemonConfig(ctx)
			return err == nil && saved(cfg.Placement) && cfg.Placement.MaxSessions == 2
		})
	}
	list("settings-placement-labels", "zone=home, gpu=yes", func(c protocol.PlacementConfig) bool {
		return protocol.FormatHostLabels(c.Labels) == "gpu=yes,zone=home"
	})
	list("settings-placement-taints", "ci, team=web", func(c protocol.PlacementConfig) bool { return slices.Equal(c.Taints, []string{"ci", "team=web"}) })
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:settings-placement-labels").Text == "gpu=yes,zone=home" })
	app.Settle()
	app.Screenshot("placement/limits")
	// A list that cannot be read stays in the field and changes nothing.
	app.Focus("id:settings-placement-taints")
	app.Clear("id:settings-placement-taints")
	app.Type("id:settings-placement-taints", "not a taint")
	app.Key("enter")
	app.Settle()
	if got := app.Find("id:settings-placement-taints").Text; got != "not a taint" {
		t.Errorf("the refused taints read %q", got)
	}
	if cfg, err := cl.GetDaemonConfig(ctx); err != nil || !slices.Equal(cfg.Placement.Taints, []string{"ci", "team=web"}) {
		t.Errorf("refused taints were saved: %v, %v", cfg.Placement.Taints, err)
	}
	list("settings-placement-taints", "", func(c protocol.PlacementConfig) bool { return len(c.Taints) == 0 && len(c.Labels) == 2 })
	app.Press("id:settings-placement-accept")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.Placement.Disabled && !app.Enabled("id:settings-placement-sessions")
	})
}
