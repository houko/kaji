package agenthooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func testOptions(t *testing.T) Options {
	home := t.TempDir()
	return Options{HomeDir: home, Env: func(string) string { return "" }}
}

const userClaudeSettings = `{
  "model": "opus",
  "hooks": {
    "Stop": [
      {
        "matcher": "",
        "hooks": [
          {"type": "command", "command": "afplay done.aiff"},
          {"type": "command", "command": "if [ -n \"$PASEO_TERMINAL_ID\" ]; then \"${PASEO_HOOK_CLI:-paseo}\" hooks claude Stop; fi"}
        ]
      }
    ],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "lint.sh"}]}]
  },
  "permissions": {"allow": ["Bash(ls:*)"]}
}
`

func TestClaudeInstallKeepsUserSettingsAndIsIdempotent(t *testing.T) {
	o := testOptions(t)
	path := claudeProvider.ConfigPath(o)
	if path != filepath.Join(o.HomeDir, ".claude", "settings.json") {
		t.Fatalf("config path %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(userClaudeSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	if claudeProvider.Installed(o) {
		t.Fatal("not installed before Install")
	}
	changed, err := claudeProvider.Install(o)
	if err != nil || !changed {
		t.Fatalf("Install = %v, %v", changed, err)
	}
	if !claudeProvider.Installed(o) {
		t.Fatal("installed after Install")
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	// The user's keys keep their order and values; Paseo's and the user's hooks stay.
	if i, j, k := strings.Index(text, `"model"`), strings.Index(text, `"hooks"`), strings.Index(text, `"permissions"`); i < 0 || !(i < j && j < k) {
		t.Fatalf("key order changed:\n%s", text)
	}
	for _, want := range []string{"afplay done.aiff", "PASEO_HOOK_CLI", "lint.sh", `"Bash(ls:*)"`, "KAJI_HOOK_CLI:-kaji}\\\" hooks claude UserPromptSubmit"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	var parsed struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, event := range claudeProvider.Events {
		groups := parsed.Hooks[event]
		if len(groups) == 0 {
			t.Fatalf("no hooks for %s", event)
		}
		own := groups[len(groups)-1]
		if len(own.Hooks) != 1 || own.Hooks[0].Command != claudeProvider.ShellCommand(event) || own.Hooks[0].Timeout != 10 {
			t.Fatalf("%s hook = %+v", event, own)
		}
	}
	if changed, err := claudeProvider.Install(o); err != nil || changed {
		t.Fatalf("a second Install changes nothing: %v, %v", changed, err)
	}

	if changed, err := claudeProvider.Uninstall(o); err != nil || !changed {
		t.Fatalf("Uninstall = %v, %v", changed, err)
	}
	raw, _ = os.ReadFile(path)
	text = string(raw)
	if strings.Contains(text, "KAJI_HOOK_CLI") {
		t.Fatalf("Uninstall leaves no Kaji hook:\n%s", text)
	}
	for _, want := range []string{"afplay done.aiff", "PASEO_HOOK_CLI", "lint.sh", `"model": "opus"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("Uninstall removed %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "UserPromptSubmit") {
		t.Fatalf("events left empty are removed:\n%s", text)
	}
}

func TestCodexInstallWritesWindowsCommandsAndHonorsCodexHome(t *testing.T) {
	codexHome := t.TempDir()
	o := Options{HomeDir: t.TempDir(), Env: func(k string) string {
		if k == "CODEX_HOME" {
			return codexHome
		}
		return ""
	}}
	if _, err := codexProvider.Install(o); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(codexHome, "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command        string `json:"command"`
				CommandWindows string `json:"commandWindows"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	h := parsed.Hooks["PermissionRequest"][0].Hooks[0]
	if !strings.Contains(h.Command, "hooks codex PermissionRequest") || !strings.Contains(h.CommandWindows, `"%KAJI_HOOK_CLI%" hooks codex PermissionRequest`) {
		t.Fatalf("codex hook = %+v", h)
	}
	if st, _ := os.Stat(filepath.Join(codexHome, "hooks.json")); st.Mode().Perm() != 0o600 {
		t.Fatalf("hooks file mode %v", st.Mode())
	}
	if _, err := codexProvider.Uninstall(o); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(codexHome, "hooks.json"))
	if strings.TrimSpace(string(raw)) != "{}" {
		t.Fatalf("uninstall of a file with only Kaji hooks leaves an empty object, got %s", raw)
	}
}

func TestOpenCodePluginFile(t *testing.T) {
	o := testOptions(t)
	path := opencodeProvider.ConfigPath(o)
	if path != filepath.Join(o.HomeDir, ".config", "opencode", "plugins", "kaji-terminal-activity.js") {
		t.Fatalf("plugin path %s", path)
	}
	if changed, err := opencodeProvider.Install(o); err != nil || !changed {
		t.Fatalf("Install = %v, %v", changed, err)
	}
	if !opencodeProvider.Installed(o) {
		t.Fatal("installed")
	}
	if changed, _ := opencodeProvider.Install(o); changed {
		t.Fatal("idempotent")
	}
	if changed, err := opencodeProvider.Uninstall(o); err != nil || !changed {
		t.Fatalf("Uninstall = %v, %v", changed, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the plugin file is removed")
	}
	if changed, err := opencodeProvider.Uninstall(o); err != nil || changed {
		t.Fatal("uninstalling twice is a no-op")
	}
}

func TestInstallAllOnMissingConfigsAndBrokenJSON(t *testing.T) {
	o := testOptions(t)
	if err := UninstallAll(o); err != nil {
		t.Fatalf("UninstallAll without configs: %v", err)
	}
	if _, err := os.Stat(claudeProvider.ConfigPath(o)); !os.IsNotExist(err) {
		t.Fatal("uninstall creates no config")
	}
	if err := InstallAll(o); err != nil {
		t.Fatal(err)
	}
	for _, p := range Providers {
		if !p.Installed(o) {
			t.Fatalf("%s not installed", p.ID)
		}
	}
	if err := os.WriteFile(claudeProvider.ConfigPath(o), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := claudeProvider.Install(o); err == nil {
		t.Fatal("a config Kaji cannot parse is left alone with an error")
	}
	if b, _ := os.ReadFile(claudeProvider.ConfigPath(o)); string(b) != "{not json" {
		t.Fatal("a broken config is not overwritten")
	}
}

func TestResolveActivity(t *testing.T) {
	idle := func() string { return `{"notification_type":"idle_prompt"}` }
	notice := func(kind string) func() string {
		return func() string { return `{"notification_type":"` + kind + `"}` }
	}
	tool := func() string { return `{"tool_name":"Bash","tool_response":{"stdout":"ok"}}` }
	subagentTool := func() string { return `{"agent_id":"a1","agent_type":"Explore","tool_name":"Bash"}` }
	cases := []struct {
		provider, event string
		input           func() string
		want            string
	}{
		{"claude", "UserPromptSubmit", nil, protocol.HookActivityRunning},
		{"Claude", "Stop", nil, protocol.HookActivityIdle},
		{"claude", "SessionEnd", nil, protocol.HookActivityIdle},
		{"claude", "Notification", idle, protocol.HookActivityNeedsInput},
		{"claude", "Notification", notice("permission_prompt"), protocol.HookActivityNeedsInput},
		{"claude", "Notification", notice("elicitation_dialog"), protocol.HookActivityNeedsInput},
		{"claude", "Notification", notice("elicitation_url_dialog"), protocol.HookActivityNeedsInput},
		{"claude", "Notification", notice("auth_success"), ""},
		{"claude", "PostToolUse", tool, protocol.HookActivityRunning},
		{"claude", "PostToolUseFailure", tool, protocol.HookActivityRunning},
		{"claude", "PostToolUse", subagentTool, ""},
		{"claude", "PostToolUseFailure", func() string { return `{"tool_name":"Bash","is_interrupt":true}` }, ""},
		{"claude", "PostToolUse", nil, ""},
		{"claude", "Notification", nil, ""},
		{"codex", "PreToolUse", nil, protocol.HookActivityRunning},
		{"codex", "PermissionRequest", nil, protocol.HookActivityNeedsInput},
		{"codex", "Stop", nil, protocol.HookActivityIdle},
		{"opencode", "permission.replied", nil, protocol.HookActivityRunning},
		{"opencode", "session.status.idle", nil, protocol.HookActivityIdle},
		{"gemini", "Stop", nil, ""},
	}
	for _, c := range cases {
		if got := ResolveActivity(c.provider, c.event, c.input); got != c.want {
			t.Errorf("ResolveActivity(%s, %s) = %q, want %q", c.provider, c.event, got, c.want)
		}
	}
}

func TestShellCommandQuoting(t *testing.T) {
	got := claudeProvider.ShellCommand("Stop")
	want := `if [ -n "$KAJI_TERMINAL_ID" ]; then "${KAJI_HOOK_CLI:-kaji}" hooks claude Stop; fi`
	if got != want {
		t.Fatalf("ShellCommand = %s", got)
	}
	if shellToken("it's") != `'it'\''s'` || windowsToken(`a b`) != `"a b"` {
		t.Fatal("unsafe tokens are quoted")
	}
}

// TestInstallWritesThroughALinkedConfig keeps the link of a settings file that lives with the user's dotfiles.
func TestInstallWritesThroughALinkedConfig(t *testing.T) {
	home, dotfiles := t.TempDir(), t.TempDir()
	target := filepath.Join(dotfiles, "settings.json")
	if err := os.WriteFile(target, []byte(`{"model": "opus"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	o := Options{HomeDir: home, Env: func(string) string { return "" }}
	p := Lookup("claude")
	if _, err := p.Install(o); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("settings.json is no longer the link it was: %q, %v", got, err)
	}
	b, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(b), "KAJI_HOOK_CLI") || !strings.Contains(string(b), `"model": "opus"`) {
		t.Fatalf("linked settings: %s, %v", b, err)
	}
}
