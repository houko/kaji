//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/yldm/kaji/pkg/protocol"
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
	// ToolCall rewrites a vendor's tool call into the name and detail Kaji shows; nil keeps the generic mapping (see acp_transformers.go).
	ToolCall func(call ACPToolCall, previous *ACPToolCall) (string, *protocol.ToolCallDetail)
	// Notification handles a vendor notification the ACP client does not know and reports whether it did.
	Notification func(method string, params json.RawMessage, sink EventSink) bool
}

// ACPProvider runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) coding agent subprocess,
// falling back to line-streaming CLI mode when the provider is not configured for ACP/RPC.
type ACPProvider struct {
	spec ACPProviderSpec
	conf protocol.ProviderUserConf

	cmdMu        sync.Mutex
	lastCommands []protocol.SlashCommand
}

func NewACPProvider(spec ACPProviderSpec, conf protocol.ProviderUserConf) *ACPProvider {
	if spec.Source == "" {
		spec.Source = "builtin"
	}
	return &ACPProvider{spec: spec, conf: conf}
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
	env = LaunchOverride{Env: l.Env}.environ(extra)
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

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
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
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}
	trackHarness(cmd, req.AgentID)
	defer untrackHarness(cmd)

	var (
		writeMu   sync.Mutex
		nextID    atomic.Int64
		pendingMu sync.Mutex
		pending   = make(map[string]chan rpcEnvelope)
		result    TurnResult
		seenTools = make(map[string]bool)
		stateMu   sync.Mutex
		state     acpSessionState
		usage     protocol.AgentUsage
		toolCalls = make(map[string]*ACPToolCall)
		mcpNames  = sortedKeys(req.McpServers)
	)
	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = stdin.Write(append(b, '\n'))
		return err
	}
	call := func(method string, params any) (json.RawMessage, error) {
		id := nextID.Add(1)
		idKey := fmt.Sprintf("%d", id)
		ch := make(chan rpcEnvelope, 1)
		pendingMu.Lock()
		pending[idKey] = ch
		pendingMu.Unlock()
		defer func() {
			pendingMu.Lock()
			delete(pending, idKey)
			pendingMu.Unlock()
		}()
		if err := sendJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		}); err != nil {
			return nil, err
		}
		select {
		case resp, ok := <-ch:
			if !ok {
				return nil, io.EOF
			}
			if resp.Error != nil {
				return nil, fmt.Errorf("acp %s: %s", method, resp.Error.Message)
			}
			return resp.Result, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	terminals := newACPTerminals(req.Cwd, env, sendJSON)
	defer terminals.closeAll()

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer func() {
			pendingMu.Lock()
			for k, ch := range pending {
				close(ch)
				delete(pending, k)
			}
			pendingMu.Unlock()
		}()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var msg rpcEnvelope
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				continue
			}
			// Response to one of our RPC requests
			if msg.Method == "" && len(msg.ID) > 0 {
				key := strings.Trim(string(msg.ID), `"`)
				pendingMu.Lock()
				ch := pending[key]
				pendingMu.Unlock()
				if ch != nil {
					ch <- msg
				}
				continue
			}
			// Server-initiated notification or RPC request
			switch msg.Method {
			case "session/update":
				p.handleACPUpdate(msg.Params, sink, &result, seenTools, toolCalls, mcpNames)
				p.handleACPSessionUpdate(msg.Params, sink, &stateMu, &state, &usage)
			case "session/request_permission":
				go p.handleACPPermission(ctx, msg.ID, msg.Params, req, sendJSON)
			case "fs/read_text_file":
				go p.handleACPReadTextFile(msg.ID, msg.Params, req.Cwd, sendJSON)
			case "fs/write_text_file":
				go p.handleACPWriteTextFile(msg.ID, msg.Params, req.Cwd, sendJSON)
			case "terminal/create", "terminal/output", "terminal/wait_for_exit", "terminal/kill", "terminal/release":
				go terminals.handle(msg.Method, msg.ID, msg.Params)
			default:
				if len(msg.ID) == 0 && p.spec.Notification != nil && p.spec.Notification(msg.Method, msg.Params, sink) {
					continue
				}
				if len(msg.ID) > 0 {
					_ = sendJSON(map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"error":   map[string]any{"code": -32601, "message": "method not supported: " + msg.Method},
					})
				}
			}
		}
	}()

	// 1. Initialize ACP handshake
	if _, err := call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": acpClientCapabilities(req.Options),
		"clientInfo":         map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		<-readDone
		_ = cmd.Wait()
		return result, err
	}

	mcpList := buildACPMcpServers(req.McpServers)
	if v, set := optionBool(req.Options, "supportsMcpServers"); set && !v {
		mcpList = []any{}
	}

	// 2. Open or resume ACP session
	sessionID := ""
	if req.Resume != nil && req.Resume.SessionID != "" {
		if raw, err := call("session/load", map[string]any{
			"sessionId":  req.Resume.SessionID,
			"cwd":        req.Cwd,
			"mcpServers": mcpList,
		}); err == nil {
			sessionID = req.Resume.SessionID
			stateMu.Lock()
			state = parseACPSessionState(p.spec.ID, raw)
			stateMu.Unlock()
		}
	}
	if sessionID == "" {
		raw, err := call("session/new", map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": mcpList,
		})
		if err != nil {
			_ = stdin.Close()
			_ = cmd.Process.Kill()
			<-readDone
			_ = cmd.Wait()
			return result, err
		}
		var newResp struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(raw, &newResp)
		sessionID = newResp.SessionID
		stateMu.Lock()
		state = parseACPSessionState(p.spec.ID, raw)
		stateMu.Unlock()
	}
	if sessionID != "" {
		result.Persistence = &protocol.AgentPersistenceHandle{Provider: p.spec.ID, SessionID: sessionID}
	}

	// Apply mode, model and thinking level through the session's own modes, models and config options.
	if sessionID != "" {
		stateMu.Lock()
		snapshot := state
		stateMu.Unlock()
		for _, step := range acpSelectionCalls(&snapshot, sessionID, req) {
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
	promptBlocks := buildACPPromptBlocks(req)
	promptParams := map[string]any{
		"sessionId": sessionID,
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
	if promptErr != nil && ctx.Err() != nil && sessionID != "" {
		_ = sendJSON(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/cancel",
			"params":  map[string]any{"sessionId": sessionID},
		})
	}
	_ = stdin.Close()
	<-readDone
	waitErr := cmd.Wait()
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
		if p.spec.ToolCall != nil {
			prev := toolCalls[callID]
			call := mergeACPToolCall(u, prev)
			call.MCPServers = mcpNames
			toolCalls[callID] = &call
			if n, d := p.spec.ToolCall(call, prev); d != nil {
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
	return target, nil
}

func (p *ACPProvider) handleACPReadTextFile(id json.RawMessage, raw json.RawMessage, cwd string, sendJSON func(any) error) {
	var params struct {
		Path  string `json:"path"`
		Line  int    `json:"line,omitempty"`
		Limit int    `json:"limit,omitempty"`
	}
	_ = json.Unmarshal(raw, &params)
	target, err := resolveACPPath(cwd, params.Path)
	if err != nil {
		_ = sendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32602, "message": err.Error()}})
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		_ = sendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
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
	_ = sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"content": content},
	})
}

func (p *ACPProvider) handleACPWriteTextFile(id json.RawMessage, raw json.RawMessage, cwd string, sendJSON func(any) error) {
	var params struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	_ = json.Unmarshal(raw, &params)
	target, err := resolveACPPath(cwd, params.Path)
	if err != nil {
		_ = sendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32602, "message": err.Error()}})
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		_ = sendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
		return
	}
	if err := os.WriteFile(target, []byte(params.Content), 0o644); err != nil {
		_ = sendJSON(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": err.Error()}})
		return
	}
	_ = sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{},
	})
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

func buildACPPromptBlocks(req TurnRequest) []map[string]any {
	var blocks []map[string]any
	if req.SystemPrompt != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": "<system-instructions>\n" + req.SystemPrompt + "\n</system-instructions>",
		})
	}
	blocks = append(blocks, map[string]any{
		"type": "text",
		"text": req.Prompt,
	})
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
			if b, err := os.ReadFile(a.Path); err == nil && len(b) <= 10*1024*1024 {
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

func (p *ACPProvider) handleACPPermission(ctx context.Context, id json.RawMessage, raw json.RawMessage, req TurnRequest, sendJSON func(any) error) {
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
	_ = json.Unmarshal(raw, &params)
	decision := protocol.PermissionAllowOnce
	if req.AskPermission != nil {
		d, err := req.AskPermission(ctx, protocol.AgentPermissionRequest{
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
	_ = sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{"outcome": outcome},
	})
}

func (p *ACPProvider) runStreamingCLITurn(ctx context.Context, bin string, args, env []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args = append(append([]string(nil), args...), req.Prompt)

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
	trackHarness(cmd, req.AgentID)
	defer untrackHarness(cmd)

	var result TurnResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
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
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, errors.New(msg)
	}
	return result, nil
}

func (p *ACPProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
