//go:build !js

package providers

import (
	"context"
	"os/exec"
	"sync"
	"time"

	"github.com/yldm/kaji/pkg/protocol"
)

// TurnRequest holds all inputs for running one turn on an agent provider.
type TurnRequest struct {
	AgentID        string
	TurnID         string
	Cwd            string
	Prompt         string
	Attachments    []protocol.AgentAttachment
	Model          string
	Mode           string
	ThinkingOption string
	SystemPrompt   string
	McpServers     map[string]protocol.McpServerConfig
	Resume         *protocol.AgentPersistenceHandle
	AskPermission  func(ctx context.Context, req protocol.AgentPermissionRequest) (protocol.PermissionDecision, error)
}

// EventSink receives real-time normalized events from a provider during a turn.
type EventSink interface {
	OnReasoningDelta(text string)
	OnAssistantDelta(text string)
	OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail)
	OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail)
	OnTodos(todos []protocol.TodoItem)
	OnNotice(severity, text string)
	OnUsage(usage protocol.AgentUsage)
}

// TurnResult returns final turn metadata and updated persistence handle.
type TurnResult struct {
	Persistence *protocol.AgentPersistenceHandle
	Usage       *protocol.AgentUsage
	LastText    string
}

// Provider adapts an external or built-in coding agent harness.
type Provider interface {
	ID() string
	Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry
	Capabilities() protocol.AgentCapabilityFlags
	RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error)
	ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error)
}

// Registry manages built-in and custom ACP coding agent providers.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
	order     []string
}

// NewRegistry creates the default provider registry with Claude, Codex, Copilot,
// OpenCode, Pi, Cursor, Gemini, custom ACP providers, and the built-in Demo provider.
func NewRegistry(cfg protocol.DaemonConfig) *Registry {
	r := &Registry{providers: make(map[string]Provider)}
	r.Register(NewClaudeProvider(cfg.Providers["claude"]))
	r.Register(NewCodexProvider(cfg.Providers["codex"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:          "copilot",
		Label:       "GitHub Copilot",
		Description: "GitHub Copilot CLI via Agent Client Protocol",
		Command:     "copilot",
		Args:        []string{"--acp"},
		DocsURL:     "https://docs.github.com/en/copilot",
		Models: []protocol.AgentModelDefinition{
			{Provider: "copilot", ID: "claude-sonnet-4.6", Label: "Claude Sonnet 4.6", IsDefault: true, IsSelectable: true},
			{Provider: "copilot", ID: "gpt-5.3", Label: "GPT-5.3", IsSelectable: true},
		},
	}, cfg.Providers["copilot"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:          "opencode",
		Label:       "OpenCode",
		Description: "OpenCode open-source coding agent",
		Command:     "opencode",
		Args:        []string{"run", "--format", "json"},
		DocsURL:     "https://opencode.ai",
		Models: []protocol.AgentModelDefinition{
			{Provider: "opencode", ID: "default", Label: "Configured Default", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["opencode"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:          "pi",
		Label:       "Pi",
		Description: "Local Pi RPC coding agent",
		Command:     "pi",
		Args:        []string{"--mode", "rpc"},
		DocsURL:     "https://pi.dev",
		Models: []protocol.AgentModelDefinition{
			{Provider: "pi", ID: "default", Label: "Pi Default", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["pi"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:          "cursor",
		Label:       "Cursor Agent",
		Description: "Cursor CLI coding agent via ACP",
		Command:     "cursor-agent",
		Args:        []string{"--output-format", "stream-json"},
		DocsURL:     "https://cursor.com",
		Models: []protocol.AgentModelDefinition{
			{Provider: "cursor", ID: "auto", Label: "Auto", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["cursor"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:          "gemini",
		Label:       "Gemini CLI",
		Description: "Google Gemini CLI coding agent",
		Command:     "gemini",
		Args:        []string{"--output-format", "stream-json"},
		DocsURL:     "https://github.com/google-gemini/gemini-cli",
		Models: []protocol.AgentModelDefinition{
			{Provider: "gemini", ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["gemini"]))

	for _, custom := range cfg.CustomACP {
		if custom.ID == "" || custom.Command == "" {
			continue
		}
		r.Register(NewACPProvider(ACPProviderSpec{
			ID:          custom.ID,
			Label:       custom.Label,
			Description: "Custom ACP provider (" + custom.Command + ")",
			Command:     custom.Command,
			Args:        custom.Args,
			Env:         custom.Env,
			Source:      "custom",
		}, cfg.Providers[custom.ID]))
	}

	// Built-in deterministic Demo/Mock provider for instant exploration & offline testing.
	r.Register(NewMockProvider())
	return r
}

func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := p.ID()
	if _, exists := r.providers[id]; !exists {
		r.order = append(r.order, id)
	}
	r.providers[id] = p
}

func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[id]
	return p, ok
}

func (r *Registry) Snapshots(ctx context.Context) []protocol.ProviderSnapshotEntry {
	r.mu.RLock()
	order := append([]string(nil), r.order...)
	provs := make([]Provider, 0, len(order))
	for _, id := range order {
		provs = append(provs, r.providers[id])
	}
	r.mu.RUnlock()

	out := make([]protocol.ProviderSnapshotEntry, 0, len(provs))
	for _, p := range provs {
		out = append(out, p.Snapshot(ctx))
	}
	return out
}

func (r *Registry) ListAllSessions(ctx context.Context, cwd string) []protocol.ProviderSessionSummary {
	r.mu.RLock()
	provs := make([]Provider, 0, len(r.order))
	for _, id := range r.order {
		provs = append(provs, r.providers[id])
	}
	r.mu.RUnlock()

	var out []protocol.ProviderSessionSummary
	for _, p := range provs {
		list, err := p.ListSessions(ctx, cwd)
		if err == nil && len(list) > 0 {
			out = append(out, list...)
		}
	}
	return out
}

func lookupBinary(preferred, fallback string) (string, bool) {
	if preferred != "" {
		if path, err := exec.LookPath(preferred); err == nil {
			return path, true
		}
	}
	if path, err := exec.LookPath(fallback); err == nil {
		return path, true
	}
	return "", false
}

func defaultModes() []protocol.AgentMode {
	return []protocol.AgentMode{
		{ID: "default", Label: "Default", Description: "Ask before running risky tools"},
		{ID: "plan", Label: "Plan", Description: "Read-only exploration and planning"},
		{ID: "full-access", Label: "Full access", Description: "Auto-approve edits and commands"},
	}
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}
