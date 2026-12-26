//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// acpConfigChoice is one value of an ACP select config option.
type acpConfigChoice struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// acpConfigOption is an ACP session config option (category "model", "mode", "thought_level", ...). Options may be flat or grouped; grouped entries are flattened on parse.
type acpConfigOption struct {
	ID           string
	Name         string
	Category     string
	Type         string
	CurrentValue string
	Options      []acpConfigChoice
}

func (o *acpConfigOption) UnmarshalJSON(b []byte) error {
	var raw struct {
		ID           string            `json:"id"`
		Name         string            `json:"name"`
		Category     string            `json:"category"`
		Type         string            `json:"type"`
		CurrentValue any               `json:"currentValue"`
		Options      []json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	o.ID, o.Name, o.Category, o.Type = raw.ID, raw.Name, raw.Category, raw.Type
	if s, ok := raw.CurrentValue.(string); ok {
		o.CurrentValue = s
	}
	o.Options = nil
	for _, rawOpt := range raw.Options {
		var group struct {
			Options []acpConfigChoice `json:"options"`
		}
		if json.Unmarshal(rawOpt, &group) == nil && len(group.Options) > 0 {
			o.Options = append(o.Options, group.Options...)
			continue
		}
		var choice acpConfigChoice
		if json.Unmarshal(rawOpt, &choice) == nil && choice.Value != "" {
			o.Options = append(o.Options, choice)
		}
	}
	return nil
}

// acpSessionState is what an ACP agent reports about a session in session/new, session/load and later updates.
type acpSessionState struct {
	Modes          []protocol.SessionMode
	CurrentModeID  string
	Models         []protocol.AgentModelDefinition
	CurrentModelID string
	ConfigOptions  []acpConfigOption
	// ModelsFromSession is true when Models came from the session's model list (selected with session/set_model) rather than a model config option.
	ModelsFromSession bool
}

func parseACPSessionState(providerID string, raw json.RawMessage) acpSessionState {
	var resp struct {
		Modes *struct {
			CurrentModeID  string `json:"currentModeId"`
			AvailableModes []struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"availableModes"`
		} `json:"modes"`
		Models *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ModelID     string         `json:"modelId"`
				Name        string         `json:"name"`
				Description string         `json:"description"`
				Meta        map[string]any `json:"_meta"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	var st acpSessionState
	if json.Unmarshal(raw, &resp) != nil {
		return st
	}
	st.ConfigOptions = resp.ConfigOptions
	if resp.Modes != nil && len(resp.Modes.AvailableModes) > 0 {
		st.CurrentModeID = resp.Modes.CurrentModeID
		for _, m := range resp.Modes.AvailableModes {
			st.Modes = append(st.Modes, protocol.SessionMode{ID: m.ID, Label: m.Name, Description: m.Description})
		}
	} else if opt := st.selectOption("mode"); opt != nil {
		st.CurrentModeID = opt.CurrentValue
		for _, c := range opt.Options {
			st.Modes = append(st.Modes, protocol.SessionMode{ID: c.Value, Label: c.Name, Description: c.Description})
		}
	}
	thinking, thinkingDefault := st.sessionThinking()
	if resp.Models != nil && len(resp.Models.AvailableModels) > 0 {
		st.CurrentModelID = resp.Models.CurrentModelID
		st.ModelsFromSession = true
		for _, m := range resp.Models.AvailableModels {
			label := m.Name
			if label == "" {
				label = m.ModelID
			}
			md := protocol.AgentModelDefinition{Provider: providerID, ID: m.ModelID, Label: label, Description: m.Description, IsSelectable: true, IsDefault: m.ModelID == resp.Models.CurrentModelID}
			md.ThinkingOptions, md.DefaultThinkingOptionID = acpModelThinking(m.Meta, md.IsDefault, thinking, thinkingDefault)
			st.Models = append(st.Models, md)
		}
	} else if opt := st.selectOption("model"); opt != nil {
		st.CurrentModelID = opt.CurrentValue
		for _, c := range opt.Options {
			md := protocol.AgentModelDefinition{Provider: providerID, ID: c.Value, Label: c.Name, Description: c.Description, IsSelectable: true, IsDefault: c.Value == opt.CurrentValue}
			md.ThinkingOptions, md.DefaultThinkingOptionID = thinking, thinkingDefault
			st.Models = append(st.Models, md)
		}
	}
	return st
}

func (st *acpSessionState) selectOption(category string) *acpConfigOption {
	for i := range st.ConfigOptions {
		o := &st.ConfigOptions[i]
		if (o.Type == "" || o.Type == "select") && o.Category == category {
			return o
		}
	}
	return nil
}

func (st *acpSessionState) sessionThinking() ([]protocol.AgentSelectOption, string) {
	opt := st.selectOption("thought_level")
	if opt == nil || len(opt.Options) == 0 {
		return nil, ""
	}
	out := make([]protocol.AgentSelectOption, 0, len(opt.Options))
	for _, c := range opt.Options {
		out = append(out, protocol.AgentSelectOption{ID: c.Value, Label: c.Name, Description: c.Description, IsDefault: c.Value == opt.CurrentValue})
	}
	return out, opt.CurrentValue
}

// acpModelThinking reads per-model reasoning levels from a model's `_meta` (supportsReasoningEffort / reasoningEfforts), falling back to the session's thought_level options.
func acpModelThinking(meta map[string]any, isDefault bool, session []protocol.AgentSelectOption, sessionDefault string) ([]protocol.AgentSelectOption, string) {
	if meta == nil {
		return session, sessionDefault
	}
	if supports, ok := meta["supportsReasoningEffort"].(bool); ok && !supports {
		return nil, ""
	}
	efforts, ok := meta["reasoningEfforts"].([]any)
	if !ok {
		return session, sessionDefault
	}
	if len(efforts) == 0 {
		return nil, ""
	}
	var out []protocol.AgentSelectOption
	marked := ""
	for _, raw := range efforts {
		e, _ := raw.(map[string]any)
		id, _ := e["value"].(string)
		if id == "" {
			id, _ = e["id"].(string)
		}
		label, _ := e["label"].(string)
		desc, _ := e["description"].(string)
		if id == "" {
			return session, sessionDefault
		}
		if d, _ := e["default"].(bool); d {
			marked = id
		}
		out = append(out, protocol.AgentSelectOption{ID: id, Label: label, Description: desc})
	}
	def := ""
	candidates := []string{marked}
	if r, _ := meta["reasoningEffort"].(string); r != "" {
		candidates = append([]string{r}, candidates...)
	}
	if isDefault {
		candidates = append([]string{sessionDefault}, candidates...)
	}
	for _, c := range candidates {
		for _, o := range out {
			if c != "" && o.ID == c {
				def = c
				break
			}
		}
		if def != "" {
			break
		}
	}
	for i := range out {
		out[i].IsDefault = out[i].ID == def
	}
	return out, def
}

// applyConfigOptions replaces the cached config options after a config_option_update or set_config_option response.
func (st *acpSessionState) applyConfigOptions(raw json.RawMessage) {
	var payload struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if json.Unmarshal(raw, &payload) == nil && payload.ConfigOptions != nil {
		st.ConfigOptions = payload.ConfigOptions
	}
}

func (st *acpSessionState) hasMode(id string) bool {
	for _, m := range st.Modes {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (st *acpSessionState) hasModel(id string) bool {
	for _, m := range st.Models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func (opt *acpConfigOption) hasValue(v string) bool {
	for _, c := range opt.Options {
		if c.Value == v {
			return true
		}
	}
	return false
}

// acpModeAlias maps Kaji's generic mode ids onto an agent's own mode ids when the agent does not offer the generic id (e.g. "full-access" -> "bypassPermissions" / "yolo").
func acpModeAlias(st *acpSessionState, mode string) string {
	if mode == "" || (mode != protocol.SessionModeAuto && st.hasMode(mode)) {
		return mode
	}
	candidates := protocol.SessionModeAliases(mode)
	if mode == protocol.SessionModeAuto {
		// Auto runs on the agent's ask-before-acting mode, never on a native "auto" that may approve tools itself, so every permission request reaches Kaji's review. Only an agent without a default-like mode keeps its native auto, which withAutoMode then offers in place of Kaji's.
		candidates = append(candidates, protocol.SessionModeAuto)
	}
	for _, c := range candidates {
		for _, m := range st.Modes {
			if strings.EqualFold(m.ID, c) {
				return m.ID
			}
		}
	}
	return ""
}

func parseACPCommands(raw json.RawMessage) []protocol.SlashCommand {
	var payload struct {
		Update struct {
			AvailableCommands []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Input       *struct {
					Hint string `json:"hint"`
				} `json:"input"`
			} `json:"availableCommands"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil
	}
	out := make([]protocol.SlashCommand, 0, len(payload.Update.AvailableCommands))
	for _, c := range payload.Update.AvailableCommands {
		name := c.Name
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		cmd := protocol.SlashCommand{Name: name, Description: c.Description, Source: "provider"}
		if c.Input != nil {
			cmd.ArgsHint = c.Input.Hint
		}
		out = append(out, cmd)
	}
	return out
}

// acpClientCapabilities advertises filesystem and terminal support; providers.<id>.options.clientCapabilities overrides it (e.g. terminal: false for agents that run their own shell in a container).
func acpClientCapabilities(opts map[string]any) map[string]any {
	caps := map[string]any{
		"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
		"terminal": true,
	}
	if override, ok := opts["clientCapabilities"].(map[string]any); ok {
		caps = MergeProviderOptions(caps, override)
	}
	return caps
}

type acpCall struct {
	method     string
	params     map[string]any
	bestEffort bool
}

// acpSelectionCalls returns the requests that put the session on the requested mode, model and thinking level, using session/set_mode and session/set_model when the agent lists modes and models, and session/set_config_option for config-option based agents.
func acpSelectionCalls(st *acpSessionState, providerSessionID string, req TurnRequest) []acpCall {
	var calls []acpCall
	if mode := req.heldMode(); mode != "" {
		target := acpModeAlias(st, mode)
		if target == "" && req.ReadOnly {
			// Without a mode for reading only, the one that asks lets Kaji refuse what changes something.
			target = acpModeAlias(st, protocol.SessionModeDefault)
		}
		modeOpt := st.selectOption("mode")
		switch {
		case target != "" && target == st.CurrentModeID:
		case target != "" && modeOpt != nil && modeOpt.hasValue(target):
			calls = append(calls, acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": modeOpt.ID, "value": target}})
		case target != "" && st.hasMode(target):
			calls = append(calls, acpCall{method: "session/set_mode", params: map[string]any{"sessionId": providerSessionID, "modeId": target}})
		case len(st.Modes) == 0 && mode != "default" && mode != protocol.SessionModeAuto:
			calls = append(calls, acpCall{method: "session/set_mode", params: map[string]any{"sessionId": providerSessionID, "modeId": mode}, bestEffort: true})
		}
	}
	if req.Model != "" && req.Model != "default" && req.Model != st.CurrentModelID {
		modelOpt := st.selectOption("model")
		switch {
		case st.ModelsFromSession && st.hasModel(req.Model):
			calls = append(calls, acpCall{method: "session/set_model", params: map[string]any{"sessionId": providerSessionID, "modelId": req.Model}})
		case modelOpt != nil && modelOpt.hasValue(req.Model):
			calls = append(calls, acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": modelOpt.ID, "value": req.Model}})
		case len(st.Models) == 0:
			calls = append(calls, acpCall{method: "session/set_model", params: map[string]any{"sessionId": providerSessionID, "modelId": req.Model}, bestEffort: true})
		}
	}
	if req.ThinkingOption != "" {
		if opt := st.selectOption("thought_level"); opt != nil && opt.hasValue(req.ThinkingOption) && opt.CurrentValue != req.ThinkingOption {
			calls = append(calls, acpCall{method: "session/set_config_option", params: map[string]any{"sessionId": providerSessionID, "configId": opt.ID, "value": req.ThinkingOption}})
		}
	}
	return calls
}

func parseACPPromptUsage(raw json.RawMessage) *protocol.SessionUsage {
	var resp struct {
		Usage *struct {
			InputTokens       int `json:"inputTokens"`
			OutputTokens      int `json:"outputTokens"`
			CachedReadTokens  int `json:"cachedReadTokens"`
			CachedWriteTokens int `json:"cachedWriteTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &resp) != nil || resp.Usage == nil {
		return nil
	}
	return &protocol.SessionUsage{InputTokens: resp.Usage.InputTokens + resp.Usage.CachedWriteTokens, OutputTokens: resp.Usage.OutputTokens, CachedInputTokens: resp.Usage.CachedReadTokens}
}

// handleACPSessionUpdate handles the session-level updates: available commands, current mode, config options, context usage and session info.
func (p *ACPProvider) handleACPSessionUpdate(raw json.RawMessage, sink EventSink, mu *sync.Mutex, st *acpSessionState, usage *protocol.SessionUsage) {
	var params struct {
		Update json.RawMessage `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || len(params.Update) == 0 {
		return
	}
	var u struct {
		SessionUpdate string  `json:"sessionUpdate"`
		CurrentModeID string  `json:"currentModeId"`
		Title         *string `json:"title"`
		Used          float64 `json:"used"`
		Size          float64 `json:"size"`
	}
	if json.Unmarshal(params.Update, &u) != nil {
		return
	}
	switch u.SessionUpdate {
	case "available_commands_update":
		cmds := parseACPCommands(raw)
		p.SetCommands(cmds)
		if s, ok := sink.(CommandsSink); ok {
			s.OnCommands(cmds)
		}
	case "current_mode_update":
		if u.CurrentModeID == "" {
			return
		}
		mu.Lock()
		st.CurrentModeID = u.CurrentModeID
		mu.Unlock()
		reportSessionInfo(sink, SessionInfo{ModeID: u.CurrentModeID})
	case "config_option_update":
		mu.Lock()
		st.applyConfigOptions(params.Update)
		mu.Unlock()
	case "usage_update":
		if u.Size <= 0 || u.Used < 0 {
			return
		}
		mu.Lock()
		usage.ContextWindowMaxTokens = int(u.Size)
		usage.ContextWindowUsed = int(u.Used)
		snapshot := *usage
		mu.Unlock()
		sink.OnUsage(snapshot)
	case "session_info_update":
		if u.Title != nil && strings.TrimSpace(*u.Title) != "" {
			reportSessionInfo(sink, SessionInfo{Title: strings.TrimSpace(*u.Title)})
		}
	}
}

// SetCommands implements CommandsKeeper.
func (p *ACPProvider) SetCommands(cmds []protocol.SlashCommand) {
	p.cmdMu.Lock()
	p.lastCommands = cmds
	p.cmdMu.Unlock()
}

// ListCommands returns the commands the agent advertised in its most recent session (available_commands_update).
func (p *ACPProvider) ListCommands(_ context.Context, _ string, _ LaunchOverride) ([]protocol.SlashCommand, error) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
	return append([]protocol.SlashCommand(nil), p.lastCommands...), nil
}

// FetchCatalog reads the catalog of a session in the home directory.
func (p *ACPProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	return p.FetchCatalogIn(ctx, launch, probeDir())
}

// FetchCatalogIn runs a short ACP handshake (initialize + session/new in dir) to read the agent's models, modes, thinking levels and advertised commands.
func (p *ACPProvider) FetchCatalogIn(ctx context.Context, launch LaunchOverride, dir string) (ProviderCatalog, error) {
	bin, args, env, ok := p.launch(launch)
	if !ok {
		return ProviderCatalog{}, errNotInstalled
	}
	if !acpArgsUseJSONRPC(args) && len(launch.Command) == 0 {
		return ProviderCatalog{}, fmt.Errorf("%s does not run in ACP mode", p.spec.Label)
	}
	for k, v := range probeEnv {
		env = append(env, k+"="+v)
	}
	var cmdMu sync.Mutex
	var cmds []protocol.SlashCommand
	gotCommands := make(chan struct{}, 1)
	rpc, err := startStdioRPC(ctx, bin, args, dir, env, func(method string, params json.RawMessage) {
		if method != "session/update" {
			return
		}
		var head struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &head) != nil || head.Update.SessionUpdate != "available_commands_update" {
			return
		}
		cmdMu.Lock()
		cmds = parseACPCommands(params)
		cmdMu.Unlock()
		select {
		case gotCommands <- struct{}{}:
		default:
		}
	})
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer rpc.Close()
	if _, err := rpc.Call(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		return ProviderCatalog{}, err
	}
	if p.spec.AuthMethod != "" {
		if _, err := rpc.Call(ctx, "authenticate", map[string]any{"methodId": p.spec.AuthMethod}); err != nil {
			return ProviderCatalog{}, err
		}
	}
	raw, err := rpc.Call(ctx, "session/new", map[string]any{"cwd": dir, "mcpServers": []any{}})
	if err != nil {
		return ProviderCatalog{}, err
	}
	st := parseACPSessionState(p.spec.ID, raw)
	// Commands usually follow session/new as a notification; wait briefly for them.
	select {
	case <-gotCommands:
	case <-time.After(1500 * time.Millisecond):
	case <-ctx.Done():
	}
	cmdMu.Lock()
	defer cmdMu.Unlock()
	if len(cmds) > 0 {
		p.SetCommands(cmds)
	}
	// acpSelectionCalls leaves a session that lists models on its own model when asked for one it does not list.
	return ProviderCatalog{Models: st.Models, ModelsComplete: len(st.Models) > 0, Modes: withAutoMode(st.Modes), Commands: cmds}, nil
}
