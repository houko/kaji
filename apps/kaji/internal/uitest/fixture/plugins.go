//go:build !js

package fixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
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

// InstallDemoPlugin writes the demo plugin into a temp directory and installs it through the daemon.
func InstallDemoPlugin(t *testing.T, wsURL string, enableGlobal bool) {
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
