//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rpcEnvelope is any JSON-RPC 2.0 frame, as the fake ACP and Codex servers in these tests read them.
type rpcEnvelope struct {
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

type recordingSink struct {
	mu        sync.Mutex
	reasoning string
	assistant string
	tools     map[string]protocol.ToolCallStatus
	todos     []protocol.TodoItem
	notices   []string
	usage     *protocol.SessionUsage
	observed  []usage.Observation
}

func newRecordingSink() *recordingSink {
	return &recordingSink{tools: make(map[string]protocol.ToolCallStatus)}
}

func (s *recordingSink) OnReasoningDelta(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reasoning += text
}

func (s *recordingSink) OnAssistantDelta(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.assistant += text
}

func (s *recordingSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[callID] = protocol.ToolCallRunning
}

func (s *recordingSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[callID] = status
}

func (s *recordingSink) OnTodos(todos []protocol.TodoItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.todos = append([]protocol.TodoItem(nil), todos...)
}

func (s *recordingSink) OnNotice(severity, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, severity+":"+text)
}

func (s *recordingSink) OnUsageObserved(obs usage.Observation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observed = append(s.observed, obs)
}

func (s *recordingSink) OnUsage(usage protocol.SessionUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := usage
	s.usage = &u
}

// TestHelperProcess emulates real CLI subprocesses for ACP, Pi RPC, Claude, Codex, and OpenCode 2.
func TestHelperProcess(t *testing.T) {
	mode := os.Getenv("KAJI_PROVIDER_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "acp":
		runFakeACPServer()
	case "pi":
		runFakePiRPCServer()
	case "claude":
		runFakeClaudeCLI()
	case "codex":
		runFakeCodexCLI()
	case "acp-rich":
		runFakeRichACPServer()
	case "acp-auth":
		runFakeAuthACPServer()
	case "acp-large":
		runFakeLargeACPServer()
	case "codex-catalog":
		runFakeCodexCatalogServer()
	case "codex-app-server":
		runFakeCodexAppServer(false)
	case "codex-app-server-steer":
		runFakeCodexAppServer(true)
	case "codex-app-server-instructions":
		runFakeCodexInstructionsServer()
	case "opencode-v2":
		runFakeOpenCode2()
	case "muse":
		runFakeMuseServe()
	case "omp":
		runFakeOMPServer()
	}
	os.Exit(0)
}

func writeHelperWrapper(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-"+mode+".sh")
	body := fmt.Sprintf("#!/bin/sh\nexport KAJI_PROVIDER_HELPER_MODE=%s\nexec %q -test.run=TestHelperProcess -- \"$@\"\n", mode, exe)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}
	return script
}

func runFakeACPServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	providerSessionID := "acp-sess-1"
	var pendingPromptID json.RawMessage
	readDone := false
	writeDone := false
	permDone := false

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg rpcEnvelope
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method == "" && len(msg.ID) > 0 {
			key := strings.Trim(string(msg.ID), `"`)
			switch key {
			case "fs-read-1":
				var r struct {
					Content string `json:"content"`
				}
				_ = json.Unmarshal(msg.Result, &r)
				readDone = strings.Contains(r.Content, "line2")
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "fs-write-1",
					"method":  "fs/write_text_file",
					"params":  map[string]any{"path": "out.txt", "content": "written-by-acp"},
				})
			case "fs-write-1":
				writeDone = msg.Error == nil
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"toolCall": map[string]any{"toolCallId": "tc-1", "title": "run tests"},
						"options":  []map[string]any{{"optionId": "always", "kind": "allow_always"}, {"optionId": "once", "kind": "allow_once"}, {"optionId": "no", "kind": "reject_once"}},
					},
				})
			case "perm-1":
				var r struct {
					Outcome struct {
						OptionID string `json:"optionId"`
					} `json:"outcome"`
				}
				_ = json.Unmarshal(msg.Result, &r)
				permDone = r.Outcome.OptionID == "once"
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"update": map[string]any{
							"sessionUpdate": "agent_thought_chunk",
							"content":       map[string]any{"text": "thinking acp"},
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    "tc-1",
							"title":         "bash",
							"status":        "completed",
							"rawOutput":     "ok",
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"update": map[string]any{
							"sessionUpdate": "plan",
							"entries":       []map[string]any{{"content": "verify fs", "status": "completed"}},
						},
					},
				})
				reply := fmt.Sprintf("acp-ok read=%v write=%v perm=%v", readDone, writeDone, permDone)
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"update": map[string]any{
							"sessionUpdate": "agent_message_chunk",
							"content":       map[string]any{"text": reply},
						},
					},
				})
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      pendingPromptID,
					"result":  map[string]any{"stopReason": "end_turn"},
				})
			}
			continue
		}

		switch msg.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": providerSessionID}})
		case "session/load":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/set_mode", "session/set_config_option":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
		case "session/prompt":
			pendingPromptID = msg.ID
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      "fs-read-1",
				"method":  "fs/read_text_file",
				"params":  map[string]any{"path": "input.txt", "line": 2, "limit": 1},
			})
		}
	}
}

func runFakePiRPCServer() {
	// The stats count the session's earlier turns too.
	tokens := map[string]any{"input": 2000, "output": 600, "cacheRead": 700, "cacheWrite": 0}
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req map[string]any
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		id, _ := req["id"].(string)
		typ, _ := req["type"].(string)
		switch typ {
		case "get_state":
			_ = enc.Encode(map[string]any{
				"id": id, "type": "response", "command": "get_state", "success": true,
				"data": map[string]any{"sessionId": "pi-sess-42", "sessionFile": "/tmp/pi-42.jsonl", "model": map[string]any{"provider": "anthropic", "id": "claude-x"}},
			})
		case "get_available_models":
			_ = enc.Encode(map[string]any{
				"id": id, "type": "response", "command": typ, "success": true,
				"data": map[string]any{"models": []map[string]any{
					{"provider": "anthropic", "id": "claude-x", "name": "Claude X", "reasoning": true, "thinkingLevelMap": map[string]any{"off": nil, "xhigh": "xhigh"}, "contextWindow": 200000},
					{"provider": "openai", "id": "gpt-y", "name": "GPT Y", "reasoning": false},
				}},
			})
		case "get_commands":
			_ = enc.Encode(map[string]any{
				"id": id, "type": "response", "command": typ, "success": true,
				"data": map[string]any{"commands": []map[string]any{{"name": "compact", "description": "Compact context", "source": "extension", "input": map[string]any{"hint": "[focus]"}}}},
			})
		case "set_model", "set_thinking_level", "abort":
			_ = enc.Encode(map[string]any{"id": id, "type": "response", "command": typ, "success": true})
		case "prompt":
			tokens = map[string]any{"input": 2100, "output": 645, "cacheRead": 1500, "cacheWrite": 20}
			_ = enc.Encode(map[string]any{"id": id, "type": "response", "command": "prompt", "success": true})
			_ = enc.Encode(map[string]any{
				"type":                  "message_update",
				"assistantMessageEvent": map[string]any{"type": "thinking_delta", "delta": "pi-reasoning"},
			})
			_ = enc.Encode(map[string]any{
				"type": "tool_execution_start", "toolCallId": "pi-tc-1", "toolName": "bash", "args": map[string]any{"command": "echo hi"},
			})
			_ = enc.Encode(map[string]any{
				"type": "tool_execution_end", "toolCallId": "pi-tc-1", "toolName": "bash", "result": "hi", "isError": false,
			})
			_ = enc.Encode(map[string]any{
				"type": "extension_ui_request", "id": "ui-1", "method": "confirm", "title": "Bash", "message": "Run echo hi?",
			})
		case "extension_ui_response":
			_ = enc.Encode(map[string]any{
				"type":                  "message_update",
				"assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "pi-reply-ok"},
			})
			_ = enc.Encode(map[string]any{"type": "agent_end", "willRetry": false})
		case "get_session_stats":
			_ = enc.Encode(map[string]any{
				"id": id, "type": "response", "command": "get_session_stats", "success": true,
				"data": map[string]any{"tokens": tokens, "cost": 0.0021, "contextUsage": map[string]any{"contextWindow": 200000, "tokens": 31000}},
			})
		case "compact":
			// The context held before echoes whether the instructions arrived, so the test can see them.
			before := 1
			if req["customInstructions"] == "keep the API decisions" {
				before = 182000
			}
			_ = enc.Encode(map[string]any{"type": "compaction_start", "reason": "manual"})
			_ = enc.Encode(map[string]any{"type": "compaction_end", "reason": "manual"})
			_ = enc.Encode(map[string]any{
				"id": id, "type": "response", "command": "compact", "success": true,
				"data": map[string]any{"summary": "summary", "firstKeptEntryId": "e-9", "tokensBefore": before},
			})
		}
	}
}

func runFakeClaudeCLI() {
	joined := strings.Join(os.Args, " ")
	hasEffort := strings.Contains(joined, "--effort high")
	hasSys := strings.Contains(joined, "--append-system-prompt be-concise")
	hasMCP := strings.Contains(joined, "--mcp-config")
	profileEnv := os.Getenv("KAJI_PROFILE_PROBE")
	hasFast := strings.Contains(joined, `--settings {"fastMode":true}`)
	hasDisallowed := strings.Contains(joined, "--disallowedTools WebSearch")
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{
		"type":       "assistant",
		"session_id": "claude-sess-99",
		"message": map[string]any{
			"content": []map[string]any{
				{"type": "thinking", "thinking": "claude-thought"},
				{"type": "tool_use", "id": "cl-1", "name": "Read", "input": map[string]any{"file_path": "main.go"}},
				{"type": "text", "text": fmt.Sprintf("claude-ok effort=%v sys=%v mcp=%v env=%s fast=%v disallowed=%v", hasEffort, hasSys, hasMCP, profileEnv, hasFast, hasDisallowed)},
			},
		},
	})
	_ = enc.Encode(map[string]any{
		"type": "rate_limit_event",
		"rate_limit_info": map[string]any{
			"rateLimitType": "five_hour",
			"utilization":   0.4213,
			"resetsAt":      1800000000,
			"unifiedWindows": map[string]any{
				"seven_day": map[string]any{"utilization": 0.25, "resetsAt": 1800500000},
			},
		},
	})
	_ = enc.Encode(map[string]any{
		"type": "user",
		"message": map[string]any{
			"content": []map[string]any{
				{"type": "tool_result", "tool_use_id": "cl-1", "content": "package main", "is_error": false},
			},
		},
	})
	_ = enc.Encode(map[string]any{
		"type":           "result",
		"session_id":     "claude-sess-99",
		"total_cost_usd": 0.015,
		"usage":          map[string]any{"input_tokens": 100, "cache_creation_input_tokens": 400, "cache_read_input_tokens": 9000, "output_tokens": 200},
	})
}

func runFakeCodexCLI() {
	joined := strings.Join(os.Args, " ")
	if strings.Contains(joined, "app-server") {
		os.Exit(2)
	}
	hasResume := strings.Contains(joined, "resume codex-prev-1")
	hasEffort := strings.Contains(joined, `model_reasoning_effort="high"`)
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{"type": "thread.started", "thread_id": "codex-prev-1"})
	_ = enc.Encode(map[string]any{"type": "item.completed", "item": map[string]any{"id": "r1", "type": "reasoning", "text": "codex-thought"}})
	_ = enc.Encode(map[string]any{"type": "item.completed", "item": map[string]any{"id": "c1", "type": "command_execution", "command": "go test", "aggregated_output": "PASS", "exit_code": 0}})
	_ = enc.Encode(map[string]any{"type": "item.completed", "item": map[string]any{"id": "m1", "type": "agent_message", "text": fmt.Sprintf("codex-ok resume=%v effort=%v", hasResume, hasEffort)}})
	_ = enc.Encode(map[string]any{"type": "turn.completed", "usage": map[string]any{"input_tokens": 1300, "cached_input_tokens": 1000, "output_tokens": 90}})
}

// runFakeCodexAppServer plays a Codex app-server turn that asks for a permission and a question; with awaitSteer it completes the turn only once a turn/steer has arrived, as the client forwards steers concurrently with its replies.
func runFakeCodexAppServer(awaitSteer bool) {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	var permDecision string
	var questionAnswer string
	var steeredText string
	answered := false
	// completeTurn streams the turn's output and completes it, reflecting the permission decision, the question's answer and any steer received.
	completeTurn := func() {
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "item/reasoning/summaryTextDelta",
			"params":  map[string]any{"delta": "app-server-reasoning"},
		})
		outText := fmt.Sprintf("codex-app-ok decision=%s answer=%s", permDecision, questionAnswer)
		if steeredText != "" {
			outText += " steer=" + steeredText
		}
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "item/agentMessage/delta",
			"params":  map[string]any{"delta": outText},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "account/rateLimits/updated",
			"params": map[string]any{"rateLimits": map[string]any{
				"limitId":   "codex",
				"planType":  "pro",
				"primary":   map[string]any{"usedPercent": 37.0, "windowDurationMins": 300, "resetsAt": 1800000000},
				"secondary": map[string]any{"usedPercent": 12.0, "windowDurationMins": 10080, "resetsAt": 1800500000},
				"credits":   map[string]any{"balance": "12.50"},
			}},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "thread/tokenUsage/updated",
			"params": map[string]any{
				"tokenUsage": map[string]any{
					"last": map[string]any{"inputTokens": 410, "outputTokens": 115},
				},
			},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "turn/completed",
			"params":  map[string]any{"turn": map[string]any{"id": "turn-1", "status": "completed"}},
		})
	}
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		// Handle client replies to our server-initiated approval/question requests.
		if msg.Method == "" && len(msg.ID) > 0 {
			idStr := strings.Trim(string(msg.ID), `"`)
			var res map[string]any
			_ = json.Unmarshal(msg.Result, &res)
			switch idStr {
			case "srv-perm-1":
				permDecision, _ = res["decision"].(string)
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "srv-q-1",
					"method":  "item/tool/requestUserInput",
					"params": map[string]any{
						"itemId":   "q-item-1",
						"threadId": "codex-app-1",
						"turnId":   "turn-1",
						"questions": []map[string]any{
							{
								"id":       "target",
								"header":   "Target",
								"question": "Pick deployment target",
								"options":  []map[string]any{{"label": "Staging"}, {"label": "Production"}},
							},
						},
					},
				})
			case "srv-q-1":
				if ans, ok := res["answers"].(map[string]any); ok {
					if t, ok := ans["target"].(map[string]any); ok {
						if arr, ok := t["answers"].([]any); ok && len(arr) > 0 {
							questionAnswer, _ = arr[0].(string)
							for _, more := range arr[1:] {
								questionAnswer += fmt.Sprintf(" + %v", more)
							}
						}
					}
				}
				answered = true
				if !awaitSteer || steeredText != "" {
					completeTurn()
				}
			}
			continue
		}

		var idVal any
		_ = json.Unmarshal(msg.ID, &idVal)
		switch msg.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": idVal, "result": map[string]any{"userAgent": "codex/0.160.0"}})
		case "thread/start":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": idVal, "result": map[string]any{"thread": map[string]any{"id": "codex-app-1"}}})
		case "turn/steer":
			var sp map[string]any
			_ = json.Unmarshal(msg.Params, &sp)
			if inputs, ok := sp["input"].([]any); ok && len(inputs) > 0 {
				if m, ok := inputs[0].(map[string]any); ok {
					steeredText, _ = m["text"].(string)
				}
			}
			if strings.HasPrefix(steeredText, "refuse") {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": idVal, "error": map[string]any{"code": -32600, "message": "no active turn to steer"}})
			} else {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": idVal, "result": map[string]any{"status": "accepted"}})
			}
			if awaitSteer && answered {
				completeTurn()
			}
		case "turn/start":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": idVal, "result": map[string]any{"turn": map[string]any{"id": "turn-1"}}})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      "srv-perm-1",
				"method":  "item/commandExecution/requestApproval",
				"params": map[string]any{
					"itemId":   "cmd-1",
					"threadId": "codex-app-1",
					"turnId":   "turn-1",
					"command":  "go test ./...",
					"reason":   "Run test suite",
				},
			})
		}
	}
}

func TestACPProviderRoundTripWithFSAndPermissions(t *testing.T) {
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "input.txt"), []byte("line1\nline2\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := writeHelperWrapper(t, "acp")
	p := NewACPProvider(ACPProviderSpec{
		ID:      "cursor",
		Label:   "Cursor",
		Command: bin,
		Args:    []string{"acp"},
	}, protocol.ProviderUserConf{BinaryPath: bin})

	sink := newRecordingSink()
	askedPerm := false
	res, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd:            cwd,
		Prompt:         "check files",
		Mode:           "default",
		ThinkingOption: "high",
		McpServers:     map[string]protocol.McpServerConfig{"kaji": {URL: "http://127.0.0.1:4242/mcp/sessions"}},
		AskPermission: func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			askedPerm = true
			return protocol.PermissionAllowOnce, nil
		},
	}, sink)
	if err != nil {
		t.Fatalf("ACP RunTurn failed: %v", err)
	}
	if !askedPerm {
		t.Fatal("expected ACP permission callback to be invoked")
	}
	if !strings.Contains(sink.assistant, "acp-ok read=true write=true perm=true") {
		t.Fatalf("unexpected ACP assistant output: %q", sink.assistant)
	}
	if sink.reasoning != "thinking acp" {
		t.Fatalf("unexpected ACP reasoning: %q", sink.reasoning)
	}
	if sink.tools["tc-1"] != protocol.ToolCallCompleted {
		t.Fatalf("expected tc-1 completed, got %v", sink.tools["tc-1"])
	}
	if len(sink.todos) != 1 || sink.todos[0].Content != "verify fs" {
		t.Fatalf("expected plan todo, got %+v", sink.todos)
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "acp-sess-1" {
		t.Fatalf("expected session persistence, got %+v", res.Persistence)
	}
	written, err := os.ReadFile(filepath.Join(cwd, "out.txt"))
	if err != nil || string(written) != "written-by-acp" {
		t.Fatalf("expected fs/write_text_file output, got %q err=%v", string(written), err)
	}
}

func TestPiRPCProviderRoundTrip(t *testing.T) {
	cwd := t.TempDir()
	bin := writeHelperWrapper(t, "pi")
	p := NewPiRPCProvider(PiRPCProviderSpec{
		ID:      "pi",
		Label:   "Pi",
		Command: bin,
		Args:    []string{"--mode", "rpc"},
	}, protocol.ProviderUserConf{BinaryPath: bin})

	sink := newRecordingSink()
	askedPerm := false
	res, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd:            cwd,
		Prompt:         "hello pi",
		Model:          "anthropic/claude-sonnet-4-6",
		ThinkingOption: "high",
		AskPermission: func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			askedPerm = true
			return protocol.PermissionAllowOnce, nil
		},
	}, sink)
	if err != nil {
		t.Fatalf("PiRPC RunTurn failed: %v", err)
	}
	if !askedPerm {
		t.Fatal("expected Pi extension_ui_request permission callback")
	}
	if sink.assistant != "pi-reply-ok" {
		t.Fatalf("unexpected Pi reply: %q", sink.assistant)
	}
	if sink.reasoning != "pi-reasoning" {
		t.Fatalf("unexpected Pi reasoning: %q", sink.reasoning)
	}
	if sink.tools["pi-tc-1"] != protocol.ToolCallCompleted {
		t.Fatalf("expected pi-tc-1 completed, got %v", sink.tools["pi-tc-1"])
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "/tmp/pi-42.jsonl" {
		t.Fatalf("unexpected Pi persistence: %+v", res.Persistence)
	}
	if res.Usage == nil || res.Usage.InputTokens != 120 || res.Usage.CachedInputTokens != 800 || res.Usage.OutputTokens != 45 {
		t.Fatalf("unexpected Pi usage: %+v", res.Usage)
	}
}

func TestClaudeCodexProviders(t *testing.T) {
	cwd := t.TempDir()

	// Claude
	clBin := writeHelperWrapper(t, "claude")
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: clBin})
	clSink := newRecordingSink()
	clRes, err := cl.RunTurn(context.Background(), TurnRequest{
		Cwd:            cwd,
		Prompt:         "test claude",
		ThinkingOption: "high",
		SystemPrompt:   "be-concise",
		McpServers:     map[string]protocol.McpServerConfig{"kaji": {URL: "http://127.0.0.1:4242/mcp/sessions"}},
	}, clSink)
	if err != nil {
		t.Fatalf("Claude RunTurn failed: %v", err)
	}
	if !strings.Contains(clSink.assistant, "claude-ok effort=true sys=true mcp=true") {
		t.Fatalf("unexpected Claude output: %q", clSink.assistant)
	}
	if clRes.Usage == nil || clRes.Usage.InputTokens != 500 || clRes.Usage.CachedInputTokens != 9000 || clRes.Persistence.ProviderSessionID != "claude-sess-99" {
		t.Fatalf("unexpected Claude result: %+v", clRes)
	}

	// Codex
	cxBin := writeHelperWrapper(t, "codex")
	cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: cxBin})
	cxSink := newRecordingSink()
	cxRes, err := cx.RunTurn(context.Background(), TurnRequest{
		Cwd:            cwd,
		Prompt:         "test codex",
		ThinkingOption: "high",
		Resume:         &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: "codex-prev-1"},
	}, cxSink)
	if err != nil {
		t.Fatalf("Codex RunTurn failed: %v", err)
	}
	if !strings.Contains(cxSink.assistant, "codex-ok resume=true effort=true") {
		t.Fatalf("unexpected Codex output: %q", cxSink.assistant)
	}
	if cxRes.Usage == nil || cxRes.Usage.InputTokens != 300 || cxRes.Usage.CachedInputTokens != 1000 || cxSink.tools["c1"] != protocol.ToolCallCompleted {
		t.Fatalf("unexpected Codex result: %+v tools=%+v", cxRes, cxSink.tools)
	}
}

func TestCodexAppServerInteractiveApprovalAndQuestion(t *testing.T) {
	cwd := t.TempDir()
	bin := writeHelperWrapper(t, "codex-app-server")
	cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin})
	sink := newRecordingSink()

	askedPerm := false
	askedQ := false
	res, err := cx.RunTurn(context.Background(), TurnRequest{
		Cwd:            cwd,
		Prompt:         "deploy to staging",
		ThinkingOption: "high",
		AskPermission: func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			askedPerm = true
			if req.ToolName != "CodexBash" {
				t.Errorf("unexpected permission tool name: %q", req.ToolName)
			}
			return protocol.PermissionAllowAlways, nil
		},
		AskQuestion: func(ctx context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			askedQ = true
			return protocol.QuestionAnswerRequest{
				QuestionID: req.ID,
				Approved:   true,
				Answers:    map[string]string{"Target": "Staging"},
			}, nil
		},
	}, sink)
	if err != nil {
		t.Fatalf("Codex app-server RunTurn failed: %v", err)
	}
	if !askedPerm || !askedQ {
		t.Fatalf("expected both permission (%v) and question (%v) callbacks", askedPerm, askedQ)
	}
	if sink.assistant != "codex-app-ok decision=acceptForSession answer=Staging" {
		t.Fatalf("unexpected codex app-server output: %q", sink.assistant)
	}
	if sink.reasoning != "app-server-reasoning" {
		t.Fatalf("unexpected codex reasoning: %q", sink.reasoning)
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "codex-app-1" {
		t.Fatalf("unexpected codex persistence: %+v", res.Persistence)
	}
	if res.Usage == nil || res.Usage.InputTokens != 410 || res.Usage.OutputTokens != 115 {
		t.Fatalf("unexpected codex usage: %+v", res.Usage)
	}
}

// The text typed beside the options answers the question when none was picked, and goes with the option otherwise.
func TestCodexGetsTheTextTypedBesideAQuestion(t *testing.T) {
	p := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server")})
	for want, answers := range map[string]map[string]string{
		"only the canary":           {"Notes": "only the canary"},
		"Staging + only the canary": {"Target": "Staging", "Notes": "only the canary"},
	} {
		sink := newRecordingSink()
		_, err := p.RunTurn(context.Background(), TurnRequest{
			Cwd: t.TempDir(), Prompt: "deploy",
			AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
				return protocol.PermissionAllowOnce, nil
			},
			AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
				return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true, Answers: answers}, nil
			},
		}, sink)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(sink.assistant, " answer="+want) {
			t.Errorf("%v reached Codex as %q", answers, sink.assistant)
		}
	}
}

func TestCodexHandsBackASteerTheAppServerRefused(t *testing.T) {
	p := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server-steer")})
	steerCh := make(chan string, 1)
	steerCh <- "refuse this"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res, err := p.RunTurn(ctx, TurnRequest{
		Cwd: t.TempDir(), Prompt: "Start", SteerCh: steerCh,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionAllowOnce, nil
		},
		AskQuestion: func(context.Context, protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{}, nil
		},
	}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Undelivered, []string{"refuse this"}) {
		t.Fatalf("undelivered = %q", res.Undelivered)
	}
}

func TestCodexAppServerMidTurnSteer(t *testing.T) {
	cwd := t.TempDir()
	bin := writeHelperWrapper(t, "codex-app-server-steer")
	cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin})
	sink := newRecordingSink()
	steerCh := make(chan string, 2)

	_, err := cx.RunTurn(context.Background(), TurnRequest{
		Cwd:     cwd,
		Prompt:  "deploy to staging",
		SteerCh: steerCh,
		AskPermission: func(ctx context.Context, req protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			// Inject a mid-turn steer while the turn is actively running before replying.
			steerCh <- "use-canary-rollout"
			return protocol.PermissionAllowOnce, nil
		},
		AskQuestion: func(ctx context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{
				QuestionID: req.ID,
				Approved:   true,
				Answers:    map[string]string{"Target": "Staging"},
			}, nil
		},
	}, sink)
	if err != nil {
		t.Fatalf("Codex mid-turn steer RunTurn failed: %v", err)
	}
	if !strings.Contains(sink.assistant, "steer=use-canary-rollout") {
		t.Fatalf("expected mid-turn steer reflected in assistant output, got %q", sink.assistant)
	}
}
