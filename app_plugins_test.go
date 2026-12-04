//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/client"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/protocol"
)

// demoPluginServer is a POSIX sh plugin server answering the plugin process protocol with canned demo data.
const demoPluginServer = `#!/bin/sh
while IFS= read -r line; do
  type=$(printf '%s' "$line" | sed -n 's/.*"type":"\([^"]*\)".*/\1/p')
  rid=$(printf '%s' "$line" | sed -n 's/.*"requestId":"\([^"]*\)".*/\1/p')
  case "$type" in
    initialize)
      echo "deploy helper started" >&2
      echo '{"type":"ready","methods":["panel","deploy"]}'
      ;;
    invoke)
      case "$line" in
        *'"method":"panel"'*)
          printf '{"type":"result","requestId":"%s","output":{"title":"Preview deploys","blocks":[{"type":"heading","text":"demo-app"},{"type":"kv","text":"Environment","value":"staging"},{"type":"kv","text":"Last deploy","value":"2 minutes ago"},{"type":"code","text":"https://preview.example.test"},{"type":"button","text":"Deploy again","action":{"method":"deploy"}}]}}\n' "$rid"
          ;;
        *)
          echo "deploy requested"
          printf '{"type":"result","requestId":"%s","output":{"text":"Deploy queued"}}\n' "$rid"
          ;;
      esac
      ;;
    shutdown) exit 0 ;;
  esac
done
`

const demoPluginManifest = `id: deploy-helper
name: Deploy Helper
version: 1.2.0
description: Preview deploys for the current workspace
server:
  command: ["/bin/sh", "server.sh"]
settings:
  - key: environment
    label: Environment
    type: select
    options: [staging, production]
    default: staging
  - key: apiToken
    label: API token
    type: secret
  - key: autoDeploy
    label: Deploy on merge
    type: boolean
panels:
  - id: status
    title: Preview deploys
    method: panel
buttons:
  - id: deploy
    label: Deploy
    method: deploy
themes:
  - id: dusk
    name: Dusk
    light:
      accent: "#7a4fd8"
      accentFill: "#7a4fd8"
      selection: "#e6dcfa"
      background: "#f4f0fb"
      surface: "#faf8fe"
    dark:
      accent: "#a58bf0"
      accentFill: "#8a6be0"
      selection: "#3a2f5c"
      background: "#16131f"
      surface: "#1e1a2b"
`

// installDemoPlugin writes the demo plugin into a temp directory and installs it through the daemon.
func installDemoPlugin(t *testing.T, wsURL string, enableGlobal bool) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "deploy-helper")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte(demoPluginManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.sh"), []byte(demoPluginServer), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: wsURL, ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if enableGlobal {
		if err := cl.SetPluginsEnabled(ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cl.InstallPluginDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
}

func TestKajiPluginRuntimeVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	installDemoPlugin(t, d.WSURL(), true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))

	// A plugin card appended to the demo agent's timeline.
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	agents, err := cl.ListAgents(ctx, "", false)
	if err != nil || len(agents) == 0 {
		t.Fatalf("list agents: %v", err)
	}
	if _, err := cl.AppendPluginTimeline(ctx, protocol.AgentTimelineAppendRequest{AgentID: agents[0].ID, PluginID: "deploy-helper", Title: "Preview deployed", Text: "https://preview.example.test is serving this branch."}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("text:Preview deployed", 5*time.Second)
	app.Screenshot("plugin-runtime-05-timeline-card")

	// Installed plugins: status, actions, details with a declarative panel and the output tail, and the generated settings form.
	runPaletteCommand(app, "Plugins")
	app.WaitFor("id:screen-plugins", 5*time.Second)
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
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-plugin-theme-select", 3*time.Second)
	app.Screenshot("plugin-runtime-02-appearance")
	app.Press("id:settings-plugin-theme-select")
	app.Press("text:Dusk · Deploy Helper")
	app.WaitFor("text:Dusk · Deploy Helper", 3*time.Second)
	runPaletteCommand(app, "Plugins")
	app.WaitFor("id:plugin-global-switch", 5*time.Second)
	app.Screenshot("plugin-runtime-06-theme-applied")
}
