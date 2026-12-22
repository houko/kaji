//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// openCodeConfigEnv is the variable OpenCode merges over its config files as inline JSON.
const openCodeConfigEnv = "OPENCODE_CONFIG_CONTENT"

var openCodeVersionPattern = regexp.MustCompile(`(?:^|\s)v?(\d+)\.\d+\.\d+`)

// newOpenCodeACP is the `opencode acp` client OpenCode 2 runs on. OpenCode 2 replaced the HTTP API the serve path speaks, while its ACP server takes MCP servers per session and runs one process per turn.
func newOpenCodeACP(conf protocol.ProviderUserConf) *ACPProvider {
	return NewACPProvider(ACPProviderSpec{ID: "opencode", Label: "OpenCode", Command: "opencode", Args: []string{"acp"}}, conf)
}

// openCodeACPLaunch adds the acp subcommand to a profile command, which replaces the ACP client's own arguments.
func openCodeACPLaunch(launch LaunchOverride) LaunchOverride {
	if len(launch.Command) > 0 {
		launch.Command = append(append([]string(nil), launch.Command...), "acp")
	}
	return launch
}

func openCodeForcedCLI() bool {
	return strings.ToLower(strings.TrimSpace(os.Getenv("KAJI_OPENCODE_TRANSPORT"))) == "cli"
}

// isV2 reports whether the installed OpenCode is version 2 or later. An external server is always addressed with the version 1 API, and a version that cannot be read counts as version 1. The answer is cached per binary and modification time, so an upgrade while the daemon runs is noticed.
func (o *OpenCodeProvider) isV2(ctx context.Context, launch LaunchOverride) bool {
	if externalOpenCodeURL(launch) != "" {
		return false
	}
	bin, prefix, ok := launch.resolve(o.conf.BinaryPath, "opencode")
	if !ok {
		return false
	}
	key := strings.Join(append([]string{bin}, prefix...), "\x00")
	if real, err := filepath.EvalSymlinks(bin); err == nil {
		if st, err := os.Stat(real); err == nil {
			key += "\x00" + real + "\x00" + st.ModTime().String()
		}
	}
	o.mu.Lock()
	major, known := o.majors[key]
	o.mu.Unlock()
	if !known {
		vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(vctx, bin, append(prefix, "--version")...)
		cmd.WaitDelay = time.Second
		launch.apply(cmd)
		out, err := cmd.Output()
		if err != nil {
			return false
		}
		m := openCodeVersionPattern.FindSubmatch(out)
		if m == nil {
			return false
		}
		major, _ = strconv.Atoi(string(m[1]))
		o.mu.Lock()
		o.majors[key] = major
		o.mu.Unlock()
	}
	return major >= 2
}

// openCodeMcpConfig merges the turn's MCP servers into an inline OpenCode config, keeping everything else in it.
func openCodeMcpConfig(existing string, servers map[string]protocol.McpServerConfig) (string, error) {
	cfg := map[string]any{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &cfg); err != nil {
			return "", fmt.Errorf("%s is not valid JSON: %w", openCodeConfigEnv, err)
		}
	}
	mcp, _ := cfg["mcp"].(map[string]any)
	if mcp == nil {
		mcp = map[string]any{}
	}
	for name, s := range servers {
		entry := map[string]any{"enabled": true}
		if s.URL != "" {
			entry["type"] = "remote"
			entry["url"] = s.URL
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
			for h := range s.Headers {
				// A server with its own credentials must not start OpenCode's OAuth discovery.
				if strings.EqualFold(h, "Authorization") {
					entry["oauth"] = false
				}
			}
		} else if s.Command != "" {
			entry["type"] = "local"
			entry["command"] = append([]string{s.Command}, s.Args...)
			if len(s.Env) > 0 {
				entry["environment"] = s.Env
			}
		} else {
			continue
		}
		mcp[name] = entry
	}
	cfg["mcp"] = mcp
	b, err := json.Marshal(cfg)
	return string(b), err
}

// openCodeTurnLaunch returns the launch for a process that serves only this turn: the profile launch plus the agent's own environment and MCP servers. own is false when the turn has no MCP servers and can use the shared server.
func openCodeTurnLaunch(req TurnRequest) (launch LaunchOverride, own bool, err error) {
	if len(req.McpServers) == 0 {
		return req.Launch, false, nil
	}
	if v, set := optionBool(req.Options, "supportsMcpServers"); set && !v {
		return req.Launch, false, nil
	}
	existing, set := req.Launch.Env[openCodeConfigEnv]
	if !set {
		existing = os.Getenv(openCodeConfigEnv)
	}
	cfg, err := openCodeMcpConfig(existing, req.McpServers)
	if err != nil {
		return req.Launch, false, err
	}
	launch = req.Launch
	launch.Env = make(map[string]string, len(req.Launch.Env)+len(req.Env)+1)
	for k, v := range req.Launch.Env {
		launch.Env[k] = v
	}
	for k, v := range req.Env {
		launch.Env[k] = v
	}
	launch.Env[openCodeConfigEnv] = cfg
	return launch, true, nil
}
