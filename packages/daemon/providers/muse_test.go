//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runFakeMuseServe emulates `muse serve`: one session, one turn that streams text, asks for a shell approval and a question, then completes.
func runFakeMuseServe() {
	if len(os.Args) < 2 || !strings.Contains(strings.Join(os.Args, " "), "serve") {
		os.Exit(2)
	}
	enc := json.NewEncoder(os.Stdout)
	note := func(method string, params any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}
	reply := func(id any, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	item := func(id, kind, status string, rev int, extra map[string]any) map[string]any {
		it := map[string]any{"itemId": id, "kind": kind, "status": status, "revision": rev, "turnId": "t1"}
		for k, v := range extra {
			it[k] = v
		}
		return map[string]any{"sessionId": "muse-s1", "item": it}
	}
	resumed := false
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		switch req.Method {
		case "initialize":
			reply(req.ID, map[string]any{"schema": map[string]any{"fingerprint": msp.Fingerprint}})
		case "session/start", "session/resume":
			resumed = req.Method == "session/resume"
			reply(req.ID, map[string]any{
				"session":         map[string]any{"sessionId": "muse-s1", "modelId": "muse-large", "providerId": "meta", "approvalMode": map[string]any{"mode": "onRequest"}},
				"viewCursor":      "c1",
				"pendingRequests": []any{},
			})
		case "session/setModel", "session/setApprovalMode", "session/compact":
			reply(req.ID, map[string]any{})
		case "turn/start":
			input, _ := req.Params["input"].([]any)
			first, _ := input[0].(map[string]any)
			sys := strings.HasPrefix(first["text"].(string), "<system_instructions>")
			reply(req.ID, map[string]any{"turnId": "t1", "disposition": "started", "commandId": req.Params["commandId"]})
			note("turn/started", map[string]any{"sessionId": "muse-s1", "turnId": "t1", "commandId": req.Params["commandId"]})
			note("item/started", item("r1", "reasoning", "inProgress", 1, map[string]any{"summary": []string{"plan"}}))
			note("item/started", item("m1", "agentMessage", "inProgress", 1, map[string]any{"text": "muse-ok"}))
			text := " sys=false"
			if sys {
				text = " sys=true"
			}
			if resumed {
				text += " resumed"
			}
			note("item/delta", map[string]any{"sessionId": "muse-s1", "itemId": "m1", "field": "text", "delta": text})
			note("item/started", item("tc1", "toolCall", "inProgress", 1, map[string]any{"tool": "shell", "args": `{"command":"go test ./..."}`}))
			note("approval/requested", map[string]any{
				"sessionId":        "muse-s1",
				"approvalId":       "ap1",
				"toolName":         "shell",
				"availableChoices": []any{map[string]any{"choiceId": "allow", "decision": "approved", "label": "Allow", "scope": "once"}, map[string]any{"choiceId": "deny", "decision": "denied", "label": "Deny", "scope": "once"}},
				"subject":          map[string]any{"kind": "shell", "command": "go test ./..."},
			})
		case "approval/decide":
			reply(req.ID, map[string]any{})
			if req.Params["choiceId"] != "allow" {
				note("turn/completed", map[string]any{"sessionId": "muse-s1", "turnId": "t1", "terminal": "failed"})
				continue
			}
			note("item/completed", item("tc1", "toolCall", "completed", 2, map[string]any{"tool": "shell", "args": `{"command":"go test ./..."}`, "visibleOutput": "ok", "exitCode": 0}))
			note("userInput/requested", map[string]any{
				"sessionId":   "muse-s1",
				"userInputId": "q1",
				"toolName":    "ask_user",
				"questions": []any{map[string]any{
					"id": "q-target", "header": "Target", "question": "Where?",
					"options":   []any{map[string]any{"label": "Staging"}, map[string]any{"label": "Prod"}},
					"selection": map[string]any{"mode": "single"},
				}},
			})
		case "userInput/answer":
			reply(req.ID, map[string]any{})
			answers, _ := req.Params["answers"].([]any)
			a, _ := answers[0].(map[string]any)
			answer, ok := a["selectedLabel"].(string)
			if !ok {
				answer = fmt.Sprintf("%q", a["freeText"])
			}
			note("session/todoListChanged", map[string]any{"sessionId": "muse-s1", "viewCursor": "c2", "items": []any{map[string]any{"text": "Run tests", "status": "completed"}, map[string]any{"text": "Ship", "status": "inProgress", "activeForm": "Shipping"}}})
			// The count goes on over the session's turns.
			prompt := 120
			if resumed {
				prompt = 200
			}
			note("session/tokenUsage", map[string]any{"sessionId": "muse-s1", "cumulative": map[string]any{"promptTokens": prompt, "outputTokens": 40, "cost": map[string]any{"usd": 0.02, "partial": false}}})
			note("session/contextUsage", map[string]any{"sessionId": "muse-s1", "usedTokens": 160, "windowTokens": 200000})
			note("item/completed", item("m1", "agentMessage", "completed", 3, map[string]any{"text": "muse-ok" + strings.TrimSpace(" ") + " answer=" + answer}))
			note("turn/completed", map[string]any{"sessionId": "muse-s1", "turnId": "t1", "terminal": "completed"})
		case "usage/read":
			reply(req.ID, map[string]any{"usage": map[string]any{
				"observedAtMs": 1800000000000.0, "tier": "Pro",
				"window": map[string]any{"resetsAtMs": 1800003600000.0, "usedPercent": 33, "windowDurationMins": 300},
				"weekly": map[string]any{"resetsAtMs": 1800300000000.0, "usedPercent": 12},
			}})
		case "session/list":
			reply(req.ID, map[string]any{"nextCursor": nil, "sessions": []any{
				map[string]any{"sessionId": "muse-s1", "workspaceRoot": "/work/demo", "title": "Fix tests", "updatedAt": "2026-12-01T10:00:00Z", "modelId": "muse-large"},
				map[string]any{"sessionId": "muse-s0", "workspaceRoot": nil, "updatedAt": "2026-12-01T09:00:00Z", "modelId": nil},
			}})
		default:
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "unknown " + req.Method}})
		}
	}
}

func TestMuseProviderTurnOverMSP(t *testing.T) {
	p := NewMuseProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "muse")})
	sink := newRecordingSink()
	var perm protocol.SessionPermissionRequest
	var question protocol.SessionQuestionRequest
	req := TurnRequest{
		Cwd:          t.TempDir(),
		Prompt:       "run the tests",
		SystemPrompt: "be brief",
		Mode:         "default",
		AskPermission: func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			perm = r
			return protocol.PermissionAllowOnce, nil
		},
		AskQuestion: func(_ context.Context, r protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			question = r
			return protocol.QuestionAnswerRequest{QuestionID: r.ID, Approved: true, Answers: map[string]string{"Target": "Staging"}}, nil
		},
	}
	res, err := p.RunTurn(context.Background(), req, sink)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if sink.assistant != "muse-ok sys=true" {
		t.Fatalf("streamed text = %q", sink.assistant)
	}
	if res.LastText != "muse-ok answer=Staging" {
		t.Fatalf("last text = %q", res.LastText)
	}
	if sink.reasoning != "plan" {
		t.Fatalf("reasoning = %q", sink.reasoning)
	}
	if perm.Command != "go test ./..." || perm.ToolName != "shell" {
		t.Fatalf("unexpected permission request: %+v", perm)
	}
	if len(question.Questions) != 1 || question.Questions[0].Header != "Target" || len(question.Questions[0].Options) != 2 {
		t.Fatalf("unexpected question: %+v", question)
	}
	if sink.tools["tc1"] != protocol.ToolCallCompleted {
		t.Fatalf("tool status = %v", sink.tools)
	}
	if len(sink.todos) != 2 || sink.todos[1].Status != "in_progress" || sink.todos[1].Content != "Shipping" {
		t.Fatalf("todos = %+v", sink.todos)
	}
	if res.Usage == nil || res.Usage.InputTokens != 120 || res.Usage.TotalCostUSD != 0.02 || res.Usage.ContextWindowMaxTokens != 200000 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "muse-s1" || res.Persistence.Metadata["model"] != "muse-large" {
		t.Fatalf("persistence = %+v", res.Persistence)
	}
	if len(sink.observed) != 1 || sink.observed[0].Provider != "muse" || sink.observed[0].Plan != "Pro" || sink.observed[0].Windows[0].ID != "five_hour" {
		t.Fatalf("observed usage = %+v", sink.observed)
	}

	// Text typed beside the options is the answer when none was picked, and goes with the option otherwise.
	for want, answers := range map[string]map[string]string{
		`"only the canary"`:          {"Notes": "only the canary"},
		`"Staging\nonly the canary"`: {"Target": "Staging", "Notes": "only the canary"},
	} {
		req := req
		req.AskQuestion = func(_ context.Context, r protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{QuestionID: r.ID, Approved: true, Answers: answers}, nil
		}
		if res, err := p.RunTurn(context.Background(), req, newRecordingSink()); err != nil || res.LastText != "muse-ok answer="+want {
			t.Errorf("%v reached Muse as %q, %v", answers, res.LastText, err)
		}
	}

	// A second turn resumes the Muse session and does not repeat the system prompt.
	resumeSink := newRecordingSink()
	req.Resume = res.Persistence
	res, err = p.RunTurn(context.Background(), req, resumeSink)
	if err != nil {
		t.Fatalf("resumed RunTurn: %v", err)
	}
	if res.Usage.InputTokens != 80 || res.Usage.OutputTokens != 0 {
		t.Fatalf("usage of the second turn = %+v, want only what it added", res.Usage)
	}
	if resumeSink.assistant != "muse-ok sys=false resumed" {
		t.Fatalf("resumed text = %q", resumeSink.assistant)
	}
}

func TestMuseProviderDeniedApprovalFailsTurn(t *testing.T) {
	p := NewMuseProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "muse")})
	_, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd:    t.TempDir(),
		Prompt: "x",
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionDeny, nil
		},
	}, newRecordingSink())
	if err == nil || !strings.Contains(err.Error(), "Muse turn failed") {
		t.Fatalf("want a failed turn after a denied approval, got %v", err)
	}
}

func TestMuseProviderListSessions(t *testing.T) {
	p := NewMuseProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "muse")})
	list, err := p.ListProviderSessions(context.Background(), "/work/demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ProviderSessionID != "muse-s1" || list[0].Title != "Fix tests" || list[0].Cwd != "/work/demo" {
		t.Fatalf("sessions = %+v", list)
	}
}

func TestMuseChoiceAndModes(t *testing.T) {
	saved := msp.Choice{ChoiceID: "ap", Decision: "approvedForProject", Scope: "project"}
	session := msp.Choice{ChoiceID: "as", Decision: "approvedForSession", Scope: "session"}
	once := msp.Choice{ChoiceID: "a1", Decision: "approved", Scope: "once"}
	abort := msp.Choice{ChoiceID: "ab", Decision: "abort", Scope: "once"}
	for _, c := range []struct {
		name               string
		choices            []msp.Choice
		once, always, deny string
	}{
		{"all", []msp.Choice{saved, session, once, abort}, "a1", "a1", "ab"},
		{"no once", []msp.Choice{saved, session, abort}, "as", "as", "ab"},
		{"only saved", []msp.Choice{saved, abort}, "", "ap", "ab"},
	} {
		for d, want := range map[protocol.PermissionDecision]string{protocol.PermissionAllowOnce: c.once, protocol.PermissionAllowAlways: c.always, protocol.PermissionDeny: c.deny} {
			if got, ok := museChoice(c.choices, d); ok != (want != "") || got != want {
				t.Errorf("%s: museChoice(%s) = %q, want %q", c.name, d, got, want)
			}
		}
	}
	if museApprovalMode("full-access") != "allowAll" || museApprovalMode("promptUnmatched") != "promptUnmatched" || museApprovalMode("") != "onRequest" {
		t.Fatal("unexpected approval mode mapping")
	}
}
