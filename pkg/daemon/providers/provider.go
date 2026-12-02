//go:build !js

package providers

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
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
	Env            map[string]string // extra environment for the provider process (KAJI_AGENT_ID, KAJI_AGENT_CWD, KAJI_WORKSPACE_ID)
	Resume         *protocol.AgentPersistenceHandle
	SteerCh        <-chan string // optional channel delivering mid-turn steer instructions (e.g. Codex turn/steer)
	AskPermission  func(ctx context.Context, req protocol.AgentPermissionRequest) (protocol.PermissionDecision, error)
	AskQuestion    func(ctx context.Context, req protocol.AgentQuestionRequest) (protocol.QuestionAnswerRequest, error)
	// AskPermissionResponse is the optional detailed variant of AskPermission; see AskPermissionDetailed.
	AskPermissionResponse func(ctx context.Context, req protocol.AgentPermissionRequest) (protocol.PermissionResponseRequest, error)
	// Env holds extra environment variables for provider processes spawned for this turn.
	Env map[string]string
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

// Registry manages built-in, plugin, and custom ACP coding agent providers.
type Registry struct {
	mu           sync.RWMutex
	providers    map[string]Provider
	order        []string
	versionCache map[string]string
}

// NewRegistry creates the default provider registry with Claude, Codex, OpenCode,
// Cursor (ACP), Kimi (ACP), Pi, OMP, Gemini, custom ACP providers, and Demo.
func NewRegistry(cfg protocol.DaemonConfig) *Registry {
	r := &Registry{
		providers:    make(map[string]Provider),
		versionCache: make(map[string]string),
	}
	r.Register(NewClaudeProvider(cfg.Providers["claude"]))
	r.Register(NewCodexProvider(cfg.Providers["codex"]))
	r.Register(NewOpenCodeProvider(cfg.Providers["opencode"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:             "cursor",
		Label:          "Cursor Agent",
		Description:    "Cursor CLI coding agent via Agent Client Protocol",
		Command:        "cursor-agent",
		Args:           []string{"acp"},
		DocsURL:        "https://cursor.com",
		InstallCommand: "curl https://cursor.com/install -fsS | bash",
		Models: []protocol.AgentModelDefinition{
			{Provider: "cursor", ID: "auto", Label: "Auto", IsDefault: true, IsSelectable: true},
			{Provider: "cursor", ID: "sonnet-4.6", Label: "Claude Sonnet 4.6", IsSelectable: true},
			{Provider: "cursor", ID: "gpt-5", Label: "GPT-5", IsSelectable: true},
		},
	}, cfg.Providers["cursor"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:             "kimi",
		Label:          "Kimi CLI",
		Description:    "Moonshot Kimi coding agent via Agent Client Protocol",
		Command:        "kimi",
		Args:           []string{"acp"},
		DocsURL:        "https://github.com/MoonshotAI/kimi-cli",
		InstallCommand: "uv tool install kimi-cli",
		Models: []protocol.AgentModelDefinition{
			{Provider: "kimi", ID: "kimi-k2-thinking", Label: "Kimi K2 Thinking", IsDefault: true, IsSelectable: true},
			{Provider: "kimi", ID: "kimi-k2", Label: "Kimi K2", IsSelectable: true},
		},
	}, cfg.Providers["kimi"]))
	r.Register(NewPiRPCProvider(PiRPCProviderSpec{
		ID:             "pi",
		Label:          "Pi",
		Description:    "Local Pi JSONL-RPC coding agent",
		Command:        "pi",
		Args:           []string{"--mode", "rpc"},
		DocsURL:        "https://pi.dev",
		InstallCommand: "npm install -g @mariozechner/pi-coding-agent",
		SessionDirName: ".pi",
		Models: []protocol.AgentModelDefinition{
			{Provider: "pi", ID: "default", Label: "Pi Default", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["pi"]))
	r.Register(NewPiRPCProvider(PiRPCProviderSpec{
		ID:             "omp",
		Label:          "Oh My Pi (OMP)",
		Description:    "OMP JSONL-RPC coding agent harness with subagents",
		Command:        "omp",
		Args:           []string{"--mode", "rpc"},
		DocsURL:        "https://github.com/can1357/oh-my-pi",
		InstallCommand: "npm install -g @oh-my-pi/omp",
		SessionDirName: ".omp",
		Models: []protocol.AgentModelDefinition{
			{Provider: "omp", ID: "default", Label: "OMP Default", IsDefault: true, IsSelectable: true},
		},
	}, cfg.Providers["omp"]))
	r.Register(NewACPProvider(ACPProviderSpec{
		ID:             "gemini",
		Label:          "Gemini CLI",
		Description:    "Google Gemini CLI coding agent",
		Command:        "gemini",
		Args:           []string{"--output-format", "stream-json"},
		DocsURL:        "https://github.com/google-gemini/gemini-cli",
		InstallCommand: "npm install -g @google/gemini-cli",
		Models: []protocol.AgentModelDefinition{
			{Provider: "gemini", ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro", IsDefault: true, IsSelectable: true},
			{Provider: "gemini", ID: "gemini-2.5-flash", Label: "Gemini 2.5 Flash", IsSelectable: true},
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

func (r *Registry) Unregister(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[id]; !exists {
		return
	}
	delete(r.providers, id)
	next := r.order[:0]
	for _, k := range r.order {
		if k != id {
			next = append(next, k)
		}
	}
	r.order = next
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

// InstallProvider executes a provider's advertised install command safely and returns output.
func (r *Registry) InstallProvider(ctx context.Context, providerID string) (string, error) {
	p, ok := r.Get(providerID)
	if !ok {
		return "", fmt.Errorf("unknown provider %q", providerID)
	}
	snap := p.Snapshot(ctx)
	if snap.InstallCommand == "" {
		return "", fmt.Errorf("provider %q has no automated install command", providerID)
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(tctx, "sh", "-c", snap.InstallCommand)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("install %s: %s (%w)", providerID, strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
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
	if fallback == "" {
		return "", false
	}
	if path, err := exec.LookPath(fallback); err == nil {
		return path, true
	}
	return "", false
}

var (
	verCacheMu sync.RWMutex
	verCache   = make(map[string]string)
	verProbing = make(map[string]bool)
)

// probeBinaryVersion returns a cached binary version immediately without blocking RPC responses,
// and warms the cache asynchronously in the background on first encounter.
func probeBinaryVersion(_ context.Context, bin string) string {
	if bin == "" {
		return ""
	}
	verCacheMu.RLock()
	v, ok := verCache[bin]
	probing := verProbing[bin]
	verCacheMu.RUnlock()
	if ok {
		return v
	}
	if !probing {
		verCacheMu.Lock()
		if !verProbing[bin] {
			verProbing[bin] = true
			go func(path string) {
				tctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				cmd := exec.CommandContext(tctx, path, "--version")
				var buf bytes.Buffer
				cmd.Stdout = &buf
				cmd.Stderr = &buf
				ver := ""
				if err := cmd.Run(); err == nil {
					line := strings.TrimSpace(strings.Split(buf.String(), "\n")[0])
					if len(line) > 48 {
						line = line[:48]
					}
					ver = line
				}
				verCacheMu.Lock()
				verCache[path] = ver
				delete(verProbing, path)
				verCacheMu.Unlock()
			}(bin)
		}
		verCacheMu.Unlock()
	}
	return ""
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

func appendAttachmentsToPrompt(prompt string, attachments []protocol.AgentAttachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(prompt)
	// Forge issues and change requests carry their content inline, so they render as text blocks instead of file references.
	var files []protocol.AgentAttachment
	for _, a := range attachments {
		if protocol.IsForgeAttachment(a) {
			b.WriteString("\n\n")
			b.WriteString(protocol.RenderForgeAttachment(a))
			continue
		}
		files = append(files, a)
	}
	if len(files) == 0 {
		return b.String()
	}
	b.WriteString("\n\n<attachments>\n")
	for _, a := range files {
		name := a.Name
		if name == "" {
			name = a.Path
		}
		fmt.Fprintf(&b, "- %s (%s)", name, a.MimeType)
		// A PR context attachment's Path is a dedupe key, not a file; its text follows in a <context> block.
		if a.Path != "" && a.Type != protocol.AttachmentPRContext {
			fmt.Fprintf(&b, " path=%q", a.Path)
		}
		b.WriteByte('\n')
	}
	b.WriteString("</attachments>")
	for _, a := range attachments {
		// Pull request comments, threads and checks attached from the PR panel carry their text inline.
		if a.Type == protocol.AttachmentPRContext && strings.TrimSpace(a.Data) != "" {
			fmt.Fprintf(&b, "\n\n<context name=%q>\n%s\n</context>", a.Name, strings.TrimSpace(a.Data))
		}
	}
	return b.String()
}
