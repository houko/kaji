//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nopWriteCloser records what a Claude session writes to the process.
type nopWriteCloser struct{ *lockedBuffer }

func (nopWriteCloser) Close() error { return nil }

func TestClaudeCompactSendsSlashCommandAndNeedsBoundary(t *testing.T) {
	cases := []struct {
		name       string
		events     []map[string]any
		wantErr    string
		wantBefore int
		wantAfter  int
	}{
		{
			name: "compact boundary marks success",
			events: []map[string]any{
				{"type": "system", "subtype": "compact_boundary", "compact_metadata": map[string]any{"trigger": "manual", "pre_tokens": 182000.0, "post_tokens": 31000.0}},
				{"type": "result", "subtype": "success", "is_error": false, "result": ""},
			},
			wantBefore: 182000,
			wantAfter:  31000,
		},
		{
			name:    "a result without a boundary did not compact",
			events:  []map[string]any{{"type": "result", "subtype": "success", "is_error": false, "result": "Not enough messages to compact."}},
			wantErr: "Claude Code did not compact the conversation: Not enough messages to compact.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			written := &lockedBuffer{}
			s := &claudeSession{stdin: nopWriteCloser{written}, exited: make(chan struct{})}
			t.Cleanup(func() {
				s.mu.Lock()
				if s.idleTimer != nil {
					s.idleTimer.Stop()
				}
				s.mu.Unlock()
			})
			turn := &claudeTurn{ctx: context.Background(), req: TurnRequest{Prompt: compactCommand(" keep the API decisions ")}, sink: newRecordingSink(), done: make(chan struct{}), compacting: true}
			type outcome struct {
				res TurnResult
				err error
			}
			done := make(chan outcome, 1)
			go func() {
				res, err := s.run(turn)
				done <- outcome{res, err}
			}()
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(written.String(), "\n") {
				if time.Now().After(deadline) {
					t.Fatal("the /compact message was never written")
				}
				time.Sleep(5 * time.Millisecond)
			}
			var frame struct {
				Type    string `json:"type"`
				Message struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"message"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(written.String())), &frame); err != nil {
				t.Fatal(err)
			}
			if frame.Type != "user" || frame.Message.Role != "user" || frame.Message.Content != "/compact keep the API decisions" {
				t.Fatalf("compaction must be sent as the /compact user message, got %+v", frame)
			}
			for _, ev := range c.events {
				s.handle(ev)
			}
			var out outcome
			select {
			case out = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("the compaction turn never settled")
			}
			if c.wantErr != "" {
				if out.err == nil || out.err.Error() != c.wantErr {
					t.Fatalf("err = %v, want %q", out.err, c.wantErr)
				}
				return
			}
			if out.err != nil {
				t.Fatal(out.err)
			}
			if cmp := out.res.Compaction; cmp == nil || cmp.BeforeTokens != c.wantBefore || cmp.AfterTokens != c.wantAfter {
				t.Fatalf("compaction = %+v, want %d → %d", out.res.Compaction, c.wantBefore, c.wantAfter)
			}
		})
	}
}

func TestOpenCodeCompactSummarizesTheSession(t *testing.T) {
	var path, directory string
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/session/ses_1/message":
			_, _ = io.WriteString(w, `[
				{"info":{"id":"msg_u1","role":"user"}},
				{"info":{"id":"msg_a1","role":"assistant","providerID":"anthropic","modelID":"claude-sonnet-4-6"}},
				{"info":{"id":"msg_u2","role":"user"}}
			]`)
		case r.Method == http.MethodPost:
			path, directory = r.URL.Path, r.URL.Query().Get("directory")
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = io.WriteString(w, "true")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oc := NewOpenCodeProvider(protocol.ProviderUserConf{})
	req := CompactRequest{TurnRequest: TurnRequest{
		Cwd:    "/work dir",
		Model:  "openai/gpt-5.4",
		Resume: &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: "ses_1"},
		Launch: LaunchOverride{Env: map[string]string{"OPENCODE_SERVER_URL": srv.URL}},
	}}
	res, err := oc.Compact(context.Background(), req, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	if path != "/session/ses_1/summarize" || directory != "/work dir" || body["providerID"] != "openai" || body["modelID"] != "gpt-5.4" {
		t.Fatalf("summarize request = %s in %q with %v", path, directory, body)
	}
	if res.Persistence == nil || res.Persistence.SessionID != "ses_1" {
		t.Fatalf("persistence = %+v", res.Persistence)
	}

	// An agent on OpenCode's default model summarizes with the model of the session's latest reply.
	req.Model = "default"
	body = nil
	if _, err := oc.Compact(context.Background(), req, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	if body["providerID"] != "anthropic" || body["modelID"] != "claude-sonnet-4-6" {
		t.Fatalf("default model summarize body = %v", body)
	}
}

func TestPiCompactSendsCompactCommand(t *testing.T) {
	bin := writeHelperWrapper(t, "pi")
	p := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: bin, Args: []string{"--mode", "rpc"}}, protocol.ProviderUserConf{BinaryPath: bin})
	sink := newRecordingSink()
	res, err := p.Compact(context.Background(), CompactRequest{
		TurnRequest:  TurnRequest{Cwd: t.TempDir(), Resume: &protocol.AgentPersistenceHandle{Provider: "pi", SessionID: "/tmp/pi-42.jsonl"}},
		Instructions: "keep the API decisions",
	}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if res.Compaction == nil || res.Compaction.BeforeTokens != 182000 {
		t.Fatalf("the compact command must carry the instructions and report tokensBefore, got %+v", res.Compaction)
	}
	if res.Usage == nil || res.Usage.ContextWindowMaxTokens != 200000 || res.Usage.ContextWindowUsed != 31000 {
		t.Fatalf("usage after compaction = %+v", res.Usage)
	}
	if len(sink.notices) != 0 {
		t.Fatalf("a requested compaction must not add Pi's compacting notices: %v", sink.notices)
	}
	if _, err := p.Compact(context.Background(), CompactRequest{TurnRequest: TurnRequest{Cwd: t.TempDir()}}, sink); err == nil {
		t.Fatal("an agent without a session has nothing to compact")
	}
}

func TestCodexCompactionErrors(t *testing.T) {
	err := codexTurnError(map[string]any{"message": "Your input exceeds the context window of this model.", "codexErrorInfo": "contextWindowExceeded"})
	var cw *ContextWindowExceededError
	if !errors.As(err, &cw) {
		t.Fatalf("contextWindowExceeded must map to ContextWindowExceededError, got %T %v", err, err)
	}
	var limit *UsageLimitError
	if errors.As(codexTurnError(map[string]any{"message": "limit", "codexErrorInfo": "usageLimitExceeded"}), &limit) == false {
		t.Fatal("usageLimitExceeded must stay a usage limit")
	}
	for _, c := range []struct {
		err  codexRPCError
		want bool
	}{
		{codexRPCError{code: -32601, message: "Method not found"}, true},
		{codexRPCError{code: -32600, message: "Invalid request: unknown variant `thread/compact/start`, expected one of ..."}, true},
		{codexRPCError{code: -32600, message: "Invalid request: missing field `threadId`"}, false},
		{codexRPCError{code: -32603, message: "thread not loaded"}, false},
	} {
		if got := c.err.unknownMethod(); got != c.want {
			t.Errorf("unknownMethod(%d %q) = %v, want %v", c.err.code, c.err.message, got, c.want)
		}
	}
}

func TestMuseCompactionOutcome(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	done := msp.Item{Kind: "compaction", Status: "completed", Outcome: "compacted", TokensBefore: f(22192), TokensAfter: f(21322)}
	if !museCompactionSettled(done) || museCompactionErr(done) != nil {
		t.Fatalf("a compacted item settles without error")
	}
	if d := museCompactionDetail(done); d.BeforeTokens != 22192 || d.AfterTokens != 21322 {
		t.Fatalf("detail = %+v", d)
	}
	if museCompactionSettled(msp.Item{Kind: "compaction", Status: "inProgress"}) {
		t.Fatal("an in-progress compaction has not settled")
	}
	if err := museCompactionErr(msp.Item{Status: "completed", Outcome: "noop", FailureReason: "no_compactable_history"}); err == nil || !strings.Contains(err.Error(), "no_compactable_history") {
		t.Fatalf("noop = %v", err)
	}
	if err := museCompactionErr(msp.Item{Status: "failed", Outcome: "failed", FailureReason: "summarizer_failed"}); err == nil || !strings.Contains(err.Error(), "summarizer_failed") {
		t.Fatalf("failed = %v", err)
	}
	if err := museCompactionErr(msp.Item{Status: "cancelled", Outcome: "cancelled"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v", err)
	}
}

func TestProfileCompactForwardsOrRefuses(t *testing.T) {
	reg := NewRegistry(protocol.DaemonConfig{})
	demo, _ := reg.Get("demo")
	if !demo.Capabilities().SupportsCompaction {
		t.Fatal("the demo provider compacts")
	}
	if _, err := demo.RunTurn(context.Background(), TurnRequest{AgentID: "ag-1", Cwd: t.TempDir(), Prompt: "fill context"}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	res, err := demo.(Compactor).Compact(context.Background(), CompactRequest{TurnRequest: TurnRequest{AgentID: "ag-1"}}, newRecordingSink())
	if err != nil || res.Persistence == nil || res.Persistence.Provider != "demo" || res.Usage == nil || res.Usage.ContextWindowUsed != demoFilledContext/demoCompactedShare {
		t.Fatalf("demo compact = %+v, %v", res, err)
	}
	gemini, _ := reg.Get("gemini")
	if gemini.Capabilities().SupportsCompaction {
		t.Fatal("ACP providers cannot compact natively")
	}
	if _, err := gemini.(Compactor).Compact(context.Background(), CompactRequest{}, newRecordingSink()); !errors.Is(err, ErrCompactionUnsupported) {
		t.Fatalf("an ACP provider must refuse to compact, got %v", err)
	}
}

func TestClaudeTurnReportsContextWindowUsage(t *testing.T) {
	written := &lockedBuffer{}
	s := &claudeSession{stdin: nopWriteCloser{written}, exited: make(chan struct{})}
	t.Cleanup(func() {
		s.mu.Lock()
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.mu.Unlock()
	})
	turn := &claudeTurn{ctx: context.Background(), req: TurnRequest{Prompt: "fix the tests"}, sink: newRecordingSink(), done: make(chan struct{})}
	type outcome struct {
		res TurnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := s.run(turn)
		done <- outcome{res, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(written.String(), "\n") {
		if time.Now().After(deadline) {
			t.Fatal("the prompt was never written")
		}
		time.Sleep(5 * time.Millisecond)
	}
	assistant := func(input, cacheRead, output float64) map[string]any {
		return map[string]any{"type": "assistant", "message": map[string]any{
			"id": "msg-1", "role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": "Done."}},
			"usage":   map[string]any{"input_tokens": input, "cache_creation_input_tokens": 0.0, "cache_read_input_tokens": cacheRead, "output_tokens": output},
		}}
	}
	s.handle(assistant(10, 20000, 300))
	s.handle(assistant(12, 150000, 800))
	s.handle(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "Done.", "total_cost_usd": 0.42,
		"usage": map[string]any{"input_tokens": 22.0, "output_tokens": 1100.0},
		"modelUsage": map[string]any{
			"claude-haiku-4-5": map[string]any{"inputTokens": 900.0, "contextWindow": 200000.0},
			"claude-sonnet-5":  map[string]any{"inputTokens": 22.0, "cacheReadInputTokens": 170000.0, "contextWindow": 200000.0},
		},
	})
	var out outcome
	select {
	case out = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never settled")
	}
	if out.err != nil {
		t.Fatal(out.err)
	}
	u := out.res.Usage
	if u == nil || u.ContextWindowMaxTokens != 200000 || u.ContextWindowUsed != 12+150000+800 {
		t.Fatalf("usage = %+v, want the last request's 150812 of a 200000 window", u)
	}
}

func TestClaudeContextWindowPicksTheConversationModel(t *testing.T) {
	ev := map[string]any{"modelUsage": map[string]any{
		"claude-haiku-4-5": map[string]any{"inputTokens": 900.0, "contextWindow": 200000.0},
		"claude-opus-5-5":  map[string]any{"inputTokens": 40.0, "cacheReadInputTokens": 400000.0, "contextWindow": 1000000.0},
		"claude-no-window": map[string]any{"inputTokens": 9e6},
	}}
	if got := claudeContextWindow(ev); got != 1000000 {
		t.Fatalf("claudeContextWindow = %d, want the conversation model's 1000000", got)
	}
	if got := claudeContextWindow(map[string]any{}); got != 0 {
		t.Fatalf("without modelUsage the window is unknown, got %d", got)
	}
}
