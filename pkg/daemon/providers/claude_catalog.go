//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

type claudeManifestModel struct {
	id            string
	label         string
	description   string
	contextWindow int
	efforts       []string
	defaultEffort string
	fastMode      bool
	legacy        bool
	isDefault     bool
}

var (
	claudeEffortsStandard = []string{"low", "medium", "high", "max"}
	claudeEffortsXHigh    = []string{"low", "medium", "high", "xhigh", "max"}
)

// claudeModelManifest mirrors Paseo's first-party Claude model manifest (providers/claude/model-manifest.ts). Legacy entries are previous releases that pickers fold behind current models.
var claudeModelManifest = []claudeManifestModel{
	{id: "claude-opus-5-5", label: "Opus 5.5", description: "Opus 5.5 · Latest release", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, defaultEffort: "medium", fastMode: true, isDefault: true},
	{id: "claude-fable-5-2", label: "Fable 5.2", description: "Fable 5.2 · Most powerful model", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, defaultEffort: "medium", fastMode: true},
	{id: "claude-sonnet-5-5", label: "Sonnet 5.5", description: "Sonnet 5.5 · Best for everyday tasks", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, defaultEffort: "medium"},
	{id: "claude-haiku-5-5", label: "Haiku 5.5", description: "Haiku 5.5 · Fastest for quick answers", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, defaultEffort: "medium"},
	{id: "claude-opus-5", label: "Opus 5", description: "Opus 5 · Previous release", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, fastMode: true, legacy: true},
	{id: "claude-fable-5-1", label: "Fable 5.1", description: "Fable 5.1 · Previous release", contextWindow: 1_000_000, efforts: claudeEffortsXHigh, legacy: true},
	{id: "claude-sonnet-5", label: "Sonnet 5", description: "Sonnet 5 · Previous release", contextWindow: 200_000, efforts: claudeEffortsXHigh, legacy: true},
	{id: "claude-opus-4-8", label: "Opus 4.8", description: "Opus 4.8 · Previous release", contextWindow: 200_000, efforts: claudeEffortsXHigh, fastMode: true, legacy: true},
	{id: "claude-opus-4-7", label: "Opus 4.7", description: "Opus 4.7 · Previous release", contextWindow: 200_000, efforts: claudeEffortsXHigh, fastMode: true, legacy: true},
	{id: "claude-opus-4-6", label: "Opus 4.6", description: "Opus 4.6 · Previous release", contextWindow: 200_000, efforts: claudeEffortsStandard, fastMode: true, legacy: true},
	{id: "claude-sonnet-4-6", label: "Sonnet 4.6", description: "Sonnet 4.6 · Previous release", contextWindow: 200_000, efforts: claudeEffortsStandard, legacy: true},
	{id: "claude-haiku-4-5", label: "Haiku 4.5", description: "Haiku 4.5 · Previous release", contextWindow: 200_000, legacy: true},
}

var claudeEffortLabels = map[string]string{"low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra High", "max": "Max"}

func claudeThinkingOptions(efforts []string, def string) []protocol.AgentSelectOption {
	if len(efforts) == 0 {
		return nil
	}
	out := make([]protocol.AgentSelectOption, 0, len(efforts))
	for _, e := range efforts {
		out = append(out, protocol.AgentSelectOption{ID: e, Label: claudeEffortLabels[e], IsDefault: e == def})
	}
	return out
}

func claudeManifestModels() []protocol.AgentModelDefinition {
	out := make([]protocol.AgentModelDefinition, 0, len(claudeModelManifest))
	for _, m := range claudeModelManifest {
		def := m.defaultEffort
		if def == "" && len(m.efforts) > 0 {
			def = "high"
		}
		md := protocol.AgentModelDefinition{
			Provider:               "claude",
			ID:                     m.id,
			Label:                  m.label,
			Description:            m.description,
			IsSelectable:           true,
			IsDefault:              m.isDefault,
			Legacy:                 m.legacy,
			ContextWindowMaxTokens: m.contextWindow,
			ThinkingOptions:        claudeThinkingOptions(m.efforts, def),
		}
		if len(md.ThinkingOptions) > 0 {
			md.DefaultThinkingOptionID = def
		}
		out = append(out, md)
	}
	return out
}

// claudeControls are the Fast and Ultracode toggles from Paseo's providers/claude/feature-definitions.ts, scoped to the models that support them.
func claudeControls() []protocol.AgentOptionControl {
	var fast, ultra []string
	for _, m := range claudeModelManifest {
		if m.fastMode {
			fast = append(fast, m.id)
		}
		for _, e := range m.efforts {
			if e == "xhigh" {
				ultra = append(ultra, m.id)
				break
			}
		}
	}
	return []protocol.AgentOptionControl{
		{Type: "toggle", Key: "fast_mode", Label: "Fast", Description: "Lower latency responses at higher token cost", Icon: "zap", Models: fast},
		{Type: "toggle", Key: "ultracode", Label: "Ultracode", Description: "Let Claude plan workflows for substantive tasks", Icon: "workflow", Models: ultra},
	}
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
	id := strings.TrimSuffix(strings.TrimSpace(model), "[1m]")
	for _, m := range claudeModelManifest {
		if m.id == id {
			return m.fastMode
		}
	}
	return false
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

// readClaudeSettingsModels returns the concrete model ids configured in Claude's settings.json (top-level `model` and the ANTHROPIC_* model env keys), so gateway users (Bedrock, OpenRouter, Z.AI, ...) can pick them.
func readClaudeSettingsModels(configDir string) []protocol.AgentModelDefinition {
	b, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err != nil {
		return nil
	}
	var parsed map[string]any
	if json.Unmarshal(b, &parsed) != nil {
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
	return out
}

// FetchCatalog returns the built-in Claude manifest plus models configured in settings.json.
func (c *ClaudeProvider) FetchCatalog(_ context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	models := claudeManifestModels()
	for _, sm := range readClaudeSettingsModels(claudeConfigDir(launch)) {
		found := false
		for _, m := range models {
			if m.ID == sm.ID {
				found = true
				break
			}
		}
		if !found {
			sm.ThinkingOptions = claudeThinkingOptions(claudeEffortsStandard, "high")
			sm.DefaultThinkingOptionID = "high"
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

// scanMarkdownCommands reads `<dir>/**/<name>.md` command files; subdirectories namespace the command as `dir:name`.
func scanMarkdownCommands(dir string) []protocol.SlashCommand {
	var out []protocol.SlashCommand
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		name := strings.TrimSuffix(filepath.ToSlash(rel), ".md")
		name = strings.ReplaceAll(name, "/", ":")
		desc, hint := readMarkdownFrontmatter(path)
		out = append(out, protocol.SlashCommand{Name: "/" + name, Description: desc, Source: "provider", ArgsHint: hint})
		return nil
	})
	return out
}

// scanSkillDirs reads `<dir>/<skill>/SKILL.md` skills.
func scanSkillDirs(dir string) []protocol.SlashCommand {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []protocol.SlashCommand
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name(), "SKILL.md")
		if _, err := os.Stat(path); err != nil {
			continue
		}
		desc, hint := readMarkdownFrontmatter(path)
		out = append(out, protocol.SlashCommand{Name: "/" + e.Name(), Description: desc, Source: "provider", ArgsHint: hint})
	}
	return out
}

// readMarkdownFrontmatter returns the `description` and `argument-hint` frontmatter values, falling back to the first body line for the description.
func readMarkdownFrontmatter(path string) (desc, hint string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	inFront := false
	lineNo := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		lineNo++
		if lineNo == 1 && line == "---" {
			inFront = true
			continue
		}
		if inFront {
			if line == "---" {
				inFront = false
				continue
			}
			key, val, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			val = strings.Trim(strings.TrimSpace(val), `"'`)
			switch strings.TrimSpace(key) {
			case "description":
				desc = val
			case "argument-hint":
				hint = val
			}
			continue
		}
		if desc == "" && line != "" && !strings.HasPrefix(line, "#") {
			desc = line
		}
		if desc != "" {
			break
		}
		if lineNo > 40 {
			break
		}
	}
	if len([]rune(desc)) > 120 {
		desc = string([]rune(desc)[:120]) + "…"
	}
	return desc, hint
}
