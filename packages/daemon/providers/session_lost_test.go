//go:build !js

package providers

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An agent that no longer has the conversation says so in its own way; the answers here are recorded from the CLIs. Anything else that goes wrong on the way keeps the conversation.
func TestLostSessionIsTold(t *testing.T) {
	ask := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionDeny, nil
	}
	codex := func(bin string) Provider { return NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}) }
	acp := func(bin string) Provider {
		return NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake", Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
	}
	pi := func(bin string) Provider {
		return NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: "pi"}, protocol.ProviderUserConf{BinaryPath: bin})
	}
	claude := func(bin string) Provider { return NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin}) }

	const (
		claudeMissing = "No conversation found with session ID: 0b1c"
		codexReady    = `{"jsonrpc":"2.0","id":"1","result":{}}`
		acpReady      = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}`
	)
	for _, c := range []struct {
		name    string
		make    func(string) Provider
		oneShot bool
		id      string
		replies []string
		stderr  string
		lost    bool
	}{
		{name: "claude", make: claude, id: "0b1c", lost: true,
			replies: []string{`{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":0,"session_id":"77aa","total_cost_usd":0,"errors":["` + claudeMissing + `"]}`}},
		{name: "claude says it on stderr only", make: claude, id: "0b1c", stderr: claudeMissing, lost: true},
		{name: "claude -p", make: claude, oneShot: true, id: "0b1c", stderr: claudeMissing, lost: true},
		{name: "claude exits for another reason", make: claude, id: "0b1c", stderr: "not signed in"},
		{name: "codex", make: codex, id: "th", lost: true,
			replies: []string{codexReady, `{"jsonrpc":"2.0","id":"2","error":{"code":-32600,"message":"no rollout found for thread id th"}}`}},
		{name: "codex, malformed id", make: codex, id: "th", lost: true,
			replies: []string{codexReady, `{"jsonrpc":"2.0","id":"2","error":{"code":-32600,"message":"invalid session id: invalid character"}}`}},
		{name: "codex fails to resume", make: codex, id: "th",
			replies: []string{codexReady, `{"jsonrpc":"2.0","id":"2","error":{"code":-32603,"message":"failed to load configuration"}}`}},
		{name: "gemini", make: acp, id: "s", lost: true,
			replies: []string{acpReady, `{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"Internal error","data":{"details":"Invalid session identifier \"s\"."}}}`}},
		{name: "qwen", make: acp, id: "s", lost: true,
			replies: []string{acpReady, `{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"Resource not found: session:s"}}`}},
		{name: "opencode", make: acp, id: "s", lost: true,
			replies: []string{acpReady, `{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"Invalid params: session not found: s"}}`}},
		{name: "kimi signed out", make: acp, id: "s",
			replies: []string{acpReady, `{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Authentication required"}}`}},
		{name: "acp service out of reach", make: acp, id: "s",
			replies: []string{acpReady, `{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"503 Service Unavailable"}}`}},
		{name: "pi", make: pi, id: "abc", stderr: `No session found matching '\''abc'\''`, lost: true},
		{name: "pi, session file gone", make: pi, id: filepath.Join(t.TempDir(), "gone.jsonl"), lost: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.make(exitAfter(t, c.replies, c.stderr, 1))
			if cl, ok := p.(*ClaudeProvider); ok {
				t.Cleanup(func() { cl.CloseSession("a") })
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			req := TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: c.id}}
			if !c.oneShot {
				req.AskPermission = ask
			}
			_, err := p.RunTurn(ctx, req, newRecordingSink())
			var lost *SessionLostError
			if err == nil || errors.As(err, &lost) != c.lost {
				t.Fatalf("err = %#v, want lost %v", err, c.lost)
			}
		})
	}
}

// An agent that cannot reopen sessions at all starts a new one, as it does for every turn.
func TestACPWithoutReloadStartsANewSession(t *testing.T) {
	bin := exitAfter(t, []string{
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
		`{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"Internal error"}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"new"}}`,
		`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`,
	}, "", 0)
	p := NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake", Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
	res, err := p.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: "s"}}, newRecordingSink())
	if err != nil || res.Persistence == nil || res.Persistence.ProviderSessionID != "new" {
		t.Fatalf("persistence = %+v, err = %v", res.Persistence, err)
	}
}
