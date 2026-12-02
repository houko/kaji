//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yldm/kaji/pkg/protocol"
)

// ClaudeProvider invokes the local `claude` CLI in stream-json mode and scans ~/.claude/projects sessions.
type ClaudeProvider struct {
	conf     protocol.ProviderUserConf
	sessions claudeSessionStore
}

func NewClaudeProvider(conf protocol.ProviderUserConf) *ClaudeProvider {
	return &ClaudeProvider{conf: conf}
}

func (c *ClaudeProvider) ID() string { return "claude" }

func (c *ClaudeProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
	}
}

func (c *ClaudeProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(c.conf.BinaryPath, "claude")
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	thinking := []protocol.AgentSelectOption{
		{ID: "low", Label: "Low"},
		{ID: "medium", Label: "Medium", IsDefault: true},
		{ID: "high", Label: "High"},
		{ID: "max", Label: "Max"},
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       "claude",
		Label:          "Claude Code",
		Description:    "Anthropic Claude Code CLI agent",
		DocsURL:        "https://docs.anthropic.com/en/docs/claude-code",
		InstallCommand: "npm install -g @anthropic-ai/claude-code",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models: []protocol.AgentModelDefinition{
			{Provider: "claude", ID: "claude-opus-4-6", Label: "Claude Opus 4.6", IsSelectable: true, ContextWindowMaxTokens: 200000, ThinkingOptions: thinking, DefaultThinkingOptionID: "medium"},
			{Provider: "claude", ID: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6", IsDefault: true, IsSelectable: true, ContextWindowMaxTokens: 200000, ThinkingOptions: thinking, DefaultThinkingOptionID: "medium"},
			{Provider: "claude", ID: "claude-haiku-4-5", Label: "Claude Haiku 4.5", IsSelectable: true, ContextWindowMaxTokens: 200000},
		},
	}
}

func (c *ClaudeProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, ok := lookupBinary(c.conf.BinaryPath, "claude")
	if !ok {
		return TurnResult{}, errors.New("claude CLI not found on PATH; install Claude Code or choose another provider")
	}

	if req.AskPermission != nil || req.AskQuestion != nil {
		// Interactive turns run on a long-lived per-agent process so background shells and backgrounded subagents survive the turn.
		// A session can exit or idle out between acquire and the turn starting; acquire a fresh one once in that case.
		for attempt := 0; ; attempt++ {
			sess, err := c.acquireSession(bin, req)
			if err != nil {
				return TurnResult{}, err
			}
			res, err := sess.runTurn(ctx, req, sink)
			if errors.Is(err, errClaudeSessionGone) && attempt == 0 {
				continue
			}
			return res, err
		}
	}
	return c.runOneShotStreamJSON(ctx, bin, req, sink)
}

func (c *ClaudeProvider) runOneShotStreamJSON(ctx context.Context, bin string, req TurnRequest, sink EventSink) (TurnResult, error) {
	prompt := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	args := []string{"-p", prompt, "--output-format", "stream-json", "--verbose"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "--effort", req.ThinkingOption)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	if req.Resume != nil && req.Resume.SessionID != "" {
		args = append(args, "--resume", req.Resume.SessionID)
	}
	if len(req.McpServers) > 0 {
		if tmpFile, err := writeTempMCPConfig(req.McpServers); err == nil {
			defer os.Remove(tmpFile)
			args = append(args, "--mcp-config", tmpFile)
		}
	}
	switch req.Mode {
	case "plan":
		args = append(args, "--permission-mode", "plan")
	case "full-access":
		args = append(args, "--permission-mode", "bypassPermissions")
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf

	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start claude: %w", err)
	}

	var result TurnResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if sid, _ := ev["session_id"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "claude", SessionID: sid}
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "assistant":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				btype, _ := block["type"].(string)
				switch btype {
				case "thinking":
					if t, _ := block["thinking"].(string); t != "" {
						sink.OnReasoningDelta(t)
					}
				case "text":
					if t, _ := block["text"].(string); t != "" {
						sink.OnAssistantDelta(t)
						result.LastText += t
					}
				case "tool_use":
					id, _ := block["id"].(string)
					name, _ := block["name"].(string)
					input, _ := block["input"].(map[string]any)
					sink.OnToolCallStart(id, name, normalizeToolDetail(name, input))
				}
			}
		case "user":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				if block["type"] == "tool_result" {
					callID, _ := block["tool_use_id"].(string)
					isErr, _ := block["is_error"].(bool)
					outText := stringifyToolContent(block["content"])
					status := protocol.ToolCallCompleted
					if isErr {
						status = protocol.ToolCallFailed
					}
					sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{
						Type:   protocol.ToolDetailPlainText,
						Output: outText,
					})
				}
			}
		case "result":
			if cost, ok := ev["total_cost_usd"].(float64); ok {
				u := protocol.AgentUsage{TotalCostUSD: cost}
				if usageMap, ok := ev["usage"].(map[string]any); ok {
					if v, ok := usageMap["input_tokens"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := usageMap["output_tokens"].(float64); ok {
						u.OutputTokens = int(v)
					}
				}
				result.Usage = &u
				sink.OnUsage(u)
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("claude exited with error: %s", msg)
	}
	return result, nil
}

// runInteractiveStreamJSON bridges Claude Code's bidirectional stream-json control protocol
// (--input-format stream-json --output-format stream-json --permission-prompt-tool stdio),
// enabling live permission approval, AskUserQuestion forms, and ExitPlanMode plan approval cards.
func (c *ClaudeProvider) runInteractiveStreamJSON(ctx context.Context, bin string, req TurnRequest, sink EventSink) (TurnResult, error) {
	prompt := appendAttachmentsToPrompt(req.Prompt, req.Attachments)
	args := []string{"--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-prompt-tool", "stdio"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "--effort", req.ThinkingOption)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	if req.Resume != nil && req.Resume.SessionID != "" {
		args = append(args, "--resume", req.Resume.SessionID)
	}
	if len(req.McpServers) > 0 {
		if tmpFile, err := writeTempMCPConfig(req.McpServers); err == nil {
			defer os.Remove(tmpFile)
			args = append(args, "--mcp-config", tmpFile)
		}
	}
	switch req.Mode {
	case "plan":
		args = append(args, "--permission-mode", "plan")
	case "full-access":
		args = append(args, "--permission-mode", "bypassPermissions")
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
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
		return TurnResult{}, fmt.Errorf("start claude interactive: %w", err)
	}

	writeLine := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = stdin.Write(append(b, '\n'))
	}

	// Send the initial user turn message in stream-json format.
	writeLine(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": prompt,
		},
	})

	var result TurnResult
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if sid, _ := ev["session_id"].(string); sid != "" {
			result.Persistence = &protocol.AgentPersistenceHandle{Provider: "claude", SessionID: sid}
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "control_request":
			reqID, _ := ev["request_id"].(string)
			creq, _ := ev["request"].(map[string]any)
			subtype, _ := creq["subtype"].(string)
			if subtype == "can_use_tool" {
				toolName, _ := creq["tool_name"].(string)
				inputMap, _ := creq["input"].(map[string]any)
				c.handleClaudeControlTool(ctx, reqID, toolName, inputMap, req, writeLine)
			}
		case "assistant":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				btype, _ := block["type"].(string)
				switch btype {
				case "thinking":
					if t, _ := block["thinking"].(string); t != "" {
						sink.OnReasoningDelta(t)
					}
				case "text":
					if t, _ := block["text"].(string); t != "" {
						sink.OnAssistantDelta(t)
						result.LastText += t
					}
				case "tool_use":
					id, _ := block["id"].(string)
					name, _ := block["name"].(string)
					input, _ := block["input"].(map[string]any)
					sink.OnToolCallStart(id, name, normalizeToolDetail(name, input))
				}
			}
		case "user":
			msg, _ := ev["message"].(map[string]any)
			content, _ := msg["content"].([]any)
			for _, blockAny := range content {
				block, _ := blockAny.(map[string]any)
				if block["type"] == "tool_result" {
					callID, _ := block["tool_use_id"].(string)
					isErr, _ := block["is_error"].(bool)
					outText := stringifyToolContent(block["content"])
					status := protocol.ToolCallCompleted
					if isErr {
						status = protocol.ToolCallFailed
					}
					sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{
						Type:   protocol.ToolDetailPlainText,
						Output: outText,
					})
				}
			}
		case "result":
			if cost, ok := ev["total_cost_usd"].(float64); ok {
				u := protocol.AgentUsage{TotalCostUSD: cost}
				if usageMap, ok := ev["usage"].(map[string]any); ok {
					if v, ok := usageMap["input_tokens"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := usageMap["output_tokens"].(float64); ok {
						u.OutputTokens = int(v)
					}
				}
				result.Usage = &u
				sink.OnUsage(u)
			}
			_ = stdin.Close()
		}
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("claude exited with error: %s", msg)
	}
	return result, nil
}

func (c *ClaudeProvider) handleClaudeControlTool(
	ctx context.Context,
	reqID, toolName string,
	input map[string]any,
	req TurnRequest,
	writeLine func(any),
) {
	replyAllow := func(updatedInput map[string]any) {
		if updatedInput == nil {
			updatedInput = input
		}
		writeLine(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response": map[string]any{
					"behavior":     "allow",
					"updatedInput": updatedInput,
				},
			},
		})
	}
	replyDenyWith := func(reason string, interrupt bool) {
		resp := map[string]any{
			"behavior": "deny",
			"message":  reason,
		}
		if interrupt {
			resp["interrupt"] = true
		}
		writeLine(map[string]any{
			"type": "control_response",
			"response": map[string]any{
				"subtype":    "success",
				"request_id": reqID,
				"response":   resp,
			},
		})
	}
	replyDeny := func(reason string) { replyDenyWith(reason, false) }

	// Structured AskUserQuestion -> QuestionFormCard
	if toolName == "AskUserQuestion" && req.AskQuestion != nil {
		var items []protocol.AgentQuestionItem
		if rawQs, ok := input["questions"].([]any); ok {
			for _, rq := range rawQs {
				m, _ := rq.(map[string]any)
				qi := protocol.AgentQuestionItem{
					Header:      firstString(m, "header"),
					Question:    firstString(m, "question"),
					MultiSelect: boolField(m, "multiSelect"),
				}
				if opts, ok := m["options"].([]any); ok {
					for _, ro := range opts {
						om, _ := ro.(map[string]any)
						qi.Options = append(qi.Options, protocol.AgentQuestionOption{
							Label:       firstString(om, "label"),
							Description: firstString(om, "description"),
						})
					}
				}
				items = append(items, qi)
			}
		}
		ans, err := req.AskQuestion(ctx, protocol.AgentQuestionRequest{
			AgentID:   req.AgentID,
			Kind:      "question",
			Title:     "Claude needs your input",
			Questions: items,
		})
		if err != nil {
			replyDeny("User canceled question")
			return
		}
		updated := make(map[string]any, len(input)+1)
		for k, v := range input {
			updated[k] = v
		}
		updated["answers"] = ans.Answers
		replyAllow(updated)
		return
	}

	// ExitPlanMode -> PlanApprovalCard
	if toolName == "ExitPlanMode" && req.AskQuestion != nil {
		planText := firstString(input, "plan", "summary")
		ans, err := req.AskQuestion(ctx, protocol.AgentQuestionRequest{
			AgentID:  req.AgentID,
			Kind:     "plan",
			Title:    "Review & Approve Plan",
			PlanText: planText,
		})
		if err != nil || !ans.Approved {
			fb := strings.TrimSpace(ans.Feedback)
			if fb == "" {
				fb = "User requested plan changes"
			}
			replyDeny(fb)
			return
		}
		replyAllow(input)
		return
	}

	// Standard tool permission check
	if req.AskPermission != nil || req.AskPermissionResponse != nil {
		resp, err := req.AskPermissionDetailed(ctx, protocol.AgentPermissionRequest{
			ID:          reqID,
			AgentID:     req.AgentID,
			ToolName:    toolName,
			Title:       toolName,
			Command:     firstString(input, "command"),
			FilePath:    firstString(input, "file_path", "path"),
			Description: firstString(input, "description", "command", "file_path"),
			Input:       input,
		})
		if err != nil || resp.Decision == protocol.PermissionDeny {
			reason := strings.TrimSpace(resp.Message)
			if reason == "" {
				reason = "Permission denied by user"
			}
			replyDenyWith(reason, resp.Interrupt)
			return
		}
		if len(resp.UpdatedInput) > 0 {
			replyAllow(resp.UpdatedInput)
			return
		}
	}
	replyAllow(input)
}

func boolField(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

func (c *ClaudeProvider) ListSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".claude", "projects")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil
	}
	var out []protocol.ProviderSessionSummary
	for _, dir := range entries {
		if !dir.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			sid := strings.TrimSuffix(f.Name(), ".jsonl")
			fullPath := filepath.Join(root, dir.Name(), f.Name())
			sessionCwd, title := readClaudeSessionMeta(fullPath)
			if sessionCwd == "" {
				sessionCwd = strings.ReplaceAll(dir.Name(), "-", string(filepath.Separator))
			}
			if cwd != "" && filepath.Clean(sessionCwd) != filepath.Clean(cwd) {
				continue
			}
			if title == "" {
				title = "Claude session " + sid[:min(8, len(sid))]
			}
			out = append(out, protocol.ProviderSessionSummary{
				Provider:  "claude",
				SessionID: sid,
				Cwd:       sessionCwd,
				Title:     title,
				UpdatedAt: info.ModTime().UTC(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if len(out) > 30 {
		out = out[:30]
	}
	return out, nil
}

func readClaudeSessionMeta(path string) (cwd string, title string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 32*1024), 512*1024)
	for lines := 0; lines < 25 && sc.Scan(); lines++ {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			continue
		}
		if cwd == "" {
			if c, _ := row["cwd"].(string); c != "" {
				cwd = c
			}
		}
		if title == "" {
			if typ, _ := row["type"].(string); typ == "user" {
				if msg, ok := row["message"].(map[string]any); ok {
					txt := strings.TrimSpace(stringifyToolContent(msg["content"]))
					if txt != "" {
						if len(txt) > 72 {
							txt = txt[:72] + "…"
						}
						title = txt
					}
				}
			}
		}
		if cwd != "" && title != "" {
			break
		}
	}
	return cwd, title
}

func normalizeToolDetail(name string, input map[string]any) *protocol.ToolCallDetail {
	low := strings.ToLower(name)
	d := &protocol.ToolCallDetail{RawInput: input}
	switch {
	case low == "task" || low == "agent":
		// Claude's Task/Agent tool and OpenCode's task tool launch a provider subagent; the caller fills SubAgentID with the tool call id.
		d.Type = protocol.ToolDetailSubAgent
		d.Description = firstString(input, "description")
		d.Content = firstString(input, "prompt")
	case strings.Contains(low, "bash") || strings.Contains(low, "shell") || strings.Contains(low, "exec") || strings.Contains(low, "command"):
		d.Type = protocol.ToolDetailShell
		d.Command, _ = input["command"].(string)
		d.Description, _ = input["description"].(string)
	case strings.Contains(low, "read") || strings.Contains(low, "view"):
		d.Type = protocol.ToolDetailRead
		d.FilePath = firstString(input, "file_path", "path")
	case strings.Contains(low, "edit") || strings.Contains(low, "replace"):
		d.Type = protocol.ToolDetailEdit
		d.FilePath = firstString(input, "file_path", "path")
		d.OldString, _ = input["old_string"].(string)
		d.NewString, _ = input["new_string"].(string)
	case strings.Contains(low, "write") || strings.Contains(low, "create"):
		d.Type = protocol.ToolDetailWrite
		d.FilePath = firstString(input, "file_path", "path")
		d.Content, _ = input["content"].(string)
	case strings.Contains(low, "grep") || strings.Contains(low, "glob") || strings.Contains(low, "search"):
		d.Type = protocol.ToolDetailSearch
		d.Query = firstString(input, "pattern", "query")
		d.FilePath = firstString(input, "path")
	case strings.Contains(low, "fetch") || strings.Contains(low, "web"):
		d.Type = protocol.ToolDetailFetch
		d.URL = firstString(input, "url", "query")
	default:
		d.Type = protocol.ToolDetailUnknown
	}
	return d
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func stringifyToolContent(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func writeTempMCPConfig(servers map[string]protocol.McpServerConfig) (string, error) {
	f, err := os.CreateTemp("", "kaji-mcp-*.json")
	if err != nil {
		return "", err
	}
	payload := map[string]any{"mcpServers": servers}
	b, err := json.Marshal(payload)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
