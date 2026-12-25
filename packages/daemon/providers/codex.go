//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CodexProvider wraps OpenAI's Codex CLI using the bidirectional `codex app-server`
// JSON-RPC 2.0 protocol (with interactive command/file approvals and user input
// questions) and falls back cleanly to `codex exec --json` when needed.
type CodexProvider struct {
	conf protocol.ProviderUserConf
}

func NewCodexProvider(conf protocol.ProviderUserConf) *CodexProvider {
	return &CodexProvider{conf: conf}
}

func (c *CodexProvider) ID() string { return "codex" }

func (c *CodexProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsRewindConversation: true,
		SupportsRewindBoth:         true,
		SupportsCompaction:         true,
	}
}

var defaultCodexEffortOptions = []protocol.AgentSelectOption{
	{ID: "low", Label: "Low"},
	{ID: "medium", Label: "Medium", IsDefault: true},
	{ID: "high", Label: "High"},
}

var defaultCodexModels = []protocol.AgentModelDefinition{
	{Provider: "codex", ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra", IsDefault: true, IsSelectable: true, ThinkingOptions: defaultCodexEffortOptions, DefaultThinkingOptionID: "medium"},
	{Provider: "codex", ID: "gpt-6-luna", Label: "GPT-6-Luna", IsSelectable: true, ThinkingOptions: defaultCodexEffortOptions, DefaultThinkingOptionID: "medium"},
}

func (c *CodexProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(c.conf.BinaryPath, "codex")
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       "codex",
		Label:          "Codex",
		Description:    "OpenAI Codex CLI coding agent (app-server JSON-RPC + exec fallback)",
		DocsURL:        "https://github.com/openai/codex",
		InstallCommand: "npm install -g @openai/codex",
		Source:         "builtin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "default",
		Modes:          defaultModes(),
		Models:         defaultCodexModels,
		Controls:       codexControls(nil, true),
	}
}

func (c *CodexProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(c.conf.BinaryPath, "codex")
	if !ok {
		return TurnResult{}, errors.New("codex CLI not found on PATH; install Codex or choose another provider")
	}

	// Prefer the interactive `codex app-server` JSON-RPC transport unless explicitly disabled.
	if strings.ToLower(strings.TrimSpace(os.Getenv("KAJI_CODEX_TRANSPORT"))) != "exec" {
		res, fallback, err := c.runAppServerTurn(ctx, bin, prefix, req, sink, nil)
		// EveryAPI's launcher failing (signed out, no route) would only fail the same way again; report what it said.
		if !fallback || everyAPITool(req.Launch.Command) != "" {
			return res, err
		}
	}
	return c.runExecTurn(ctx, bin, prefix, req, sink)
}

type codexRPCMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// runAppServerTurn drives `codex app-server` over bidirectional stdio JSON-RPC 2.0, supporting interactive command/file approval dialogs and request_user_input forms. A non-nil compact compacts the resumed thread with thread/compact/start instead of starting a turn. Returns fallback=true only if startup/initialize failed before any turn work began.
func (c *CodexProvider) runAppServerTurn(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink, compact *CompactRequest) (TurnResult, bool, error) {
	cmd := exec.CommandContext(ctx, bin, append(prefix, "app-server")...)
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return TurnResult{}, true, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, true, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	cmd.WaitDelay = harnessExitGrace

	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, true, err
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	// nextID numbers the item ids Kaji makes up for requests that carry none.
	var nextID atomic.Int64
	var conn *stdiorpc.Conn
	callRPC := func(callCtx context.Context, method string, params any) (json.RawMessage, error) {
		res, err := conn.Call(callCtx, method, params)
		// An error answer keeps its code, so a compaction can tell an app-server that lacks thread/compact/start (codexCompactThread).
		var rpcErr *stdiorpc.Error
		if errors.As(err, &rpcErr) {
			return nil, &codexRPCError{method: method, code: int(rpcErr.Code), message: rpcErr.Message}
		}
		return res, err
	}

	var result TurnResult
	var lastText strings.Builder
	var resMu sync.Mutex
	var threadID string
	var turnID string
	seenTools := make(map[string]bool)
	turnDone := make(chan error, 1)

	signalDone := func(err error) {
		select {
		case turnDone <- err:
		default:
		}
	}

	handleServerRequest := func(msg *stdiorpc.Request) {
		reply := func(res any) {
			_ = msg.Reply(res, nil)
		}
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)

		switch msg.Method {
		case "item/commandExecution/requestApproval":
			itemID := firstString(params, "approvalId", "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-cmd-%d", nextID.Add(1))
			}
			cmdStr := firstString(params, "command")
			reason := firstString(params, "reason")
			title := "Run command"
			if cmdStr != "" {
				title = "Run command: " + cmdStr
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          "permission-" + itemID,
				SessionID:   req.SessionID,
				ToolName:    "CodexBash",
				Title:       title,
				Description: reason,
				Command:     cmdStr,
				Input:       params,
				CreatedAt:   time.Now().UTC(),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			reply(map[string]any{"decision": codexPermissionDecision(decision)})

		case "item/fileChange/requestApproval":
			itemID := firstString(params, "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-file-%d", nextID.Add(1))
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          "permission-" + itemID,
				SessionID:   req.SessionID,
				ToolName:    "CodexFileChange",
				Title:       "Apply file changes",
				Description: firstString(params, "reason"),
				FilePath:    firstString(params, "filePath", "path"),
				Input:       params,
				CreatedAt:   time.Now().UTC(),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			reply(map[string]any{"decision": codexPermissionDecision(decision)})

		case "item/tool/requestUserInput", "tool/requestUserInput":
			itemID := firstString(params, "itemId")
			if itemID == "" {
				itemID = fmt.Sprintf("codex-q-%d", nextID.Add(1))
			}
			qReq := protocol.SessionQuestionRequest{
				ID:        "question-" + itemID,
				SessionID: req.SessionID,
				Kind:      "question",
				Title:     "Question from Codex",
				CreatedAt: time.Now().UTC(),
			}
			var qIDs []string
			if rawQs, ok := params["questions"].([]any); ok {
				for idx, rawQ := range rawQs {
					qm, ok := rawQ.(map[string]any)
					if !ok {
						continue
					}
					qid := firstString(qm, "id")
					if qid == "" {
						qid = fmt.Sprintf("q-%d", idx+1)
					}
					qIDs = append(qIDs, qid)
					field := protocol.SessionQuestionItem{
						Header:   firstString(qm, "header"),
						Question: firstString(qm, "question"),
					}
					if field.Header == "" {
						field.Header = qid
					}
					if opts, ok := qm["options"].([]any); ok {
						for _, rawOpt := range opts {
							if om, ok := rawOpt.(map[string]any); ok {
								field.Options = append(field.Options, protocol.SessionQuestionOption{
									Label:       firstString(om, "label"),
									Description: firstString(om, "description"),
								})
							}
						}
					}
					qReq.Questions = append(qReq.Questions, field)
				}
			}
			if req.AskQuestion == nil {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			ans, err := req.AskQuestion(ctx, qReq)
			if err != nil || !ans.Approved {
				reply(map[string]any{"answers": map[string]any{}})
				return
			}
			mapped := make(map[string]any, len(qReq.Questions))
			note := questionNote(qReq.Questions, ans.Answers)
			noted := note == ""
			for idx, f := range qReq.Questions {
				qid := qIDs[idx]
				val := ans.Answers[qid]
				if val == "" {
					val = ans.Answers[f.Header]
				}
				if val == "" {
					val = ans.Answers[f.Question]
				}
				if val == "" {
					val = ans.Feedback
				}
				if val == "" {
					val, noted = note, true
				}
				said := []string{val}
				if !noted && idx == len(qReq.Questions)-1 {
					said = append(said, note)
				}
				if val != "" {
					mapped[qid] = map[string]any{"answers": said}
				}
			}
			reply(map[string]any{"answers": mapped})

		case "mcpServer/elicitation/request":
			serverName := firstString(params, "serverName")
			// Auto-accept in full-access mode and for Kaji's own built-in MCP server
			// (which already enforces Kaji's guardrails and read-only role filters).
			if req.Mode == "full-access" || serverName == "kaji" {
				reply(map[string]any{"action": "accept", "content": map[string]any{}, "_meta": nil})
				return
			}
			permReq := protocol.SessionPermissionRequest{
				ID:          fmt.Sprintf("codex-mcp-%d", nextID.Add(1)),
				SessionID:   req.SessionID,
				ToolName:    "CodexMcpElicitation",
				Title:       "MCP request: " + serverName,
				Description: firstString(params, "message"),
				Input:       params,
				CreatedAt:   time.Now().UTC(),
			}
			var decision protocol.PermissionDecision = protocol.PermissionAllowOnce
			if req.AskPermission != nil {
				if d, err := req.AskPermission(ctx, permReq); err == nil {
					decision = d
				} else {
					decision = protocol.PermissionDeny
				}
			}
			if decision == protocol.PermissionAllowOnce || decision == protocol.PermissionAllowAlways {
				reply(map[string]any{"action": "accept", "content": map[string]any{}, "_meta": nil})
			} else {
				reply(map[string]any{"action": "decline", "content": nil, "_meta": nil})
			}

		default:
			reply(map[string]any{})
		}
	}

	handleNotification := func(msg *stdiorpc.Request) {
		// Fast zero-reflection path for high-frequency token streaming deltas.
		switch msg.Method {
		case "item/agentMessage/delta":
			if delta, ok := fastExtractCodexDelta(msg.Params); ok {
				if delta != "" {
					sink.OnAssistantDelta(delta)
					resMu.Lock()
					lastText.WriteString(delta)
					resMu.Unlock()
				}
				return
			}
		case "item/reasoning/summaryTextDelta":
			if delta, ok := fastExtractCodexDelta(msg.Params); ok {
				if delta != "" {
					sink.OnReasoningDelta(delta)
				}
				return
			}
		}
		var params map[string]any
		_ = json.Unmarshal(msg.Params, &params)
		switch msg.Method {
		case "thread/started":
			if th, ok := params["thread"].(map[string]any); ok {
				if tid := firstString(th, "id"); tid != "" {
					resMu.Lock()
					threadID = tid
					result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: tid}
					resMu.Unlock()
				}
			}
		case "turn/started":
			if tn, ok := params["turn"].(map[string]any); ok {
				if id := firstString(tn, "id"); id != "" {
					resMu.Lock()
					turnID = id
					resMu.Unlock()
				}
			}
		case "item/agentMessage/delta":
			if delta := firstString(params, "delta", "text"); delta != "" {
				sink.OnAssistantDelta(delta)
				resMu.Lock()
				lastText.WriteString(delta)
				resMu.Unlock()
			}
		case "item/reasoning/summaryTextDelta":
			if delta := firstString(params, "delta", "text"); delta != "" {
				sink.OnReasoningDelta(delta)
			}
		case "item/started", "item/completed":
			item, _ := params["item"].(map[string]any)
			if item == nil {
				return
			}
			itype := strings.ToLower(firstString(item, "type"))
			id := firstString(item, "id")
			if id == "" {
				id = fmt.Sprintf("codex-item-%d", nextID.Add(1))
			}
			switch itype {
			case "commandexecution", "command_execution":
				detail := &protocol.ToolCallDetail{
					Type:    protocol.ToolDetailShell,
					Command: firstString(item, "command"),
					Output:  firstString(item, "aggregatedOutput", "aggregated_output", "output"),
				}
				if code, ok := item["exitCode"].(float64); ok {
					ec := int(code)
					detail.ExitCode = &ec
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, "shell", detail)
				}
				if msg.Method == "item/completed" {
					st := protocol.ToolCallCompleted
					if detail.ExitCode != nil && *detail.ExitCode != 0 {
						st = protocol.ToolCallFailed
					}
					sink.OnToolCallUpdate(id, st, detail)
				}
			case "filechange", "file_change":
				detail := &protocol.ToolCallDetail{
					Type:        protocol.ToolDetailEdit,
					FilePath:    firstString(item, "filePath", "path"),
					Description: firstString(item, "description", "summary"),
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, "edit", detail)
				}
				if msg.Method == "item/completed" {
					sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, detail)
				}
			case "contextcompaction":
				// A compaction settles when its item completes; some Codex builds report it only through thread/compacted.
				if compact != nil && msg.Method == "item/completed" {
					signalDone(nil)
				}
			case "agentmessage", "agent_message":
				if msg.Method == "item/completed" {
					if txt := firstString(item, "text"); txt != "" {
						resMu.Lock()
						already := lastText.Len() > 0
						if !already {
							lastText.WriteString(txt)
						}
						resMu.Unlock()
						if !already {
							sink.OnAssistantDelta(txt)
						}
					}
				}
			}
		case "turn/plan/updated":
			if planItems, ok := params["plan"].([]any); ok {
				var todos []protocol.TodoItem
				for idx, raw := range planItems {
					if m, ok := raw.(map[string]any); ok {
						todos = append(todos, protocol.TodoItem{
							ID:      fmt.Sprintf("plan-%d", idx+1),
							Content: firstString(m, "step", "text", "content"),
							Status:  firstString(m, "status"),
						})
					}
				}
				if len(todos) > 0 {
					sink.OnTodos(todos)
				}
			}
		case "account/rateLimits/updated":
			if obs, ok := readCodexRateLimitUsage(params["rateLimits"]); ok {
				observeUsage(sink, obs)
			}
		case "thread/compacted":
			if compact != nil {
				signalDone(nil)
			}
		case "thread/tokenUsage/updated":
			u := protocol.SessionUsage{}
			if tu, ok := params["tokenUsage"].(map[string]any); ok {
				// The last request's total is what the thread holds in the model's context window.
				if window, ok := tu["modelContextWindow"].(float64); ok && window > 0 {
					u.ContextWindowMaxTokens = int(window)
					if last, ok := tu["last"].(map[string]any); ok {
						if v, ok := last["totalTokens"].(float64); ok {
							u.ContextWindowUsed = int(v)
						}
					}
				}
				if last, ok := tu["last"].(map[string]any); ok {
					if v, ok := last["inputTokens"].(float64); ok {
						u.InputTokens = int(v)
					}
					if v, ok := last["outputTokens"].(float64); ok {
						u.OutputTokens = int(v)
					}
					if v, ok := last["cachedInputTokens"].(float64); ok {
						u.CachedInputTokens = int(v)
					}
				}
			}
			if u.InputTokens > 0 || u.OutputTokens > 0 || u.ContextWindowMaxTokens > 0 {
				resMu.Lock()
				result.Usage = &u
				resMu.Unlock()
				sink.OnUsage(u)
			}
		case "turn/completed":
			if tn, ok := params["turn"].(map[string]any); ok {
				if st := firstString(tn, "status"); st == "failed" {
					if err := codexTurnError(tn["error"]); err != nil {
						signalDone(err)
						return
					}
				}
			}
			signalDone(nil)
		case "error":
			if willRetry, _ := params["willRetry"].(bool); willRetry {
				// Codex retries this request itself; the turn has not failed.
				break
			}
			if em := firstString(params, "message"); em != "" {
				signalDone(errors.New(em))
			} else if err := codexTurnError(params["error"]); err != nil {
				signalDone(err)
			}
		}
	}

	// Notifications are handled in order on the read goroutine; server requests wait on the user, so each replies from its own goroutine.
	conn = stdiorpc.New(stdin, stdout, stdiorpc.Options{Name: "codex app-server", StringIDs: true, Handle: func(r *stdiorpc.Request) {
		if r.Notif {
			handleNotification(r)
			return
		}
		go handleServerRequest(r)
	}})
	go func() {
		<-conn.Drained()
		if err := conn.Err(); err != nil {
			signalDone(err)
			return
		}
		signalDone(io.EOF)
	}()
	exitError := func(err error) error {
		return harnessExitError(ctx, "codex app-server", err, cmd, conn.Drained(), &stderrBuf)
	}

	// 1. Handshake (`initialize` + `initialized`). If this fails, fall back cleanly to `codex exec`.
	initTimeout := 8 * time.Second
	routed := everyAPITool(req.Launch.Command) != ""
	if routed {
		// EveryAPI fetches its model catalog before it starts Codex.
		initTimeout = 30 * time.Second
	}
	initCtx, cancelInit := context.WithTimeout(ctx, initTimeout)
	defer cancelInit()
	if _, err := callRPC(initCtx, "initialize", map[string]any{
		"clientInfo": map[string]any{"name": "kaji", "version": "0.1.0"},
	}); err != nil {
		return TurnResult{}, true, exitError(err)
	}
	_ = conn.Notify("initialized", nil)

	// 2. Start or resume thread. Auto keeps default's on-request approvals in the workspace-write sandbox, so approval requests reach Kaji's auto review.
	approvalPolicy := "on-request"
	sandbox := "workspace-write"
	switch req.Mode {
	case "plan":
		sandbox = "read-only"
	case "full-access":
		approvalPolicy = "never"
		sandbox = "danger-full-access"
	}

	threadConfig := codexThreadConfig(req)
	// Kaji MCP servers share the thread "config" object with the profile/provider overrides, so merge them instead of letting one replace the other.
	if mcpConfig := codexMcpConfig(req.McpServers); mcpConfig != nil {
		if threadConfig == nil {
			threadConfig = map[string]any{}
		}
		for k, v := range mcpConfig {
			threadConfig[k] = v
		}
	}
	instructions := codexDeveloperInstructions(ctx, callRPC, req)
	var threadRaw json.RawMessage
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		resumeParams := map[string]any{
			"threadId":       req.Resume.ProviderSessionID,
			"cwd":            req.Cwd,
			"approvalPolicy": approvalPolicy,
			"sandbox":        sandbox,
		}
		if req.Model != "" {
			resumeParams["model"] = req.Model
		}
		if threadConfig != nil {
			resumeParams["config"] = threadConfig
		}
		if instructions != "" {
			resumeParams["developerInstructions"] = instructions
		}
		threadRaw, err = callRPC(ctx, "thread/resume", resumeParams)
	} else {
		params := map[string]any{
			"cwd":            req.Cwd,
			"approvalPolicy": approvalPolicy,
			"sandbox":        sandbox,
		}
		if threadConfig != nil {
			params["config"] = threadConfig
		}
		if req.Model != "" {
			params["model"] = req.Model
		}
		if instructions != "" {
			params["developerInstructions"] = instructions
		}
		threadRaw, err = callRPC(ctx, "thread/start", params)
	}
	if err != nil {
		return TurnResult{}, false, exitError(err)
	}
	var threadResp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(threadRaw, &threadResp)
	tid := threadResp.Thread.ID
	if tid == "" {
		tid = threadResp.ThreadID
	}
	if tid != "" {
		resMu.Lock()
		threadID = tid
		result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: tid}
		resMu.Unlock()
	}

	if compact != nil {
		res, fallback, err := codexCompactThread(ctx, callRPC, threadID, turnDone, &result, &resMu)
		return res, fallback, exitError(err)
	}

	// 3. Build turn input (text + localImage attachments) and start turn.
	turnParams := map[string]any{
		"threadId": threadID,
		"input":    codexTurnInput(req),
	}
	if req.ThinkingOption != "" {
		turnParams["effort"] = req.ThinkingOption
	}
	if tier := optionString(req.Options, "service_tier"); tier != "" {
		turnParams["serviceTier"] = tier
	}
	if planMode, set := optionBool(req.Options, "plan_mode"); set {
		if modesRaw, err := callRPC(ctx, "collaborationMode/list", map[string]any{}); err == nil {
			if mode := codexCollaborationMode(modesRaw, planMode, req); mode != nil {
				turnParams["collaborationMode"] = mode
			}
		}
	}
	turnRaw, err := callRPC(ctx, "turn/start", turnParams)
	if err != nil {
		return result, false, exitError(err)
	}
	var turnResp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(turnRaw, &turnResp)
	if turnResp.Turn.ID != "" {
		resMu.Lock()
		turnID = turnResp.Turn.ID
		resMu.Unlock()
	}

	// 3b. Forward mid-turn steer messages over JSON-RPC `turn/steer` while the turn is running.
	steerStop, steerDone := make(chan struct{}), make(chan struct{})
	// endSteering returns once no message is on its way any more, so the result names every one that did not arrive.
	endSteering := func() {
		close(steerStop)
		<-steerDone
	}
	undelivered := func(text string) {
		resMu.Lock()
		result.Undelivered = append(result.Undelivered, text)
		resMu.Unlock()
	}
	if req.SteerCh == nil {
		close(steerDone)
	} else {
		go func() {
			defer close(steerDone)
			for {
				select {
				case <-steerStop:
					return
				case <-ctx.Done():
					return
				case steerText, ok := <-req.SteerCh:
					if !ok {
						return
					}
					steerText = strings.TrimSpace(steerText)
					if steerText == "" {
						continue
					}
					resMu.Lock()
					tidCopy, turnCopy := threadID, turnID
					resMu.Unlock()
					if tidCopy == "" {
						undelivered(steerText)
						continue
					}
					steerParams := map[string]any{
						"threadId": tidCopy,
						"input":    []map[string]any{{"type": "text", "text": steerText}},
					}
					if turnCopy != "" {
						steerParams["expectedTurnId"] = turnCopy
					}
					sctx, scancel := context.WithTimeout(ctx, 5*time.Second)
					_, err := callRPC(sctx, "turn/steer", steerParams)
					scancel()
					if err != nil {
						undelivered(steerText)
					}
				}
			}
		}()
	}

	// 4. Wait for turn completion or context cancellation (sending turn/interrupt).
	select {
	case err := <-turnDone:
		endSteering()
		resMu.Lock()
		result.LastText = lastText.String()
		out := result
		resMu.Unlock()
		// A turn that completed was signaled before the output ended, so an app-server that is gone here left its turn unfinished, even one that had begun to answer.
		return out, false, exitError(err)
	case <-ctx.Done():
		endSteering()
		resMu.Lock()
		tidCopy, turnCopy := threadID, turnID
		result.LastText = lastText.String()
		out := result
		resMu.Unlock()
		if tidCopy != "" && turnCopy != "" {
			intCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = callRPC(intCtx, "turn/interrupt", map[string]any{
				"threadId": tidCopy,
				"turnId":   turnCopy,
			})
			cancel()
		}
		return out, false, ctx.Err()
	}
}

// codexTurnInput is the input of a turn: the prompt with the files it names, then its pictures. Pictures sent alone go without a text item, as models refuse an empty one.
func codexTurnInput(req TurnRequest) []map[string]any {
	var nonImage []protocol.SessionAttachment
	var images []map[string]any
	for _, a := range req.Attachments {
		if strings.HasPrefix(strings.ToLower(a.MimeType), "image/") && a.Path != "" {
			images = append(images, map[string]any{"type": "localImage", "path": a.Path})
		} else {
			nonImage = append(nonImage, a)
		}
	}
	text := appendAttachmentsToPrompt(req.Prompt, nonImage)
	if text == "" && len(images) > 0 {
		return images
	}
	return append([]map[string]any{{"type": "text", "text": text}}, images...)
}

// codexDeveloperInstructions returns what a thread is told besides Codex's own instructions, or "" to leave the thread as configured. Kaji's instructions go here and not into baseInstructions, which would replace the ones Codex works by. The parameter replaces developer_instructions from the user's config.toml, so those come first. A resumed thread needs them too: Codex writes them into the conversation again after it compacts it.
func codexDeveloperInstructions(ctx context.Context, call func(context.Context, string, any) (json.RawMessage, error), req TurnRequest) string {
	if strings.TrimSpace(req.SystemPrompt) == "" {
		return ""
	}
	var resp struct {
		Config struct {
			DeveloperInstructions string `json:"developer_instructions"`
		} `json:"config"`
	}
	// An app-server that cannot read its configuration still gets Kaji's instructions.
	if raw, err := call(ctx, "config/read", map[string]any{"cwd": req.Cwd, "includeLayers": false}); err == nil {
		_ = json.Unmarshal(raw, &resp)
	}
	return strings.TrimSpace(resp.Config.DeveloperInstructions + "\n\n" + req.SystemPrompt)
}

// fastExtractCodexDelta extracts the "delta" (preferred) or "text" string field from a
// Codex app-server delta notification JSON object without reflection or map allocations.
func fastExtractCodexDelta(raw []byte) (string, bool) {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return "", false
	}
	i = skipJSONWS(raw, i+1)
	var deltaVal, textVal string
	var hasDelta, hasText bool
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, ok := scanSimpleJSONString(raw, i)
		if !ok {
			return "", false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return "", false
		}
		i = skipJSONWS(raw, i+1)
		switch string(raw[kStart:kEnd]) {
		case "delta":
			if i < len(raw) && raw[i] == '"' {
				s, vnext, vok := readFastJSONString(raw, i)
				if !vok {
					return "", false
				}
				deltaVal = s
				hasDelta = true
				i = vnext
			} else {
				var sok bool
				i, sok = skipJSONValue(raw, i, 0)
				if !sok {
					return "", false
				}
			}
		case "text":
			if i < len(raw) && raw[i] == '"' {
				s, vnext, vok := readFastJSONString(raw, i)
				if !vok {
					return "", false
				}
				textVal = s
				hasText = true
				i = vnext
			} else {
				var sok bool
				i, sok = skipJSONValue(raw, i, 0)
				if !sok {
					return "", false
				}
			}
		default:
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return "", false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return "", false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return "", false
		}
	}
	if i >= len(raw) || raw[i] != '}' || skipJSONWS(raw, i+1) != len(raw) {
		return "", false
	}
	if hasDelta && deltaVal != "" {
		return deltaVal, true
	}
	if hasText {
		return textVal, true
	}
	return "", true
}

// codexPermissionDecision is Codex's word for a decision. "Always" is sent as a single approval, since Kaji itself remembers it for the session and the user can take it back there.
func codexPermissionDecision(decision protocol.PermissionDecision) string {
	switch decision {
	case protocol.PermissionAllowOnce, protocol.PermissionAllowAlways:
		return "accept"
	default:
		return "decline"
	}
}

func (c *CodexProvider) runExecTurn(ctx context.Context, bin string, prefix []string, req TurnRequest, sink EventSink) (TurnResult, error) {
	args := append(prefix, "exec", "--json")
	args = append(args, codexExecConfigArgs(req)...)
	if req.Model != "" {
		args = append(args, "-m", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", req.ThinkingOption))
	}
	args = append(args, codexMcpConfigArgs(req.McpServers)...)
	switch req.Mode {
	case "plan":
		args = append(args, "--sandbox", "read-only")
	case "full-access":
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	}
	var nonImageAttachments []protocol.SessionAttachment
	for _, a := range req.Attachments {
		if strings.HasPrefix(strings.ToLower(a.MimeType), "image/") && a.Path != "" {
			args = append(args, "-i", a.Path)
		} else {
			nonImageAttachments = append(nonImageAttachments, a)
		}
	}
	prompt := appendAttachmentsToPrompt(req.Prompt, nonImageAttachments)
	if prompt == "" {
		// The CLI always sends its prompt argument as text, so pictures sent alone are named in it.
		prompt = appendAttachmentsToPrompt("", req.Attachments)
	}
	if req.SystemPrompt != "" {
		prompt = "<system-instructions>\n" + req.SystemPrompt + "\n</system-instructions>\n\n" + prompt
	}
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		args = append(args, "resume", req.Resume.ProviderSessionID, prompt)
	} else {
		args = append(args, prompt)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return TurnResult{}, err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	applyLaunch(cmd, req)
	if err := cmd.Start(); err != nil {
		return TurnResult{}, fmt.Errorf("start codex: %w", err)
	}
	trackHarness(cmd, req.SessionID)
	defer untrackHarness(cmd)

	var result TurnResult
	seenTools := make(map[string]bool)
	lines := stdiorpc.NewLineReader(stdout)
	var lastText strings.Builder
	// EveryAPI prints a banner on stdout before Codex starts.
	banner := everyAPITool(req.Launch.Command) != ""
	for raw := range lines.Lines() {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			continue
		}
		var ev map[string]any
		err := json.Unmarshal(trimmed, &ev)
		if err != nil && banner {
			continue
		}
		banner = false
		if err != nil {
			line := string(trimmed)
			sink.OnAssistantDelta(line + "\n")
			lastText.WriteString(line)
			lastText.WriteByte('\n')
			continue
		}
		if tid, _ := ev["thread_id"].(string); tid != "" {
			result.Persistence = &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: tid}
		}
		typ, _ := ev["type"].(string)
		switch typ {
		case "item.completed", "item.updated", "item.started":
			item, _ := ev["item"].(map[string]any)
			itype, _ := item["type"].(string)
			id, _ := item["id"].(string)
			switch itype {
			case "reasoning":
				if txt, _ := item["text"].(string); txt != "" && typ == "item.completed" {
					sink.OnReasoningDelta(txt)
				}
			case "agent_message":
				if txt, _ := item["text"].(string); txt != "" && typ == "item.completed" {
					sink.OnAssistantDelta(txt)
					lastText.Reset()
					lastText.WriteString(txt)
				}
			case "command_execution":
				cmdStr, _ := item["command"].(string)
				outStr, _ := item["aggregated_output"].(string)
				detail := &protocol.ToolCallDetail{
					Type:    protocol.ToolDetailShell,
					Command: cmdStr,
					Output:  outStr,
				}
				if code, ok := item["exit_code"].(float64); ok {
					ec := int(code)
					detail.ExitCode = &ec
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, "shell", detail)
				}
				if typ == "item.completed" {
					st := protocol.ToolCallCompleted
					if detail.ExitCode != nil && *detail.ExitCode != 0 {
						st = protocol.ToolCallFailed
					}
					sink.OnToolCallUpdate(id, st, detail)
				}
			case "file_change":
				changes, _ := item["changes"].([]any)
				var paths []string
				for _, ch := range changes {
					if m, ok := ch.(map[string]any); ok {
						if p, _ := m["path"].(string); p != "" {
							paths = append(paths, p)
						}
					}
				}
				detail := &protocol.ToolCallDetail{
					Type:        protocol.ToolDetailEdit,
					FilePath:    strings.Join(paths, ", "),
					Description: fmt.Sprintf("Modified %d file(s)", len(paths)),
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, "edit", detail)
				}
				if typ == "item.completed" {
					sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, detail)
				}
			case "mcp_tool_call", "web_search":
				name, _ := item["tool"].(string)
				if name == "" {
					name = itype
				}
				detail := &protocol.ToolCallDetail{
					Type:  protocol.ToolDetailFetch,
					Query: firstString(item, "query", "tool"),
				}
				if !seenTools[id] {
					seenTools[id] = true
					sink.OnToolCallStart(id, name, detail)
				}
				if typ == "item.completed" {
					sink.OnToolCallUpdate(id, protocol.ToolCallCompleted, detail)
				}
			case "todo_list":
				if items, ok := item["items"].([]any); ok {
					var todos []protocol.TodoItem
					for idx, rawItem := range items {
						if m, ok := rawItem.(map[string]any); ok {
							txt, _ := m["text"].(string)
							done, _ := m["completed"].(bool)
							st := "pending"
							if done {
								st = "completed"
							}
							todos = append(todos, protocol.TodoItem{ID: fmt.Sprintf("todo-%d", idx), Content: txt, Status: st})
						}
					}
					if len(todos) > 0 {
						sink.OnTodos(todos)
					}
				}
			}
		case "turn.completed":
			if u, ok := ev["usage"].(map[string]any); ok {
				usage := protocol.SessionUsage{}
				if v, ok := u["input_tokens"].(float64); ok {
					usage.InputTokens = int(v)
				}
				if v, ok := u["output_tokens"].(float64); ok {
					usage.OutputTokens = int(v)
				}
				result.Usage = &usage
				sink.OnUsage(usage)
			}
		}
	}
	result.LastText = lastText.String()
	if readErr := lines.Err(); readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return result, fmt.Errorf("reading codex output: %w", readErr)
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return result, fmt.Errorf("codex exited with error: %s", msg)
	}
	return result, nil
}

func (c *CodexProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".codex", "sessions")
	var out []protocol.ProviderSessionSummary
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		sid := strings.TrimSuffix(d.Name(), ".jsonl")
		sessCwd := readCodexSessionCwd(path)
		if cwd != "" && sessCwd != "" && filepath.Clean(sessCwd) != filepath.Clean(cwd) {
			return nil
		}
		out = append(out, protocol.ProviderSessionSummary{
			Provider:          "codex",
			ProviderSessionID: sid,
			Cwd:               sessCwd,
			Title:             "Codex " + sid[:min(14, len(sid))],
			UpdatedAt:         info.ModTime().UTC(),
		})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if len(out) > 30 {
		out = out[:30]
	}
	return out, nil
}

func readCodexSessionCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 32*1024), 256*1024)
	for i := 0; i < 10 && sc.Scan(); i++ {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			continue
		}
		if c, _ := row["cwd"].(string); c != "" {
			return c
		}
		if payload, ok := row["payload"].(map[string]any); ok {
			if c, _ := payload["cwd"].(string); c != "" {
				return c
			}
		}
	}
	return ""
}
