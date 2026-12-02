//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// SteeringProvider is implemented by providers that can take a message into a running turn through TurnRequest.SteerCh.
type SteeringProvider interface {
	SupportsSteering() bool
}

// SupportsSteering reports that Codex app-server turns accept turn/steer.
func (c *CodexProvider) SupportsSteering() bool { return true }

// applyTurnEnv adds the per-agent environment to a provider process, keeping whatever environment the command already carries.
func applyTurnEnv(cmd *exec.Cmd, env map[string]string) {
	if len(env) == 0 {
		return
	}
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		base = append(base, k+"="+env[k])
	}
	cmd.Env = base
}

// codexMcpServer converts one MCP server to Codex's config table shape.
func codexMcpServer(server protocol.McpServerConfig) map[string]any {
	cfg := map[string]any{}
	switch server.Type {
	case "stdio":
		cfg["command"] = server.Command
		if len(server.Args) > 0 {
			cfg["args"] = server.Args
		}
		if len(server.Env) > 0 {
			cfg["env"] = server.Env
		}
	default:
		cfg["url"] = server.URL
		if len(server.Headers) > 0 {
			cfg["http_headers"] = server.Headers
		}
	}
	return cfg
}

// codexMcpConfig builds the app-server `config` override for thread/start and thread/resume. It emits per-server dotted keys (`mcp_servers.<name>`) so user-level overrides survive, and falls back to one whole `mcp_servers` table when a server name contains a dot that Codex cannot address as a single path segment.
func codexMcpConfig(servers map[string]protocol.McpServerConfig) map[string]any {
	if len(servers) == 0 {
		return nil
	}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	out := map[string]any{}
	dotted := false
	for _, n := range names {
		if strings.Contains(n, ".") {
			dotted = true
			break
		}
	}
	if dotted {
		whole := map[string]any{}
		for _, n := range names {
			whole[n] = codexMcpServer(servers[n])
		}
		out["mcp_servers"] = whole
		return out
	}
	for _, n := range names {
		out["mcp_servers."+n] = codexMcpServer(servers[n])
	}
	return out
}

// codexMcpConfigArgs renders the same overrides as `-c key=<toml>` flags for `codex exec`.
func codexMcpConfigArgs(servers map[string]protocol.McpServerConfig) []string {
	cfg := codexMcpConfig(servers)
	if cfg == nil {
		return nil
	}
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var args []string
	for _, k := range keys {
		args = append(args, "-c", k+"="+tomlValue(cfg[k]))
	}
	return args
}

// tomlValue renders a JSON-like value as an inline TOML value. JSON string escapes are a subset of TOML basic-string escapes, so strings go through encoding/json.
func tomlValue(v any) string {
	switch t := v.(type) {
	case string:
		b, _ := json.Marshal(t)
		return string(b)
	case []string:
		parts := make([]string, len(t))
		for i, s := range t {
			parts[i] = tomlValue(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]string:
		m := make(map[string]any, len(t))
		for k, s := range t {
			m[k] = s
		}
		return tomlValue(m)
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = tomlValue(k) + " = " + tomlValue(t[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}
