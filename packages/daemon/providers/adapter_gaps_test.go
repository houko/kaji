//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Pi answers a prompt with success before it asks the model. A request that failed for good only shows in the last message of agent_end; one that Pi tries again is not the end of the turn.
func TestPiFailedRequestFailsTheTurn(t *testing.T) {
	failed := `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"500: overloaded"}}
{"type":"agent_end","messages":[{"role":"assistant","content":[],"stopReason":"error","errorMessage":"500: overloaded"}],"willRetry":%t}`
	retried, final := strings.Replace(failed, "%t", "true", 1), strings.Replace(failed, "%t", "false", 1)
	answered := `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"hello"}}
{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"hello"}],"stopReason":"stop"}],"willRetry":false}`
	for _, tc := range []struct{ name, events, text, err string }{
		{"failed", retried + "\n" + final, "", "500: overloaded"},
		{"answered on the second try", retried + "\n" + answered, "hello", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := exitAfter(t, []string{
				`{"id":"kaji-1","type":"response","command":"get_state","success":true,"data":{}}`,
				`{"id":"kaji-2","type":"response","command":"get_session_stats","success":true,"data":{}}`,
				`{"id":"kaji-3","type":"response","command":"prompt","success":true}` + "\n" + tc.events,
				`{"id":"kaji-4","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"input":7}}}`,
			}, "", 0)
			sink := newRecordingSink()
			res, err := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: "pi"}, protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, sink)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.err || res.LastText != tc.text || len(sink.notices) != 0 || res.Usage == nil || res.Usage.InputTokens != 7 {
				t.Fatalf("text = %q, err = %q, notices = %q, usage = %+v", res.LastText, got, sink.notices, res.Usage)
			}
		})
	}
}

// The protocol wants lists here. Gemini CLI and Qwen Code refuse the whole session over a null.
func TestACPMcpServersSendListsNotNull(t *testing.T) {
	b, err := json.Marshal(buildACPMcpServers(map[string]protocol.McpServerConfig{"local": {Command: "run"}, "remote": {URL: "http://127.0.0.1/mcp"}}))
	if err != nil || strings.Contains(string(b), "null") {
		t.Fatalf("servers = %s, err = %v", b, err)
	}
}

// An update of a tool call only names what changed.
func TestACPToolUpdateKeepsTheCall(t *testing.T) {
	for _, tc := range []struct {
		name, call, update string
		want               protocol.ToolCallDetail
	}{
		// OpenCode 2.5 titles a shell call with its command and finishes a call without repeating anything.
		{"opencode shell", `"name":"bash","title":"cat README.md","kind":"execute","status":"pending","rawInput":{"command":"cat README.md","cwd":"/w"}`, `"status":"completed","content":[{"type":"content","content":{"type":"text","text":"# Kaji"}}],"rawOutput":{"metadata":{}}`,
			protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "cat README.md", Output: "# Kaji"}},
		{"opencode read", `"name":"read","title":"read","kind":"read","status":"pending","locations":[{"path":"/w/a.go"}],"rawInput":{"filePath":"a.go"}`, `"status":"completed","locations":[{"path":"/w/a.go"}],"content":[{"type":"content","content":{"type":"text","text":"package a"}}],"rawOutput":{}`,
			protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "/w/a.go", Output: "package a"}},
		{"changed title", `"title":"bash","kind":"execute","status":"pending","rawInput":{"command":"git status"}`, `"status":"failed","title":"View the state","rawOutput":{"output":"no repository"}`,
			protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "git status", Output: "no repository"}},
		// Gemini CLI sends no input: the title is all there is, and a shell row without a command would show nothing.
		{"title only", `"title":"npm test","kind":"execute","status":"in_progress","content":[],"locations":[]`, `"status":"completed","title":"npm test","kind":"execute","content":[{"type":"content","content":{"type":"text","text":"ok"}}]`,
			protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: "ok"}},
	} {
		p := NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake"}, protocol.ProviderUserConf{})
		sink := &detailSink{recordingSink: newRecordingSink()}
		var (
			text  strings.Builder
			mu    sync.Mutex
			state acpSessionState
			usage protocol.SessionUsage
		)
		seen, calls := map[string]bool{}, map[string]*ACPToolCall{}
		history := acpHistory{tools: map[string]int{}}
		for _, u := range []string{`"sessionUpdate":"tool_call",` + tc.call, `"sessionUpdate":"tool_call_update",` + tc.update} {
			raw := json.RawMessage(`{"sessionId":"s","update":{"toolCallId":"c",` + u + `}}`)
			history.add(raw)
			p.handleACPSessionNotification(raw, sink, &text, seen, calls, nil, "", &mu, &state, &usage, false, nil)
		}
		items := history.finish()
		if len(items) != 1 {
			t.Fatalf("%s: history = %+v", tc.name, items)
		}
		for from, got := range map[string]*protocol.ToolCallDetail{"turn": sink.last, "history": items[0].Detail} {
			if got == nil || got.Type != tc.want.Type || got.Command != tc.want.Command || got.FilePath != tc.want.FilePath || got.Output != tc.want.Output {
				t.Errorf("%s in the %s: detail = %+v, want %+v", tc.name, from, got, tc.want)
			}
		}
	}
}

// Pi puts the blocks of a tool's result into an object.
func TestPiToolOutputIsItsText(t *testing.T) {
	var result any
	if err := json.Unmarshal([]byte(`{"content":[{"type":"text","text":"total 8"}],"details":{}}`), &result); err != nil {
		t.Fatal(err)
	}
	if got := stringifyToolContent(result); got != "total 8" {
		t.Fatalf("output = %q", got)
	}
}

// Skills are often shared between agents through links, which Claude Code follows.
func TestLinkedSkillsAreListed(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "review")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "SKILL.md"), []byte("---\ndescription: Reviews a change\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skills := t.TempDir()
	if err := os.Symlink(shared, filepath.Join(skills, "review")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.WriteFile(filepath.Join(skills, "README.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := scanSkillDirsCached(skills).cmds
	if len(got) != 1 || got[0].Name != "/review" || got[0].Description != "Reviews a change" {
		t.Fatalf("skills = %+v", got)
	}
}
