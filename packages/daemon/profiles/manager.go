//go:build !js

package profiles

import (
	"cmp"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Manager handles reusable Session Profiles (stored in SQLite + built-in presets)
// and Agent Skills discovery from workspace/user SKILL.md directories.
type Manager struct {
	store *store.Store
}

func NewManager(st *store.Store) *Manager {
	return &Manager{store: st}
}

// AdvisorID is the ID of the built-in profile that advises a session which names no other (session.Manager.AskAdvisor). The user's edited copy keeps the ID.
const AdvisorID = "builtin-advisor"

const advisorPrompt = "You advise another agent that does the work. Read the code its question depends on before you answer, and say what you did not check. Give one recommendation with its reasons and the main risk. When you review a plan, name what is wrong or missing in it, or say that it holds. When the session is stuck, question the assumption behind its attempts and give the next step that tells the possible causes apart. Do not do the work yourself and do not start or message other sessions."

var defaultBuiltinProfiles = [...]protocol.SessionProfile{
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
		ID:             AdvisorID,
		Name:           "Advisor",
		Description:    "Claude's strongest model, asked by other sessions for advice, plan reviews and help when stuck",
		Provider:       "claude",
		Model:          "fable",
		Mode:           "plan",
		ThinkingOption: "high",
		SystemPrompt:   advisorPrompt,
		Builtin:        true,
	},
	{
		ID:             "builtin-advisor-gpt",
		Name:           "GPT Advisor",
		Description:    "Second opinion from OpenAI's GPT, asked by other sessions alone or beside the other advisors",
		Provider:       "codex",
		Mode:           "plan",
		ThinkingOption: "high",
		SystemPrompt:   advisorPrompt,
		Builtin:        true,
	},
	{
		ID:           "builtin-advisor-gemini",
		Name:         "Gemini Advisor",
		Description:  "Second opinion from Google's Gemini, asked by other sessions alone or beside the other advisors",
		Provider:     "gemini",
		Mode:         "plan",
		SystemPrompt: advisorPrompt,
		Builtin:      true,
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

var defaultBuiltinSkills = [...]protocol.AgentSkill{
	{
		ID:          "builtin:orchestrate-sessions",
		Name:        "orchestrate-sessions",
		Description: "Delegate parallel subtasks to subagents via Kaji MCP tools and synthesize results",
		Source:      "builtin",
		Content:     "Use list_workspaces, create_session, wait_for_session, and git_status MCP tools to coordinate parallel worktree sessions cleanly.",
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

func builtinProfiles() []protocol.SessionProfile {
	return defaultBuiltinProfiles[:]
}

func builtinProfileIndex(id string) int {
	if !strings.HasPrefix(id, "builtin-") {
		return -1
	}
	for i := range defaultBuiltinProfiles {
		if defaultBuiltinProfiles[i].ID == id {
			return i
		}
	}
	return -1
}

func (m *Manager) ListProfiles() ([]protocol.SessionProfile, error) {
	custom, err := m.store.ListProfiles()
	if err != nil {
		return nil, err
	}
	if len(custom) == 0 {
		out := make([]protocol.SessionProfile, len(defaultBuiltinProfiles))
		copy(out, defaultBuiltinProfiles[:])
		return out, nil
	}
	// An edited built-in profile is saved under the built-in's ID and takes its place, so an ID always names one profile.
	var edited uint8
	for i := range custom {
		if idx := builtinProfileIndex(custom[i].ID); idx >= 0 {
			edited |= 1 << idx
		}
	}
	out := make([]protocol.SessionProfile, 0, len(defaultBuiltinProfiles)-bits.OnesCount8(edited)+len(custom))
	for i := range defaultBuiltinProfiles {
		if edited&(1<<i) == 0 {
			out = append(out, defaultBuiltinProfiles[i])
		}
	}
	return append(out, custom...), nil
}

// Find returns the profile ref names: the one with that ID, else the one with that name, ignoring case. The user's own profile wins over a built-in one with the same name.
func (m *Manager) Find(ref string) (protocol.SessionProfile, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.SessionProfile{}, errors.New("a session profile name or ID is required")
	}
	list, err := m.ListProfiles()
	if err != nil {
		return protocol.SessionProfile{}, err
	}
	var (
		customMatch  protocol.SessionProfile
		builtinMatch protocol.SessionProfile
		customCount  int
		builtinCount int
	)
	for i := range list {
		p := &list[i]
		if p.ID == ref {
			return *p, nil
		}
		if !strings.EqualFold(strings.TrimSpace(p.Name), ref) {
			continue
		}
		if p.Builtin {
			if builtinCount == 0 {
				builtinMatch = *p
			}
			builtinCount++
		} else {
			if customCount == 0 {
				customMatch = *p
			}
			customCount++
		}
	}
	if customCount == 1 {
		return customMatch, nil
	}
	if customCount == 0 {
		if builtinCount == 1 {
			return builtinMatch, nil
		}
		if builtinCount == 0 {
			names := make([]string, len(list))
			for i := range list {
				names[i] = list[i].Name
			}
			return protocol.SessionProfile{}, fmt.Errorf("unknown session profile %q (available: %s)", ref, strings.Join(names, ", "))
		}
	}
	wantBuiltin := customCount == 0
	count := customCount
	if wantBuiltin {
		count = builtinCount
	}
	ids := make([]string, 0, count)
	for i := range list {
		p := &list[i]
		if p.Builtin == wantBuiltin && strings.EqualFold(strings.TrimSpace(p.Name), ref) {
			ids = append(ids, p.ID)
		}
	}
	return protocol.SessionProfile{}, fmt.Errorf("several session profiles are named %q; name one by its ID (%s)", ref, strings.Join(ids, ", "))
}

func (m *Manager) SaveProfile(p protocol.SessionProfile) (protocol.SessionProfile, error) {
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
	seen := make(map[string]struct{}, 16)
	out := make([]protocol.AgentSkill, 0, 16)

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
			dirName := e.Name()
			if _, ok := seen[dirName]; ok {
				continue
			}
			skillFile := filepath.Join(root, dirName, "SKILL.md")
			b, err := os.ReadFile(skillFile)
			if err != nil {
				continue
			}
			seen[dirName] = struct{}{}
			name, desc := parseSkillFrontmatterBytes(dirName, b)
			out = append(out, protocol.AgentSkill{
				ID:          source + ":" + dirName,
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
	for i := range defaultBuiltinSkills {
		b := &defaultBuiltinSkills[i]
		if _, ok := seen[b.Name]; !ok {
			out = append(out, *b)
		}
	}

	slices.SortStableFunc(out, func(a, b protocol.AgentSkill) int {
		if a.Source != b.Source {
			// workspace > user > builtin
			return cmp.Compare(b.Source, a.Source)
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

// parseSkillFrontmatterBytes returns a SKILL.md's `name` and `description` front matter values, falling back to the directory name and the first body line.
func parseSkillFrontmatterBytes(fallbackName string, content []byte) (string, string) {
	fields, body, _ := frontmatter.Fields(content)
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
