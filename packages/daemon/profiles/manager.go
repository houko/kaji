//go:build !js

package profiles

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxSkillsCacheEntries = 32
	maxSkillFileCache     = 512
	// skillsSettle is how old a change must be to be cached. Clocks of file systems tick every few milliseconds, so a second change right after the scan can leave the same time.
	skillsSettle = 50 * time.Millisecond
)

type skillsCacheKey struct {
	workspaceCwd string
	homeDir      string
}

type statFingerprint struct {
	path    string
	exists  bool
	isDir   bool
	size    int64
	modTime int64
}

type skillsCacheEntry struct {
	checks []statFingerprint
	skills []protocol.AgentSkill
}

type cachedSkillFile struct {
	size    int64
	modTime int64
	name    string
	desc    string
	content string
}

// Manager handles reusable Session Profiles (stored in SQLite + built-in presets)
// and Agent Skills discovery from workspace/user SKILL.md directories.
type Manager struct {
	store *store.Store

	profMu    sync.RWMutex
	profValid bool
	// profChanges is the store's ProfileChanges the list was read at. The daemon has several managers of one store, and each has to see what another one saved.
	profChanges       uint64
	profList          []protocol.SessionProfile
	profByID          map[string]int
	profCustomByName  map[string][]int
	profBuiltinByName map[string][]int

	skillsMu       sync.RWMutex
	skillsCache    map[skillsCacheKey]*skillsCacheEntry
	skillFileCache map[string]cachedSkillFile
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

func (m *Manager) ensureProfilesLoaded() error {
	m.profMu.RLock()
	if m.profValid && m.profChanges == m.store.ProfileChanges() {
		m.profMu.RUnlock()
		return nil
	}
	m.profMu.RUnlock()

	m.profMu.Lock()
	defer m.profMu.Unlock()
	if m.profValid && m.profChanges == m.store.ProfileChanges() {
		return nil
	}
	changes := m.store.ProfileChanges()
	custom, err := m.store.ListProfiles()
	if err != nil {
		return err
	}
	var out []protocol.SessionProfile
	if len(custom) == 0 {
		out = make([]protocol.SessionProfile, len(defaultBuiltinProfiles))
		copy(out, defaultBuiltinProfiles[:])
	} else {
		// An edited built-in profile is saved under the built-in's ID and takes its place, so an ID always names one profile.
		var edited uint8
		for i := range custom {
			if idx := builtinProfileIndex(custom[i].ID); idx >= 0 {
				edited |= 1 << idx
			}
		}
		out = make([]protocol.SessionProfile, 0, len(defaultBuiltinProfiles)-bits.OnesCount8(edited)+len(custom))
		for i := range defaultBuiltinProfiles {
			if edited&(1<<i) == 0 {
				out = append(out, defaultBuiltinProfiles[i])
			}
		}
		out = append(out, custom...)
	}

	byID := make(map[string]int, len(out))
	customByName := make(map[string][]int, len(custom))
	builtinByName := make(map[string][]int, len(defaultBuiltinProfiles))
	for i := range out {
		p := &out[i]
		byID[p.ID] = i
		key := strings.ToLower(strings.TrimSpace(p.Name))
		if p.Builtin {
			builtinByName[key] = append(builtinByName[key], i)
		} else {
			customByName[key] = append(customByName[key], i)
		}
	}
	m.profList = out
	m.profByID = byID
	m.profCustomByName = customByName
	m.profBuiltinByName = builtinByName
	m.profValid, m.profChanges = true, changes
	return nil
}

func (m *Manager) ListProfiles() ([]protocol.SessionProfile, error) {
	changes := m.store.ProfileChanges()
	m.profMu.RLock()
	if m.profValid && m.profChanges == changes {
		out := slices.Clone(m.profList)
		m.profMu.RUnlock()
		return out, nil
	}
	m.profMu.RUnlock()
	if err := m.ensureProfilesLoaded(); err != nil {
		return nil, err
	}
	m.profMu.RLock()
	out := slices.Clone(m.profList)
	m.profMu.RUnlock()
	return out, nil
}

// lookupNameMap looks up a lowercased ref in a map without allocating for short ASCII strings.
func lookupNameMap(index map[string][]int, ref string) []int {
	if len(index) == 0 {
		return nil
	}
	if len(ref) <= 64 {
		var buf [64]byte
		ascii := true
		for i := 0; i < len(ref); i++ {
			c := ref[i]
			if c >= 0x80 {
				ascii = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[i] = c
		}
		if ascii {
			return index[string(buf[:len(ref)])]
		}
	}
	return index[strings.ToLower(ref)]
}

// Find returns the profile ref names: the one with that ID, else the one with that name, ignoring case. The user's own profile wins over a built-in one with the same name.
func (m *Manager) Find(ref string) (protocol.SessionProfile, error) {
	if len(ref) > 0 && (ref[0] <= ' ' || ref[len(ref)-1] <= ' ') {
		ref = strings.TrimSpace(ref)
	}
	if ref == "" {
		return protocol.SessionProfile{}, errors.New("a session profile name or ID is required")
	}
	changes := m.store.ProfileChanges()
	m.profMu.RLock()
	if !m.profValid || m.profChanges != changes {
		m.profMu.RUnlock()
		if err := m.ensureProfilesLoaded(); err != nil {
			return protocol.SessionProfile{}, err
		}
		m.profMu.RLock()
	}
	defer m.profMu.RUnlock()

	if idx, ok := m.profByID[ref]; ok {
		return m.profList[idx], nil
	}
	customIdxs := lookupNameMap(m.profCustomByName, ref)
	if len(customIdxs) == 1 {
		return m.profList[customIdxs[0]], nil
	}
	if len(customIdxs) == 0 {
		builtinIdxs := lookupNameMap(m.profBuiltinByName, ref)
		if len(builtinIdxs) == 1 {
			return m.profList[builtinIdxs[0]], nil
		}
		if len(builtinIdxs) == 0 {
			names := make([]string, len(m.profList))
			for i := range m.profList {
				names[i] = m.profList[i].Name
			}
			return protocol.SessionProfile{}, fmt.Errorf("unknown session profile %q (available: %s)", ref, strings.Join(names, ", "))
		}
		ids := make([]string, len(builtinIdxs))
		for i, idx := range builtinIdxs {
			ids[i] = m.profList[idx].ID
		}
		return protocol.SessionProfile{}, fmt.Errorf("several session profiles are named %q; name one by its ID (%s)", ref, strings.Join(ids, ", "))
	}
	ids := make([]string, len(customIdxs))
	for i, idx := range customIdxs {
		ids[i] = m.profList[idx].ID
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
	home, homeErr := os.UserHomeDir()
	homeKey := ""
	if homeErr == nil {
		homeKey = home
	}
	cacheKey := skillsCacheKey{workspaceCwd: workspaceCwd, homeDir: homeKey}

	m.skillsMu.RLock()
	entry := m.skillsCache[cacheKey]
	m.skillsMu.RUnlock()
	if entry != nil && checksMatch(entry.checks) {
		return slices.Clone(entry.skills)
	}

	settled := time.Now().Add(-skillsSettle).UnixNano()
	seen := make(map[string]struct{}, 24)
	out := make([]protocol.AgentSkill, 0, 24)
	checks := make([]statFingerprint, 0, 32)
	var updatedFiles map[string]cachedSkillFile

	scanDir := func(root, source string) {
		if root == "" {
			return
		}
		fp := statPath(root)
		checks = append(checks, fp)
		if !fp.exists || !fp.isDir {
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
			subDir := root + string(filepath.Separator) + dirName
			skillFile := subDir + string(filepath.Separator) + "SKILL.md"
			sfp := statPath(skillFile)
			if !sfp.exists || sfp.isDir {
				// Track this directory so adding a SKILL.md inside it invalidates the cache.
				checks = append(checks, statPath(subDir))
				continue
			}

			m.skillsMu.RLock()
			cached, ok := m.skillFileCache[skillFile]
			m.skillsMu.RUnlock()
			var name, desc, content string
			if ok && cached.size == sfp.size && cached.modTime == sfp.modTime {
				name, desc, content = cached.name, cached.desc, cached.content
			} else {
				b, err := os.ReadFile(skillFile)
				if err != nil {
					checks = append(checks, statPath(subDir))
					continue
				}
				name, desc = parseSkillFrontmatterBytes(dirName, b)
				content = string(b)
				if updatedFiles == nil {
					updatedFiles = make(map[string]cachedSkillFile, 8)
				}
				updatedFiles[skillFile] = cachedSkillFile{
					size:    sfp.size,
					modTime: sfp.modTime,
					name:    name,
					desc:    desc,
					content: content,
				}
			}

			checks = append(checks, sfp)
			seen[dirName] = struct{}{}
			out = append(out, protocol.AgentSkill{
				ID:          source + ":" + dirName,
				Name:        name,
				Description: desc,
				Source:      source,
				Path:        skillFile,
				Content:     content,
			})
		}
	}

	if workspaceCwd != "" {
		scanDir(filepath.Join(workspaceCwd, ".agents", "skills"), "workspace")
		scanDir(filepath.Join(workspaceCwd, ".claude", "skills"), "workspace")
		scanDir(filepath.Join(workspaceCwd, "skills"), "workspace")
	}
	if homeErr == nil {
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

	maps.DeleteFunc(updatedFiles, func(_ string, f cachedSkillFile) bool { return f.modTime > settled })
	fresh := slices.ContainsFunc(checks, func(c statFingerprint) bool { return c.modTime > settled })
	newEntry := &skillsCacheEntry{checks: checks, skills: out}
	m.skillsMu.Lock()
	if m.skillsCache == nil {
		m.skillsCache = make(map[skillsCacheKey]*skillsCacheEntry, 4)
	} else if len(m.skillsCache) >= maxSkillsCacheEntries {
		clear(m.skillsCache)
	}
	if fresh {
		delete(m.skillsCache, cacheKey)
	} else {
		m.skillsCache[cacheKey] = newEntry
	}
	if len(updatedFiles) > 0 {
		if m.skillFileCache == nil {
			m.skillFileCache = make(map[string]cachedSkillFile, len(updatedFiles))
		} else if len(m.skillFileCache)+len(updatedFiles) > maxSkillFileCache {
			clear(m.skillFileCache)
		}
		for k, v := range updatedFiles {
			m.skillFileCache[k] = v
		}
	}
	m.skillsMu.Unlock()

	return slices.Clone(out)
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
