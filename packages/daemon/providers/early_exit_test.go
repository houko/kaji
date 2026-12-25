//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// exitAfter is a fake CLI that answers the requests in replies in turn, then reads one more, says why it gives up and exits with code.
func exitAfter(t *testing.T, replies []string, stderr string, code int) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLIs are shell scripts")
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	for _, r := range replies {
		// Notifications carry no id and get no answer.
		b.WriteString("while read -r line; do case $line in *'\"id\"'*|*'\"type\":\"user\"'*) break;; esac; done\n")
		fmt.Fprintf(&b, "echo '%s'\n", r)
	}
	b.WriteString("while read -r line; do case $line in *'\"id\"'*|*'\"type\":\"user\"'*) break;; esac; done\n")
	if stderr != "" {
		fmt.Fprintf(&b, "echo '%s' >&2\n", stderr)
	}
	fmt.Fprintf(&b, "exit %d\n", code)
	path := filepath.Join(t.TempDir(), "agent")
	writeScript(t, path, b.String())
	return path
}

// A provider that exits before its turn is over fails the turn with what it wrote to stderr, or else with how it exited, whatever step it had reached.
func TestEarlyExitSaysWhy(t *testing.T) {
	codex := func(bin string) Provider { return NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}) }
	acp := func(bin string) Provider {
		return NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake", Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
	}
	pi := func(bin string) Provider {
		return NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: "pi"}, protocol.ProviderUserConf{BinaryPath: bin})
	}
	claude := func(bin string) Provider { return NewClaudeProvider(protocol.ProviderUserConf{BinaryPath: bin}) }
	// Claude keeps an interactive session only for a caller that answers permission requests.
	ask := func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		return protocol.PermissionDeny, nil
	}
	codexSteps := []string{
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}`,
	}
	acpSteps := []string{
		`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s"}}`,
	}
	piSteps := []string{`{"id":"kaji-1","type":"response","command":"get_state","success":true,"data":{}}`}
	cases := []struct {
		name    string
		make    func(string) Provider
		replies []string
	}{
		{"codex thread/start", codex, codexSteps[:1]},
		{"codex turn/start", codex, codexSteps},
		{"acp initialize", acp, nil},
		{"acp session/new", acp, acpSteps[:1]},
		{"acp session/prompt", acp, acpSteps},
		{"pi get_state", pi, nil},
		{"pi prompt", pi, piSteps},
		{"claude start", claude, nil},
	}
	for _, tc := range cases {
		for _, end := range []struct {
			name, stderr string
			code         int
			want         string
		}{
			{"stderr", "not signed in", 3, "not signed in"},
			{"silent", "", 3, "exit status 3"},
			{"silent success", "", 0, "exited before"},
		} {
			t.Run(tc.name+"/"+end.name, func(t *testing.T) {
				p := tc.make(exitAfter(t, tc.replies, end.stderr, end.code))
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, err := p.RunTurn(ctx, TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi", AskPermission: ask}, newRecordingSink())
				if err == nil || !strings.Contains(err.Error(), end.want) {
					t.Fatalf("err = %v, want it to say %q", err, end.want)
				}
			})
		}
	}
}

// An app-server that dies in the middle of its answer has not finished the turn.
func TestCodexExitMidAnswerFails(t *testing.T) {
	bin := exitAfter(t, []string{
		`{"jsonrpc":"2.0","id":"1","result":{}}`,
		`{"jsonrpc":"2.0","id":"2","result":{"thread":{"id":"th"}}}`,
		`{"jsonrpc":"2.0","id":"3","result":{"turn":{"id":"tu"}}}
{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"tu","itemId":"i","delta":"Half an ans"}}`,
	}, "out of memory", 137)
	// The script exits on the next request or at the end of its input; end it right after the delta instead.
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(body), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "while ") {
			lines = append(lines[:i], lines[i+1:]...)
			break
		}
	}
	writeScript(t, bin, strings.Join(lines, "\n"))
	res, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
	if err == nil || err.Error() != "out of memory" || res.LastText != "Half an ans" {
		t.Fatalf("text = %q, err = %v", res.LastText, err)
	}
}

// A child the provider left behind with its stderr open must not keep the failed turn running.
func TestEarlyExitWithSurvivingChild(t *testing.T) {
	bin := exitAfter(t, nil, "not signed in", 3)
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	writeScript(t, bin, strings.Replace(string(body), "#!/bin/sh\n", "#!/bin/sh\nsleep 20 </dev/null >/dev/null &\n", 1))
	start := time.Now()
	p := NewACPProvider(ACPProviderSpec{ID: "fake", Label: "Fake", Command: "fake", Args: []string{"acp"}}, protocol.ProviderUserConf{BinaryPath: bin})
	_, err = p.RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
	if err == nil || err.Error() != "not signed in" {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the turn failed only after %s", took)
	}
}

// A process killed because its turn was stopped is a canceled turn, not a failed one.
func TestStoppedTurnIsCanceledNotFailed(t *testing.T) {
	var gone strings.Builder
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := harnessExitError(ctx, "Fake", io.EOF, nil, nil, &gone); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
