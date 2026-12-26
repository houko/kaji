//go:build !js

package providers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// codexExecTurn runs a turn on the exec transport of a fake Codex that prints lines and exits with code.
func codexExecTurn(t *testing.T, sink EventSink, lines string, code string) (TurnResult, error) {
	t.Helper()
	t.Setenv("KAJI_CODEX_TRANSPORT", "exec")
	bin := scriptedAgent(t, "cat <<'END'\n"+lines+"\nEND\necho 'To disable approval prompts, pass --config' >&2\nexit "+code+"\n")
	return NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, sink)
}

// Codex says why a turn failed among its events; stderr then only has advice. An error event alone can be a lost connection that it opens again.
func TestCodexExecSaysWhyATurnFailed(t *testing.T) {
	const thread, reconnecting = `{"type":"thread.started","thread_id":"th"}`, `{"type":"error","message":"Reconnecting... 1/2"}`
	for _, tc := range []struct{ name, lines, code, text, err string }{
		{"failed", thread + "\n" + reconnecting + "\n" + `{"type":"error","message":"the limit"}` + "\n" + `{"type":"turn.failed","error":{"message":"You've hit your usage limit"}}`, "1", "", "You've hit your usage limit"},
		{"failed but exited cleanly", thread + "\n" + `{"type":"turn.failed","error":{"message":"no"}}`, "0", "", "no"},
		{"stopped by an error", thread + "\n" + `{"type":"error","message":"no such model"}`, "1", "", "no such model"},
		{"connected again", thread + "\n" + reconnecting + "\n" + `{"type":"item.completed","item":{"id":"m","type":"agent_message","text":"done"}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`, "0", "done", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := codexExecTurn(t, newRecordingSink(), tc.lines, tc.code)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if !strings.Contains(got, tc.err) || (got == "") != (tc.err == "") || strings.Contains(got, "approval prompts") || res.LastText != tc.text {
				t.Fatalf("text = %q, err = %q", res.LastText, got)
			}
		})
	}
}

// The exec transport shows the same steps as the app-server.
func TestCodexExecToolRowsSayWhatHappened(t *testing.T) {
	sink := newRowSink()
	if _, err := codexExecTurn(t, sink, `{"type":"item.completed","item":{"id":"e","type":"file_change","changes":[{"path":"/w/a.go","kind":"update"},{"path":"/w/b.go","kind":"add"}],"status":"completed"}}
{"type":"item.completed","item":{"id":"c","type":"command_execution","command":"rm x","aggregated_output":"","exit_code":null,"status":"declined"}}
{"type":"item.completed","item":{"id":"m","type":"mcp_tool_call","server":"docs","tool":"find","arguments":{"q":"go"},"result":null,"error":{"message":"gone"},"status":"failed"}}
{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`, "0"); err != nil {
		t.Fatal(err)
	}
	if e := sink.rows["e"]; e.detail.FilePath != "/w/a.go" || e.detail.Output != "/w/a.go\n/w/b.go" {
		t.Errorf("edit = %+v", e)
	}
	if c := sink.rows["c"]; c.status != protocol.ToolCallFailed {
		t.Errorf("declined command = %+v", c)
	}
	if m := sink.rows["m"]; m.name != "mcp__docs__find" || m.status != protocol.ToolCallFailed || m.detail.Output != "gone" {
		t.Errorf("mcp call = %+v", m)
	}
}

// Codex waits for a grant in a fixed form; one without permissions grants nothing.
func TestCodexGetsAValidRefusalOfMorePermissions(t *testing.T) {
	log := filepath.Join(t.TempDir(), "answer")
	bin := scriptedAgent(t, `await '"initialize"'
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
await thread/start
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}'
await turn/start
echo '{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}'
echo '{"jsonrpc":"2.0","id":"ask","method":"item/permissions/requestApproval","params":{"threadId":"th","turnId":"tu","itemId":"i","permissions":{"network":{"enabled":true}}}}'
await '"ask"'
printf '%s' "$line" > "$ANSWER_LOG"
echo '{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"tu","status":"completed"}}}'
await never
`)
	if _, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Env: map[string]string{"ANSWER_LOG": log}}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Result struct {
			Permissions map[string]any `json:"permissions"`
			Scope       string         `json:"scope"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &answer); err != nil || answer.Result.Permissions == nil || len(answer.Result.Permissions) != 0 || answer.Result.Scope != "turn" {
		t.Fatalf("answer = %s, err = %v", b, err)
	}
}

// An error result is a failed turn whatever the exit code is.
func TestClaudeOneShotErrorResultFailsTheTurn(t *testing.T) {
	for result, want := range map[string]string{
		`{"type":"result","subtype":"success","is_error":true,"result":"API Error: no"}`:            "API Error: no",
		`{"type":"result","subtype":"error_during_execution","is_error":true,"total_cost_usd":0.5}`: "did not finish",
		`{"type":"result","subtype":"success","is_error":false,"result":"ok"}`:                      "",
	} {
		_, err := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: scriptedAgent(t, "echo '"+result+"'\n")}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v", result, err)
		}
	}
}

// An ACP agent also answers a prompt that it did not finish.
func TestACPStopReasonEndsTheTurn(t *testing.T) {
	for reason, want := range map[string]string{"end_turn": "", "cancelled": "", "refusal": "refused", "max_tokens": "output tokens", "max_turn_requests": "model requests"} {
		res, err := fakeACPProvider(scriptedAgent(t, fakeACPHandshake+`echo '{"jsonrpc":"2.0","id":3,"result":{"stopReason":"`+reason+`"}}'
await never
`)).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) || res.LastText != "working" {
			t.Errorf("%s: text = %q, err = %v", reason, res.LastText, err)
		}
	}
}

// Muse gets the command, environment and arguments a session or a plugin sets, like every other agent.
func TestMuseStartsAsTheTurnAsks(t *testing.T) {
	log := filepath.Join(t.TempDir(), "start")
	bin := scriptedAgent(t, `echo "$FROM_LAUNCH $FROM_TURN $FROM_PLUGIN $*" > "$START_LOG"
exit 1
`)
	_, err := NewMuseProvider(protocol.ProviderUserConf{}).RunTurn(t.Context(), TurnRequest{
		SessionID: "a", Cwd: t.TempDir(), Prompt: "hi",
		Launch:    LaunchOverride{Command: []string{bin, "--profile", "work"}, Env: map[string]string{"FROM_LAUNCH": "one"}},
		Env:       map[string]string{"FROM_TURN": "two", "START_LOG": log},
		LaunchEnv: map[string]string{"FROM_PLUGIN": "three"},
		Wrap:      []string{"/usr/bin/env"},
	}, newRecordingSink())
	if err == nil {
		t.Fatal("the turn of a Muse that exits at once succeeded")
	}
	b, _ := os.ReadFile(log)
	if !strings.HasPrefix(string(b), "one two three --profile work serve ") {
		t.Fatalf("started with %q, err = %v", b, err)
	}
}

// Only ".." itself leaves the workspace, not every name that begins with it.
func TestACPPathsThatBeginWithDots(t *testing.T) {
	cwd := t.TempDir()
	for path, inside := range map[string]bool{"..notes": true, "...": true, "..d/a.go": true, "..": false, "../a.go": false, "d/../../a.go": false} {
		if _, err := resolveACPPath(cwd, path); (err == nil) != inside {
			t.Errorf("%s: err = %v", path, err)
		}
	}
}

// An agent that keeps writing to stderr must not fill the daemon's memory; the end of it says what went wrong.
func TestAgentStderrStaysBounded(t *testing.T) {
	noise := "i=0; while [ $i -lt 5000 ]; do echo '" + strings.Repeat("x", 99) + "' >&2; i=$((i+1)); done; echo 'it broke' >&2; exit 1\n"
	for name, provider := range map[string]func(string) Provider{
		"codex":  func(bin string) Provider { return NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}) },
		"claude": func(bin string) Provider { return NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin}) },
		"acp":    fakeACPProvider,
		"pi":     fakePiProvider,
		"acp stream": func(bin string) Provider {
			return NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake"}, protocol.ProviderUserConf{BinaryPath: bin})
		},
	} {
		_, err := provider(scriptedAgent(t, noise)).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
		if err == nil || !strings.HasSuffix(err.Error(), "it broke") || len(err.Error()) > 200<<10 {
			n := 0
			if err != nil {
				n = len(err.Error())
			}
			t.Errorf("%s: the error has %d bytes", name, n)
		}
	}
}

// The protocol leaves the output limit to the agent; without one a command could fill the daemon's memory.
func TestACPTerminalOutputHasALimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell line")
	}
	const most = 4 << 20
	for _, limit := range []int{0, 1 << 30} {
		ts := newACPTerminals(t.TempDir(), nil)
		tid, err := ts.create("head -c 6000000 /dev/zero | tr '\\0' a; echo end", nil, "", limit, func(env []string) []string { return env })
		if err != nil {
			t.Fatal(err)
		}
		term := ts.m[tid]
		select {
		case <-term.done:
		case <-time.After(30 * time.Second):
			t.Fatal("the command did not end")
		}
		if out := term.outputString(); len(out) > most || !strings.HasSuffix(out, "aend\n") || !term.truncated {
			t.Errorf("limit %d: kept %d bytes, truncated = %v", limit, len(out), term.truncated)
		}
		ts.closeAll()
	}
}
