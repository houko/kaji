//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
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
}

// ACPProvider runs an Agent Client Protocol (JSON-RPC 2.0 over stdio) coding agent subprocess,
// falling back to line-streaming CLI mode when the provider is not configured for ACP/RPC.
type ACPProvider struct {
	spec ACPProviderSpec
	conf protocol.ProviderUserConf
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

func (p *ACPProvider) usesJSONRPC() bool {
	for _, a := range p.spec.Args {
		low := strings.ToLower(a)
		if strings.Contains(low, "acp") || low == "rpc" || strings.Contains(low, "stdio") {
			return true
		}
	}
	return false
}

func (p *ACPProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, ok := lookupBinary(p.conf.BinaryPath, p.spec.Command)
	if !ok {
		return TurnResult{}, fmt.Errorf("%s CLI (%s) not found on PATH", p.spec.Label, p.spec.Command)
	}
	if p.usesJSONRPC() {
		return p.runACPTurn(ctx, bin, req, sink)
	}
	return p.runStreamingCLITurn(ctx, bin, req, sink)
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

func (p *ACPProvider) runACPTurn(ctx context.Context, bin string, req TurnRequest, sink EventSink) (TurnResult, error) {
	cmd := exec.CommandContext(ctx, bin, p.spec.Args...)
	cmd.Dir = req.Cwd
	if len(p.spec.Env) > 0 {
		env := os.Environ()
		for k, v := range p.spec.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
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
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}

	var (
		writeMu   sync.Mutex
		nextID    atomic.Int64
		pendingMu sync.Mutex
		pending   = make(map[string]chan rpcEnvelope)
		result    TurnResult
		seenTools = make(map[string]bool)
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
			// Server-initiated notification or permission request
			switch msg.Method {
			case "session/update":
				p.handleACPUpdate(msg.Params, sink, &result, seenTools)
			case "session/request_permission":
				go p.handleACPPermission(ctx, msg.ID, msg.Params, req, sendJSON)
			}
		}
	}()

	// 1. Initialize ACP handshake
	if _, err := call("initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs": map[string]any{"readTextFile": true, "writeTextFile": true},
		},
		"clientInfo": map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		<-readDone
		_ = cmd.Wait()
		return result, err
	}

	// 2. Open or resume ACP session
	sessionID := ""
	if req.Resume != nil && req.Resume.SessionID != "" {
		sessionID = req.Resume.SessionID
	} else {
		raw, err := call("session/new", map[string]any{
			"cwd":        req.Cwd,
			"mcpServers": []any{},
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
	}
	if sessionID != "" {
		result.Persistence = &protocol.AgentPersistenceHandle{Provider: p.spec.ID, SessionID: sessionID}
	}

	// 3. Send prompt turn
	promptParams := map[string]any{
		"sessionId": sessionID,
		"prompt": []map[string]any{
			{"type": "text", "text": req.Prompt},
		},
	}
	if req.Model != "" {
		promptParams["model"] = req.Model
	}
	if req.Mode != "" {
		promptParams["mode"] = req.Mode
	}
	_, promptErr := call("session/prompt", promptParams)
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

func (p *ACPProvider) handleACPUpdate(raw json.RawMessage, sink EventSink, result *TurnResult, seenTools map[string]bool) {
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
		if !seenTools[callID] {
			seenTools[callID] = true
			sink.OnToolCallStart(callID, title, detail)
		}
		switch statusStr {
		case "completed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, detail)
		case "failed":
			sink.OnToolCallUpdate(callID, protocol.ToolCallFailed, detail)
		}
	}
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

func (p *ACPProvider) runStreamingCLITurn(ctx context.Context, bin string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args := append([]string(nil), p.spec.Args...)
	args = append(args, req.Prompt)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	if len(p.spec.Env) > 0 {
		env := os.Environ()
		for k, v := range p.spec.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return TurnResult{}, err
	}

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
