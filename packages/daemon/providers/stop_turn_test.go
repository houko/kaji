//go:build !js

package providers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// speechSink calls spoke when the agent begins to answer.
type speechSink struct {
	*recordingSink
	spoke func()
}

func (s *speechSink) OnAssistantDelta(text string) {
	s.recordingSink.OnAssistantDelta(text)
	s.spoke()
}

// scriptedAgent writes a fake CLI that runs body, a shell script in which `await WORD` reads its input up to a line with WORD.
func scriptedAgent(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLIs are shell scripts")
	}
	path := filepath.Join(t.TempDir(), "agent")
	writeScript(t, path, "#!/bin/sh\nawait() { while read -r line; do case $line in *\"$1\"*) return 0;; esac; done; exit 0; }\n"+body)
	return path
}

func fakeACPProvider(bin string) Provider {
	return NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake", Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
}

func fakePiProvider(bin string) Provider {
	return NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: "pi"}, protocol.ProviderUserConf{BinaryPath: bin})
}

const (
	fakeACPHandshake = `await initialize
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
await session/new
echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s"}}'
await session/prompt
echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"working"}}}}'
`
	fakePiHandshake = `await get_state
echo '{"id":"kaji-1","type":"response","command":"get_state","success":true,"data":{}}'
await get_session_stats
echo '{"id":"kaji-2","type":"response","command":"get_session_stats","success":true,"data":{}}'
await '"prompt"'
`
	fakePiSpeaks = `echo '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"working"}}'
`
)

// Stopping a turn asks the agent to stop and gives it time to end what it runs: an agent that is killed at once leaves its commands behind.
func TestStoppedTurnLetsTheAgentCleanUp(t *testing.T) {
	cases := []struct {
		name string
		make func(string) Provider
		body string
	}{
		{"codex", func(bin string) Provider { return NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}) }, `await '"initialize"'
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
await thread/start
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}'
await turn/start
echo '{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}'
echo '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"i","delta":"working"}}'
await turn/interrupt
echo '{"jsonrpc":"2.0","id":"4","result":{}}'
while read -r line; do :; done
sleep 0.3
echo stopped > "$STOPPED"
`},
		{"acp", fakeACPProvider, fakeACPHandshake + `await session/cancel
sleep 0.3
echo stopped > "$STOPPED"
echo '{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}'
await never
`},
		{"pi while it answers the prompt request", fakePiProvider, fakePiHandshake + fakePiSpeaks + `await '"abort"'
sleep 0.3
echo stopped > "$STOPPED"
echo '{"id":"kaji-4","type":"response","command":"abort","success":true}'
await never
`},
		{"pi after the prompt request", fakePiProvider, fakePiHandshake + `echo '{"id":"kaji-3","type":"response","command":"prompt","success":true}'
` + fakePiSpeaks + `await '"abort"'
sleep 0.3
echo stopped > "$STOPPED"
echo '{"id":"kaji-4","type":"response","command":"abort","success":true}'
await never
`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stopped := filepath.Join(t.TempDir(), "stopped")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sink := &speechSink{recordingSink: newRecordingSink(), spoke: cancel}
			res, err := tc.make(scriptedAgent(t, tc.body)).RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", Env: map[string]string{"STOPPED": stopped}}, sink)
			if !errors.Is(err, context.Canceled) || res.LastText != "working" {
				t.Fatalf("text = %q, err = %v", res.LastText, err)
			}
			if _, err := os.Stat(stopped); err != nil {
				t.Fatal("the agent was killed before it could stop its work")
			}
		})
	}
}

// What Codex still says between the stop and its answer to turn/interrupt belongs to the turn: its text and the tokens it used.
func TestStoppedCodexTurnKeepsWhatCameBeforeTheAnswer(t *testing.T) {
	bin := scriptedAgent(t, `await '"initialize"'
echo '{"jsonrpc":"2.0","id":"1","result":{}}'
await thread/start
echo '{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}'
await turn/start
echo '{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}'
echo '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"i","delta":"working"}}'
await turn/interrupt
echo '{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"i","delta":" on it"}}'
echo '{"jsonrpc":"2.0","method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"tu","tokenUsage":{"total":{"inputTokens":70,"outputTokens":7},"last":{"inputTokens":70,"outputTokens":7}}}}'
echo '{"jsonrpc":"2.0","id":"4","result":{}}'
await never
`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sink := &speechSink{recordingSink: newRecordingSink(), spoke: cancel}
	res, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, sink)
	if !errors.Is(err, context.Canceled) || res.LastText != "working on it" {
		t.Fatalf("text = %q, err = %v", res.LastText, err)
	}
	if res.Usage == nil || res.Usage.InputTokens != 70 || res.Usage.OutputTokens != 7 {
		t.Fatalf("usage = %+v", res.Usage)
	}
}

// An agent that ignores the request to stop is killed.
func TestStoppedTurnKillsAnAgentThatIgnoresIt(t *testing.T) {
	for name, tc := range map[string]struct {
		make func(string) Provider
		body string
	}{
		"acp": {fakeACPProvider, fakeACPHandshake},
		"pi":  {fakePiProvider, fakePiHandshake + fakePiSpeaks},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sink := &speechSink{recordingSink: newRecordingSink(), spoke: cancel}
			start := time.Now()
			_, err := tc.make(scriptedAgent(t, tc.body+"exec sleep 30\n")).RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, sink)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}
			if took := time.Since(start); took > 15*time.Second {
				t.Fatalf("the stopped turn went on for %s", took)
			}
		})
	}
}

// A finished turn ends although the agent, or a command it left running, keeps the process's output open.
func TestFinishedTurnDoesNotWaitForALingeringAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		make func(string) Provider
		body string
	}{
		"acp": {fakeACPProvider, fakeACPHandshake + `echo '{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}'
`},
		"pi": {fakePiProvider, fakePiHandshake + fakePiSpeaks + `echo '{"id":"kaji-3","type":"response","command":"prompt","success":true}'
echo '{"type":"agent_end"}'
await get_session_stats
echo '{"id":"kaji-4","type":"response","command":"get_session_stats","success":true,"data":{}}'
`},
	} {
		for end, last := range map[string]string{"agent": "exec sleep 30\n", "command": "sleep 30 &\nexit 0\n"} {
			t.Run(name+"/"+end, func(t *testing.T) {
				start := time.Now()
				res, err := tc.make(scriptedAgent(t, tc.body+last)).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
				if err != nil || res.LastText != "working" {
					t.Fatalf("text = %q, err = %v", res.LastText, err)
				}
				if took := time.Since(start); took > 15*time.Second {
					t.Fatalf("the finished turn went on for %s", took)
				}
			})
		}
	}
}

func allowOnce(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
	return protocol.PermissionAllowOnce, nil
}

// Closing a Claude session lets Claude Code end its background shells, which run in process groups of their own and outlive a killed parent.
func TestClaudeCloseLetsItCleanUp(t *testing.T) {
	stopped := filepath.Join(t.TempDir(), "stopped")
	bin := scriptedAgent(t, `trap 'echo stopped > "$STOPPED"; exit 0' TERM
await '"type":"user"'
echo '{"type":"assistant","session_id":"s","message":{"content":[{"type":"text","text":"done"}]}}'
echo '{"type":"result","subtype":"success","session_id":"s"}'
while :; do sleep 0.05; done
`)
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	if _, err := cl.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", AskPermission: allowOnce, Env: map[string]string{"STOPPED": stopped}}, newRecordingSink()); err != nil {
		t.Fatal(err)
	}
	cl.sessions.mu.Lock()
	sess := cl.sessions.bySession["a"]
	cl.sessions.mu.Unlock()
	cl.CloseSession("a")
	select {
	case <-sess.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the closed session did not exit")
	}
	if _, err := os.Stat(stopped); err != nil {
		t.Fatal("Claude Code was killed before it could end its background shells")
	}
}

// A Claude process that stopped reading its input must not keep a stopped turn running.
func TestClaudeStopWhileThePromptIsWritten(t *testing.T) {
	bin := scriptedAgent(t, "exec sleep 60\n")
	cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := cl.RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: strings.Repeat("x", 1<<20), AskPermission: allowOnce}, newRecordingSink())
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(claudeInterruptGrace + 10*time.Second):
		t.Fatal("the stopped turn is still running")
	}
}

// Claude Code writes a message in one line, whatever its size.
func TestClaudeReadsVeryLongLines(t *testing.T) {
	const size = 17 << 20
	bin := scriptedAgent(t, `case "$*" in *--input-format*) await '"type":"user"';; esac
printf '{"type":"assistant","session_id":"s","message":{"content":[{"type":"text","text":"'
head -c 17825792 /dev/zero | tr '\0' a
echo '"}]}}'
echo '{"type":"result","subtype":"success","session_id":"s"}'
case "$*" in *--input-format*) await never;; esac
`)
	for name, ask := range map[string]func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error){"session": allowOnce, "one shot": nil} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cl := NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin})
			defer cl.CloseSession("a")
			res, err := cl.RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", AskPermission: ask}, newRecordingSink())
			if err != nil || len(res.LastText) != size {
				t.Fatalf("read %d bytes, err = %v", len(res.LastText), err)
			}
		})
	}
}
