//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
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
	defaultClaudeThinkingOptions         = buildClaudeThinkingOptions(claudeEffortsFamily, claudeDefaultEffort)
	defaultClaudeStandardThinkingOptions = buildClaudeThinkingOptions(claudeEffortsStandard, "high")
	defaultClaudeAliasModels             = buildClaudeAliasModels()
	defaultClaudeControls                = buildClaudeControls()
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
	if def == "high" && len(efforts) == len(claudeEffortsStandard) && &efforts[0] == &claudeEffortsStandard[0] {
		return defaultClaudeStandardThinkingOptions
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
	size          int64
	modNano       int64
	models        []protocol.AgentModelDefinition
	catalogModels []protocol.AgentModelDefinition
}

var (
	claudeSettingsCacheMu sync.RWMutex
	claudeSettingsCache   = make(map[string]cachedClaudeSettings)
)

func buildMergedClaudeCatalogModels(c *ClaudeProvider, settingsModels []protocol.AgentModelDefinition) []protocol.AgentModelDefinition {
	if len(settingsModels) == 0 {
		return claudeAliasModels()
	}
	base := claudeAliasModels()
	models := make([]protocol.AgentModelDefinition, len(base), len(base)+len(settingsModels))
	copy(models, base)
	for _, sm := range settingsModels {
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
				sm.ThinkingOptions = defaultClaudeStandardThinkingOptions
				sm.DefaultThinkingOptionID = "high"
			}
			models = append(models, sm)
		}
	}
	return models
}

// readClaudeSettingsCatalog returns both the raw settings.json models and the merged catalog model list.
func readClaudeSettingsCatalog(c *ClaudeProvider, configDir string) ([]protocol.AgentModelDefinition, []protocol.AgentModelDefinition) {
	p := filepath.Join(configDir, "settings.json")
	meta := fastStat(p)
	if !meta.exists {
		claudeSettingsCacheMu.RLock()
		_, existed := claudeSettingsCache[p]
		claudeSettingsCacheMu.RUnlock()
		if existed {
			claudeSettingsCacheMu.Lock()
			delete(claudeSettingsCache, p)
			claudeSettingsCacheMu.Unlock()
		}
		return nil, claudeAliasModels()
	}
	sz := meta.size
	mt := meta.modNano
	claudeSettingsCacheMu.RLock()
	cached, ok := claudeSettingsCache[p]
	claudeSettingsCacheMu.RUnlock()
	if ok && cached.size == sz && cached.modNano == mt {
		return cached.models, cached.catalogModels
	}

	b, err := os.ReadFile(p)
	if err != nil {
		return nil, claudeAliasModels()
	}
	var parsed map[string]any
	if json.Unmarshal(b, &parsed) != nil {
		base := claudeAliasModels()
		claudeSettingsCacheMu.Lock()
		claudeSettingsCache[p] = cachedClaudeSettings{size: sz, modNano: mt, models: nil, catalogModels: base}
		claudeSettingsCacheMu.Unlock()
		return nil, base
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
	merged := buildMergedClaudeCatalogModels(c, out)
	claudeSettingsCacheMu.Lock()
	claudeSettingsCache[p] = cachedClaudeSettings{size: sz, modNano: mt, models: out, catalogModels: merged}
	claudeSettingsCacheMu.Unlock()
	return out, merged
}

// readClaudeSettingsModels returns the concrete model ids configured in Claude's settings.json (top-level `model` and the ANTHROPIC_* model env keys), so gateway users (Bedrock, OpenRouter, Z.AI, ...) can pick them.
func readClaudeSettingsModels(configDir string) []protocol.AgentModelDefinition {
	models, _ := readClaudeSettingsCatalog(&ClaudeProvider{}, configDir)
	return models
}

// FetchCatalog returns the aliases of the Claude model families plus models configured in settings.json.
func (c *ClaudeProvider) FetchCatalog(_ context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	_, models := readClaudeSettingsCatalog(c, claudeConfigDir(launch))
	return ProviderCatalog{Models: models, Modes: defaultModes(), Controls: claudeControls()}, nil
}

// ListCommands scans Claude Code custom commands and skills in the user config dir and the project's .claude dir.
func (c *ClaudeProvider) ListCommands(_ context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error) {
	var scans [4][]protocol.SlashCommand
	cfgDir := claudeConfigDir(launch)
	scans[0] = scanMarkdownCommands(filepath.Join(cfgDir, "commands"))
	scans[1] = scanSkillDirs(filepath.Join(cfgDir, "skills"))
	nScans := 2
	if cwd != "" {
		projDir := filepath.Join(cwd, ".claude")
		scans[2] = scanMarkdownCommands(filepath.Join(projDir, "commands"))
		scans[3] = scanSkillDirs(filepath.Join(projDir, "skills"))
		nScans = 4
	}
	total := 0
	for i := 0; i < nScans; i++ {
		total += len(scans[i])
	}
	if total == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, total)
	out := make([]protocol.SlashCommand, 0, total)
	for i := 0; i < nScans; i++ {
		for _, cmd := range scans[i] {
			if _, dup := seen[cmd.Name]; !dup {
				seen[cmd.Name] = struct{}{}
				out = append(out, cmd)
			}
		}
	}
	slices.SortFunc(out, func(a, b protocol.SlashCommand) int {
		return strings.Compare(a.Name, b.Name)
	})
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
	for i := range c.dirs {
		d := &c.dirs[i]
		meta := fastStat(d.path)
		if !meta.exists || !meta.isDir || meta.modNano != d.modNano {
			return false
		}
	}
	for i := range c.files {
		f := &c.files[i]
		meta := fastStat(f.path)
		if !meta.exists || meta.isDir || meta.size != f.size || meta.modNano != f.modNano {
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

	if meta := fastStat(dir); !meta.exists || !meta.isDir {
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
			if dm := fastStat(path); dm.exists && dm.isDir {
				dirs = append(dirs, claudeDirStamp{path: path, modNano: settledModNano(dm.modNano)})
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

	rootMeta := fastStat(dir)
	if !rootMeta.exists || !rootMeta.isDir {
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
	dirs := []claudeDirStamp{{path: dir, modNano: settledModNano(rootMeta.modNano)}}
	var files []claudeFileStamp
	var out []protocol.SlashCommand
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		if dm := fastStat(subDir); dm.exists && dm.isDir {
			dirs = append(dirs, claudeDirStamp{path: subDir, modNano: settledModNano(dm.modNano)})
		}
		path := filepath.Join(subDir, "SKILL.md")
		fm := fastStat(path)
		if !fm.exists {
			continue
		}
		desc, hint := readMarkdownFrontmatterWithMeta(path, fm.size, fm.modNano)
		files = append(files, claudeFileStamp{path: path, size: fm.size, modNano: fm.modNano})
		out = append(out, protocol.SlashCommand{Name: "/" + e.Name(), Description: desc, Source: "provider", ArgsHint: hint})
	}
	claudeCmdCacheMu.Lock()
	claudeSkillDirCache[dir] = &cachedCommandScan{dirs: dirs, files: files, cmds: out}
	claudeCmdCacheMu.Unlock()
	return out
}

func readMarkdownFrontmatterCached(path string) (desc, hint string, size, modNano int64) {
	fm := fastStat(path)
	if !fm.exists {
		return "", "", 0, 0
	}
	desc, hint = readMarkdownFrontmatterWithMeta(path, fm.size, fm.modNano)
	return desc, hint, fm.size, fm.modNano
}

func readMarkdownFrontmatterWithMeta(path string, sz, mt int64) (desc, hint string) {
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
