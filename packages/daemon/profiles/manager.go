//go:build !js

package profiles

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Manager handles reusable Agent Profiles (stored in SQLite + built-in presets)
// and Agent Skills discovery from workspace/user SKILL.md directories.
type Manager struct {
	store *store.Store
}

func NewManager(st *store.Store) *Manager {
	return &Manager{store: st}
}

func builtinProfiles() []protocol.AgentProfile {
	return []protocol.AgentProfile{
		{
			ID:             "builtin-architect",
			Name:           "Architect",
			Description:    "Plan-first system design and architecture reviews",
			Provider:       "claude",
			Mode:           "plan",
			ThinkingOption: "high",
			SystemPrompt:   "Focus on clean boundaries, failure modes, and minimal, verifiable architecture plans before editing code.",
			Builtin:        true,
		},
		{
			ID:             "builtin-reviewer",
			Name:           "Code Reviewer",
			Description:    "Thorough diff, security, and regression review",
			Provider:       "codex",
			Mode:           "plan",
			ThinkingOption: "medium",
			SystemPrompt:   "Review git diffs for bugs, race conditions, security flaws, and missing tests. Cite exact file:line locations.",
			Builtin:        true,
		},
		{
			ID:             "builtin-fast-fixer",
			Name:           "Fast Fixer",
			Description:    "Autonomous bug fixes and targeted refactoring",
			Provider:       "claude",
			Mode:           "full-access",
			ThinkingOption: "medium",
			SystemPrompt:   "Reproduce the bug, implement the smallest clean fix, and run tests to verify.",
			Builtin:        true,
		},
		{
			ID:             "builtin-demo",
			Name:           "Demo Explorer",
			Description:    "Offline deterministic assistant for local exploration",
			Provider:       "demo",
			Mode:           "default",
			ThinkingOption: "medium",
			Builtin:        true,
		},
	}
}

func (m *Manager) ListProfiles() ([]protocol.AgentProfile, error) {
	custom, err := m.store.ListProfiles()
	if err != nil {
		return nil, err
	}
	out := append([]protocol.AgentProfile(nil), builtinProfiles()...)
	out = append(out, custom...)
	return out, nil
}

func (m *Manager) SaveProfile(p protocol.AgentProfile) (protocol.AgentProfile, error) {
	if strings.TrimSpace(p.ID) == "" {
		p.ID = "prof-" + uuid.NewString()[:8]
	}
	p.Builtin = false
	return m.store.SaveProfile(p)
}

func (m *Manager) DeleteProfile(id string) error {
	return m.store.DeleteProfile(id)
}

// DiscoverSkills scans workspace and user skill folders (*.md / SKILL.md) and includes built-in orchestration skills.
func (m *Manager) DiscoverSkills(workspaceCwd string) []protocol.AgentSkill {
	seen := make(map[string]bool)
	var out []protocol.AgentSkill

	scanDir := func(root, source string) {
		if root == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillFile := filepath.Join(root, e.Name(), "SKILL.md")
			b, err := os.ReadFile(skillFile)
			if err != nil {
				continue
			}
			id := source + ":" + e.Name()
			if seen[e.Name()] {
				continue
			}
			seen[e.Name()] = true
			name, desc := parseSkillFrontmatter(e.Name(), string(b))
			out = append(out, protocol.AgentSkill{
				ID:          id,
				Name:        name,
				Description: desc,
				Source:      source,
				Path:        skillFile,
				Content:     string(b),
			})
		}
	}

	if workspaceCwd != "" {
		scanDir(filepath.Join(workspaceCwd, ".agents", "skills"), "workspace")
		scanDir(filepath.Join(workspaceCwd, ".claude", "skills"), "workspace")
		scanDir(filepath.Join(workspaceCwd, "skills"), "workspace")
	}
	if home, err := os.UserHomeDir(); err == nil {
		scanDir(filepath.Join(home, ".agents", "skills"), "user")
		scanDir(filepath.Join(home, ".claude", "skills"), "user")
		scanDir(filepath.Join(home, ".kaji", "skills"), "user")
	}

	// Built-in Paseo/Kaji orchestration skills
	builtins := []protocol.AgentSkill{
		{
			ID:          "builtin:orchestrate-agents",
			Name:        "orchestrate-agents",
			Description: "Delegate parallel subtasks to subagents via Kaji MCP tools and synthesize results",
			Source:      "builtin",
			Content:     "Use list_workspaces, create_agent, wait_for_agent, and git_status MCP tools to coordinate parallel worktree agents cleanly.",
		},
		{
			ID:          "builtin:diff-review",
			Name:        "diff-review",
			Description: "Structured code review against branch base with file:line annotations",
			Source:      "builtin",
			Content:     "Inspect working tree and branch diff, check edge cases, concurrency, error handling, and missing unit tests.",
		},
		{
			ID:          "builtin:worktree-pr",
			Name:        "worktree-pr",
			Description: "Isolate changes in a git worktree, run tests, push branch, and open a GitHub PR",
			Source:      "builtin",
			Content:     "Keep main clean, verify tests pass, commit with clear messages, push branch, and open a GitHub pull request.",
		},
	}
	for _, b := range builtins {
		if !seen[b.Name] {
			out = append(out, b)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source > out[j].Source // workspace > user > builtin
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// parseSkillFrontmatter returns a SKILL.md's `name` and `description` front matter values, falling back to the directory name and the first body line.
func parseSkillFrontmatter(fallbackName, content string) (string, string) {
	fields, body, _ := frontmatter.Fields([]byte(content))
	name := fields["name"]
	if name == "" {
		name = fallbackName
	}
	desc := fields["description"]
	if desc == "" {
		desc = frontmatter.Lead(body)
	}
	return name, desc
}
