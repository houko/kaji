// Package agenthooks installs Kaji's terminal activity hooks into coding agents' own configs (Claude Code, Codex, OpenCode) and maps the hook events back to coarse activity states, as Paseo's terminal/agent-hooks. Agents running in a Kaji terminal then run `kaji hooks <agent> <event>`, which reports working, idle or needs-input to the daemon.
package agenthooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Provider is one agent whose hooks Kaji installs.
type Provider struct {
	ID     string
	Events []string
	// configDir is relative to the home directory, or to the XDG config directory with xdgConfig; configDirEnv overrides it.
	configDir    string
	configDirEnv string
	xdgConfig    bool
	configFile   string
	// windowsCommand adds commandWindows to each hook, for agents that run hooks through cmd.exe on Windows.
	windowsCommand bool
	// pluginSource, when set, is a whole file Kaji owns instead of hooks merged into a config.
	pluginSource string
	resolve      func(event string, input func() string) string
}

// Providers are the agents Kaji installs hooks for.
var Providers = []*Provider{claudeProvider, codexProvider, opencodeProvider}

// Lookup returns the provider with id.
func Lookup(id string) *Provider {
	for _, p := range Providers {
		if strings.EqualFold(p.ID, id) {
			return p
		}
	}
	return nil
}

// ResolveActivity maps an agent's hook event to a hook activity state (running, idle, needs-input), or "" when the event says nothing about activity. input reads the hook's stdin, which only some events need.
func ResolveActivity(provider, event string, input func() string) string {
	p := Lookup(provider)
	if p == nil {
		return ""
	}
	return p.resolve(event, input)
}

// Options locate the agents' configs; empty fields take the process's environment and home directory.
type Options struct {
	Env     func(string) string
	HomeDir string
}

func (o Options) getenv(key string) string {
	if o.Env != nil {
		return o.Env(key)
	}
	return os.Getenv(key)
}

func (o Options) home() string {
	if o.HomeDir != "" {
		return o.HomeDir
	}
	h, _ := os.UserHomeDir()
	return h
}

// ConfigPath returns the file the provider's hooks live in.
func (p *Provider) ConfigPath(o Options) string {
	if p.configDirEnv != "" {
		if dir := o.getenv(p.configDirEnv); dir != "" {
			return filepath.Join(dir, p.configFile)
		}
	}
	if p.xdgConfig {
		base := o.getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(o.home(), ".config")
		}
		return filepath.Join(base, p.configDir, p.configFile)
	}
	return filepath.Join(o.home(), p.configDir, p.configFile)
}

// Install writes the provider's hooks, keeping the user's own, and reports whether the file changed.
func (p *Provider) Install(o Options) (bool, error) {
	path := p.ConfigPath(o)
	if p.pluginSource != "" {
		return writeIfChanged(path, []byte(p.pluginSource))
	}
	return p.updateConfig(path, true)
}

// Uninstall removes the hooks Kaji installed, leaving the user's, and reports whether the file changed.
func (p *Provider) Uninstall(o Options) (bool, error) {
	path := p.ConfigPath(o)
	if p.pluginSource != "" {
		if err := os.Remove(path); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return p.updateConfig(path, false)
}

// Installed reports whether every one of the provider's hooks is in place.
func (p *Provider) Installed(o Options) bool {
	raw, err := os.ReadFile(p.ConfigPath(o))
	if err != nil {
		return false
	}
	if p.pluginSource != "" {
		return string(raw) == p.pluginSource
	}
	root, err := parseObject(raw)
	if err != nil {
		return false
	}
	hooks, _ := parseObject(root.get("hooks"))
	for _, event := range p.Events {
		found := false
		for _, group := range parseArray(hooks.get(event)) {
			g, err := parseObject(group)
			if err != nil {
				continue
			}
			for _, h := range parseArray(g.get("hooks")) {
				if p.isOwnHook(h) {
					found = true
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// InstallAll installs every provider's hooks, collecting the errors of those that failed.
func InstallAll(o Options) error {
	var errs []error
	for _, p := range Providers {
		if _, err := p.Install(o); err != nil {
			errs = append(errs, fmt.Errorf("%s hooks: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// UninstallAll removes every provider's Kaji hooks.
func UninstallAll(o Options) error {
	var errs []error
	for _, p := range Providers {
		if _, err := p.Uninstall(o); err != nil {
			errs = append(errs, fmt.Errorf("%s hooks: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

func isSafeToken(v string) bool {
	if len(v) == 0 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '/' || c == ':' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func shellToken(v string) string {
	if isSafeToken(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func windowsToken(v string) string {
	if isSafeToken(v) {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}

// ShellCommand is the hook command for event: inert outside Kaji terminals, and running the Kaji CLI the terminal names, else kaji on PATH.
func (p *Provider) ShellCommand(event string) string {
	return fmt.Sprintf(`if [ -n "$KAJI_TERMINAL_ID" ]; then "${KAJI_HOOK_CLI:-kaji}" hooks %s %s; fi`, shellToken(p.ID), shellToken(event))
}

// WindowsCommand is ShellCommand for cmd.exe.
func (p *Provider) WindowsCommand(event string) string {
	args := fmt.Sprintf("hooks %s %s", windowsToken(p.ID), windowsToken(event))
	return fmt.Sprintf(`if defined KAJI_TERMINAL_ID (if defined KAJI_HOOK_CLI ("%%KAJI_HOOK_CLI%%" %s) else (kaji %s)) else (exit /b 0)`, args, args)
}

// isOwnHook reports a command hook Kaji installed: it names KAJI_HOOK_CLI and this provider, so Paseo's hooks and the user's are left alone.
func (p *Provider) isOwnHook(raw json.RawMessage) bool {
	h, err := parseObject(raw)
	if err != nil {
		return false
	}
	marker := "hooks " + shellToken(p.ID)
	for _, key := range []string{"command", "commandWindows", "command_windows"} {
		var cmd string
		if json.Unmarshal(h.get(key), &cmd) == nil && strings.Contains(cmd, "KAJI_HOOK_CLI") && strings.Contains(cmd, marker) {
			return true
		}
	}
	return false
}

// updateConfig merges (install) or removes (uninstall) Kaji's hooks in a JSON hooks config, keeping every other key in its place.
func (p *Provider) updateConfig(path string, install bool) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	root := &object{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if root, err = parseObject(raw); err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	hooks, err := parseObject(root.get("hooks"))
	if err != nil {
		hooks = &object{}
	}
	for _, event := range p.Events {
		var kept []json.RawMessage
		for _, group := range parseArray(hooks.get(event)) {
			g, err := parseObject(group)
			if err != nil {
				kept = append(kept, group)
				continue
			}
			var own, others []json.RawMessage
			for _, h := range parseArray(g.get("hooks")) {
				if p.isOwnHook(h) {
					own = append(own, h)
				} else {
					others = append(others, h)
				}
			}
			switch {
			case len(own) == 0:
				kept = append(kept, group)
			case len(others) > 0:
				g.set("hooks", mustMarshal(others))
				kept = append(kept, g.marshal())
			}
		}
		if install {
			hook := &object{}
			hook.set("type", mustMarshal("command"))
			hook.set("command", mustMarshal(p.ShellCommand(event)))
			if p.windowsCommand {
				hook.set("commandWindows", mustMarshal(p.WindowsCommand(event)))
			}
			hook.set("timeout", mustMarshal(10))
			group := &object{}
			group.set("matcher", mustMarshal(""))
			group.set("hooks", mustMarshal([]json.RawMessage{hook.marshal()}))
			kept = append(kept, group.marshal())
		}
		if len(kept) > 0 {
			hooks.set(event, mustMarshal(kept))
		} else {
			hooks.remove(event)
		}
	}
	if len(hooks.members) > 0 {
		root.set("hooks", hooks.marshal())
	} else {
		root.remove("hooks")
	}
	var out bytes.Buffer
	if err := json.Indent(&out, root.marshal(), "", "  "); err != nil {
		return false, err
	}
	out.WriteByte('\n')
	if raw == nil && !install {
		return false, nil
	}
	return writeIfChanged(path, out.Bytes())
}

// writeIfChanged writes data to path through a private temporary file unless the file holds it already.
func writeIfChanged(path string, data []byte) (bool, error) {
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return false, nil
	}
	// The settings may be a link to where the user keeps their dotfiles, which is where they belong then.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return false, err
	}
	return true, nil
}

// object is a JSON object that keeps its members' order, so editing hooks leaves the rest of a user's settings file as it was.
type object struct {
	members []member
}

type member struct {
	key   string
	value json.RawMessage
}

func parseObject(raw []byte) (*object, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return &object{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	o := &object{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		o.set(key, value)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return o, nil
}

func parseArray(raw json.RawMessage) []json.RawMessage {
	var out []json.RawMessage
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

func (o *object) get(key string) json.RawMessage {
	for _, m := range o.members {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

func (o *object) set(key string, value json.RawMessage) {
	for i := range o.members {
		if o.members[i].key == key {
			o.members[i].value = value
			return
		}
	}
	o.members = append(o.members, member{key: key, value: value})
}

func (o *object) remove(key string) {
	for i := range o.members {
		if o.members[i].key == key {
			o.members = append(o.members[:i], o.members[i+1:]...)
			return
		}
	}
}

func (o *object) marshal() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o.members {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(mustMarshal(m.key))
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func mustMarshal(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

// hookStates maps events to activity directly, for providers whose events need no input.
func hookStates(states map[string]string) func(string, func() string) string {
	return func(event string, _ func() string) string { return states[event] }
}

var claudeProvider = &Provider{
	ID:           "claude",
	Events:       []string{"UserPromptSubmit", "PostToolUse", "PostToolUseFailure", "Stop", "StopFailure", "SessionEnd", "Notification"},
	configDir:    ".claude",
	configDirEnv: "CLAUDE_CONFIG_DIR",
	configFile:   "settings.json",
	resolve: func(event string, input func() string) string {
		switch event {
		case "UserPromptSubmit":
			return protocol.HookActivityRunning
		case "Stop", "StopFailure", "SessionEnd":
			return protocol.HookActivityIdle
		case "Notification":
			// The other notifications, such as a finished sign-in, ask nothing of the user. permission_prompt comes once a prompt has waited about six seconds; the PermissionRequest hook would come at once, but also for calls that another hook answers or that are refused without a prompt.
			var n struct {
				NotificationType string `json:"notification_type"`
			}
			if input == nil || json.Unmarshal([]byte(input()), &n) != nil {
				return ""
			}
			switch n.NotificationType {
			case "idle_prompt", "permission_prompt", "elicitation_dialog", "elicitation_url_dialog":
				return protocol.HookActivityNeedsInput
			}
		case "PostToolUse", "PostToolUseFailure":
			// No hook reports the answer to a prompt, so the turn counts as running again once a tool has finished. A tool of a subagent says nothing: it may finish while the main conversation waits for the user, or after its Stop, which no other Stop would follow. Neither does a tool that the user interrupted, because no Stop follows then.
			var tool struct {
				AgentID     string `json:"agent_id"`
				IsInterrupt bool   `json:"is_interrupt"`
			}
			if input != nil && json.Unmarshal([]byte(input()), &tool) == nil && tool.AgentID == "" && !tool.IsInterrupt {
				return protocol.HookActivityRunning
			}
		}
		return ""
	},
}

var codexProvider = &Provider{
	ID:             "codex",
	Events:         []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop"},
	configDir:      ".codex",
	configDirEnv:   "CODEX_HOME",
	configFile:     "hooks.json",
	windowsCommand: true,
	resolve: hookStates(map[string]string{
		"UserPromptSubmit":  protocol.HookActivityRunning,
		"PreToolUse":        protocol.HookActivityRunning,
		"PostToolUse":       protocol.HookActivityRunning,
		"PermissionRequest": protocol.HookActivityNeedsInput,
		"Stop":              protocol.HookActivityIdle,
	}),
}

var opencodeProvider = &Provider{
	ID:           "opencode",
	Events:       []string{"session.status.busy", "session.status.retry", "session.status.idle", "permission.asked", "permission.replied"},
	configDir:    "opencode",
	configDirEnv: "OPENCODE_CONFIG_DIR",
	xdgConfig:    true,
	configFile:   "plugins/kaji-terminal-activity.js",
	pluginSource: opencodePluginSource,
	resolve: hookStates(map[string]string{
		"session.status.busy":  protocol.HookActivityRunning,
		"session.status.retry": protocol.HookActivityRunning,
		"session.status.idle":  protocol.HookActivityIdle,
		"permission.asked":     protocol.HookActivityNeedsInput,
		"permission.replied":   protocol.HookActivityRunning,
	}),
}

// opencodePluginSource is the OpenCode plugin, as Paseo's: OpenCode 1 calls server() with session.status snapshots, OpenCode 2 calls setup() and publishes session.execution transitions, and both enqueue reports so an older busy report cannot overwrite idle.
const opencodePluginSource = `const V1_STATUS_EVENTS = {
  busy: "session.status.busy",
  retry: "session.status.retry",
  idle: "session.status.idle",
};

const V2_EVENTS = {
  "session.execution.started": "session.status.busy",
  "session.execution.succeeded": "session.status.idle",
  "session.execution.failed": "session.status.idle",
  "session.execution.interrupted": "session.status.idle",
  "permission.asked": "permission.asked",
  "permission.replied": "permission.replied",
};

function kajiEventForV1(event) {
  const type = event.type;
  if (type === "permission.asked") return "permission.asked";
  if (type === "permission.replied") return "permission.replied";
  if (type !== "session.status") return null;
  return V1_STATUS_EVENTS[event.properties.status.type] ?? null;
}

let pendingHook = Promise.resolve();

function runKajiHook(event) {
  if (!process.env.KAJI_TERMINAL_ID) return;
  pendingHook = pendingHook.then(async () => {
    try {
      const child = Bun.spawn([process.env.KAJI_HOOK_CLI || "kaji", "hooks", "opencode", event], {
        stdin: "ignore",
        stdout: "ignore",
        stderr: "ignore",
      });
      await child.exited;
    } catch {}
  });
  return pendingHook;
}

export default {
  id: "kaji-terminal-activity",
  server() {
    return {
      event: async ({ event }) => {
        const kajiEvent = kajiEventForV1(event);
        if (kajiEvent) await runKajiHook(kajiEvent);
      },
    };
  },
  setup(ctx) {
    const controller = new AbortController();
    void (async () => {
      for await (const event of ctx.event.subscribe({ signal: controller.signal })) {
        const kajiEvent = V2_EVENTS[event.type];
        if (kajiEvent) await runKajiHook(kajiEvent);
      }
    })().catch(() => {});
    return () => controller.abort();
  },
};
`
