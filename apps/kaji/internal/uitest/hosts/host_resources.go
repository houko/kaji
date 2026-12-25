//go:build !js

package hosts

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startPressuredApp runs the app against a daemon whose memory threshold every machine is under, so the host pressure notice shows real samples of the test's own terminals.
func startPressuredApp(t *testing.T, w, h core.Points) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	th := resources.DefaultThresholds()
	th.MemoryEnter, th.MemoryExit = 1.01, 2
	// A busy or nearly full test host would otherwise raise load, CPU or disk pressure, which outranks memory once severe and changes the notice, so those kinds are made unreachable.
	th.LoadEnter, th.LoadSevere = math.Inf(1), math.Inf(1)
	th.CPUEnter, th.CPUSevere = math.Inf(1), math.Inf(1)
	th.DiskEnter, th.DiskSevere = 0, 0
	d, err := server.Start(server.Options{
		HomeDir:                t.TempDir(),
		ListenAddr:             "127.0.0.1:0",
		ResourceSampleInterval: 200 * time.Millisecond,
		ResourceThresholds:     &th,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	return app, d
}

func HostResourcesVisualAcceptance(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("KAJI_DEVICE_NAME", "Studio Desktop")
	app, d := startPressuredApp(t, 1280, 860)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("workspaces: %v", err)
	}
	ws := list[0]
	devServer, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Title: "dev-server", Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}
	testWatch, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.ID, Cwd: ws.Cwd, Title: "test-watch", Rows: 24, Cols: 80})
	if err != nil {
		t.Fatal(err)
	}

	// The sidebar notice, among the sidebar's notices, names the heaviest process trees, each with a Stop.
	fixture.OpenNotices(app, "host-pressure-notice")
	app.WaitFor("text:Memory is slowing sessions down", 3*time.Second)
	app.WaitFor("id:host-pressure-row-"+devServer.ID, 10*time.Second)
	app.WaitFor("id:host-pressure-row-"+testWatch.ID, 10*time.Second)
	app.Settle()
	app.Screenshot("host-resources/sidebar-notice")

	// Stop asks first, then ends the terminal through its kill path.
	app.Press("id:host-pressure-stop-" + devServer.ID)
	app.WaitFor("id:resource-end-dialog", 3*time.Second)
	app.WaitFor("text:End dev-server?", 3*time.Second)
	app.Settle()
	app.Screenshot("host-resources/end-confirm")
	app.Press("id:resource-end-confirm")
	app.WaitForGone("id:resource-end-dialog", 3*time.Second)
	fixture.OpenNotices(app, "host-pressure-notice")
	// Each sample reads every process of the machine, which takes long on a busy one.
	app.WaitForGone("id:host-pressure-row-"+devServer.ID, 30*time.Second)
	terms, err := cl.ListTerminals(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ti := range terms {
		if ti.ID == devServer.ID {
			t.Fatal("dev-server terminal still runs after End")
		}
	}

	// Hiding for an hour keeps the notice away through later samples of the same episode.
	app.Press("id:host-pressure-hide")
	app.WaitFor("id:host-pressure-hide-hour", 3*time.Second)
	app.Settle()
	app.Screenshot("host-resources/notice-hide-menu")
	app.Press("id:host-pressure-hide-hour")
	app.WaitForGone("id:host-pressure-notice", 3*time.Second)
	time.Sleep(time.Second)
	app.Settle()
	if n := len(app.Query("id:host-pressure-notice")); n != 0 {
		t.Fatal("a hidden notice came back within the same episode")
	}

	// Usage > Resources lists the remaining terminal under its workspace with memory, CPU and End.
	fixture.OpenUsage(app)
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-resources", 3*time.Second)
	app.WaitFor("id:usage-resource-row-"+testWatch.ID, 10*time.Second)
	app.WaitFor("id:usage-resources-group-"+ws.ID, 3*time.Second)
	app.WaitFor("text:/Load [0-9.]+ · .* free/", 10*time.Second)
	app.Settle()
	app.Screenshot("host-resources/usage-resources")
	app.Press("id:usage-resource-end-" + testWatch.ID)
	app.WaitFor("id:resource-end-dialog", 3*time.Second)
	app.Press("id:resource-end-confirm")
	app.WaitForGone("id:usage-resource-row-"+testWatch.ID, 10*time.Second)
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)

	// Settings > Hosts lists each daemon with its state, version, uptime and the load of its machine.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "hosts")
	app.WaitUntil(10*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:settings-node-local >> text:Active")
	})
	app.WaitFor("id:settings-node-local >> text:/Up /", 10*time.Second)
	for _, metric := range []string{"cpu", "memory", "load"} {
		app.WaitUntil(10*time.Second, func() bool {
			app.Advance(time.Second)
			return strings.ContainsAny(app.Find("id:settings-node-local-"+metric+"-value").Text, "0123456789")
		})
	}
	app.Settle()
	app.Screenshot("host-resources/settings-hosts")

	// The warning switch writes the daemon config, which stops the sampler.
	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-host-pressure", 3*time.Second)
	app.Press("id:settings-host-pressure")
	deadline := time.Now().Add(5 * time.Second)
	for {
		cfg, err := cl.GetDaemonConfig(ctx)
		if err == nil && !cfg.HostPressureWarnings {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("host pressure warnings still on: %v", err)
		}
		app.Settle()
		time.Sleep(50 * time.Millisecond)
	}
}
