//go:build !js

package plugins

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const scaffoldManifest = `id: {{id}}
name: {{name}}
version: 0.1.0
description: A Kaji plugin
# The server process speaks newline-delimited JSON on stdin/stdout (see server.mjs).
server:
  command: ["node", "server.mjs"]
settings:
  - key: greeting
    label: Greeting
    type: string
    default: Hello
panels:
  - id: main
    title: {{name}}
    method: panel
buttons:
  - id: greet
    label: Greet
    method: greet
`

const scaffoldServer = `// Kaji plugin server: one JSON object per line on stdin (requests) and stdout (replies and events); anything else written to stdout or stderr shows up in "kaji plugin logs <id>".
import { createInterface } from "node:readline";

let settings = {};

function send(message) {
  process.stdout.write(JSON.stringify(message) + "\n");
}

const methods = {
  greet: (input) => ({ text: (settings.greeting ?? "Hello") + ", " + (input?.name ?? "world") }),
  panel: () => ({
    title: "Status",
    blocks: [
      { type: "heading", text: "Plugin is running" },
      { type: "kv", text: "Greeting", value: settings.greeting ?? "Hello" },
      { type: "button", text: "Greet", action: { method: "greet", params: { name: "Kaji" } } },
    ],
  }),
};

const hooks = {
  "session.open.before": ({ request }) => ({ ...request, env: { ...request.env, KAJI_PLUGIN_DEMO: "1" } }),
};

const lines = createInterface({ input: process.stdin });
lines.on("line", async (line) => {
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return;
  }
  try {
    switch (msg.type) {
      case "initialize":
        settings = msg.settings ?? {};
        send({ type: "ready", methods: Object.keys(methods), hooks: Object.keys(hooks) });
        break;
      case "settings.changed":
        settings = msg.settings ?? {};
        break;
      case "invoke":
        send({ type: "result", requestId: msg.requestId, output: await methods[msg.method](msg.input) });
        break;
      case "hook":
        send({ type: "result", requestId: msg.requestId, output: (await hooks[msg.name]?.(msg.input)) ?? null });
        break;
      case "shutdown":
        process.exit(0);
    }
  } catch (error) {
    if (msg.requestId) send({ type: "error", requestId: msg.requestId, error: String(error?.message ?? error) });
  }
});
`

// Scaffold writes a minimal runnable plugin (manifest plus a Node server) into dir, refusing to overwrite existing files.
func Scaffold(dir, id string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(id) == "" {
		id = filepath.Base(abs)
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if !validPluginID(id) {
		return nil, fmt.Errorf("invalid plugin id %q (use --id)", id)
	}
	files := map[string]string{
		"kaji-plugin.yaml": strings.NewReplacer("{{id}}", id, "{{name}}", id).Replace(scaffoldManifest),
		"server.mjs":       scaffoldServer,
	}
	for name := range files {
		if _, err := os.Stat(filepath.Join(abs, name)); err == nil {
			return nil, fmt.Errorf("%s already exists", filepath.Join(abs, name))
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	var written []string
	for _, name := range []string{"kaji-plugin.yaml", "server.mjs"} {
		path := filepath.Join(abs, name)
		if err := os.WriteFile(path, []byte(files[name]), 0o644); err != nil {
			return written, err
		}
		written = append(written, path)
	}
	return written, nil
}
