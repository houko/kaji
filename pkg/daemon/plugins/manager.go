//go:build !js

package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
	"go.yaml.in/yaml/v3"
)

// Manager manages local directory Kaji/Paseo plugins and their slash commands / UI contributions.
type Manager struct {
	store *store.Store
}

func NewManager(st *store.Store) *Manager {
	return &Manager{store: st}
}

func (m *Manager) List() ([]protocol.PluginManifest, error) {
	return m.store.ListPlugins()
}

// InstallFromDirectory inspects a local plugin directory for kaji-plugin.yaml or paseo-plugin.json and registers it.
func (m *Manager) InstallFromDirectory(dir string) (protocol.PluginManifest, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return protocol.PluginManifest{}, fmt.Errorf("plugin directory %q does not exist", dir)
	}
	var manifest protocol.PluginManifest
	loaded := false
	for _, candidate := range []string{"kaji-plugin.yaml", "plugin.yaml"} {
		if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
			if err := yaml.Unmarshal(b, &manifest); err != nil {
				return protocol.PluginManifest{}, err
			}
			loaded = true
			break
		}
	}
	if !loaded {
		for _, candidate := range []string{"paseo-plugin.json", "manifest.json", "package.json"} {
			if b, err := os.ReadFile(filepath.Join(abs, candidate)); err == nil {
				if err := json.Unmarshal(b, &manifest); err != nil {
					return protocol.PluginManifest{}, err
				}
				loaded = true
				break
			}
		}
	}
	if !loaded {
		manifest = protocol.PluginManifest{
			ID:          filepath.Base(abs),
			Name:        filepath.Base(abs),
			Version:     "0.1.0",
			Description: "Local directory plugin",
		}
	}
	if manifest.ID == "" {
		manifest.ID = filepath.Base(abs)
	}
	if manifest.Name == "" {
		manifest.Name = manifest.ID
	}
	manifest.Path = abs
	manifest.Source = "directory"
	manifest.Enabled = true
	if err := m.store.SavePlugin(manifest); err != nil {
		return protocol.PluginManifest{}, err
	}
	return manifest, nil
}

func (m *Manager) SetEnabled(id string, enabled bool) (protocol.PluginManifest, error) {
	list, err := m.store.ListPlugins()
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	for _, p := range list {
		if p.ID == id {
			p.Enabled = enabled
			if err := m.store.SavePlugin(p); err != nil {
				return p, err
			}
			return p, nil
		}
	}
	return protocol.PluginManifest{}, fmt.Errorf("plugin %q not found", id)
}

func (m *Manager) Remove(id string) error {
	return m.store.DeletePlugin(id)
}

// SlashCommands aggregates all slash commands contributed by enabled plugins.
func (m *Manager) SlashCommands() []protocol.SlashCommand {
	list, err := m.store.ListPlugins()
	if err != nil {
		return nil
	}
	var out []protocol.SlashCommand
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		for _, cmd := range p.Commands {
			cmd.Source = "plugin"
			out = append(out, cmd)
		}
	}
	return out
}

// HookResult records the outcome of running one plugin's lifecycle hook script.
type HookResult struct {
	PluginID string `json:"pluginId"`
	Hook     string `json:"hook"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error,omitempty"`
}

// RunHook executes all enabled directory plugins that register hookName (via manifest.Hooks
// or a convention script under <pluginDir>/hooks/<hookName>.{sh,js,mjs,py}).
func (m *Manager) RunHook(ctx context.Context, hookName, cwd string, payload map[string]any) []HookResult {
	list, err := m.store.ListPlugins()
	if err != nil {
		return nil
	}
	var results []HookResult
	for _, p := range list {
		if !p.Enabled || strings.TrimSpace(p.Path) == "" {
			continue
		}
		scriptRel := ""
		if p.Hooks != nil {
			scriptRel = strings.TrimSpace(p.Hooks[hookName])
		}
		if scriptRel == "" {
			// Convention-based hook discovery inside pluginDir/hooks/
			for _, ext := range []string{".sh", ".js", ".mjs", ".py"} {
				cand := filepath.Join("hooks", hookName+ext)
				if fi, err := os.Stat(filepath.Join(p.Path, cand)); err == nil && !fi.IsDir() {
					scriptRel = cand
					break
				}
			}
		}
		if scriptRel == "" {
			continue
		}
		stdout, stderr, code, execErr := runPluginScript(ctx, p, scriptRel, cwd, "", hookName, payload)
		hr := HookResult{
			PluginID: p.ID,
			Hook:     hookName,
			Stdout:   stdout,
			Stderr:   stderr,
			ExitCode: code,
		}
		if execErr != nil {
			hr.Error = execErr.Error()
		}
		results = append(results, hr)
	}
	return results
}

// ExecuteCommand executes a slash command contributed by an enabled plugin (either via
// a confined script entrypoint in cmd.Exec or prompt template expansion in cmd.Template).
func (m *Manager) ExecuteCommand(ctx context.Context, commandName, args, cwd string) (protocol.PluginCommandResult, error) {
	want := strings.TrimPrefix(strings.TrimSpace(commandName), "/")
	if want == "" {
		return protocol.PluginCommandResult{}, errors.New("command name is required")
	}
	list, err := m.store.ListPlugins()
	if err != nil {
		return protocol.PluginCommandResult{}, err
	}
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		for _, cmd := range p.Commands {
			if strings.TrimPrefix(cmd.Name, "/") != want {
				continue
			}
			res := protocol.PluginCommandResult{
				PluginID: p.ID,
				Command:  want,
			}
			if strings.TrimSpace(cmd.Template) != "" {
				res.Prompt = strings.ReplaceAll(cmd.Template, "{{args}}", args)
			}
			if strings.TrimSpace(cmd.Exec) != "" && strings.TrimSpace(p.Path) != "" {
				stdout, stderr, code, execErr := runPluginScript(ctx, p, cmd.Exec, cwd, args, "command:"+want, map[string]any{
					"command": want,
					"args":    args,
					"cwd":     cwd,
				})
				res.Stdout = stdout
				res.Stderr = stderr
				res.ExitCode = code
				if res.Prompt == "" && strings.TrimSpace(stdout) != "" {
					res.Prompt = strings.TrimSpace(stdout)
				}
				return res, execErr
			}
			return res, nil
		}
	}
	return protocol.PluginCommandResult{}, fmt.Errorf("plugin slash command %q not found", commandName)
}

func runPluginScript(ctx context.Context, p protocol.PluginManifest, relScript, cwd, args, hookName string, payload map[string]any) (string, string, int, error) {
	root, err := filepath.Abs(p.Path)
	if err != nil {
		return "", "", 1, err
	}
	clean := filepath.Clean(filepath.FromSlash(relScript))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", "", 1, fmt.Errorf("plugin script %q escapes plugin root", relScript)
	}
	full := filepath.Join(root, clean)
	relCheck, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(relCheck, "..") {
		return "", "", 1, fmt.Errorf("plugin script %q escapes plugin root", relScript)
	}
	if _, err := os.Stat(full); err != nil {
		return "", "", 1, fmt.Errorf("plugin script %q not found: %w", relScript, err)
	}

	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	ext := strings.ToLower(filepath.Ext(full))
	switch ext {
	case ".js", ".mjs", ".cjs":
		cmd = exec.CommandContext(runCtx, "node", full)
	case ".py":
		cmd = exec.CommandContext(runCtx, "python3", full)
	case ".sh":
		cmd = exec.CommandContext(runCtx, "/bin/sh", full)
	default:
		cmd = exec.CommandContext(runCtx, full)
	}
	if strings.TrimSpace(cwd) != "" {
		cmd.Dir = cwd
	} else {
		cmd.Dir = root
	}
	cmd.Env = append(os.Environ(),
		"KAJI_PLUGIN_ID="+p.ID,
		"KAJI_PLUGIN_DIR="+root,
		"KAJI_HOOK="+hookName,
		"KAJI_CWD="+cmd.Dir,
		"KAJI_ARGS="+args,
	)
	if payload != nil {
		if b, err := json.Marshal(payload); err == nil {
			cmd.Stdin = bytes.NewReader(b)
		}
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}
	return strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()), exitCode, err
}
