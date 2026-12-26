package providers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClaudeSubagents(t *testing.T) {
	root := t.TempDir()
	config, repo, pluginDir := filepath.Join(root, "config"), filepath.Join(root, "repo"), filepath.Join(root, "plugin")
	cwd := filepath.Join(repo, "app")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(name, description string) string {
		return "---\nname: " + name + "\ndescription: " + description + "\n---\nYou help.\n"
	}
	write(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(root, ".claude", "agents", "outside.md"), agent("outside", "Above the repository"))
	write(filepath.Join(repo, ".claude", "agents", "review", "security.md"), agent("security", `"Use this when: a change touches login.\n\n<example>Long</example>"`))
	write(filepath.Join(repo, ".claude", "agents", "tester.md"), agent("tester", "Of the repository"))
	write(filepath.Join(cwd, ".claude", "agents", "tester.md"), agent("tester", "Of the app: the closest"))
	write(filepath.Join(cwd, ".claude", "agents", "spaced.md"), agent("two words", "No message can call it"))
	write(filepath.Join(cwd, ".claude", "agents", "nameless.md"), "---\ndescription: No name\n---\n")
	write(filepath.Join(cwd, ".claude", "agents", "notes.md"), "Just notes\n")
	write(filepath.Join(config, "agents", "own.md"), agent("own", "Of the user"))
	write(filepath.Join(config, "agents", "plan.md"), agent("Plan", "The user's plan"))
	write(filepath.Join(pluginDir, "agents", "lint.md"), "---\ndescription: Lints\n---\n")
	write(filepath.Join(pluginDir, "agents", "team", "file.md"), agent("lead", "Leads"))
	registry := fmt.Sprintf(`{"version":2,"plugins":{"tools@shop":[{"scope":"project","projectPath":"/elsewhere","installPath":"/nowhere"},{"scope":"project","projectPath":%q,"installPath":%q}],"off@shop":[{"installPath":%[2]q}],"unset@shop":[{"installPath":%[2]q}]}}`, cwd, pluginDir)
	write(filepath.Join(config, "plugins", "installed_plugins.json"), registry)
	write(filepath.Join(config, "settings.json"), `{"enabledPlugins":{"off@shop":true}}`)
	write(filepath.Join(cwd, ".claude", "settings.json"), `{"enabledPlugins":{"tools@shop":true,"off@shop":false}}`)

	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": config}}
	list := func(cwd string) []protocol.SubagentDefinition {
		t.Helper()
		got, err := NewClaudeProvider(protocol.ProviderUserConf{}).ListSubagentDefinitions(context.Background(), cwd, launch)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := []protocol.SubagentDefinition{
		{Name: "tester", Description: "Of the app: the closest", Source: "project", Mention: "@agent-tester"},
		{Name: "security", Description: "Use this when: a change touches login.", Source: "project", Mention: "@agent-security"},
		{Name: "Plan", Description: "The user's plan", Source: "user", Mention: "@agent-Plan"},
		{Name: "own", Description: "Of the user", Source: "user", Mention: "@agent-own"},
		{Name: "tools:lint", Description: "Lints", Source: "plugin", Mention: "@agent-tools:lint"},
		{Name: "tools:team:lead", Description: "Leads", Source: "plugin", Mention: "@agent-tools:team:lead"},
	}
	for _, a := range claudeOwnSubagents[:2] {
		a.Source, a.Mention = "builtin", "@agent-"+a.Name
		want = append(want, a)
	}
	if got := list(cwd); !slices.Equal(got, want) {
		t.Errorf("in the app:\n got %+v\nwant %+v", got, want)
	}
	// Without a directory only what the user has counts, and there the plugin that the project turned off is on.
	var names []string
	for _, a := range list("") {
		names = append(names, a.Name)
	}
	if want := []string{"Plan", "own", "off:lint", "off:team:lead", "Explore", "general-purpose"}; !slices.Equal(names, want) {
		t.Errorf("without a directory: got %q, want %q", names, want)
	}
}
