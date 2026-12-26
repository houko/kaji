//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const claudeTranscriptFixture = `{"type":"summary","summary":"Old title","leafUuid":"u6"}
{"type":"user","uuid":"u1","parentUuid":null,"sessionId":"old","message":{"role":"user","content":"one"}}
{"type":"assistant","uuid":"u2","parentUuid":"u1","sessionId":"old","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}],"usage":{"input_tokens":12345678901234567}},"costUSD":0.000123}
{"type":"user","uuid":"u3","parentUuid":"u2","sessionId":"old","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"a <b> & c"}]}}
{"type":"user","uuid":"m1","parentUuid":"u3","sessionId":"old","isMeta":true,"message":{"role":"user","content":"meta note"}}
{"type":"user","uuid":"u4","parentUuid":"m1","sessionId":"old","message":{"role":"user","content":[{"type":"text","text":"<chat-history-summary>x</chat-history-summary>\n\ntwo"}]}}
{"type":"assistant","uuid":"u5","parentUuid":"u4","sessionId":"old","message":{"role":"assistant","content":"done"}}
not json
{"type":"user","uuid":"u6","parentUuid":"u5","sessionId":"old","message":{"role":"user","content":"three"}}
`

func writeClaudeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "old.jsonl")
	if err := os.WriteFile(path, []byte(claudeTranscriptFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestForkClaudeTranscriptCutsBeforeTargetPrompt(t *testing.T) {
	path := writeClaudeFixture(t)
	newID, err := forkClaudeTranscript(path, 2, "two")
	if err != nil {
		t.Fatal(err)
	}
	original, _ := os.ReadFile(path)
	if string(original) != claudeTranscriptFixture {
		t.Fatal("the original transcript must stay untouched")
	}
	forked, err := os.ReadFile(filepath.Join(filepath.Dir(path), newID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var uuids []string
	sc := bufio.NewScanner(strings.NewReader(string(forked)))
	for sc.Scan() {
		var e map[string]any
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("forked line is not JSON: %q", sc.Text())
		}
		if e["type"] == "summary" {
			t.Fatal("a summary of a removed leaf must not be copied")
		}
		if e["sessionId"] != newID {
			t.Fatalf("expected sessionId %s, got %v", newID, e["sessionId"])
		}
		uuids = append(uuids, e["uuid"].(string))
	}
	if strings.Join(uuids, ",") != "u1,u2,u3,m1" {
		t.Fatalf("expected the entries before prompt two, got %v", uuids)
	}
	text := string(forked)
	if !strings.Contains(text, "12345678901234567") || !strings.Contains(text, "0.000123") || !strings.Contains(text, "a <b> & c") {
		t.Fatalf("numbers and text must survive the copy unchanged:\n%s", text)
	}
}

func TestForkClaudeTranscriptRefusesMismatchedTarget(t *testing.T) {
	path := writeClaudeFixture(t)
	if _, err := forkClaudeTranscript(path, 1, "two"); err == nil {
		t.Fatal("expected a mismatched prompt to be refused")
	}
	if _, err := forkClaudeTranscript(path, 4, ""); err == nil {
		t.Fatal("expected dropping more prompts than the session has to be refused")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("a refused fork must not write a session file, found %d files", len(entries))
	}
}

// fakeCodex answers JSON-RPC calls from a script and records them.
type fakeCodex struct {
	calls   []string
	params  []map[string]any
	results map[string]string
}

func (f *fakeCodex) call(_ context.Context, method string, params any) (json.RawMessage, error) {
	f.calls = append(f.calls, method)
	b, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(b, &p)
	f.params = append(f.params, p)
	key := method
	if method == "thread/read" && p["includeTurns"] == true {
		key = "thread/read+turns"
	}
	res, ok := f.results[key]
	if !ok {
		return nil, errors.New("unexpected call " + key)
	}
	return json.RawMessage(res), nil
}

func TestRewindCodexThreadForksThenRollsBackLegacyThreads(t *testing.T) {
	f := &fakeCodex{results: map[string]string{
		"thread/read":     `{"thread":{"id":"t-old"}}`,
		"thread/fork":     `{"thread":{"id":"t-fork"}}`,
		"thread/rollback": `{"thread":{"id":"t-fork"}}`,
	}}
	id, err := rewindCodexThread(context.Background(), f, codexRewindInput{ThreadID: "t-old", Cwd: "/w", Model: "gpt", DropTurns: 2, RollbackAvailable: true})
	if err != nil {
		t.Fatal(err)
	}
	if id != "t-fork" || strings.Join(f.calls, ",") != "thread/read,thread/read,thread/fork,thread/rollback" {
		t.Fatalf("got id=%s calls=%v", id, f.calls)
	}
	if f.params[2]["threadId"] != "t-old" || f.params[2]["model"] != "gpt" || f.params[2]["cwd"] != "/w" {
		t.Fatalf("fork must carry the thread config: %v", f.params[2])
	}
	if f.params[3]["threadId"] != "t-fork" || f.params[3]["numTurns"] != float64(2) {
		t.Fatalf("rollback must act on the fork: %v", f.params[3])
	}
}

func TestRewindCodexThreadForksBeforeTurnWithoutRollback(t *testing.T) {
	f := &fakeCodex{results: map[string]string{
		"thread/read":       `{"thread":{"id":"t-old"}}`,
		"thread/read+turns": `{"thread":{"id":"t-old","turns":[{"id":"turn-1"},{"id":"turn-2"},{"id":"turn-3"}]}}`,
		"thread/fork":       `{"thread":{"id":"t-new"}}`,
	}}
	id, err := rewindCodexThread(context.Background(), f, codexRewindInput{ThreadID: "t-old", DropTurns: 2})
	if err != nil {
		t.Fatal(err)
	}
	if id != "t-new" || f.params[2]["beforeTurnId"] != "turn-2" {
		t.Fatalf("expected a fork before turn-2, got id=%s params=%v", id, f.params[2])
	}

	f = &fakeCodex{results: map[string]string{
		"thread/read":       `{"thread":{"id":"t-old","historyMode":"paginated"}}`,
		"thread/turns/list": `{"data":[{"id":"turn-9"},{"id":"turn-8"},{"id":"turn-7"}]}`,
		"thread/fork":       `{"thread":{"id":"t-new"}}`,
	}}
	if _, err := rewindCodexThread(context.Background(), f, codexRewindInput{ThreadID: "t-old", DropTurns: 2, RollbackAvailable: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.calls, ",") != "thread/read,thread/turns/list,thread/fork" || f.params[2]["beforeTurnId"] != "turn-8" {
		t.Fatalf("a paginated thread forks before its earliest dropped turn: calls=%v params=%v", f.calls, f.params[2])
	}

	f = &fakeCodex{results: map[string]string{
		"thread/read":       `{"thread":{"id":"t-old"}}`,
		"thread/read+turns": `{"thread":{"id":"t-old","turns":[{"id":"turn-1"}]}}`,
	}}
	if _, err := rewindCodexThread(context.Background(), f, codexRewindInput{ThreadID: "t-old", DropTurns: 2}); err == nil {
		t.Fatal("expected dropping more turns than the thread has to fail before forking")
	}
}

// A server that answers without the turns has not said that there are none: it still rolls back if it can, and only one without rollback needs them.
func TestRewindCodexThreadWithoutReportedTurns(t *testing.T) {
	results := map[string]string{
		"thread/read":       `{"thread":{"id":"t-old"}}`,
		"thread/read+turns": `{"thread":{"id":"t-old"}}`,
		"thread/fork":       `{"thread":{"id":"t-fork"}}`,
		"thread/rollback":   `{"thread":{"id":"t-fork"}}`,
	}
	in := codexRewindInput{ThreadID: "t-old", DropTurns: 1, TargetText: "two", RollbackAvailable: true}
	f := &fakeCodex{results: results}
	if id, err := rewindCodexThread(context.Background(), f, in); err != nil || id != "t-fork" || strings.Join(f.calls, ",") != "thread/read,thread/read,thread/fork,thread/rollback" {
		t.Errorf("with rollback: got %q, %v, calls %v", id, err, f.calls)
	}
	in.RollbackAvailable = false
	f = &fakeCodex{results: results}
	if id, err := rewindCodexThread(context.Background(), f, in); err == nil || !strings.Contains(err.Error(), "did not report the turns") || strings.Contains(strings.Join(f.calls, ","), "fork") {
		t.Errorf("without rollback: got %q, %v, calls %v, want a refusal before the fork", id, err, f.calls)
	}
}

// The first turn of a thread may have brought the earlier conversation with it, so a thread without any turn is not the same as the conversation before it.
func TestRewindCodexThreadRefusesToDropEveryTurn(t *testing.T) {
	for name, f := range map[string]*fakeCodex{
		"rollback": {results: map[string]string{
			"thread/read":     `{"thread":{"id":"t-old"}}`,
			"thread/fork":     `{"thread":{"id":"t-fork"}}`,
			"thread/rollback": `{"thread":{"id":"t-fork","turns":[]}}`,
		}},
		"legacy": {results: map[string]string{
			"thread/read":       `{"thread":{"id":"t-old"}}`,
			"thread/read+turns": `{"thread":{"id":"t-old","turns":[{"id":"turn-1"},{"id":"turn-2"}]}}`,
			"thread/fork":       `{"thread":{"id":"t-new"}}`,
		}},
		"paginated": {results: map[string]string{
			"thread/read":       `{"thread":{"id":"t-old","historyMode":"paginated"}}`,
			"thread/turns/list": `{"data":[{"id":"turn-2"},{"id":"turn-1"}]}`,
			"thread/fork":       `{"thread":{"id":"t-new"}}`,
		}},
	} {
		if id, err := rewindCodexThread(context.Background(), f, codexRewindInput{ThreadID: "t-old", DropTurns: 2, RollbackAvailable: name == "rollback"}); err == nil {
			t.Errorf("%s: got thread %s, want a refusal", name, id)
		}
	}
}

// A prompt that never reached Codex has a row in the timeline but no turn in the thread, so counting turns alone would drop one too many.
func TestRewindCodexThreadChecksThePromptItCutsAt(t *testing.T) {
	const reasoning = `{"id":"r","type":"reasoning","content":["two"],"summary":[]}`
	turn := func(id, text string) string {
		return `{"id":"` + id + `","items":[` + reasoning + `,{"id":"u","type":"userMessage","content":[{"type":"localImage","path":"/a.png"},{"type":"text","text":"` + text + `"}]}]}`
	}
	turns := turn("turn-1", "one") + "," + turn("turn-2", "two, please") + "," + turn("turn-3", "three")
	for name, results := range map[string]map[string]string{
		"rollback": {
			"thread/read":       `{"thread":{"id":"t-old"}}`,
			"thread/read+turns": `{"thread":{"id":"t-old","turns":[` + turns + `]}}`,
			"thread/fork":       `{"thread":{"id":"t-new"}}`,
			"thread/rollback":   `{"thread":{"id":"t-new"}}`,
		},
		"legacy": {
			"thread/read":       `{"thread":{"id":"t-old"}}`,
			"thread/read+turns": `{"thread":{"id":"t-old","turns":[` + turns + `]}}`,
			"thread/fork":       `{"thread":{"id":"t-new"}}`,
		},
		"paginated": {
			"thread/read":       `{"thread":{"id":"t-old","historyMode":"paginated"}}`,
			"thread/turns/list": `{"data":[` + turn("turn-3", "three") + "," + turn("turn-2", "two, please") + "," + turn("turn-1", "one") + `]}`,
			"thread/fork":       `{"thread":{"id":"t-new"}}`,
		},
	} {
		in := codexRewindInput{ThreadID: "t-old", DropTurns: 2, TargetText: "two, please", RollbackAvailable: name == "rollback"}
		if id, err := rewindCodexThread(context.Background(), &fakeCodex{results: results}, in); err != nil || id != "t-new" {
			t.Errorf("%s: rewind at the prompt = %q, %v", name, id, err)
		}
		in.TargetText = "two and a half"
		f := &fakeCodex{results: results}
		if id, err := rewindCodexThread(context.Background(), f, in); err == nil || strings.Contains(strings.Join(f.calls, ","), "fork") {
			t.Errorf("%s: rewind at another prompt = %q, calls %v, want a refusal before the fork", name, id, f.calls)
		}
	}
}

func TestCodexVersionAtLeast(t *testing.T) {
	for ua, want := range map[string]bool{
		"codex_cli_rs/0.155.2 (Mac OS 15.0; arm64)": false,
		"codex_cli_rs/0.156.0":                      true,
		"codex_cli_rs/1.2.0":                        true,
		"":                                          false,
	} {
		if got := codexVersionAtLeast(ua, codexThreadRollbackRemoved); got != want {
			t.Errorf("codexVersionAtLeast(%q) = %v, want %v", ua, got, want)
		}
	}
}

func TestCodexRPCClientMatchesResponsesAndRefusesServerRequests(t *testing.T) {
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	defer serverW.Close()
	c := newCodexRPCClient(clientW, clientR)

	refused := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(serverR)
		for sc.Scan() {
			var msg map[string]any
			_ = json.Unmarshal(sc.Bytes(), &msg)
			if msg["method"] == "thread/read" {
				// A notification and a server request arrive before the reply. The pipes are unbuffered, so the server writes while it keeps reading the client's refusal.
				b, _ := json.Marshal(map[string]any{"id": msg["id"], "result": map[string]any{"thread": map[string]any{"id": "t1"}}})
				go func() {
					_, _ = io.WriteString(serverW, `{"method":"thread/started","params":{}}`+"\n")
					_, _ = io.WriteString(serverW, `{"id":"srv-1","method":"item/commandExecution/requestApproval","params":{}}`+"\n")
					_, _ = serverW.Write(append(b, '\n'))
				}()
			}
			if msg["id"] == "srv-1" {
				refused <- sc.Text()
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := c.call(ctx, "thread/read", map[string]any{"threadId": "t1"})
	if err != nil || !strings.Contains(string(raw), `"t1"`) {
		t.Fatalf("call: %s %v", raw, err)
	}
	select {
	case line := <-refused:
		if !strings.Contains(line, `"error"`) {
			t.Fatalf("expected the server request to be refused, got %s", line)
		}
	case <-ctx.Done():
		t.Fatal("server request was not answered")
	}
}

func TestStripChatHistoryHandoff(t *testing.T) {
	if got := stripChatHistoryHandoff("<chat-history-summary>\n[User] plan\n</chat-history-summary>\n\nnext"); got != "next" {
		t.Fatalf("got %q", got)
	}
	if got := stripChatHistoryHandoff("plain <chat-history-summary>"); got != "plain <chat-history-summary>" {
		t.Fatalf("got %q", got)
	}
}
