//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runFakeOMPServer emulates `omp --mode rpc`: a task sub-agent, a todo tool, a bridged host tool call and an HTML form question.
func runFakeOMPServer() {
	enc := json.NewEncoder(os.Stdout)
	emit := func(v map[string]any) { _ = enc.Encode(v) }
	ok := func(id, cmd string, data any) {
		emit(map[string]any{"id": id, "type": "response", "command": cmd, "success": true, "data": data})
	}
	var hostTools []string
	var hostResult, formData string
	// The stats count the session's earlier turns too.
	input := 1000
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var req map[string]any
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		id, _ := req["id"].(string)
		switch req["type"] {
		case "get_state":
			ok(id, "get_state", map[string]any{"sessionId": "omp-1", "sessionFile": "/tmp/omp-1.jsonl"})
		case "set_subagent_subscription", "set_thinking_level", "abort":
			ok(id, req["type"].(string), nil)
		case "set_host_tools":
			tools, _ := req["tools"].([]any)
			for _, t := range tools {
				m, _ := t.(map[string]any)
				hostTools = append(hostTools, m["name"].(string))
			}
			ok(id, "set_host_tools", hostTools)
		case "get_session_stats":
			ok(id, "get_session_stats", map[string]any{"tokens": map[string]any{"input": input, "output": 5, "cacheRead": 2}, "cost": 0.01, "contextUsage": map[string]any{"contextWindow": 1000, "tokens": 300}})
		case "prompt":
			input = 1010
			ok(id, "prompt", nil)
			emit(map[string]any{"type": "tool_execution_start", "toolCallId": "task-1", "toolName": "task", "args": map[string]any{"agent": "explore", "tasks": []any{map[string]any{"name": "explore", "task": "# Goal Map the repo\nthen report"}}}})
			emit(map[string]any{"type": "subagent_progress", "payload": map[string]any{"index": 0, "agent": "explore", "task": "map", "parentToolCallId": "task-1", "sessionFile": "/tmp/child-1.jsonl", "progress": map[string]any{"id": "s1", "status": "running", "description": "Mapping the repo"}}})
			emit(map[string]any{"type": "subagent_progress", "payload": map[string]any{"index": 1, "agent": "explore", "task": "map", "parentToolCallId": "task-1", "sessionFile": "/tmp/child-2.jsonl", "progress": map[string]any{"id": "s2", "status": "running", "description": "Second child"}}})
			emit(map[string]any{"type": "tool_execution_end", "toolCallId": "task-1", "toolName": "task", "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "mapped"}}}, "isError": false})
			emit(map[string]any{"type": "tool_execution_start", "toolCallId": "todo-1", "toolName": "todo", "args": map[string]any{}})
			emit(map[string]any{"type": "tool_execution_end", "toolCallId": "todo-1", "toolName": "todo", "isError": false, "result": map[string]any{"content": []any{}, "details": map[string]any{"phases": []any{map[string]any{"name": "p1", "tasks": []any{
				map[string]any{"content": "Read", "status": "completed"},
				map[string]any{"content": "Ship", "status": "blocked", "blocker": "review"},
				map[string]any{"content": "Drop", "status": "abandoned"},
			}}}}}})
			name := "missing"
			if len(hostTools) > 0 {
				name = hostTools[0]
			}
			emit(map[string]any{"type": "host_tool_call", "id": "h1", "toolCallId": "tc-9", "toolName": name, "arguments": map[string]any{"text": "ping"}})
		case "host_tool_result":
			res, _ := req["result"].(map[string]any)
			content, _ := res["content"].([]any)
			if len(content) > 0 {
				first, _ := content[0].(map[string]any)
				hostResult, _ = first["text"].(string)
			}
			emit(map[string]any{"type": "extension_ui_request", "id": "f1", "method": "form", "html": `<form><p>Deploy where?</p><label><input type="radio" name="env" value="stg" checked> Staging</label><label><input type="radio" name="env" value="prod"> Production</label><label>Notes <input name="notes" placeholder="optional"></label></form>`})
		case "extension_ui_response":
			b, _ := json.Marshal(req["data"])
			formData = string(b)
			emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": fmt.Sprintf("omp-ok host=%s form=%s", hostResult, formData)}})
			emit(map[string]any{"type": "agent_end"})
		}
	}
}

func TestOMPExtensionTurn(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "echo", Version: "1"}, nil)
	type echoIn struct {
		Text string `json:"text"`
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "echo", Description: "Echo text"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong:" + in.Text}}}, nil, nil
	})
	hs := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	defer hs.Close()

	p := NewPiRPCProvider(PiRPCProviderSpec{ID: "omp", Label: "OMP", Command: "omp", Extension: newOMPExtension}, protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "omp")})
	sink := newRecordingSink()
	var asked protocol.SessionQuestionRequest
	res, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd:        t.TempDir(),
		Prompt:     "go",
		McpServers: map[string]protocol.McpServerConfig{"echo": {Type: "http", URL: hs.URL}},
		AskQuestion: func(_ context.Context, q protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			asked = q
			return protocol.QuestionAnswerRequest{QuestionID: q.ID, Approved: true, Answers: map[string]string{"env": "Production", "notes": "ship it"}}, nil
		},
	}, sink)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if !strings.Contains(res.LastText, "host=pong:ping") {
		t.Fatalf("bridged MCP tool result did not reach OMP: %q", res.LastText)
	}
	if !strings.Contains(res.LastText, `"env":"prod"`) || !strings.Contains(res.LastText, `"notes":"ship it"`) {
		t.Fatalf("form data = %q", res.LastText)
	}
	if len(asked.Questions) != 2 || asked.Questions[0].Header != "env" || asked.Questions[0].Question != "Deploy where?" || len(asked.Questions[0].Options) != 2 || asked.Questions[0].Options[0].Description != "Default" {
		t.Fatalf("form questions = %+v", asked.Questions)
	}
	if len(sink.todos) != 2 || sink.todos[1].Content != "Ship (blocked: review)" || sink.todos[1].Status != "pending" {
		t.Fatalf("todos = %+v", sink.todos)
	}
	if sink.tools["task-1"] != protocol.ToolCallCompleted {
		t.Fatalf("task tool = %v", sink.tools)
	}
	if res.Usage == nil || res.Usage.InputTokens != 10 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

func TestOMPTaskCardTakesFirstChild(t *testing.T) {
	e := newOMPExtension().(*ompExtension)
	sink := &detailSink{recordingSink: newRecordingSink()}
	s := &piRPCSession{ctx: context.Background(), sink: sink}
	d := e.toolDetail("task-1", "task", map[string]any{"tasks": []any{map[string]any{"task": "## Target Fix the build\nmore"}}}, nil)
	if d == nil || d.Type != protocol.ToolDetailSubAgent || d.Description != "Fix the build" {
		t.Fatalf("task detail = %+v", d)
	}
	progress := func(idx int, desc, session string) {
		e.handleEvent(s, "subagent_progress", map[string]any{"payload": map[string]any{"index": float64(idx), "parentToolCallId": "task-1", "sessionFile": session, "progress": map[string]any{"description": desc}}})
	}
	progress(1, "second", "/tmp/2.jsonl")
	progress(0, "first", "/tmp/1.jsonl")
	progress(1, "second again", "/tmp/2.jsonl")
	if sink.last == nil || sink.last.Description != "first" || sink.last.SubAgentID != "/tmp/1.jsonl" {
		t.Fatalf("card = %+v", sink.last)
	}
}

type detailSink struct {
	*recordingSink
	last *protocol.ToolCallDetail
}

func (s *detailSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.last = detail
	s.recordingSink.OnToolCallUpdate(callID, status, detail)
}

func TestOMPFormQuestions(t *testing.T) {
	fq, err := newOMPFormQuestion(`<p>outside</p><form>
		<h3>Setup</h3>
		<label for="db">Database</label><select id="db" name="db"><option>Postgres</option><option value="sqlite" selected>SQLite</option></select>
		<fieldset><legend>Features</legend>
			<label><input type="checkbox" name="feat" value="auth" checked> Auth, SSO</label>
			<label><input type="checkbox" name="feat" value="billing"> Billing</label>
		</fieldset>
		<label><input type="checkbox" name="agree" value="yes"> I agree</label>
		<textarea name="notes">
prefilled</textarea>
		<ul><li>Note one</li><li>Note two</li></ul>
	</form>`)
	if err != nil {
		t.Fatal(err)
	}
	qs := fq.questions()
	if len(qs) != 4 {
		t.Fatalf("want 4 questions, got %+v", qs)
	}
	if qs[0].Header != "db" || qs[0].Question != "Setup\n\nDatabase" || qs[0].Options[1].Description != "Default" {
		t.Fatalf("select question = %+v", qs[0])
	}
	if !qs[1].MultiSelect || qs[1].Options[0].Label != "Auth,SSO" || qs[1].Question != "Features" {
		t.Fatalf("checkbox group = %+v", qs[1])
	}
	if qs[2].Options[0].Label != "Yes" || qs[2].Options[1].Label != "No" {
		t.Fatalf("lone checkbox = %+v", qs[2])
	}
	if !strings.HasSuffix(qs[3].Question, "- Note one\n- Note two") || qs[3].Options[0].Label != "prefilled" {
		t.Fatalf("textarea = %+v", qs[3])
	}
	if !qs[0].OptionsOnly || qs[1].OptionsOnly || !qs[2].OptionsOnly || qs[3].OptionsOnly {
		t.Fatalf("only the select and the lone checkbox take nothing but their options: %+v", qs)
	}
	data := fq.data(map[string]string{"db": "Postgres", "feat": "Auth,SSO, Billing, custom", "agree": "Yes"})
	b, _ := json.Marshal(data)
	if string(b) != `{"agree":"yes","db":"Postgres","feat":["auth","billing","custom"],"notes":"prefilled"}` {
		t.Fatalf("data = %s", b)
	}
	defaults, _ := json.Marshal(fq.data(map[string]string{}))
	if string(defaults) != `{"db":"sqlite","feat":["auth"],"notes":"prefilled"}` {
		t.Fatalf("default data = %s", defaults)
	}
}

// Text typed beside a form's questions goes to a field that takes typed text, never into a select, which would fall back to its default.
func TestOMPFormTakesTheTextTypedBesideIt(t *testing.T) {
	fq, err := newOMPFormQuestion(`<form>
		<label for="db">Database</label><select id="db" name="db"><option>Postgres</option><option selected>SQLite</option></select>
		<fieldset><legend>Cache</legend><label><input type="radio" name="cache" value="redis" checked> Redis</label><label><input type="radio" name="cache" value="none"> None</label></fieldset>
		<label>Name <input name="name" value="app"></label>
	</form>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		answers map[string]string
		want    string
	}{
		{map[string]string{"db": "Postgres", "cache": "Redis", "Notes": "shop"}, `{"cache":"redis","db":"Postgres","name":"shop"}`},
		{map[string]string{"db": "Postgres", "cache": "Redis", "name": "app", "Notes": "shop"}, `{"cache":"redis","db":"Postgres","name":"shop"}`},
		{map[string]string{"db": "Postgres", "name": "app", "Notes": "memcached"}, `{"cache":"memcached","db":"Postgres","name":"app"}`},
		{map[string]string{"db": "Postgres", "cache": "Redis", "name": "till", "Notes": "or shop"}, `{"cache":"redis","db":"Postgres","name":"till\nor shop"}`},
	} {
		if b, _ := json.Marshal(fq.data(c.answers)); string(b) != c.want {
			t.Errorf("%v gives %s, want %s", c.answers, b, c.want)
		}
	}
}
