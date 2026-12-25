//go:build !js

package plugins

import (
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type builtinProviderPlugin struct {
	pluginID string
	spec     providers.ACPProviderSpec
	// newProvider builds a provider that does not speak ACP (Muse speaks its own MSP); nil means an ACP provider from spec.
	newProvider func(conf protocol.ProviderUserConf) providers.Provider
}

var builtinProviderPlugins = []builtinProviderPlugin{
	{
		pluginID: "antigravity-provider",
		spec: providers.ACPProviderSpec{
			ID:          "antigravity",
			Label:       "Antigravity",
			Description: "Google Antigravity coding agent via ACP",
			Command:     "agy",
			Args:        []string{"acp"},
			DocsURL:     "https://antigravity.dev",
			Source:      "plugin",
			Models:      []protocol.AgentModelDefinition{{Provider: "antigravity", ID: "default", Label: "Antigravity Default", IsDefault: true, IsSelectable: true}},
			Vendor:      "antigravity",
		},
	},
	{
		pluginID: "muse-provider",
		spec: providers.ACPProviderSpec{
			ID:          "muse",
			Label:       "Muse",
			Description: "Muse coding agent harness",
			Command:     "muse",
			Args:        []string{"serve"},
			Source:      "plugin",
			Models:      []protocol.AgentModelDefinition{{Provider: "muse", ID: "default", Label: "Muse Default", IsDefault: true, IsSelectable: true}},
		},
		newProvider: func(conf protocol.ProviderUserConf) providers.Provider { return providers.NewMuseProvider(conf) },
	},
	{
		pluginID: "fx-provider",
		spec: providers.ACPProviderSpec{
			ID:          "fx",
			Label:       "FX",
			Description: "FX coding agent via ACP",
			Command:     "fx",
			Args:        []string{"acp"},
			Source:      "plugin",
			Models:      []protocol.AgentModelDefinition{{Provider: "fx", ID: "default", Label: "FX Default", IsDefault: true, IsSelectable: true}},
		},
	},
	{
		pluginID: "goose-provider",
		spec: providers.ACPProviderSpec{
			ID:             "goose",
			Label:          "Goose",
			Description:    "Block Goose coding agent via ACP",
			Command:        "goose",
			Args:           []string{"acp"},
			DocsURL:        "https://block.github.io/goose",
			InstallCommand: "brew install block-goose-cli",
			Source:         "plugin",
			Models:         []protocol.AgentModelDefinition{{Provider: "goose", ID: "default", Label: "Goose Default", IsDefault: true, IsSelectable: true}},
		},
	},
	{
		pluginID: "hermes-provider",
		spec: providers.ACPProviderSpec{
			ID:          "hermes",
			Label:       "Hermes",
			Description: "Hermes coding agent via ACP",
			Command:     "hermes",
			Args:        []string{"acp"},
			Source:      "plugin",
			Models:      []protocol.AgentModelDefinition{{Provider: "hermes", ID: "default", Label: "Hermes Default", IsDefault: true, IsSelectable: true}},
			Vendor:      "hermes",
		},
	},
	{
		pluginID: "hoplite-provider",
		spec: providers.ACPProviderSpec{
			ID:          "hoplite",
			Label:       "Hoplite",
			Description: "Hoplite coding agent via ACP",
			Command:     "hoplite",
			Args:        []string{"acp"},
			Source:      "plugin",
			Models:      []protocol.AgentModelDefinition{{Provider: "hoplite", ID: "default", Label: "Hoplite Default", IsDefault: true, IsSelectable: true}},
			Vendor:      "hoplite",
		},
	},
}

// BuiltinCatalog returns the 18 official built-in plugins (excluding Copilot).
func BuiltinCatalog() []protocol.PluginManifest {
	return []protocol.PluginManifest{
		// 6 Provider plugins
		{ID: "antigravity-provider", Name: "Antigravity Provider", Version: "1.0.0", Description: "Adds Antigravity (`agy acp`) coding agent provider & usage source", Source: "builtin", Enabled: false, Providers: []string{"antigravity"}, Metadata: map[string]string{"kind": "provider"}},
		{ID: "muse-provider", Name: "Muse Provider", Version: "1.0.0", Description: "Adds Muse (`muse serve`) coding agent provider & usage source", Source: "builtin", Enabled: false, Providers: []string{"muse"}, Metadata: map[string]string{"kind": "provider"}},
		{ID: "fx-provider", Name: "FX Provider", Version: "1.0.0", Description: "Adds FX (`fx acp`) coding agent provider", Source: "builtin", Enabled: false, Providers: []string{"fx"}, Metadata: map[string]string{"kind": "provider"}},
		{ID: "goose-provider", Name: "Goose Provider", Version: "1.0.0", Description: "Adds Block Goose (`goose acp`) coding agent provider", Source: "builtin", Enabled: false, Providers: []string{"goose"}, Metadata: map[string]string{"kind": "provider"}},
		{ID: "hermes-provider", Name: "Hermes Provider", Version: "1.0.0", Description: "Adds Hermes (`hermes acp`) coding agent provider", Source: "builtin", Enabled: false, Providers: []string{"hermes"}, Metadata: map[string]string{"kind": "provider"}},
		{ID: "hoplite-provider", Name: "Hoplite Provider", Version: "1.0.0", Description: "Adds Hoplite (`hoplite acp`) coding agent provider", Source: "builtin", Enabled: false, Providers: []string{"hoplite"}, Metadata: map[string]string{"kind": "provider"}},
		// 2 Tunnel plugins
		{ID: "cloudflared-tunnel", Name: "Cloudflare Tunnel", Version: "1.0.0", Description: "Expose local dev servers over ephemeral trycloudflare.com HTTPS tunnels", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "tunnel", "hasSettings": "true"}},
		{ID: "tailscale-funnel", Name: "Tailscale Funnel", Version: "1.0.0", Description: "Expose local dev servers over stable Tailscale MagicDNS HTTPS funnels", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "tunnel"}},
		// 1 Lifecycle hook plugin
		{ID: "worktree-include", Name: "Worktree Include", Version: "1.0.0", Description: "Copies gitignored files listed in .worktreeinclude into newly created worktrees", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "hook"}},
		// 9 Usage source plugins (no Copilot)
		{ID: "claude-usage-source", Name: "Claude Usage", Version: "1.0.0", Description: "5-hour & 7-day OAuth utilization windows for Claude Code", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "codex-usage-source", Name: "Codex Usage", Version: "1.0.0", Description: "Rate limit windows & spend tracking for OpenAI Codex", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "cursor-usage-source", Name: "Cursor Usage", Version: "1.0.0", Description: "Current billing period usage for Cursor Agent", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "kimi-usage-source", Name: "Kimi Usage", Version: "1.0.0", Description: "Quota & rate limits for Moonshot Kimi CLI", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "opencode-go-usage-source", Name: "OpenCode Go Usage", Version: "1.0.0", Description: "Rolling/weekly/monthly usage for OpenCode Go", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "openrouter-host-usage-source", Name: "OpenRouter Usage", Version: "1.0.0", Description: "Daily/weekly/monthly USD spend & credit balance for OpenRouter", Source: "builtin", Enabled: true, Metadata: map[string]string{"kind": "usage"}},
		{ID: "grok-usage-source", Name: "Grok Usage", Version: "1.0.0", Description: "Monthly credit utilization for Grok CLI", Source: "builtin", Enabled: false, Metadata: map[string]string{"kind": "usage"}},
		{ID: "minimax-usage-source", Name: "MiniMax Usage", Version: "1.0.0", Description: "Per-model token plan usage for MiniMax", Source: "builtin", Enabled: false, Metadata: map[string]string{"kind": "usage"}},
		{ID: "zai-usage-source", Name: "ZAI / GLM Usage", Version: "1.0.0", Description: "Subscription status & quota for ZAI / GLM", Source: "builtin", Enabled: false, Metadata: map[string]string{"kind": "usage"}},
	}
}

// SeedBuiltins ensures all built-in plugins exist in storage without overwriting user toggle state.
func (m *Manager) SeedBuiltins() {
	existing, _ := m.store.ListPlugins()
	seen := make(map[string]bool, len(existing))
	for _, p := range existing {
		seen[p.ID] = true
	}
	for _, b := range BuiltinCatalog() {
		if !seen[b.ID] {
			_ = m.store.SavePlugin(b)
		}
	}
}

// SyncProviders registers enabled provider plugins into reg and unregisters disabled ones.
func (m *Manager) SyncProviders(reg *providers.Registry, cfg protocol.DaemonConfig) {
	if reg == nil {
		return
	}
	list, err := m.store.ListPlugins()
	if err != nil {
		return
	}
	enabled := make(map[string]bool, len(list))
	for _, p := range list {
		enabled[p.ID] = p.Enabled
	}
	for _, bp := range builtinProviderPlugins {
		if enabled[bp.pluginID] && bp.newProvider != nil {
			reg.Register(bp.newProvider(cfg.Providers[bp.spec.ID]))
		} else if enabled[bp.pluginID] {
			reg.Register(providers.NewACPProvider(bp.spec, cfg.Providers[bp.spec.ID]))
		} else {
			reg.Unregister(bp.spec.ID)
		}
	}
	m.syncProcessProviders(reg, cfg)
}

// syncProcessProviders registers ACP providers contributed by running plugin processes and unregisters ones whose plugin stopped. A built-in provider ID is never shadowed.
func (m *Manager) syncProcessProviders(reg *providers.Registry, cfg protocol.DaemonConfig) {
	builtinIDs := map[string]bool{}
	for _, id := range reg.IDs() {
		if !m.isPluginProvider(id) {
			builtinIDs[id] = true
		}
	}
	next := map[string]bool{}
	for pluginID, contrib := range m.ProcessContributions() {
		p, ok := m.get(pluginID)
		if !ok {
			continue
		}
		for _, pc := range contrib.Providers {
			if pc.ID == "" || len(pc.Command) == 0 || builtinIDs[pc.ID] || next[pc.ID] {
				continue
			}
			argv, err := resolvePluginCommand(p.Path, pc.Command)
			if err != nil {
				m.logRing(pluginID).add("stderr", "provider "+pc.ID+": "+err.Error())
				continue
			}
			spec := providers.ACPProviderSpec{
				ID:           pc.ID,
				Label:        nonEmpty(pc.Label, pc.ID),
				Description:  pc.Description,
				Command:      argv[0],
				Args:         argv[1:],
				Env:          pc.Env,
				DocsURL:      pc.DocsURL,
				Source:       "plugin",
				ForceJSONRPC: true,
			}
			for _, md := range pc.Models {
				spec.Models = append(spec.Models, protocol.AgentModelDefinition{Provider: pc.ID, ID: md.ID, Label: nonEmpty(md.Label, md.ID), IsDefault: md.IsDefault, IsSelectable: true})
			}
			reg.Register(providers.NewACPProvider(spec, cfg.Providers[pc.ID]))
			next[pc.ID] = true
		}
	}
	m.mu.Lock()
	prev := m.providerIDs
	m.providerIDs = next
	m.mu.Unlock()
	for id := range prev {
		if !next[id] {
			reg.Unregister(id)
		}
	}
}

func (m *Manager) isPluginProvider(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.providerIDs[id]
}

// IsEnabled checks whether a plugin ID is currently enabled.
func (m *Manager) IsEnabled(id string) bool {
	list, err := m.store.ListPlugins()
	if err != nil {
		return false
	}
	for _, p := range list {
		if p.ID == id {
			return m.active(p)
		}
	}
	return false
}

func (m *Manager) GetSettings(pluginID string) (map[string]any, error) {
	return m.store.GetPluginSettings(pluginID)
}

func (m *Manager) SaveSettings(pluginID string, values map[string]any) error {
	return m.store.SavePluginSettings(pluginID, values)
}

// Invoke dispatches a plugin RPC action (settings.read, settings.write, status, etc.).
func (m *Manager) Invoke(pluginID, method string, params map[string]any) (map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "settings.read", "get_settings":
		vals, err := m.GetSettings(pluginID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"pluginId": pluginID, "values": vals}, nil
	case "settings.write", "set_settings":
		if err := m.SaveSettings(pluginID, params); err != nil {
			return nil, err
		}
		return map[string]any{"pluginId": pluginID, "saved": true}, nil
	case "status":
		return map[string]any{"pluginId": pluginID, "enabled": m.IsEnabled(pluginID)}, nil
	default:
		p, ok := m.Get(pluginID)
		switch {
		case !ok:
			return nil, fmt.Errorf("plugin %q not found", pluginID)
		case p.Status == protocol.PluginStatusDisabled:
			return nil, fmt.Errorf("plugin %q is disabled", pluginID)
		case p.Status != "":
			// Its process, which would answer the method, is not running.
			return nil, fmt.Errorf("plugin %q is not running: %s", pluginID, strings.TrimSpace(p.Status+" "+p.StatusError))
		}
		return nil, fmt.Errorf("plugin %q: unknown method %q", pluginID, method)
	}
}
