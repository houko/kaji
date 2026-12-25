//go:build !js

package automation

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func PluginRuntimeVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	fixture.InstallDemoPlugin(t, d.WSURL(), true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	// A plugin card appended to the demo agent's timeline.
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("list sessions: %v", err)
	}
	if _, err := cl.AppendPluginTimeline(ctx, protocol.SessionTimelineAppendRequest{SessionID: sessions[0].ID, PluginID: "deploy-helper", Title: "Preview deployed", Text: "https://preview.example.test is serving this branch."}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Preview deployed", 5*time.Second)
	app.Screenshot("plugin-runtime-05-timeline-card")

	// Installed plugins: status, actions, details with a declarative panel and the output tail, and the generated settings form.
	fixture.OpenSettingsSection(app, "plugins")
	app.WaitFor("id:plugins-installed", 5*time.Second)
	app.WaitFor("id:plugin-detail-btn-deploy-helper", 5*time.Second)
	app.WaitFor("id:plugin-global-switch", 3*time.Second)
	app.Screenshot("plugin-runtime-01-plugins")

	app.Press("id:plugin-detail-btn-deploy-helper")
	app.WaitFor("id:plugin-panel-deploy-helper-status", 5*time.Second)
	app.WaitFor("text:demo-app", 5*time.Second)
	app.WaitFor("id:plugin-logs-deploy-helper", 3*time.Second)
	app.Screenshot("plugin-runtime-03-plugin-detail")

	app.Press("id:plugin-settings-deploy-helper")
	app.WaitFor("id:plugin-settings-form", 5*time.Second)
	app.WaitFor("id:plugin-setting-apiToken", 3*time.Second)
	app.Screenshot("plugin-runtime-04-plugin-settings")

	// Plugin color themes appear in Appearance.
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-plugin-theme-select", 3*time.Second)
	app.Screenshot("plugin-runtime-02-appearance")
	app.Press("id:settings-plugin-theme-select")
	app.Press("text:Dusk · Deploy Helper")
	app.WaitFor("text:Dusk · Deploy Helper", 3*time.Second)
	fixture.SelectSettingsSection(app, "plugins")
	app.WaitFor("id:plugin-global-switch", 5*time.Second)
	app.Screenshot("plugin-runtime-06-theme-applied")
}
