//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// kajiAbortTimeout bounds how long a canceled turn waits for its command to stop.
	kajiAbortTimeout = 5 * time.Second
	// kajiModelListLimit bounds how much of a service's model list is read.
	kajiModelListLimit = 8 << 20
)

// kajiModelListClient does not follow redirects, which would carry the x-api-key header to another host.
var kajiModelListClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var errKajiNotConfigured = errors.New("the Kaji agent has no model service yet: add an API key or a service URL in Settings > Providers")

func init() {
	agent.Client = agent.ClientInfo{Name: "kaji", Title: "Kaji", Version: "1"}
}

// KajiProvider is Kaji's own coding agent. It runs in this process with a model service the user configures, so it needs no program on the host.
type KajiProvider struct {
	conf protocol.ProviderUserConf
	// home is the daemon's data directory, which keeps the sessions.
	home string
}

// NewKajiProvider returns the built-in agent keeping its sessions under home, or under the default data directory when home is empty.
func NewKajiProvider(conf protocol.ProviderUserConf, home string) *KajiProvider {
	return &KajiProvider{conf: conf, home: home}
}

func (p *KajiProvider) ID() string { return protocol.KajiAgentProviderID }

func (p *KajiProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

// SupportsSteering reports that a running turn takes further messages.
func (p *KajiProvider) SupportsSteering() bool { return true }

var kajiModes = []protocol.SessionMode{
	{ID: "default", Label: "Default", Description: "Ask before every command and tool"},
	autoMode,
	{ID: "full-access", Label: "Full access", Description: "Run commands and tools without asking"},
}

func (p *KajiProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	status := protocol.ProviderStatusUnavailable
	if newKajiService(p.conf.Env, p.conf.Options).configured() {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{
		Provider:      p.ID(),
		Label:         "Kaji",
		Description:   "Built-in agent for any OpenAI or Anthropic compatible model service, nothing to install",
		Source:        "builtin",
		Status:        status,
		Enabled:       true,
		FetchedAt:     nowISO(),
		DefaultModeID: autoMode.ID,
		// There is no plan mode: with a shell as its only tool, read-only could not be kept.
		Modes: kajiModes,
	}
}

// ListSessions lists nothing: every conversation of this agent belongs to a session Kaji already shows, so there is none to import.
func (p *KajiProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

// kajiService is the model service the agent talks to.
type kajiService struct {
	api     builtin.API
	baseURL string
	apiKey  string
}

func newKajiService(env map[string]string, options map[string]any) kajiService {
	s := kajiService{
		api:     builtin.API(optionString(options, protocol.KajiAgentOptionAPI)),
		baseURL: strings.TrimRight(optionString(options, protocol.KajiAgentOptionBaseURL), "/"),
		apiKey:  strings.TrimSpace(env[protocol.KajiAgentAPIKeyEnv]),
	}
	if s.api == "" {
		s.api = builtin.APIChat
	}
	return s
}

// configured reports whether the user set the service up. A local service such as Ollama needs a URL but no key.
func (s kajiService) configured() bool { return s.apiKey != "" || s.baseURL != "" }

func (s kajiService) check() error {
	if !s.configured() {
		return errKajiNotConfigured
	}
	switch s.api {
	case builtin.APIChat, builtin.APIResponses, builtin.APIAnthropic, builtin.APIGateway:
	default:
		return fmt.Errorf("unknown model API %q", s.api)
	}
	if s.baseURL != "" {
		if u, err := url.Parse(s.baseURL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("the service URL must start with http:// or https://")
		}
	}
	return nil
}

func (s kajiService) model(id string) builtin.ModelConfig {
	return builtin.ModelConfig{ID: id, Model: id, API: s.api, BaseURL: s.baseURL, APIKey: s.apiKey, Images: true}
}

// models asks the service which models it offers.
func (s kajiService) models(ctx context.Context) ([]protocol.AgentModelDefinition, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	base := s.baseURL
	anthropic := s.api == builtin.APIAnthropic
	switch {
	case anthropic && base == "":
		base = builtin.DefaultAnthropicBaseURL + "/v1"
	case anthropic && !strings.HasSuffix(base, "/v1"):
		base += "/v1"
	case base == "":
		base = builtin.DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if anthropic {
		req.URL.RawQuery = "limit=1000"
		req.Header.Set("anthropic-version", "2023-06-01")
		if s.apiKey != "" {
			req.Header.Set("x-api-key", s.apiKey)
		}
	} else if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}
	resp, err := kajiModelListClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body may quote the key back, so only the status is reported.
		return nil, fmt.Errorf("list models: the service answered %s", resp.Status)
	}
	var list struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, kajiModelListLimit)).Decode(&list); err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	var out []protocol.AgentModelDefinition
	for _, m := range list.Data {
		if m.ID == "" {
			continue
		}
		label := m.DisplayName
		if label == "" {
			label = m.ID
		}
		def := protocol.AgentModelDefinition{Provider: protocol.KajiAgentProviderID, ID: m.ID, Label: label, IsSelectable: true, IsDefault: len(out) == 0, DefaultThinkingOptionID: "medium"}
		if spec, ok := builtin.LookupModelSpec("", m.ID); ok {
			def.ContextWindowMaxTokens = int(spec.ContextWindow)
		}
		for _, e := range builtin.DefaultEfforts {
			def.ThinkingOptions = append(def.ThinkingOptions, protocol.AgentSelectOption{ID: e, Label: strings.ToUpper(e[:1]) + e[1:], IsDefault: e == "medium"})
		}
		out = append(out, def)
	}
	return out, nil
}

func (p *KajiProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	models, err := newKajiService(launch.Env, p.conf.Options).models(ctx)
	return ProviderCatalog{Models: models}, err
}

// chooseModel returns the model a turn runs: the one asked for, else the configured default, else the first the service lists.
func (p *KajiProvider) chooseModel(ctx context.Context, svc kajiService, asked string) (string, error) {
	if asked != "" && asked != "default" {
		return asked, nil
	}
	if p.conf.DefaultModel != "" {
		return p.conf.DefaultModel, nil
	}
	own := append(slices.Clone(p.conf.Models), p.conf.AdditionalModels...)
	for _, m := range own {
		if m.IsDefault {
			return m.ID, nil
		}
	}
	if len(p.conf.Models) > 0 {
		return p.conf.Models[0].ID, nil
	}
	listed, err := svc.models(ctx)
	if err != nil {
		return "", err
	}
	if len(listed) > 0 {
		return listed[0].ID, nil
	}
	if len(own) > 0 {
		return own[0].ID, nil
	}
	return "", errors.New("the model service lists no models: choose one for this session")
}

// sessionsDir is where the agent's conversations are kept.
func (p *KajiProvider) sessionsDir() (string, error) {
	home := p.home
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = filepath.Join(user, ".kaji")
	}
	return filepath.Join(home, "agent-sessions"), nil
}

func (p *KajiProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	svc := newKajiService(req.Launch.Env, req.Options)
	if err := svc.check(); err != nil {
		return TurnResult{}, err
	}
	model, err := p.chooseModel(ctx, svc, req.Model)
	if err != nil {
		return TurnResult{}, err
	}
	dir, err := p.sessionsDir()
	if err != nil {
		return TurnResult{}, err
	}
	// A turn without a session, such as one that names a branch, leaves no conversation behind.
	if req.Background == nil && req.Resume == nil {
		if dir, err = os.MkdirTemp("", "kaji-agent-"); err != nil {
			return TurnResult{}, err
		}
		defer os.RemoveAll(dir)
	}
	// The sessions hold everything the agent read, so they are only for this user. The library creates their folders with wider permissions below this one.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return TurnResult{}, err
	}
	cursor := ""
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		cursor = req.Resume.ProviderSessionID
		if !filepath.IsLocal(cursor) || filepath.Base(cursor) != cursor {
			return TurnResult{}, fmt.Errorf("invalid session %q", cursor)
		}
		if _, err := os.Stat(filepath.Join(dir, cursor)); errors.Is(err, os.ErrNotExist) {
			return TurnResult{}, &SessionLostError{Message: "The earlier conversation is no longer on this host."}
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	turn := &kajiTurn{req: req, sink: sink, stop: cancel, tools: make(map[string]*protocol.ToolCallDetail), settled: make(chan bool, 1)}

	// Variables the user or Kaji set for this agent reach its commands; secrets the daemon happened to inherit do not.
	given := make(map[string]string)
	for k, v := range req.Launch.Env {
		if k != protocol.KajiAgentAPIKeyEnv {
			given[k] = expandHome(v)
		}
	}
	maps.Copy(given, req.Env)
	maps.Copy(given, req.LaunchEnv)
	config := svc.model(model)
	ollama, window, err := ollamaFor(ctx, svc, model)
	if err != nil {
		return TurnResult{}, err
	}
	// Known, the agent sums the conversation up before it is full.
	config.ContextWindow = window
	driver := &builtin.Driver{
		Models:         func() []builtin.ModelConfig { return []builtin.ModelConfig{config} },
		SessionsDir:    dir,
		Env:            os.Environ(),
		ShellEnvPolicy: &builtin.ShellEnvPolicy{Set: given},
		// Kaji alone offers dozens of tools, whose descriptions would fill a small model's context.
		MCPDiscovery: "lazy",
		ApproveTool:  turn.approve,
	}
	if ollama != nil {
		driver.Client = &http.Client{Transport: ollama}
	}
	sess, info, err := driver.Start(agent.StartOptions{
		Dir:          req.Cwd,
		Cursor:       cursor,
		SystemPrompt: joinPrompt(projectRules(req.Cwd), req.SystemPrompt),
		MCPServers:   kajiMcpServers(req.McpServers, sink),
		Env:          given,
		Settings:     agent.Settings{Model: model, Effort: req.ThinkingOption},
	}, turn.event, nil)
	if err != nil {
		return TurnResult{}, err
	}
	defer sess.Close(kajiAbortTimeout)
	turn.window = int(info.ContextWindow)

	prompt := kajiPrompt(req.Cwd, req.Prompt, req.Attachments)
	for {
		if err := sess.Prompt(ctx, prompt); err != nil {
			return turn.result(info.Cursor), err
		}
		turn.undelivered = nil
		late, err := turn.wait(ctx, sess)
		if err != nil {
			return turn.result(info.Cursor), err
		}
		if len(late) == 0 {
			return turn.result(info.Cursor), nil
		}
		turn.undelivered = late
		// The message arrived as the agent was finishing, so it gets an answer of its own.
		// The run is over but may not have let go of the session yet; Abort returns once it has.
		if err := sess.Abort(ctx); err != nil {
			return turn.result(info.Cursor), err
		}
		prompt = agent.Prompt{Text: strings.Join(late, "\n\n")}
	}
}

// kajiTurn carries one turn's events from the agent to Kaji.
type kajiTurn struct {
	req     TurnRequest
	sink    EventSink
	stop    context.CancelFunc
	settled chan bool // whether the run was aborted
	// undelivered are the messages sent during the turn that the agent did not get.
	undelivered []string

	mu       sync.Mutex
	tools    map[string]*protocol.ToolCallDetail
	segment  string // the text segment being written
	text     strings.Builder
	lastText string
	failure  string
	changed  string // the tool and input an answer asked for in place of a call, allowed once without asking again
	usage    protocol.SessionUsage
	window   int
}

// wait returns once the agent settles. late holds messages that came too late for the run.
func (t *kajiTurn) wait(ctx context.Context, sess agent.Session) (late []string, err error) {
	steerer, _ := sess.(agent.Steerer)
	steer := t.req.SteerCh
	var missed []string
	defer func() {
		if err != nil {
			t.undelivered = missed
		}
	}()
	for {
		select {
		case text, ok := <-steer:
			if !ok {
				steer = nil
				continue
			}
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			if steerer == nil || steerer.Steer(ctx, agent.Prompt{Text: text}) != nil {
				missed = append(missed, text)
			}
		case <-ctx.Done():
			actx, cancel := context.WithTimeout(context.Background(), kajiAbortTimeout)
			defer cancel()
			_ = sess.Abort(actx)
			return nil, ctx.Err()
		case <-t.settled:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			t.mu.Lock()
			failure := t.failure
			t.mu.Unlock()
			if failure != "" {
				return nil, errors.New(failure)
			}
			return missed, nil
		}
	}
}

func (t *kajiTurn) result(cursor string) TurnResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	usage := t.usage
	return TurnResult{
		Persistence: &protocol.SessionPersistenceHandle{Provider: protocol.KajiAgentProviderID, ProviderSessionID: cursor},
		Usage:       &usage,
		LastText:    t.lastText,
		Undelivered: t.undelivered,
	}
}

func (t *kajiTurn) event(ev agent.Event) {
	switch ev.Type {
	case agent.TextDelta:
		t.mu.Lock()
		if t.segment != ev.Segment {
			t.segment = ev.Segment
			t.text.Reset()
		}
		t.text.WriteString(ev.Text)
		t.lastText = t.text.String()
		t.mu.Unlock()
		t.sink.OnAssistantDelta(ev.Text)
	case agent.ThinkingDelta:
		t.sink.OnReasoningDelta(ev.Text)
	case agent.ToolStart:
		detail := normalizeToolDetail(ev.Tool, nil)
		detail.Description = ev.Preview
		t.sink.OnToolCallStart(ev.Segment, kajiToolName(ev.Tool), t.keep(ev.Segment, detail))
	case agent.ToolOutput:
		t.sink.OnToolCallUpdate(ev.Segment, protocol.ToolCallRunning, t.output(ev.Segment, ev.Text))
	case agent.ToolEnd:
		status := protocol.ToolCallCompleted
		if ev.Failed {
			status = protocol.ToolCallFailed
		}
		t.sink.OnToolCallUpdate(ev.Segment, status, t.output(ev.Segment, ev.Text))
	case agent.Usage:
		t.mu.Lock()
		t.usage.InputTokens += int(ev.Input)
		t.usage.OutputTokens += int(ev.Output)
		t.usage.ContextWindowUsed = int(ev.Tokens)
		t.usage.ContextWindowMaxTokens = t.window
		usage := t.usage
		t.mu.Unlock()
		t.sink.OnUsage(usage)
	case agent.Error:
		t.mu.Lock()
		t.failure = ev.Text
		t.mu.Unlock()
	case agent.Settled:
		t.settled <- ev.Aborted
	}
}

// keep remembers a call's detail and returns a copy for the sink, which may hold on to it.
func (t *kajiTurn) keep(id string, detail *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.tools[id] = detail
	c := *detail
	return &c
}

func (t *kajiTurn) output(id, text string) *protocol.ToolCallDetail {
	t.mu.Lock()
	defer t.mu.Unlock()
	detail := t.tools[id]
	if detail == nil {
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
		t.tools[id] = detail
	}
	detail.Output = text
	c := *detail
	return &c
}

// approve shows what a call will do and, unless the agent has full access, asks whether it may. Without anyone to ask, nothing runs.
func (t *kajiTurn) approve(ctx context.Context, call builtin.ToolCall) error {
	var input map[string]any
	if err := json.Unmarshal(call.Input, &input); err != nil {
		return fmt.Errorf("the input is not a JSON object: %w", err)
	}
	tool := kajiToolName(call.Tool)
	detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: input, Description: call.Tool}
	if call.Tool == "bash" {
		detail = normalizeToolDetail(call.Tool, input)
		detail.Cwd = t.req.Cwd
	}
	t.sink.OnToolCallUpdate(call.ID, protocol.ToolCallRunning, t.keep(call.ID, detail))
	if slices.Contains(t.req.Launch.DisallowedTools, tool) {
		return errors.New("this tool is turned off in Kaji's settings")
	}
	if t.req.Mode == "full-access" && !t.req.ReadOnly {
		return nil
	}
	if t.takeChanged(kajiCallKey(tool, input)) {
		return nil
	}
	if t.req.AskPermission == nil && t.req.AskPermissionResponse == nil {
		return errors.New("nobody can approve it here")
	}
	resp, err := t.req.AskPermissionDetailed(ctx, protocol.SessionPermissionRequest{
		SessionID:   t.req.SessionID,
		ToolName:    tool,
		Title:       tool,
		Description: detail.Description,
		Command:     detail.Command,
		Input:       input,
	})
	if err != nil {
		return err
	}
	if resp.Decision == protocol.PermissionDeny {
		if resp.Interrupt {
			t.stop()
			// The run ends a moment later. Until then a refusal would go to the model, which would answer it.
			<-ctx.Done()
			return ctx.Err()
		}
		if reason := strings.TrimSpace(resp.Message); reason != "" {
			return errors.New(reason)
		}
		return errors.New("the user denied it")
	}
	if len(resp.UpdatedInput) == 0 || kajiCallKey(tool, resp.UpdatedInput) == kajiCallKey(tool, input) {
		return nil
	}
	// The agent cannot run another input than its own, and running the original would ignore the change.
	changed, err := json.Marshal(resp.UpdatedInput)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.changed = kajiCallKey(tool, resp.UpdatedInput)
	t.mu.Unlock()
	return fmt.Errorf("the input was changed; call the tool again with exactly this one: %s", changed)
}

// takeChanged reports whether call is the one the last changed input asked for, which has its answer already.
func (t *kajiTurn) takeChanged(call string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if call == "" || t.changed != call {
		return false
	}
	t.changed = ""
	return true
}

// kajiCallKey identifies a tool call by what it does. The description of a command only explains it.
func kajiCallKey(tool string, input map[string]any) string {
	input = maps.Clone(input)
	if tool == "Bash" {
		delete(input, "description")
	}
	key, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	return tool + " " + string(key)
}

// kajiToolName names a tool as Kaji's other agents do: mcp__server__tool for MCP tools.
func kajiToolName(tool string) string {
	if server, name, ok := strings.Cut(tool, "/"); ok {
		return "mcp__" + server + "__" + name
	}
	if tool == "bash" {
		return "Bash"
	}
	return tool
}

func kajiMcpServers(servers map[string]protocol.McpServerConfig, sink EventSink) []agent.MCPServer {
	var out []agent.MCPServer
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		c := servers[name]
		srv := agent.MCPServer{Name: name}
		if c.URL != "" {
			srv.URL, srv.Headers = c.URL, c.Headers
		} else {
			srv.Command, srv.Args, srv.Env = c.Command, c.Args, c.Env
		}
		err := srv.Check()
		if err == nil && c.Type == "sse" {
			err = errors.New("the SSE transport is not supported")
		}
		if err != nil {
			sink.OnNotice("warning", fmt.Sprintf("Kaji: MCP server %s was left out: %v", name, err))
			continue
		}
		out = append(out, srv)
	}
	return out
}

func kajiPrompt(cwd, text string, attachments []protocol.SessionAttachment) agent.Prompt {
	var p agent.Prompt
	var rest []protocol.SessionAttachment
	for _, a := range attachments {
		if pic, ok := openPicture(cwd, a); ok {
			p.Images = append(p.Images, agent.Image{Path: a.Path, MimeType: pic.MimeType, Data: pic.base64()})
			continue
		}
		rest = append(rest, a)
	}
	p.Text = appendAttachmentsToPrompt(text, rest)
	return p
}

func joinPrompt(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), "\n\n")
}
