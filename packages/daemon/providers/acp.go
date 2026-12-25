//go:build !js

package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ACPProviderSpec configures an ACP (Agent Client Protocol) JSON-RPC 2.0 or streaming CLI provider.
type ACPProviderSpec struct {
	ID             string
	Label          string
	Description    string
	Command        string
	Args           []string
	Env            map[string]string
	DocsURL        string
	InstallCommand string
	Source         string
	Models         []protocol.AgentModelDefinition
	// ForceJSONRPC selects ACP JSON-RPC regardless of argv (plugin-registered ACP providers).
	ForceJSONRPC bool
	// Vendor names the agent whose own tool calls and notifications Kaji translates (see acpVendors); empty keeps the generic mapping. It is a name rather than functions because worker processes build the provider from this spec.
	Vendor string
	// AuthMethod is the ACP authentication method requested after the handshake, for an agent whose credentials come with its launch; empty leaves the agent to its own sign-in.
	AuthMethod string
}

// ACPProvider runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) coding agent subprocess,
// falling back to line-streaming CLI mode when the provider is not configured for ACP/RPC.
type ACPProvider struct {
	spec   ACPProviderSpec
	conf   protocol.ProviderUserConf
	vendor acpVendor

	cmdMu        sync.Mutex
	lastCommands []protocol.SlashCommand
}

func NewACPProvider(spec ACPProviderSpec, conf protocol.ProviderUserConf) *ACPProvider {
	if spec.Source == "" {
		spec.Source = "builtin"
	}
	return &ACPProvider{spec: spec, conf: conf, vendor: acpVendors[spec.Vendor]}
}

func (p *ACPProvider) ID() string { return p.spec.ID }

func (p *ACPProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

func (p *ACPProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	models := p.spec.Models
	if len(models) == 0 {
		models = []protocol.AgentModelDefinition{
			{Provider: p.spec.ID, ID: "default", Label: "Default", IsDefault: true, IsSelectable: true},
		}
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       p.spec.ID,
		Label:          p.spec.Label,
		Description:    p.spec.Description,
		DocsURL:        p.spec.DocsURL,
		InstallCommand: p.spec.InstallCommand,
		Source:         p.spec.Source,
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         models,
	}
}

// launch resolves the executable, arguments and environment for one run, applying a profile command (which replaces the spec command and args) and profile environment.
func (p *ACPProvider) launch(l LaunchOverride) (bin string, args []string, env []string, ok bool) {
	if len(l.Command) > 0 {
		bin, args, ok = l.resolve("", "")
	} else {
		bin, ok = lookupBinary(p.conf.BinaryPath, p.spec.Command)
		args = append([]string(nil), p.spec.Args...)
	}
	extra := make(map[string]string, len(p.spec.Env))
	for k, v := range p.spec.Env {
		extra[k] = v
	}
	env = LaunchOverride{Env: l.Env, ShimDir: l.ShimDir}.environ(extra)
	return bin, args, env, ok
}

func (p *ACPProvider) usesJSONRPC() bool {
	if p.spec.ForceJSONRPC {
		return true
	}
	return acpArgsUseJSONRPC(p.spec.Args)
}

func acpArgsUseJSONRPC(args []string) bool {
	for _, a := range args {
		low := strings.ToLower(a)
		if strings.Contains(low, "acp") || low == "rpc" || strings.Contains(low, "stdio") {
			return true
		}
	}
	return false
}

func (p *ACPProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, args, env, ok := p.launch(req.Launch)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}
	if acpArgsUseJSONRPC(args) || len(req.Launch.Command) > 0 {
		return p.runACPTurn(ctx, bin, args, env, req, sink)
	}
	return p.runStreamingCLITurn(ctx, bin, args, env, req, sink)
}

func (p *ACPProvider) runACPTurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	cmd.Env = env
	applyTurnEnv(cmd, req.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return TurnResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	cmd.WaitDelay = harnessExitGrace
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var (
		result    TurnResult
		seenTools = make(map[string]bool)
		stateMu   sync.Mutex
		state     acpSessionState
		usage     protocol.SessionUsage
		toolCalls = make(map[string]*ACPToolCall)
		mcpNames  = sortedKeys(req.McpServers)
		terminals = newACPTerminals(req.Cwd, env)
		// replaying is set while an earlier session is reopened: session/load streams the whole history again, which is not output of this turn.
		replaying atomic.Bool
	)
	defer terminals.closeAll()

	// Only trust capabilities from this process, never a different session's cached catalog.
	swarm := p.spec.ID == "antigravity" && strings.HasPrefix(req.Prompt, "/swarm ")
	var ready chan struct{}
	if swarm {
		ready = make(chan struct{}, 1)
	}
	// Notifications are handled in arrival order on the read goroutine; requests that wait on the user or on disk reply from their own goroutine.
	conn := stdiorpc.New(stdin, stdout, stdiorpc.Options{Name: "acp", Handle: func(r *stdiorpc.Request) {
		switch r.Method {
		case "session/update":
			if swarm {
				for _, cmd := range parseACPCommands(r.Params) {
					if cmd.Name == "/swarm" {
						select {
						case ready <- struct{}{}:
						default:
						}
					}
				}
			}
			if !replaying.Load() {
				p.handleACPUpdate(r.Params, sink, &result, seenTools, toolCalls, mcpNames)
			}
			p.handleACPSessionUpdate(r.Params, sink, &stateMu, &state, &usage)
		case "session/request_permission":
			go p.handleACPPermission(ctx, r, req)
		case "fs/read_text_file":
			go p.handleACPReadTextFile(r, req.Cwd)
		case "fs/write_text_file":
			go p.handleACPWriteTextFile(r, req.Cwd)
		case "terminal/create", "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
			go terminals.handle(r.Method, r.Params, r.Reply)
		default:
			if r.Notif && p.vendor.notification != nil && p.vendor.notification(r.Method, r.Params, sink) {
				return
			}
			_ = r.Reply(nil, stdiorpc.MethodNotFound("method not supported: "+r.Method))
		}
	}})
	call := func(method string, params any) (json.RawMessage, error) {
		return conn.Call(ctx, method, params)
	}
	exitError := func(err error) error {
		return harnessExitError(ctx, p.spec.Label, err, cmd, conn.Drained(), &stderrBuf)
	}
	// stop ends the turn's process after a failed handshake: the read loop drains before Wait closes stdout.
	stop := func() {
		_ = conn.Close()
		_ = cmd.Process.Kill()
		<-conn.Drained()
		_ = cmd.Wait()
	}

	// 1. Initialize ACP handshake
	initRaw, err := call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": acpClientCapabilities(req.Options),
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	})
	if err != nil {
		// A launcher that gave up before the agent started (EveryAPI signed out) says why on stderr only.
		err = exitError(err)
		stop()
		return result, err
	}

	if p.spec.AuthMethod != "" {
		if _, err := call("authenticate", map[string]any{"methodId": p.spec.AuthMethod}); err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
	}

	mcpList := buildACPMcpServers(req.McpServers)
	if v, set := optionBool(req.Options, "supportsMcpServers"); set && !v {
		mcpList = []any{}
	}

	// 2. Open or resume ACP session
	providerSessionID := ""
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		replaying.Store(true)
		for _, method := range acpResumeMethods(initRaw) {
			raw, err := call(method, map[string]any{
				"sessionId":  req.Resume.ProviderSessionID,
				"cwd":        req.Cwd,
				"mcpServers": mcpList,
			})
			if err != nil {
				continue
			}
			providerSessionID = req.Resume.ProviderSessionID
			stateMu.Lock()
			state = parseACPSessionState(p.spec.ID, raw)
			stateMu.Unlock()
			break
		}
		replaying.Store(false)
	}
	if providerSessionID == "" {
		raw, err := call("session/new", map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": mcpList,
		})
		if err != nil {
			err = exitError(err)
			stop()
			return result, err
		}
		var newResp struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(raw, &newResp)
		providerSessionID = newResp.SessionID
		stateMu.Lock()
		state = parseACPSessionState(p.spec.ID, raw)
		stateMu.Unlock()
	}
	if providerSessionID != "" {
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: p.spec.ID, ProviderSessionID: providerSessionID}
	}

	// Apply mode, model and thinking level through the session's own modes, models and config options.
	if providerSessionID != "" {
		stateMu.Lock()
		snapshot := state
		stateMu.Unlock()
		for _, step := range acpSelectionCalls(&snapshot, providerSessionID, req) {
			raw, err := call(step.method, step.params)
			if err != nil {
				if !step.bestEffort {
					sink.OnNotice("warning", fmt.Sprintf("%s: %s", p.spec.Label, err.Error()))
				}
				continue
			}
			if step.method == "session/set_config_option" {
				stateMu.Lock()
				state.applyConfigOptions(raw)
				stateMu.Unlock()
			}
		}
	}

	// 3. Send prompt turn with system prompt & attachments
	if swarm {
		select {
		case <-ready:
		case <-ctx.Done():
			stop()
			return result, ctx.Err()
		case <-time.After(8 * time.Second):
			stop()
			return result, errors.New("Antigravity did not advertise /swarm. Check agy version and account access")
		}
	}
	promptReq := req
	if swarm && req.SystemPrompt != "" {
		// AGY parses slash commands at the start of the first text block.
		promptReq.Prompt = "/swarm " + acpSystemInstructions(req.SystemPrompt) + "\n" + strings.TrimPrefix(req.Prompt, "/swarm ")
		promptReq.SystemPrompt = ""
	}
	promptBlocks := buildACPPromptBlocks(promptReq)
	promptParams := map[string]any{
		"sessionId": providerSessionID,
		"prompt":    promptBlocks,
	}
	promptRaw, promptErr := call("session/prompt", promptParams)
	if promptErr == nil {
		if u := parseACPPromptUsage(promptRaw); u != nil {
			stateMu.Lock()
			usage.InputTokens, usage.OutputTokens, usage.CachedInputTokens = u.InputTokens, u.OutputTokens, u.CachedInputTokens
			merged := usage
			stateMu.Unlock()
			result.Usage = &merged
			sink.OnUsage(merged)
		}
	}
	if promptErr != nil && ctx.Err() != nil && providerSessionID != "" {
		_ = conn.Notify("session/cancel", map[string]any{"sessionId": providerSessionID})
	}
	promptErr = exitError(promptErr)
	_ = conn.Close()
	<-conn.Drained()
	waitErr := waitHarness(cmd)
	if promptErr != nil {
		return result, promptErr
	}
	if waitErr != nil && ctx.Err() == nil {
		if msg := strings.TrimSpace(stderrBuf.String()); msg != "" {
			return result, errors.New(msg)
		}
		return result, waitErr
	}
	return result, nil
}

func (p *ACPProvider) handleACPUpdate(raw json.RawMessage, sink EventSink, result *TurnResult, seenTools map[string]bool, toolCalls map[string]*ACPToolCall, mcpNames []string) {
	var params struct {
		Update map[string]any `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || params.Update == nil {
		return
	}
	u := params.Update
	kind, _ := u["sessionUpdate"].(string)
	switch kind {
	case "agent_message_chunk":
		if content, ok := u["content"].(map[string]any); ok {
			if txt, _ := content["text"].(string); txt != "" {
				sink.OnAssistantDelta(txt)
				result.LastText += txt
			}
		}
	case "agent_thought_chunk":
		if content, ok := u["content"].(map[string]any); ok {
			if txt, _ := content["text"].(string); txt != "" {
				sink.OnReasoningDelta(txt)
			}
		}
	case "tool_call", "tool_call_update":
		callID, _ := u["toolCallId"].(string)
		title, _ := u["title"].(string)
		statusStr, _ := u["status"].(string)
		rawInput, _ := u["rawInput"].(map[string]any)
		detail := normalizeToolDetail(title, rawInput)
		if out, _ := u["rawOutput"].(string); out != "" {
			detail.Output = out
		}
		if callID == "" {
			callID = title
		}
		name := title
		if p.vendor.toolCall != nil {
			prev := toolCalls[callID]
			call := mergeACPToolCall(u, prev)
			call.MCPServers = mcpNames
			toolCalls[callID] = &call
			if n, d := p.vendor.toolCall(call, prev); d != nil {
				detail = d
				if n != "" {
					name = n
				}
			}
		}
		if !seenTools[callID] {
			seenTools[callID] = true
			sink.OnToolCallStart(callID, name, detail)
		}
		switch statusStr {
		case "completed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
		case "failed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
		}
	case "plan":
		if entries, ok := u["entries"].([]any); ok {
			var todos []protocol.TodoItem
			for idx, rawEntry := range entries {
				if m, ok := rawEntry.(map[string]any); ok {
					content, _ := m["content"].(string)
					status, _ := m["status"].(string)
					if status == "" {
						status = "pending"
					}
					todos = append(todos, protocol.TodoItem{
						ID:      fmt.Sprintf("acp-plan-%d", idx),
						Content: content,
						Status:  status,
					})
				}
			}
			if len(todos) > 0 {
				sink.OnTodos(todos)
			}
		}
	}
}

// acpResumeMethods lists the calls that reopen a session, in order: session/resume when the agent advertises it, since it does not replay the history, then session/load.
func acpResumeMethods(initResult json.RawMessage) []string {
	var init struct {
		AgentCapabilities struct {
			SessionCapabilities struct {
				Resume json.RawMessage `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initResult, &init)
	if r := string(init.AgentCapabilities.SessionCapabilities.Resume); r != "" && r != "null" && r != "false" {
		return []string{"session/resume", "session/load"}
	}
	return []string{"session/load"}
}

func resolveACPPath(cwd, requested string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		return "", errors.New("empty path")
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.IsAbs(requested) {
		target = filepath.Clean(requested)
	} else {
		target = filepath.Clean(filepath.Join(absCwd, requested))
	}
	rel, err := filepath.Rel(absCwd, target)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("path %q escapes workspace %q", requested, absCwd)
	}
	if store.OwnFile(target) {
		return "", store.ErrOwnFile
	}
	return target, nil
}

func (p *ACPProvider) handleACPReadTextFile(r *stdiorpc.Request, cwd string) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}
	_ = json.Unmarshal(r.Params, &params)
	target, err := resolveACPPath(cwd, params.Path)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		_ = r.Reply(nil, err)
		return
	}
	content := string(data)
	if params.Line > 1 || params.Limit > 0 {
		lines := strings.Split(content, "\n")
		start := 0
		if params.Line > 1 {
			start = params.Line - 1
		}
		if start > len(lines) {
			start = len(lines)
		}
		end := len(lines)
		if params.Limit > 0 && start+params.Limit < end {
			end = start + params.Limit
		}
		content = strings.Join(lines[start:end], "\n")
	}
	_ = r.Reply(map[string]any{"content": content}, nil)
}

func (p *ACPProvider) handleACPWriteTextFile(r *stdiorpc.Request, cwd string) {
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(r.Params, &params)
	target, err := resolveACPPath(cwd, params.Path)
	if err != nil {
		_ = r.Reply(nil, stdiorpc.InvalidParams(err.Error()))
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	if err := os.WriteFile(target, []byte(params.Content), 0o644); err != nil {
		_ = r.Reply(nil, err)
		return
	}
	_ = r.Reply(map[string]any{}, nil)
}

func buildACPMcpServers(servers map[string]protocol.McpServerConfig) []any {
	if len(servers) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(servers))
	for name, cfg := range servers {
		if cfg.URL != "" {
			typ := cfg.Type
			if typ == "" {
				typ = "http"
			}
			var headers []map[string]string
			for k, v := range cfg.Headers {
				headers = append(headers, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"type":    typ,
				"name":    name,
				"url":     cfg.URL,
				"headers": headers,
			})
		} else if cfg.Command != "" {
			var envList []map[string]string
			for k, v := range cfg.Env {
				envList = append(envList, map[string]string{"name": k, "value": v})
			}
			out = append(out, map[string]any{
				"name":    name,
				"command": cfg.Command,
				"args":    cfg.Args,
				"env":     envList,
			})
		}
	}
	return out
}

func acpSystemInstructions(text string) string {
	return "<system-instructions>\n" + text + "\n</system-instructions>"
}

func buildACPPromptBlocks(req TurnRequest) []map[string]any {
	var blocks []map[string]any
	if req.SystemPrompt != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": acpSystemInstructions(req.SystemPrompt),
		})
	}
	// Models refuse an empty text block, so attachments sent alone go without one.
	if req.Prompt != "" || len(req.Attachments) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": req.Prompt,
		})
	}
	for _, a := range req.Attachments {
		if a.Type == protocol.AttachmentPRContext {
			// PR comments, threads and checks carry their text inline; their Path is a dedupe key, not a file to link.
			if text := strings.TrimSpace(a.Data); text != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": fmt.Sprintf("<context name=%q>\n%s\n</context>", a.Name, text),
				})
			}
			continue
		}
		if protocol.IsForgeAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderForgeAttachment(a)})
			continue
		}
		if protocol.IsContextAttachment(a) {
			blocks = append(blocks, map[string]any{"type": "text", "text": protocol.RenderContextAttachment(a)})
			continue
		}
		if strings.HasPrefix(strings.ToLower(a.MimeType), "image/") && a.Path != "" {
			if b, err := store.ReadFile(a.Path); err == nil && len(b) <= 10*1024*1024 {
				blocks = append(blocks, map[string]any{
					"type":     "image",
					"mimeType": a.MimeType,
					"data":     base64.StdEncoding.EncodeToString(b),
				})
				continue
			}
		}
		if a.Path != "" {
			blocks = append(blocks, map[string]any{
				"type":     "resource_link",
				"name":     a.Name,
				"uri":      "file://" + a.Path,
				"mimeType": a.MimeType,
			})
		}
	}
	return blocks
}

func (p *ACPProvider) handleACPPermission(ctx context.Context, r *stdiorpc.Request, req TurnRequest) {
	var params struct {
		ToolCall struct {
			ToolCallID string         `json:"toolCallId"`
			Title      string         `json:"title"`
			RawInput   map[string]any `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(r.Params, &params)
	decision := protocol.PermissionAllowOnce
	if req.AskPermission != nil {
		d, err := req.AskPermission(ctx, protocol.SessionPermissionRequest{
			ToolName:    params.ToolCall.Title,
			Description: params.ToolCall.Title,
			Input:       params.ToolCall.RawInput,
		})
		if err == nil {
			decision = d
		} else {
			decision = protocol.PermissionDeny
		}
	}
	chosen := ""
	for _, opt := range params.Options {
		switch decision {
		case protocol.PermissionAllowAlways:
			if strings.Contains(opt.Kind, "allow_always") || strings.Contains(opt.OptionID, "always") {
				chosen = opt.OptionID
			}
		case protocol.PermissionAllowOnce:
			if strings.Contains(opt.Kind, "allow") {
				chosen = opt.OptionID
			}
		case protocol.PermissionDeny:
			if strings.Contains(opt.Kind, "reject") || strings.Contains(opt.Kind, "deny") {
				chosen = opt.OptionID
			}
		}
		if chosen != "" {
			break
		}
	}
	var outcome map[string]any
	if decision == protocol.PermissionDeny && chosen == "" {
		outcome = map[string]any{"outcome": "cancelled"}
	} else {
		if chosen == "" && len(params.Options) > 0 {
			chosen = params.Options[0].OptionID
		}
		outcome = map[string]any{"outcome": "selected", "optionId": chosen}
	}
	_ = r.Reply(map[string]any{"outcome": outcome}, nil)
}

func (p *ACPProvider) runStreamingCLITurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args = append(append([]string(nil), args...), appendAttachmentsToPrompt(req.Prompt, req.Attachments))

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	cmd.Env = env
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	lines := stdiorpc.NewLineReader(stdout)
	for raw := range lines.Lines() {
		line := string(raw)
		var ev map[string]any
		if err := json.Unmarshal(raw, &ev); err == nil {
			if txt, ok := ev["text"].(string); ok && txt != "" {
				sink.OnAssistantDelta(txt)
				result.LastText += txt
				continue
			}
			if delta, ok := ev["delta"].(string); ok && delta != "" {
				sink.OnAssistantDelta(delta)
				result.LastText += delta
				continue
			}
		}
		if strings.TrimSpace(line) != "" {
			sink.OnAssistantDelta(line + "\n")
			result.LastText += line + "\n"
		}
	}
	if readErr := lines.Err(); readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return result, fmt.Errorf("reading %s output: %w", p.spec.Label, readErr)
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, errors.New(msg)
	}
	return result, nil
}

func (p *ACPProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
