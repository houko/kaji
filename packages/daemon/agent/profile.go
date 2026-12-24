//go:build !js

package agent

import (
	"maps"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// applyProfile resolves the profile req names into the configuration itself, so what the agent starts with is saved with it and later edits of the profile leave it alone. What the request sets wins over the profile; the profile's prompt goes ahead of the request's. It returns the zero profile when the request names none.
func (m *Manager) applyProfile(req *protocol.CreateAgentRequest) (protocol.AgentProfile, error) {
	cfg := &req.Config
	if strings.TrimSpace(cfg.ProfileID) == "" {
		return protocol.AgentProfile{}, nil
	}
	p, err := m.profiles.Find(cfg.ProfileID)
	if err != nil {
		return protocol.AgentProfile{}, err
	}
	if cfg.Provider == "" {
		cfg.Provider = p.Provider
		// A request that names its provider has settled the options too: one it leaves out may be one the user turned off.
		cfg.ProviderOptions = providers.MergeProviderOptions(p.ProviderOptions, cfg.ProviderOptions)
	}
	// Models and thinking levels belong to a provider, so a request for another provider takes neither.
	if cfg.Provider == p.Provider {
		if cfg.Model == "" {
			cfg.Model = p.Model
		}
		if cfg.ThinkingOption == "" {
			cfg.ThinkingOption = p.ThinkingOption
		}
	}
	if cfg.Mode == "" && p.Mode != "" {
		cfg.Mode = p.Mode
		if caller, ok := m.Get(req.CallerAgentID); ok {
			cfg.Mode = profileModeUnder(p.Mode, caller.Mode)
		}
	}
	cfg.SystemPrompt = strings.TrimSpace(p.SystemPrompt + "\n\n" + cfg.SystemPrompt)
	if len(p.McpServers) > 0 {
		servers := maps.Clone(p.McpServers)
		maps.Copy(servers, cfg.McpServers)
		cfg.McpServers = servers
	}
	return p, nil
}

// profileModeUnder is the mode a profile gives a child of an agent running in callerMode: a profile never gives a child more authority than its caller has. Modes above default have no order among themselves, so a caller in one of them other than full access passes on its own.
func profileModeUnder(mode, callerMode string) string {
	mode = protocol.ClampAgentMode(mode, callerMode)
	if callerMode != protocol.AgentModeFullAccess && protocol.ClampAgentMode(mode, protocol.AgentModeDefault) != mode {
		return callerMode
	}
	return mode
}
