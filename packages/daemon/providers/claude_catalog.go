//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// claudeModelFamily is one line of Claude models, offered as the alias Claude Code resolves to a current model itself (`claude --model opus`).
type claudeModelFamily struct {
	alias       string
	label       string
	description string
	fastMode    bool
}

// claudeDefaultAlias is the model new sessions start with.
const claudeDefaultAlias = "opus"

// claudeDefaultEffort is preselected for every Claude model family.
const claudeDefaultEffort = "medium"

var (
	claudeEffortsStandard = []string{"low", "medium", "high", "max"}
	// claudeEffortsFamily are the levels `claude --effort` takes. Claude Code lowers a level the resolved model lacks, so they need no list of versions.
	claudeEffortsFamily = []string{"low", "medium", "high", "xhigh", "max"}
)

// claudeModelFamilies are the aliases documented at https://code.claude.com/docs/en/model-config. They hold no version and no context window: Claude Code picks the version, and a session reports the window of the model it ran (claudeContextWindow).
var claudeModelFamilies = []claudeModelFamily{
	{alias: "opus", label: "Opus", description: "Recommended for most coding and complex work", fastMode: true},
	{alias: "fable", label: "Fable", description: "Most powerful, for the hardest and longest tasks", fastMode: true},
	{alias: "sonnet", label: "Sonnet", description: "Best for everyday tasks"},
	{alias: "haiku", label: "Haiku", description: "Fastest for quick answers"},
}

// modelPrefixes start the ids of the family's other models: its alias with a suffix (opus[1m]) and full names (claude-opus-...).
func (f claudeModelFamily) modelPrefixes() []string {
	return []string{f.alias + "[", "claude-" + f.alias + "-"}
}

// claudeFamilyOf returns the family of an alias or a full Claude model name; false for other models, such as a gateway's own.
func claudeFamilyOf(model string) (claudeModelFamily, bool) {
	model = strings.TrimSpace(model)
	for _, f := range claudeModelFamilies {
		if model == f.alias {
			return f, true
		}
		for _, prefix := range f.modelPrefixes() {
			if strings.HasPrefix(model, prefix) {
				return f, true
			}
		}
	}
	return claudeModelFamily{}, false
}

var claudeEffortLabels = map[string]string{"low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra High", "max": "Max"}

var (
	defaultClaudeThinkingOptions = buildClaudeThinkingOptions(claudeEffortsFamily, claudeDefaultEffort)
	defaultClaudeAliasModels     = buildClaudeAliasModels()
	defaultClaudeControls        = buildClaudeControls()
)

func buildClaudeThinkingOptions(efforts []string, def string) []protocol.AgentSelectOption {
	if len(efforts) == 0 {
		return nil
	}
	out := make([]protocol.AgentSelectOption, 0, len(efforts))
	for _, e := range efforts {
		out = append(out, protocol.AgentSelectOption{ID: e, Label: claudeEffortLabels[e], IsDefault: e == def})
	}
	return out
}

func claudeThinkingOptions(efforts []string, def string) []protocol.AgentSelectOption {
	if def == claudeDefaultEffort && len(efforts) == len(claudeEffortsFamily) && &efforts[0] == &claudeEffortsFamily[0] {
		return defaultClaudeThinkingOptions
	}
	return buildClaudeThinkingOptions(efforts, def)
}

func buildClaudeAliasModels() []protocol.AgentModelDefinition {
	out := make([]protocol.AgentModelDefinition, 0, len(claudeModelFamilies))
	for _, f := range claudeModelFamilies {
		out = append(out, protocol.AgentModelDefinition{
			Provider:                "claude",
			ID:                      f.alias,
			Label:                   f.label,
			Description:             f.description,
			IsSelectable:            true,
			IsDefault:               f.alias == claudeDefaultAlias,
			ThinkingOptions:         defaultClaudeThinkingOptions,
			DefaultThinkingOptionID: claudeDefaultEffort,
		})
	}
	return out
}

func claudeAliasModels() []protocol.AgentModelDefinition {
	return defaultClaudeAliasModels
}

// DescribeModel returns what is known of a Claude model the catalog does not list, such as a full model name, from its family.
func (c *ClaudeProvider) DescribeModel(id string) (protocol.AgentModelDefinition, bool) {
	if _, ok := claudeFamilyOf(id); !ok {
		return protocol.AgentModelDefinition{}, false
	}
	return protocol.AgentModelDefinition{
		Provider:                "claude",
		ID:                      id,
		Label:                   id,
		IsSelectable:            true,
		ThinkingOptions:         defaultClaudeThinkingOptions,
		DefaultThinkingOptionID: claudeDefaultEffort,
	}, true
}

func buildClaudeControls() []protocol.AgentOptionControl {
	fast := protocol.AgentOptionControl{Type: "toggle", Key: "fast_mode", Label: "Fast", Description: "Lower latency responses at higher token cost", Icon: "zap"}
	ultra := protocol.AgentOptionControl{Type: "toggle", Key: "ultracode", Label: "Ultracode", Description: "Let Claude plan workflows for substantive tasks", Icon: "workflow"}
	for _, f := range claudeModelFamilies {
		if f.fastMode {
			fast.Models = append(fast.Models, f.alias)
			fast.ModelPrefixes = append(fast.ModelPrefixes, f.modelPrefixes()...)
		}
		ultra.Models = append(ultra.Models, f.alias)
		ultra.ModelPrefixes = append(ultra.ModelPrefixes, f.modelPrefixes()...)
	}
	return []protocol.AgentOptionControl{fast, ultra}
}

// claudeControls are the Fast and Ultracode toggles from Paseo's providers/claude/feature-definitions.ts, scoped to the model families that support them.
func claudeControls() []protocol.AgentOptionControl {
	return defaultClaudeControls
}

// claudeOptionArgs maps provider options and profile restrictions onto Claude Code CLI flags.
func claudeOptionArgs(req TurnRequest) []string {
	var args []string
	if len(req.Launch.DisallowedTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(req.Launch.DisallowedTools, ","))
	}
	settings := map[string]any{}
	if v, ok := optionBool(req.Options, "fast_mode"); ok {
		settings["fastMode"] = v && claudeModelSupportsFastMode(req.Model)
	}
	if v, ok := optionBool(req.Options, "ultracode"); ok {
		settings["ultracode"] = v
	}
	if len(settings) > 0 {
		if b, err := json.Marshal(settings); err == nil {
			args = append(args, "--settings", string(b))
		}
	}
	return args
}

func claudeModelSupportsFastMode(model string) bool {
	if model == "" {
		return true
	}
	f, ok := claudeFamilyOf(model)
	return ok && f.fastMode
}

func claudeConfigDir(launch LaunchOverride) string {
	if dir := strings.TrimSpace(launch.Env["CLAUDE_CONFIG_DIR"]); dir != "" {
		return expandHome(dir)
	}
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

var claudeSettingsModelEnvKeys = []string{
	"ANTHROPIC_MODEL",
	"ANTHROPIC_SMALL_FAST_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
}

type cachedClaudeSettings struct {
	size    int64
	modNano int64
	models  []protocol.AgentModelDefinition
}

var (
	claudeSettingsCacheMu sync.RWMutex
	claudeSettingsCache   = make(map[string]cachedClaudeSettings)
)

// readClaudeSettingsModels returns the concrete model ids configured in Claude's settings.json (top-level `model` and the ANTHROPIC_* model env keys), so gateway users (Bedrock, OpenRouter, Z.AI, ...) can pick them.
func readClaudeSettingsModels(configDir string) []protocol.AgentModelDefinition {
	p := filepath.Join(configDir, "settings.json")
	info, err := os.Stat(p)
	if err != nil {
		claudeSettingsCacheMu.RLock()
		_, existed := claudeSettingsCache[p]
		claudeSettingsCacheMu.RUnlock()
		if existed {
			claudeSettingsCacheMu.Lock()
			delete(claudeSettingsCache, p)
			claudeSettingsCacheMu.Unlock()
		}
		return nil
	}
	sz := info.Size()
	mt := info.ModTime().UnixNano()
	claudeSettingsCacheMu.RLock()
	cached, ok := claudeSettingsCache[p]
	claudeSettingsCacheMu.RUnlock()
	if ok && cached.size == sz && cached.modNano == mt {
		return cached.models
	}

	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var parsed map[string]any
	if json.Unmarshal(b, &parsed) != nil {
		claudeSettingsCacheMu.Lock()
		claudeSettingsCache[p] = cachedClaudeSettings{size: sz, modNano: mt, models: nil}
		claudeSettingsCacheMu.Unlock()
		return nil
	}
	var out []protocol.AgentModelDefinition
	add := func(v any, key string) {
		id, _ := v.(string)
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		for _, m := range out {
			if m.ID == id {
				return
			}
		}
		out = append(out, protocol.AgentModelDefinition{Provider: "claude", ID: id, Label: id, Description: "From Claude settings.json " + key, IsSelectable: true})
	}
	add(parsed["model"], "model")
	if env, ok := parsed["env"].(map[string]any); ok {
		for _, k := range claudeSettingsModelEnvKeys {
			add(env[k], "env."+k)
		}
	}
	claudeSettingsCacheMu.Lock()
	claudeSettingsCache[p] = cachedClaudeSettings{size: sz, modNano: mt, models: out}
	claudeSettingsCacheMu.Unlock()
	return out
}

// FetchCatalog returns the aliases of the Claude model families plus models configured in settings.json.
func (c *ClaudeProvider) FetchCatalog(_ context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	models := claudeAliasModels()
	for _, sm := range readClaudeSettingsModels(claudeConfigDir(launch)) {
		found := false
		for _, m := range models {
			if m.ID == sm.ID {
				found = true
				break
			}
		}
		if !found {
			if known, ok := c.DescribeModel(sm.ID); ok {
				sm.ThinkingOptions, sm.DefaultThinkingOptionID = known.ThinkingOptions, known.DefaultThinkingOptionID
			} else {
				sm.ThinkingOptions = claudeThinkingOptions(claudeEffortsStandard, "high")
				sm.DefaultThinkingOptionID = "high"
			}
			models = append(models, sm)
		}
	}
	return ProviderCatalog{Models: models, Modes: defaultModes(), Controls: claudeControls()}, nil
}

// ListCommands scans Claude Code custom commands and skills in the user config dir and the project's .claude dir.
func (c *ClaudeProvider) ListCommands(_ context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error) {
	roots := []string{claudeConfigDir(launch)}
	if cwd != "" {
		roots = append(roots, filepath.Join(cwd, ".claude"))
	}
	seen := map[string]bool{}
	var out []protocol.SlashCommand
	for _, root := range roots {
		for _, cmd := range scanMarkdownCommands(filepath.Join(root, "commands")) {
			if !seen[cmd.Name] {
				seen[cmd.Name] = true
				out = append(out, cmd)
			}
		}
		for _, cmd := range scanSkillDirs(filepath.Join(root, "skills")) {
			if !seen[cmd.Name] {
				seen[cmd.Name] = true
				out = append(out, cmd)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

type claudeDirStamp struct {
	path    string
	modNano int64
}

type claudeFileStamp struct {
	path    string
	size    int64
	modNano int64
}

type cachedCommandScan struct {
	dirs  []claudeDirStamp
	files []claudeFileStamp
	cmds  []protocol.SlashCommand
}

type cachedFrontmatter struct {
	size    int64
	modNano int64
	desc    string
	hint    string
}

var (
	claudeCmdCacheMu    sync.RWMutex
	claudeMarkdownCache = make(map[string]*cachedCommandScan)
	claudeSkillDirCache = make(map[string]*cachedCommandScan)
	claudeFrontCache    = make(map[string]cachedFrontmatter)
)

func (c *cachedCommandScan) valid() bool {
	for _, d := range c.dirs {
		info, err := os.Stat(d.path)
		if err != nil || !info.IsDir() || info.ModTime().UnixNano() != d.modNano {
			return false
		}
	}
	for _, f := range c.files {
		info, err := os.Stat(f.path)
		if err != nil || info.IsDir() || info.Size() != f.size || info.ModTime().UnixNano() != f.modNano {
			return false
		}
	}
	return true
}

// scanMarkdownCommands reads `<dir>/**/<name>.md` command files; subdirectories namespace the command as `dir:name`.
func scanMarkdownCommands(dir string) []protocol.SlashCommand {
	claudeCmdCacheMu.RLock()
	cached := claudeMarkdownCache[dir]
	claudeCmdCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached.cmds
	}

	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		if cached != nil {
			claudeCmdCacheMu.Lock()
			delete(claudeMarkdownCache, dir)
			claudeCmdCacheMu.Unlock()
		}
		return nil
	}

	var out []protocol.SlashCommand
	var dirs []claudeDirStamp
	var files []claudeFileStamp
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if fi, ierr := d.Info(); ierr == nil {
				dirs = append(dirs, claudeDirStamp{path: path, modNano: fi.ModTime().UnixNano()})
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		name := strings.TrimSuffix(filepath.ToSlash(rel), ".md")
		name = strings.ReplaceAll(name, "/", ":")
		desc, hint, sz, mt := readMarkdownFrontmatterCached(path)
		files = append(files, claudeFileStamp{path: path, size: sz, modNano: mt})
		out = append(out, protocol.SlashCommand{Name: "/" + name, Description: desc, Source: "provider", ArgsHint: hint})
		return nil
	})
	claudeCmdCacheMu.Lock()
	claudeMarkdownCache[dir] = &cachedCommandScan{dirs: dirs, files: files, cmds: out}
	claudeCmdCacheMu.Unlock()
	return out
}

// scanSkillDirs reads `<dir>/<skill>/SKILL.md` skills.
func scanSkillDirs(dir string) []protocol.SlashCommand {
	claudeCmdCacheMu.RLock()
	cached := claudeSkillDirCache[dir]
	claudeCmdCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached.cmds
	}

	rootInfo, err := os.Stat(dir)
	if err != nil || !rootInfo.IsDir() {
		if cached != nil {
			claudeCmdCacheMu.Lock()
			delete(claudeSkillDirCache, dir)
			claudeCmdCacheMu.Unlock()
		}
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	dirs := []claudeDirStamp{{path: dir, modNano: rootInfo.ModTime().UnixNano()}}
	var files []claudeFileStamp
	var out []protocol.SlashCommand
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		if fi, serr := e.Info(); serr == nil {
			dirs = append(dirs, claudeDirStamp{path: subDir, modNano: fi.ModTime().UnixNano()})
		}
		path := filepath.Join(subDir, "SKILL.md")
		fi, err := os.Stat(path)
		if err != nil {
			continue
		}
		desc, hint := readMarkdownFrontmatterWithInfo(path, fi)
		files = append(files, claudeFileStamp{path: path, size: fi.Size(), modNano: fi.ModTime().UnixNano()})
		out = append(out, protocol.SlashCommand{Name: "/" + e.Name(), Description: desc, Source: "provider", ArgsHint: hint})
	}
	claudeCmdCacheMu.Lock()
	claudeSkillDirCache[dir] = &cachedCommandScan{dirs: dirs, files: files, cmds: out}
	claudeCmdCacheMu.Unlock()
	return out
}

func readMarkdownFrontmatterCached(path string) (desc, hint string, size, modNano int64) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", "", 0, 0
	}
	desc, hint = readMarkdownFrontmatterWithInfo(path, fi)
	return desc, hint, fi.Size(), fi.ModTime().UnixNano()
}

func readMarkdownFrontmatterWithInfo(path string, fi os.FileInfo) (desc, hint string) {
	sz := fi.Size()
	mt := fi.ModTime().UnixNano()
	claudeCmdCacheMu.RLock()
	cached, ok := claudeFrontCache[path]
	claudeCmdCacheMu.RUnlock()
	if ok && cached.size == sz && cached.modNano == mt {
		return cached.desc, cached.hint
	}
	desc, hint = readMarkdownFrontmatter(path)
	claudeCmdCacheMu.Lock()
	claudeFrontCache[path] = cachedFrontmatter{size: sz, modNano: mt, desc: desc, hint: hint}
	claudeCmdCacheMu.Unlock()
	return desc, hint
}

// readMarkdownFrontmatter returns the `description` and `argument-hint` frontmatter values, falling back to the first body line for the description.
func readMarkdownFrontmatter(path string) (desc, hint string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	fields, body, _ := frontmatter.Fields(b)
	desc = frontmatter.Clip(fields["description"])
	if desc == "" {
		desc = frontmatter.Lead(body)
	}
	return desc, fields["argument-hint"]
}
