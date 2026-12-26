package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// claudeOwnSubagents are the subagents Claude Code brings along that a message can sensibly call. Its other two set up its own terminal and stand for the main agent.
var claudeOwnSubagents = []protocol.SubagentDefinition{
	{Name: "Explore", Description: "Searches and reads the code without changing it"},
	{Name: "general-purpose", Description: "Researches and carries out tasks of several steps"},
	{Name: "Plan", Description: "Designs how to implement a change before it is made"},
}

// ListSubagentDefinitions lists the subagents Claude Code finds for a session in cwd: those of the project, from cwd up to the top of its repository, of the user, of the enabled plugins and its own. The first of a name stands, as the closest one does for Claude Code.
func (c *ClaudeProvider) ListSubagentDefinitions(_ context.Context, cwd string, launch LaunchOverride) ([]protocol.SubagentDefinition, error) {
	var out []protocol.SubagentDefinition
	seen := map[string]bool{}
	add := func(source string, list []protocol.SubagentDefinition) {
		for _, a := range list {
			if seen[a.Name] || !claudeMentionsSubagent(a.Name) {
				continue
			}
			seen[a.Name] = true
			a.Source, a.Mention = source, "@agent-"+a.Name
			out = append(out, a)
		}
	}
	configDir := claudeConfigDir(launch)
	if cwd != "" {
		// Outside a repository this is cwd alone, so a session in the home directory lists the user's own only once.
		for dir, top := cwd, repositoryRoot(cwd); ; dir = filepath.Dir(dir) {
			if claudeDir := filepath.Join(dir, ".claude"); claudeDir != configDir {
				add(protocol.SubagentSourceProject, scanClaudeSubagents(filepath.Join(claudeDir, "agents"), ""))
			}
			if dir == top {
				break
			}
		}
	}
	add(protocol.SubagentSourceUser, scanClaudeSubagents(filepath.Join(configDir, "agents"), ""))
	for _, p := range enabledClaudePlugins(configDir, cwd) {
		add(protocol.SubagentSourcePlugin, scanClaudeSubagents(filepath.Join(p.dir, "agents"), p.name))
	}
	add(protocol.SubagentSourceBuiltin, claudeOwnSubagents)
	return out, nil
}

// claudeMentionsSubagent reports whether Claude Code reads name to its end after "@agent-".
func claudeMentionsSubagent(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_.:@", r)
	})
}

// scanClaudeSubagents reads the subagents under dir, sorted by name. Claude Code takes a file of the project or the user only with a name and a description. In a plugin the file's own name does too, and the plugin's name and the folders below dir come before it.
func scanClaudeSubagents(dir, plugin string) []protocol.SubagentDefinition {
	var out []protocol.SubagentDefinition
	_ = fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return nil
		}
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			return nil
		}
		fields, _, _ := frontmatter.Fields(content)
		name, description := fields["name"], fields["description"]
		if plugin != "" {
			parts := []string{plugin}
			if folder := path.Dir(p); folder != "." {
				parts = append(parts, strings.Split(folder, "/")...)
			}
			name = strings.Join(append(parts, cmp.Or(name, strings.TrimSuffix(path.Base(p), ".md"))), ":")
		} else if name == "" || description == "" {
			return nil
		}
		// Descriptions often go on with examples for the model, after a line break that is written out as "\n".
		description, _, _ = strings.Cut(description, "\n")
		description, _, _ = strings.Cut(description, `\n`)
		out = append(out, protocol.SubagentDefinition{Name: name, Description: frontmatter.Clip(strings.TrimSpace(description))})
		return nil
	})
	slices.SortStableFunc(out, func(a, b protocol.SubagentDefinition) int { return strings.Compare(a.Name, b.Name) })
	return out
}

type claudePlugin struct{ name, dir string }

// enabledClaudePlugins are the installed plugins that the user's settings or those in cwd turn on, sorted by name. Claude Code leaves a plugin off that no settings name.
func enabledClaudePlugins(configDir, cwd string) []claudePlugin {
	enabled := map[string]bool{}
	settings := []string{filepath.Join(configDir, "settings.json")}
	if cwd != "" {
		settings = append(settings, filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(cwd, ".claude", "settings.local.json"))
	}
	for _, file := range settings {
		var s struct {
			EnabledPlugins map[string]any `json:"enabledPlugins"`
		}
		if b, err := os.ReadFile(file); err != nil || json.Unmarshal(b, &s) != nil {
			continue
		}
		for id, v := range s.EnabledPlugins {
			enabled[id] = v != false && v != nil
		}
	}
	type install struct {
		InstallPath string `json:"installPath"`
		ProjectPath string `json:"projectPath"`
	}
	var registry struct {
		Plugins map[string][]install `json:"plugins"`
	}
	if b, err := os.ReadFile(filepath.Join(configDir, "plugins", "installed_plugins.json")); err != nil || json.Unmarshal(b, &registry) != nil {
		return nil
	}
	var out []claudePlugin
	for id, installs := range registry.Plugins {
		if !enabled[id] {
			continue
		}
		// Settings that turn a plugin on count wherever it was installed for, as in a worktree of the project.
		i := max(slices.IndexFunc(installs, func(in install) bool { return in.ProjectPath == cwd }), 0)
		if i < len(installs) && installs[i].InstallPath != "" {
			name, _, _ := strings.Cut(id, "@")
			out = append(out, claudePlugin{name: name, dir: installs[i].InstallPath})
		}
	}
	slices.SortFunc(out, func(a, b claudePlugin) int { return strings.Compare(a.name, b.name) })
	return out
}
