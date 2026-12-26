//go:build !js

package providers

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type toolRow struct {
	name   string
	status protocol.ToolCallStatus
	detail protocol.ToolCallDetail
}

// rowSink keeps what a turn's tool rows show.
type rowSink struct {
	*recordingSink
	rows map[string]toolRow
}

func newRowSink() *rowSink {
	return &rowSink{recordingSink: newRecordingSink(), rows: map[string]toolRow{}}
}

func (s *rowSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.rows[callID] = toolRow{name, protocol.ToolCallRunning, *detail}
}

func (s *rowSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.rows[callID] = toolRow{s.rows[callID].name, status, *detail}
}

// codexTurn runs a turn on a fake app-server that answers turn/start with events; each later element of replies follows an answer from Kaji.
func runCodexTurn(t *testing.T, sink EventSink, ask func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error), replies ...string) TurnResult {
	t.Helper()
	replies[0] = `{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}` + "\n" + replies[0]
	replies[len(replies)-1] += "\n" + `{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}`
	bin := exitAfter(t, append([]string{
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}`,
	}, replies...), "", 0)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	res, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", AskPermission: ask}, sink)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The app-server reports the threads of sub-agents on the same connection. They neither end the turn nor speak in it.
func TestCodexSubAgentLeavesTheTurnAlone(t *testing.T) {
	sink := newRowSink()
	res := runCodexTurn(t, sink, nil, `{"method":"thread/started","params":{"thread":{"id":"child","parentThreadId":"th"}}}
{"method":"turn/started","params":{"threadId":"child","turn":{"id":"ctu"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"child","turnId":"ctu","itemId":"cm","delta":"child answer"}}
{"method":"item/completed","params":{"threadId":"child","turnId":"ctu","item":{"type":"commandExecution","id":"cc","command":"ls","status":"completed","exitCode":0}}}
{"method":"turn/completed","params":{"threadId":"child","turn":{"id":"ctu","status":"completed"}}}
{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"m","delta":"parent answer"}}`)
	if res.LastText != "parent answer" || res.Persistence.ProviderSessionID != "th" || len(sink.rows) != 0 {
		t.Fatalf("text = %q, thread = %+v, rows = %+v", res.LastText, res.Persistence, sink.rows)
	}
}

func TestCodexToolRowsSayWhatHappened(t *testing.T) {
	sink := newRowSink()
	runCodexTurn(t, sink, nil, `{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"completed","changes":[{"path":"/w/a.go","kind":{"type":"add"},"diff":"x"},{"path":"/w/b.go","kind":{"type":"update","move_path":"/w/c.go"},"diff":"x"}]}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"refused","status":"declined","changes":[{"path":"/w/a.go","kind":{"type":"add"},"diff":"x"}]}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"commandExecution","id":"denied","command":"rm x","status":"declined","exitCode":null}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"mcpToolCall","id":"mcp","server":"docs","tool":"find","arguments":{"q":"go"},"status":"completed","result":{"content":[{"type":"text","text":"found"}]},"error":null}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"mcpToolCall","id":"mcp-failed","server":"docs","tool":"find","arguments":{},"status":"failed","result":null,"error":{"message":"offline"}}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"webSearch","id":"web","query":"golang"}}}`)
	for id, want := range map[string]toolRow{
		"edit":       {"edit", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/w/a.go", Output: "/w/a.go\n/w/b.go\n/w/c.go"}},
		"refused":    {"edit", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/w/a.go"}},
		"denied":     {"shell", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "rm x"}},
		"mcp":        {"mcp__docs__find", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "found"}},
		"mcp-failed": {"mcp__docs__find", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "offline"}},
		"web":        {"web_search", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "golang"}},
	} {
		got := sink.rows[id]
		if got.name != want.name || got.status != want.status || got.detail.Type != want.detail.Type || got.detail.FilePath != want.detail.FilePath || got.detail.Command != want.detail.Command || got.detail.Query != want.detail.Query || got.detail.Output != want.detail.Output {
			t.Errorf("%s: got %+v, want %+v", id, got, want)
		}
	}
}

// The approval request of a file change only names the item, whose files were announced before it.
func TestCodexFileApprovalNamesTheFiles(t *testing.T) {
	var asked protocol.SessionPermissionRequest
	runCodexTurn(t, newRowSink(), func(_ context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		asked = r
		return protocol.PermissionDeny, nil
	}, `{"method":"item/started","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"inProgress","changes":[{"path":"/w/a.go","kind":{"type":"update","move_path":"/elsewhere/a.go"},"diff":"x"}]}}}
{"jsonrpc":"2.0","id":"ask","method":"item/fileChange/requestApproval","params":{"threadId":"th","turnId":"tu","itemId":"edit","reason":null,"grantRoot":null}}`,
		`{"method":"item/completed","params":{"threadId":"th","item":{"type":"fileChange","id":"edit","status":"declined","changes":[]}}}`)
	var paths []string
	changes, _ := asked.Input["changes"].([]any)
	for _, c := range changes {
		m, _ := c.(map[string]any)
		paths = append(paths, firstString(m, "path"))
	}
	if asked.FilePath != "/w/a.go" || !slices.Equal(paths, []string{"/w/a.go", "/elsewhere/a.go"}) {
		t.Fatalf("path = %q, changes = %v", asked.FilePath, paths)
	}
}

// A model that does not stream sends its messages whole, each of them.
func TestCodexMessagesWithoutDeltas(t *testing.T) {
	res := runCodexTurn(t, newRowSink(), nil, `{"method":"item/started","params":{"threadId":"th","item":{"type":"agentMessage","id":"m1","text":""}}}
{"method":"item/agentMessage/delta","params":{"threadId":"th","itemId":"m1","delta":"one."}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"agentMessage","id":"m1","text":"one."}}}
{"method":"item/started","params":{"threadId":"th","item":{"type":"agentMessage","id":"m2","text":""}}}
{"method":"item/completed","params":{"threadId":"th","item":{"type":"agentMessage","id":"m2","text":"two."}}}`)
	if res.LastText != "one.two." {
		t.Fatalf("text = %q", res.LastText)
	}
}

func TestCodexPlanStatus(t *testing.T) {
	sink := newRowSink()
	runCodexTurn(t, sink, nil, `{"method":"turn/plan/updated","params":{"threadId":"th","turnId":"tu","plan":[{"step":"a","status":"completed"},{"step":"b","status":"inProgress"},{"step":"c","status":"pending"}]}}`)
	var got []string
	for _, td := range sink.todos {
		got = append(got, td.Status)
	}
	if !slices.Equal(got, []string{"completed", "in_progress", "pending"}) {
		t.Fatalf("statuses = %v", got)
	}
}

const codexTestThread = "01a2afeb-ee19-7832-b331-a9b946211d55"

func writeRollout(t *testing.T, body string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions", "2026", "12", "26")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-12-26T10-00-00-"+codexTestThread+".jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Codex knows a session by its thread id, which its file name only ends with.
func TestCodexSessionsAreListedByThread(t *testing.T) {
	writeRollout(t, `{"type":"session_meta","payload":{"id":"`+codexTestThread+`","cwd":"/w"}}
{"type":"event_msg","payload":{"type":"user_message","message":"hello"}}
`)
	p := NewCodexProvider(protocol.ProviderUserConf{})
	list, err := p.ListProviderSessions(t.Context(), "/w")
	if err != nil || len(list) != 1 || list[0].ProviderSessionID != codexTestThread {
		t.Fatalf("sessions = %+v, err = %v", list, err)
	}
	// Sessions imported by earlier versions kept the file name.
	for _, id := range []string{codexTestThread, "rollout-2026-12-26T10-00-00-" + codexTestThread} {
		items, err := p.ReadSessionHistory(t.Context(), id, "/w")
		if err != nil || len(items) != 1 || items[0].Text != "hello" {
			t.Errorf("history of %s = %+v, err = %v", id, items, err)
		}
	}
}

func TestCodexResumesSessionsStoredByFileName(t *testing.T) {
	log := filepath.Join(t.TempDir(), "resume")
	bin := filepath.Join(t.TempDir(), "agent")
	writeScript(t, bin, `#!/bin/sh
read -r line
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
while read -r line; do case $line in *thread/resume*) break;; esac; done
printf '%s' "$line" > "$RESUME_LOG"
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"`+codexTestThread+`"}}}'
read -r line
echo '{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}'
echo '{"method":"turn/completed","params":{"turn":{"id":"tu","status":"completed"}}}'
read -r line
`)
	req := TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Env: map[string]string{"RESUME_LOG": log}, Resume: &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: "rollout-2026-12-26T10-00-00-" + codexTestThread}}
	if _, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), req, newRowSink()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil || !strings.Contains(string(b), `"threadId":"`+codexTestThread+`"`) {
		t.Fatalf("resumed with %s, err = %v", b, err)
	}
}

// historyLines renders an imported conversation, one line per item.
func historyLines(items []protocol.TimelineItem) []string {
	var out []string
	for _, it := range items {
		switch it.Type {
		case protocol.TimelineToolCall:
			out = append(out, strings.TrimSpace(it.ToolName+" "+string(it.ToolStatus)+" "+it.Detail.Command+it.Detail.FilePath+" > "+strings.TrimSpace(it.Detail.Output)))
		default:
			out = append(out, string(it.Type)+": "+it.Text)
		}
	}
	return out
}

func TestCodexHistoryOfEveryFormat(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"items", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>w</environment_context>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"fix it"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u","content":[{"type":"text","text":"fix it"}]}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"Reasoning","id":"r","summary_text":["look first"],"raw_content":[]}}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"ls\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"a.go"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","command":["/bin/zsh","-lc","ls"],"aggregated_output":"a.go","exit_code":0,"status":"completed"}}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c3","name":"spawn_agent","arguments":"{\"message\":\"look\"}"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c2","command":["/bin/zsh","-lc","false"],"aggregated_output":"","exit_code":1,"status":"failed"}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"e","changes":{"/w/a.go":{"type":"update","unified_diff":"x","move_path":null}},"status":"completed","stdout":"","stderr":""}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"m","server":"docs","tool":"find","arguments":{"q":"go"},"status":"completed","result":{"content":[{"type":"text","text":"found"}]}}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a","content":[{"type":"Text","text":"done"}]}}}
`, []string{"user_message: fix it", "reasoning: look first", "shell completed ls > a.go", "spawn_agent completed  >", "shell failed false >", "edit completed /w/a.go >", "mcp__docs__find completed  > found", "assistant_message: done"}},
		{"messages twice", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions for /w"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"run tests"}]}}
{"type":"event_msg","payload":{"type":"user_message","message":"run tests"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"c1","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"go test\"]}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":[{"type":"input_text","text":"PASS"}]}}
{"type":"event_msg","payload":{"type":"agent_message","message":"all pass"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"all pass"}]}}
`, []string{"user_message: run tests", "shell completed go test > PASS", "assistant_message: all pass"}},
		// The tool event has no id, which says nothing about the messages: they have none either.
		{"tool event without an id", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"look it up"}]}}
{"type":"response_item","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"search first"}]}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"WebSearch","query":"go 1.27"}}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"found it"}]}}
`, []string{"user_message: look it up", "reasoning: search first", "web_search completed  >", "assistant_message: found it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeRollout(t, tc.body)
			items, err := NewCodexProvider(protocol.ProviderUserConf{}).ReadSessionHistory(t.Context(), "rollout-2026-12-26T10-00-00-"+codexTestThread, "")
			if got := historyLines(items); err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("err = %v\n got %s\nwant %s", err, strings.Join(got, "\n     "), strings.Join(tc.want, "\n     "))
			}
		})
	}
}

// A picture or a large tool result makes one very long line, which must not lose the rest of the conversation.
func TestHistoryWithAVeryLongLine(t *testing.T) {
	long := strings.Repeat("a", 9<<20)
	for name, tc := range map[string]struct {
		parse func(string) ([]protocol.TimelineItem, error)
		line  string
	}{
		"claude": {parseClaudeJSONLFile, `{"type":"user","message":{"role":"user","content":"%s"}}`},
		"codex":  {parseCodexJSONLFile, `{"type":"event_msg","payload":{"type":"user_message","message":"%s"}}`},
		"pi":     {parsePiJSONLFile, `{"type":"message","message":{"role":"user","content":"%s"}}`},
	} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(strings.Replace(tc.line, "%s", long, 1)+"\n"+strings.Replace(tc.line, "%s", "next", 1)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if items, err := tc.parse(path); err != nil || len(items) != 2 || items[1].Text != "next" {
			t.Errorf("%s: %d items, err = %v", name, len(items), err)
		}
	}
}

// Claude Code keeps notes to itself, compaction summaries and what sub-agents said in the same transcript.
func TestClaudeHistoryLeavesOutWhatNobodySaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	body := `{"type":"user","isMeta":true,"message":{"role":"user","content":"Caveat: local commands"}}
{"type":"user","message":{"role":"user","content":"hello"}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"sub-agent"}]}}
{"type":"user","isCompactSummary":true,"message":{"role":"user","content":"This session is being continued"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := parseClaudeJSONLFile(path)
	if got := historyLines(items); err != nil || !slices.Equal(got, []string{"user_message: hello", "assistant_message: hi"}) {
		t.Fatalf("history = %q, err = %v", got, err)
	}
}

// A title is cut between characters, not inside one.
func TestSessionTitlesStayReadable(t *testing.T) {
	prompt := strings.Repeat("日本語", 30)
	want := strings.Repeat("日本語", 24) + "…"
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","cwd":"/w","message":{"role":"user","content":"`+prompt+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, title := readClaudeSessionMeta(path); title != want {
		t.Errorf("claude title = %q", title)
	}
	if _, title := readPiSessionMeta(path); title != want {
		t.Errorf("pi title = %q", title)
	}
}
