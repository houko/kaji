//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// claudeModelFamily is one line of Claude models, offered as the alias Claude Code resolves to a current model itself (`claude --model opus`).
type claudeModelFamily struct {
	alias        string
	label        string
	description  string
	aliasBracket string
	claudePrefix string
	fastMode     bool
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
	{alias: "opus", label: "Opus", description: "Recommended for most coding and complex work", aliasBracket: "opus[", claudePrefix: "claude-opus-", fastMode: true},
	{alias: "fable", label: "Fable", description: "Most powerful, for the hardest and longest tasks", aliasBracket: "fable[", claudePrefix: "claude-fable-", fastMode: true},
	{alias: "sonnet", label: "Sonnet", description: "Best for everyday tasks", aliasBracket: "sonnet[", claudePrefix: "claude-sonnet-"},
	{alias: "haiku", label: "Haiku", description: "Fastest for quick answers", aliasBracket: "haiku[", claudePrefix: "claude-haiku-"},
}

// modelPrefixes start the ids of the family's other models: its alias with a suffix (opus[1m]) and full names (claude-opus-...).
func (f claudeModelFamily) modelPrefixes() []string {
	return []string{f.aliasBracket, f.claudePrefix}
}

// claudeFamilyOf returns the family of an alias or a full Claude model name; false for other models, such as a gateway's own.
func claudeFamilyOf(model string) (claudeModelFamily, bool) {
	model = strings.TrimSpace(model)
	for i := range claudeModelFamilies {
		f := &claudeModelFamilies[i]
		if model == f.alias || strings.HasPrefix(model, f.aliasBracket) || strings.HasPrefix(model, f.claudePrefix) {
			return *f, true
		}
	}
	return claudeModelFamily{}, false
}

// parseClaudeModelVersion parses ^(\d{1,2})(?:-(\d{1,2}))?(?:-\d{8})?$ without regex or allocations.
func parseClaudeModelVersion(s string) (major, minor string, ok bool) {
	n := len(s)
	if n == 0 || s[0] < '0' || s[0] > '9' {
		return "", "", false
	}
	i := 1
	if i < n && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	major = s[:i]
	if i == n {
		return major, "", true
	}
	if s[i] != '-' {
		return "", "", false
	}
	i++
	// Remaining could be 8-digit release date (e.g. "20250514") OR 1-2 digit minor optionally followed by "-YYYYMMDD".
	rem := s[i:]
	if len(rem) == 8 && allASCIIDigits(rem) {
		return major, "", true
	}
	if len(rem) == 0 || rem[0] < '0' || rem[0] > '9' {
		return "", "", false
	}
	j := 1
	if j < len(rem) && rem[j] >= '0' && rem[j] <= '9' {
		j++
	}
	minor = rem[:j]
	if j == len(rem) {
		return major, minor, true
	}
	if rem[j] == '-' && len(rem)-(j+1) == 8 && allASCIIDigits(rem[j+1:]) {
		return major, minor, true
	}
	return "", "", false
}

func allASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// claudeModelName names a full Claude model name for people: "Haiku 4.5" for claude-haiku-4-5-20251001. Other names stay as they are.
func claudeModelName(model string) string {
	f, ok := claudeFamilyOf(model)
	if !ok {
		return model
	}
	suffix, cut := strings.CutPrefix(model, f.claudePrefix)
	if !cut {
		return model
	}
	major, minor, ok := parseClaudeModelVersion(suffix)
	if !ok {
		return model
	}
	if minor == "" {
		return f.label + " " + major
	}
	return f.label + " " + major + "." + minor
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
// claudeChangingTools are Claude Code's own tools that change files or run commands. Turned off, they stay off for its subagents and whatever the user's settings allow.
var claudeChangingTools = []string{"Bash", "PowerShell", "Edit", "MultiEdit", "Write", "NotebookEdit"}

// claudeModeArgs name the permission mode of a turn. Auto passes none: Claude's own auto classifier stays off and every gated tool keeps going through the stdio permission prompt, where Kaji's auto review decides it.
func claudeModeArgs(req TurnRequest) []string {
	switch {
	case req.Mode == "plan":
		return []string{"--permission-mode", "plan"}
	case req.ReadOnly:
		return []string{"--permission-mode", "default"}
	case req.Mode == "full-access":
		return []string{"--permission-mode", "bypassPermissions"}
	case everyAPITool(req.Launch.Command) == "claude":
		// EveryAPI's saved dangerous mode adds --dangerously-skip-permissions to a launch that names no permission mode.
		return []string{"--permission-mode", "default"}
	}
	return nil
}

func claudeOptionArgs(req TurnRequest) []string {
	var args []string
	off := req.Launch.DisallowedTools
	if req.ReadOnly {
		off = append(slices.Clone(off), claudeChangingTools...)
	}
	if len(off) > 0 {
		args = append(args, "--disallowedTools", strings.Join(off, ","))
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
	dir, err := configDir("claude", ".claude", launch.Env)
	if err != nil {
		return ".claude"
	}
	return dir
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
	path          string
	exists        bool
	size          int64
	modNano       int64
	models        []protocol.AgentModelDefinition
	catalogModels []protocol.AgentModelDefinition
}

var (
	claudeSettingsCacheMu sync.RWMutex
	claudeSettingsCache   = make(map[string]cachedClaudeSettings)
)

// claudePicker is Claude Code's modelPicker setting (https://code.claude.com/docs/en/settings-reference#modelpicker): the models its own /model menu shows, after the built-in ones or instead of them.
type claudePicker struct {
	models  []protocol.AgentModelDefinition
	replace bool
}

// parseClaudePicker reads modelPicker from a settings file; nil when the file does not set it. Rows without a model are dropped, as Claude Code does, and a setting without any row replaces nothing.
func parseClaudePicker(c *ClaudeProvider, settings map[string]any) *claudePicker {
	raw, ok := settings["modelPicker"].(map[string]any)
	if !ok {
		return nil
	}
	p := &claudePicker{}
	rows, _ := raw["options"].([]any)
	for _, row := range rows {
		fields, _ := row.(map[string]any)
		text := func(key string) string {
			v, _ := fields[key].(string)
			return strings.TrimSpace(v)
		}
		id := text("model")
		if id == "" || slices.ContainsFunc(p.models, func(m protocol.AgentModelDefinition) bool { return m.ID == id }) {
			continue
		}
		m := protocol.AgentModelDefinition{Provider: "claude", ID: id, Label: id, Description: "From Claude settings.json modelPicker", IsSelectable: true}
		if i := slices.IndexFunc(claudeAliasModels(), func(a protocol.AgentModelDefinition) bool { return a.ID == id }); i >= 0 {
			m = claudeAliasModels()[i]
			m.IsDefault = false
		}
		if v := text("label"); v != "" {
			m.Label = v
		}
		if v := text("description"); v != "" {
			m.Description = v
		}
		// behavesAs names the known model whose abilities a gateway's own model has.
		like := text("behavesAs")
		if like == "" {
			like = id
		}
		m.ThinkingOptions, m.DefaultThinkingOptionID = claudeThinkingFor(c, like)
		p.models = append(p.models, m)
	}
	p.replace = raw["replaceBuiltInOptions"] == true && len(p.models) > 0
	return p
}

// claudeManagedSettingsDir is where an organization puts the settings of Claude Code that go before the user's.
var claudeManagedSettingsDir = func() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/ClaudeCode"
	case "windows":
		return `C:\Program Files\ClaudeCode`
	}
	return "/etc/claude-code"
}()

type cachedManagedPicker struct {
	jsonPath    string
	jsonExists  bool
	jsonSize    int64
	jsonModNano int64
	dDirPath    string
	dDirExists  bool
	dDirModNano int64
	dFiles      []claudeFileStamp
	picker      *claudePicker
}

var (
	managedPickerCacheMu sync.RWMutex
	managedPickerCache   = make(map[string]*cachedManagedPicker)
)

func (e *cachedManagedPicker) valid() bool {
	if e == nil {
		return false
	}
	jm := fastStat(e.jsonPath)
	if jm.exists != e.jsonExists || (jm.exists && (jm.size != e.jsonSize || jm.modNano != e.jsonModNano)) {
		return false
	}
	dm := fastStat(e.dDirPath)
	dExists := dm.exists && dm.isDir
	if dExists != e.dDirExists || (dExists && dm.modNano != e.dDirModNano) {
		return false
	}
	for i := range e.dFiles {
		f := &e.dFiles[i]
		fm := fastStat(f.path)
		if !fm.exists || fm.isDir || fm.size != f.size || fm.modNano != f.modNano {
			return false
		}
	}
	return true
}

// readManagedClaudePicker returns modelPicker from the managed settings files, nil when none sets it. Files in managed-settings.d come after managed-settings.json, in alphabetical order, and the last one that sets it counts.
func readManagedClaudePicker(c *ClaudeProvider) *claudePicker {
	dir := claudeManagedSettingsDir
	managedPickerCacheMu.RLock()
	cached := managedPickerCache[dir]
	managedPickerCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached.picker
	}

	jsonPath := filepath.Join(dir, "managed-settings.json")
	dDirPath := filepath.Join(dir, "managed-settings.d")
	jm := fastStat(jsonPath)
	dm := fastStat(dDirPath)
	dExists := dm.exists && dm.isDir

	var picker *claudePicker
	parseFile := func(file string) {
		b, err := os.ReadFile(file)
		if err != nil {
			return
		}
		var parsed map[string]any
		if json.Unmarshal(b, &parsed) != nil {
			return
		}
		if p := parseClaudePicker(c, parsed); p != nil {
			picker = p
		}
	}
	if jm.exists && !jm.isDir {
		parseFile(jsonPath)
	}
	var dFiles []claudeFileStamp
	if dExists {
		entries, err := os.ReadDir(dDirPath)
		if err == nil {
			// os.ReadDir already returns entries sorted alphabetically by filename.
			for _, ent := range entries {
				name := ent.Name()
				if ent.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
					continue
				}
				full := filepath.Join(dDirPath, name)
				fm := fastStat(full)
				if !fm.exists || fm.isDir {
					continue
				}
				dFiles = append(dFiles, claudeFileStamp{path: full, size: fm.size, modNano: fm.modNano})
				parseFile(full)
			}
		}
	}
	rec := &cachedManagedPicker{
		jsonPath:    jsonPath,
		jsonExists:  jm.exists,
		jsonSize:    jm.size,
		jsonModNano: jm.modNano,
		dDirPath:    dDirPath,
		dDirExists:  dExists,
		dDirModNano: settledModNano(dm.modNano),
		dFiles:      dFiles,
		picker:      picker,
	}
	managedPickerCacheMu.Lock()
	if len(managedPickerCache) >= 32 {
		clear(managedPickerCache)
	}
	managedPickerCache[dir] = rec
	managedPickerCacheMu.Unlock()
	return picker
}

// claudeThinkingFor returns the thinking levels of a model by its family, or the standard ones for a model of no known family.
func claudeThinkingFor(c *ClaudeProvider, id string) ([]protocol.AgentSelectOption, string) {
	if known, ok := c.DescribeModel(id); ok {
		return known.ThinkingOptions, known.DefaultThinkingOptionID
	}
	return defaultClaudeStandardThinkingOptions, "high"
}

func buildMergedClaudeCatalogModels(c *ClaudeProvider, settingsModels []protocol.AgentModelDefinition, picker *claudePicker) []protocol.AgentModelDefinition {
	if picker != nil && picker.replace {
		// The list is the whole choice, so a new session starts with the model Claude Code is set to, or else with the first of the list.
		models := slices.Clone(picker.models)
		def := 0
		if len(settingsModels) > 0 {
			def = max(0, slices.IndexFunc(models, func(m protocol.AgentModelDefinition) bool { return m.ID == settingsModels[0].ID }))
		}
		models[def].IsDefault = true
		return models
	}
	if len(settingsModels) == 0 && picker == nil {
		return claudeAliasModels()
	}
	models := slices.Clone(claudeAliasModels())
	if picker != nil {
		for _, m := range picker.models {
			if !slices.ContainsFunc(models, func(o protocol.AgentModelDefinition) bool { return o.ID == m.ID }) {
				models = append(models, m)
			}
		}
	}
	for _, sm := range settingsModels {
		found := false
		for _, m := range models {
			if m.ID == sm.ID {
				found = true
				break
			}
		}
		if !found {
			sm.ThinkingOptions, sm.DefaultThinkingOptionID = claudeThinkingFor(c, sm.ID)
			models = append(models, sm)
		}
	}
	return models
}

// readClaudeSettingsCatalog returns both the raw settings.json models and the merged catalog model list.
func readClaudeSettingsCatalog(c *ClaudeProvider, configDir string) ([]protocol.AgentModelDefinition, []protocol.AgentModelDefinition) {
	claudeSettingsCacheMu.RLock()
	cached, ok := claudeSettingsCache[configDir]
	claudeSettingsCacheMu.RUnlock()

	var p string
	if ok {
		p = cached.path
	} else {
		p = filepath.Join(configDir, "settings.json")
	}
	meta := fastStat(p)
	if !meta.exists {
		if ok && !cached.exists {
			return nil, cached.catalogModels
		}
		base := claudeAliasModels()
		claudeSettingsCacheMu.Lock()
		claudeSettingsCache[configDir] = cachedClaudeSettings{path: p, exists: false, catalogModels: base}
		claudeSettingsCacheMu.Unlock()
		return nil, base
	}
	sz := meta.size
	mt := meta.modNano
	if ok && cached.exists && cached.size == sz && cached.modNano == mt {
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
		claudeSettingsCache[configDir] = cachedClaudeSettings{path: p, exists: true, size: sz, modNano: mt, models: nil, catalogModels: base}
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
	merged := buildMergedClaudeCatalogModels(c, out, parseClaudePicker(c, parsed))
	claudeSettingsCacheMu.Lock()
	claudeSettingsCache[configDir] = cachedClaudeSettings{path: p, exists: true, size: sz, modNano: mt, models: out, catalogModels: merged}
	claudeSettingsCacheMu.Unlock()
	return out, merged
}

// readClaudeSettingsModels returns the concrete model ids configured in Claude's settings.json (top-level `model` and the ANTHROPIC_* model env keys), so gateway users (Bedrock, OpenRouter, Z.AI, ...) can pick them.
func readClaudeSettingsModels(configDir string) []protocol.AgentModelDefinition {
	models, _ := readClaudeSettingsCatalog(&ClaudeProvider{}, configDir)
	return models
}

// FetchCatalog returns the aliases of the Claude model families plus the models configured in Claude Code's settings. The organization's modelPicker counts instead of the user's, never both.
func (c *ClaudeProvider) FetchCatalog(_ context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	configured, models := readClaudeSettingsCatalog(c, claudeConfigDir(launch))
	if managed := readManagedClaudePicker(c); managed != nil {
		models = buildMergedClaudeCatalogModels(c, configured, managed)
	}
	return ProviderCatalog{Models: models, Modes: defaultModes(), Controls: claudeControls()}, nil
}

// ListCommands scans Claude Code custom commands and skills in the user config dir and the project's .claude dir.
func (c *ClaudeProvider) ListCommands(_ context.Context, cwd string, launch LaunchOverride) ([]protocol.SlashCommand, error) {
	cfgDir := claudeConfigDir(launch)
	key := claudeCmdListKey{cfgDir: cfgDir, cwd: cwd}

	claudeCmdCacheMu.RLock()
	cachedList := claudeCmdListCache[key]
	claudeCmdCacheMu.RUnlock()
	if cachedList != nil {
		allValid := true
		for i := 0; i < cachedList.nDirs; i++ {
			if !cachedList.scans[i].valid() {
				allValid = false
				break
			}
		}
		if allValid {
			if len(cachedList.merged) == 0 {
				return nil, nil
			}
			return slices.Clone(cachedList.merged), nil
		}
	}

	var dirPaths [4]string
	var scans [4]*cachedCommandScan
	nDirs := 2
	if cachedList != nil {
		dirPaths = cachedList.dirPaths
		nDirs = cachedList.nDirs
	} else {
		dirPaths[0] = filepath.Join(cfgDir, "commands")
		dirPaths[1] = filepath.Join(cfgDir, "skills")
		if cwd != "" {
			projDir := filepath.Join(cwd, ".claude")
			dirPaths[2] = filepath.Join(projDir, "commands")
			dirPaths[3] = filepath.Join(projDir, "skills")
			nDirs = 4
		}
	}
	scans[0] = scanMarkdownCommandsCached(dirPaths[0])
	scans[1] = scanSkillDirsCached(dirPaths[1])
	if nDirs == 4 {
		scans[2] = scanMarkdownCommandsCached(dirPaths[2])
		scans[3] = scanSkillDirsCached(dirPaths[3])
	}

	total := 0
	for i := 0; i < nDirs; i++ {
		total += len(scans[i].cmds)
	}
	var out []protocol.SlashCommand
	if total > 0 {
		seen := make(map[string]struct{}, total)
		out = make([]protocol.SlashCommand, 0, total)
		for i := 0; i < nDirs; i++ {
			for _, cmd := range scans[i].cmds {
				if _, dup := seen[cmd.Name]; !dup {
					seen[cmd.Name] = struct{}{}
					out = append(out, cmd)
				}
			}
		}
		slices.SortFunc(out, func(a, b protocol.SlashCommand) int {
			return strings.Compare(a.Name, b.Name)
		})
	}
	claudeCmdCacheMu.Lock()
	if len(claudeCmdListCache) >= 128 {
		clear(claudeCmdListCache)
	}
	claudeCmdListCache[key] = &cachedCommandList{
		dirPaths: dirPaths,
		scans:    scans,
		nDirs:    nDirs,
		merged:   out,
	}
	claudeCmdCacheMu.Unlock()
	if len(out) == 0 {
		return nil, nil
	}
	return slices.Clone(out), nil
}

type claudeCmdListKey struct {
	cfgDir string
	cwd    string
}

type cachedCommandList struct {
	dirPaths [4]string
	scans    [4]*cachedCommandScan
	nDirs    int
	merged   []protocol.SlashCommand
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
	missingDir string
	dirs       []claudeDirStamp
	files      []claudeFileStamp
	cmds       []protocol.SlashCommand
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
	claudeCmdListCache  = make(map[claudeCmdListKey]*cachedCommandList)
	claudeFrontCache    = make(map[string]cachedFrontmatter)
)

func (c *cachedCommandScan) valid() bool {
	if c == nil {
		return false
	}
	if c.missingDir != "" {
		meta := fastStat(c.missingDir)
		return !meta.exists || !meta.isDir
	}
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
	return scanMarkdownCommandsCached(dir).cmds
}

func scanMarkdownCommandsCached(dir string) *cachedCommandScan {
	claudeCmdCacheMu.RLock()
	cached := claudeMarkdownCache[dir]
	claudeCmdCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached
	}

	if meta := fastStat(dir); !meta.exists || !meta.isDir {
		neg := &cachedCommandScan{missingDir: dir}
		claudeCmdCacheMu.Lock()
		claudeMarkdownCache[dir] = neg
		claudeCmdCacheMu.Unlock()
		return neg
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
	rec := &cachedCommandScan{dirs: dirs, files: files, cmds: out}
	claudeCmdCacheMu.Lock()
	claudeMarkdownCache[dir] = rec
	claudeCmdCacheMu.Unlock()
	return rec
}

// scanSkillDirs reads `<dir>/<skill>/SKILL.md` skills.
func scanSkillDirs(dir string) []protocol.SlashCommand {
	return scanSkillDirsCached(dir).cmds
}

func scanSkillDirsCached(dir string) *cachedCommandScan {
	claudeCmdCacheMu.RLock()
	cached := claudeSkillDirCache[dir]
	claudeCmdCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cached
	}

	rootMeta := fastStat(dir)
	if !rootMeta.exists || !rootMeta.isDir {
		neg := &cachedCommandScan{missingDir: dir}
		claudeCmdCacheMu.Lock()
		claudeSkillDirCache[dir] = neg
		claudeCmdCacheMu.Unlock()
		return neg
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return &cachedCommandScan{missingDir: dir}
	}
	dirs := []claudeDirStamp{{path: dir, modNano: settledModNano(rootMeta.modNano)}}
	var files []claudeFileStamp
	var out []protocol.SlashCommand
	for _, e := range entries {
		// Claude Code follows links to skills kept elsewhere.
		if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		dm := fastStat(subDir)
		if !dm.exists || !dm.isDir {
			continue
		}
		dirs = append(dirs, claudeDirStamp{path: subDir, modNano: settledModNano(dm.modNano)})
		path := filepath.Join(subDir, "SKILL.md")
		fm := fastStat(path)
		if !fm.exists {
			continue
		}
		desc, hint := readMarkdownFrontmatterWithMeta(path, fm.size, fm.modNano)
		files = append(files, claudeFileStamp{path: path, size: fm.size, modNano: fm.modNano})
		out = append(out, protocol.SlashCommand{Name: "/" + e.Name(), Description: desc, Source: "provider", ArgsHint: hint})
	}
	rec := &cachedCommandScan{dirs: dirs, files: files, cmds: out}
	claudeCmdCacheMu.Lock()
	claudeSkillDirCache[dir] = rec
	claudeCmdCacheMu.Unlock()
	return rec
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
