//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexThreadConfig builds the Codex thread `config` overrides: provider option keys other than the Speed and Plan controls (e.g. sandbox_mode, approval_policy), plus a custom model provider when the profile sets OPENAI_BASE_URL (see Paseo docs/custom-providers.md "Codex with a custom OpenAI-compatible endpoint").
func codexThreadConfig(req TurnRequest) map[string]any {
	cfg := map[string]any{}
	for k, v := range req.Options {
		if k == "service_tier" || k == "plan_mode" {
			continue
		}
		cfg[k] = v
	}
	if len(req.ExtraDirs) > 0 {
		// The sandbox lets the session write in the folders of its workspace, beside those the options name.
		sandbox, _ := cfg["sandbox_workspace_write"].(map[string]any)
		sandbox = maps.Clone(sandbox)
		if sandbox == nil {
			sandbox = map[string]any{}
		}
		roots, _ := sandbox["writable_roots"].([]any)
		roots = slices.Clone(roots)
		for _, dir := range req.ExtraDirs {
			roots = append(roots, dir)
		}
		sandbox["writable_roots"] = roots
		cfg["sandbox_workspace_write"] = sandbox
	}
	if base := strings.TrimSpace(req.Launch.Env["OPENAI_BASE_URL"]); base != "" {
		id := req.Launch.ProfileID
		if id == "" {
			id = "codex"
		}
		key := "kaji:" + id
		name := req.Launch.ProfileLabel
		if name == "" {
			name = id
		}
		base = strings.TrimRight(base, "/")
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		provider := map[string]any{"name": name, "base_url": base, "wire_api": "responses"}
		if strings.TrimSpace(req.Launch.Env["OPENAI_API_KEY"]) != "" {
			provider["env_key"] = "OPENAI_API_KEY"
			provider["requires_openai_auth"] = false
		}
		cfg["model_provider"] = key
		cfg["model_providers"] = map[string]any{key: provider}
	}
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

// codexExecConfigArgs renders codexThreadConfig as `-c key=value` overrides for the `codex exec` fallback.
func codexExecConfigArgs(req TurnRequest) []string {
	cfg := codexThreadConfig(req)
	if cfg == nil {
		return nil
	}
	var flat []string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		// Codex splits an override key on every "." and does not read TOML key quoting, so a table with a dotted key is sent whole as one inline table, which quotes its keys properly.
		if m, ok := v.(map[string]any); ok && (prefix == "" || !hasDottedKey(m)) {
			for k, inner := range m {
				walk(prefix+"."+k, inner)
			}
			return
		}
		// A value TOML cannot express (null) has no override to send.
		if value, ok := tomlValue(v); ok {
			flat = append(flat, strings.TrimPrefix(prefix, ".")+"="+value)
		}
	}
	walk("", cfg)
	sort.Strings(flat)
	args := make([]string, 0, len(flat)*2)
	for _, kv := range flat {
		args = append(args, "-c", kv)
	}
	return args
}

func hasDottedKey(m map[string]any) bool {
	for k := range m {
		if strings.Contains(k, ".") {
			return true
		}
	}
	return false
}

// codexCollaborationMode picks Codex's plan (or code) collaboration mode from collaborationMode/list and overlays the requested model and effort, mirroring Paseo's resolveCollaborationMode.
func codexCollaborationMode(raw json.RawMessage, plan bool, req TurnRequest) map[string]any {
	var resp struct {
		Data []struct {
			Name                  string  `json:"name"`
			Mode                  *string `json:"mode"`
			Model                 *string `json:"model"`
			ReasoningEffort       *string `json:"reasoning_effort"`
			DeveloperInstructions *string `json:"developer_instructions"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil || len(resp.Data) == 0 {
		return nil
	}
	idx := -1
	for i, m := range resp.Data {
		name := strings.ToLower(m.Name)
		isPlan := strings.Contains(name, "plan") || strings.Contains(name, "read")
		if plan && isPlan {
			idx = i
			break
		}
		if !plan && !isPlan && idx < 0 {
			idx = i
		}
	}
	if idx < 0 {
		return nil
	}
	m := resp.Data[idx]
	settings := map[string]any{"developer_instructions": nil}
	if m.DeveloperInstructions != nil {
		settings["developer_instructions"] = *m.DeveloperInstructions
	}
	if m.Model != nil {
		settings["model"] = *m.Model
	}
	if m.ReasoningEffort != nil {
		settings["reasoning_effort"] = *m.ReasoningEffort
	}
	if req.Model != "" {
		settings["model"] = req.Model
	}
	if req.ThinkingOption != "" {
		settings["reasoning_effort"] = req.ThinkingOption
	}
	mode := "code"
	if m.Mode != nil && *m.Mode != "" {
		mode = *m.Mode
	}
	return map[string]any{"mode": mode, "settings": settings}
}

type codexServiceTier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var (
	defaultCodexControlsPlan   = buildCodexControls(nil, true)
	defaultCodexControlsNoPlan = buildCodexControls(nil, false)
)

// codexControls are the Speed (service tier) select and the Plan toggle from Paseo's codex-feature-definitions.ts. Flex is always offered because Codex accepts it without advertising it per model.
func codexControls(tiers []codexServiceTier, planAvailable bool) []protocol.AgentOptionControl {
	if len(tiers) == 0 {
		if planAvailable {
			return defaultCodexControlsPlan
		}
		return defaultCodexControlsNoPlan
	}
	return buildCodexControls(tiers, planAvailable)
}

func buildCodexControls(tiers []codexServiceTier, planAvailable bool) []protocol.AgentOptionControl {
	choices := []protocol.AgentOptionChoice{{Value: "default", Label: "Normal"}}
	seen := map[string]bool{"default": true}
	if !containsTier(tiers, "flex") {
		choices = append(choices, protocol.AgentOptionChoice{Value: "flex", Label: "Flex"})
		seen["flex"] = true
	}
	for _, t := range tiers {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		label := t.Name
		if label == "" {
			label = t.ID
		}
		choices = append(choices, protocol.AgentOptionChoice{Value: t.ID, Label: label})
	}
	controls := []protocol.AgentOptionControl{
		{Type: "select", Key: "service_tier", Label: "Speed", Description: "Choose processing speed. Faster tiers increase usage.", Icon: "zap", DefaultValue: "default", Choices: choices},
	}
	if planAvailable {
		controls = append(controls, protocol.AgentOptionControl{Type: "toggle", Key: "plan_mode", Label: "Plan", Description: "Switch Codex into planning-only collaboration mode", Icon: "list-todo"})
	}
	return controls
}

func containsTier(tiers []codexServiceTier, id string) bool {
	for _, t := range tiers {
		if t.ID == id {
			return true
		}
	}
	return false
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	if s == "xhigh" {
		return "Extra High"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// FetchCatalog asks a short-lived `codex app-server` for model/list and collaborationMode/list.
func (c *CodexProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	bin, prefix, ok := launch.resolve(c.conf.BinaryPath, "codex")
	if !ok {
		return ProviderCatalog{}, errNotInstalled
	}
	rpc, err := startStdioRPC(ctx, bin, append(prefix, "app-server"), probeDir(), launch.environ(probeEnv), nil)
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer rpc.Close()
	if _, err := rpc.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "kaji", "version": "0.1.0"}}); err != nil {
		return ProviderCatalog{}, err
	}
	rpc.Notify("initialized", nil)
	raw, err := rpc.Call(ctx, "model/list", map[string]any{})
	if err != nil {
		return ProviderCatalog{}, err
	}
	var resp struct {
		Data []struct {
			ID                        string             `json:"id"`
			DisplayName               string             `json:"displayName"`
			Description               string             `json:"description"`
			IsDefault                 bool               `json:"isDefault"`
			DefaultReasoningEffort    string             `json:"defaultReasoningEffort"`
			ServiceTiers              []codexServiceTier `json:"serviceTiers"`
			SupportedReasoningEfforts []struct {
				ReasoningEffort string `json:"reasoningEffort"`
				Description     string `json:"description"`
			} `json:"supportedReasoningEfforts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return ProviderCatalog{}, fmt.Errorf("model/list: %w", err)
	}
	var models []protocol.AgentModelDefinition
	var tiers []codexServiceTier
	for _, m := range resp.Data {
		label := m.DisplayName
		if label == "" {
			label = m.ID
		}
		md := protocol.AgentModelDefinition{Provider: "codex", ID: m.ID, Label: label, Description: m.Description, IsDefault: m.IsDefault, IsSelectable: true}
		for _, e := range m.SupportedReasoningEfforts {
			if e.ReasoningEffort == "" {
				continue
			}
			md.ThinkingOptions = append(md.ThinkingOptions, protocol.AgentSelectOption{ID: e.ReasoningEffort, Label: capitalize(e.ReasoningEffort), Description: e.Description, IsDefault: e.ReasoningEffort == m.DefaultReasoningEffort})
		}
		if len(md.ThinkingOptions) > 0 {
			md.DefaultThinkingOptionID = m.DefaultReasoningEffort
			if md.DefaultThinkingOptionID == "" {
				md.DefaultThinkingOptionID = md.ThinkingOptions[0].ID
			}
		}
		for _, t := range m.ServiceTiers {
			if !containsTier(tiers, t.ID) {
				tiers = append(tiers, t)
			}
		}
		models = append(models, md)
	}
	planAvailable := false
	if modesRaw, err := rpc.Call(ctx, "collaborationMode/list", map[string]any{}); err == nil {
		planAvailable = codexCollaborationMode(modesRaw, true, TurnRequest{}) != nil
	}
	return ProviderCatalog{Models: models, Modes: defaultModes(), Controls: codexControls(tiers, planAvailable)}, nil
}
