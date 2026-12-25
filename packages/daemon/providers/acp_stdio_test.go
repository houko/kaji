//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// acpLargeChunk is bigger than the 4 MB line cap the ACP client's scanner had, which ended such a turn as a silent EOF.
const acpLargeChunk = 6 * 1024 * 1024

// runFakeLargeACPServer answers like an ACP agent that prints a banner on stdout, then either streams one message chunk over 4 MB (prompt "big") or fails the prompt with an error carrying data (prompt "fail").
func runFakeLargeACPServer() {
	w := bufio.NewWriter(os.Stdout)
	send := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = w.Write(append(b, '\n'))
		_ = w.Flush()
	}
	_, _ = fmt.Fprintln(w, "large-agent v1 ready")
	_ = w.Flush()
	r := bufio.NewReader(os.Stdin)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg rpcEnvelope
		if json.Unmarshal(line, &msg) != nil || msg.Method == "" {
			continue
		}
		switch msg.Method {
		case "initialize":
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "large-1"}})
			send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "large-1", "update": map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []map[string]string{{"name": "swarm"}}}}})
		case "session/prompt":
			var params struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			if len(params.Prompt) > 0 && params.Prompt[len(params.Prompt)-1].Text == "fail" {
				send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32603, "message": "Internal error", "data": map[string]any{"details": "model quota exceeded"}}})
				continue
			}
			text := ""
			if len(params.Prompt) > 0 && params.Prompt[0].Text == "big" {
				text = strings.Repeat("a", acpLargeChunk)
			} else {
				for _, part := range params.Prompt {
					text += part.Text
				}
			}
			send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "large-1", "update": map[string]any{
				"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text},
			}}})
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
}

func TestAntigravitySwarmCommandPrecedesSystemContext(t *testing.T) {
	bin := writeHelperWrapper(t, "acp-large")
	for _, id := range []string{"antigravity", "other"} {
		p := NewACPProvider(ACPProviderSpec{ID: id, Label: id, Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{})
		res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "/swarm verify build", SystemPrompt: "workspace only"}, newRecordingSink())
		want := "<system-instructions>\nworkspace only\n</system-instructions>/swarm verify build"
		if id == "antigravity" {
			want = "/swarm <system-instructions>\nworkspace only\n</system-instructions>\nverify build"
		}
		if err != nil || res.LastText != want {
			t.Fatalf("%s: %q, %v", id, res.LastText, err)
		}
	}
}

func TestACPTurnReadsMessageOverOldLineCap(t *testing.T) {
	bin := writeHelperWrapper(t, "acp-large")
	p := NewACPProvider(ACPProviderSpec{ID: "large", Label: "Large", Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{})
	sink := newRecordingSink()
	res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "big"}, sink)
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if len(res.LastText) != acpLargeChunk {
		t.Fatalf("last text has %d bytes, want %d", len(res.LastText), acpLargeChunk)
	}
	if res.Persistence == nil || res.Persistence.ProviderSessionID != "large-1" {
		t.Fatalf("persistence = %+v", res.Persistence)
	}
}

func TestACPTurnErrorKeepsData(t *testing.T) {
	bin := writeHelperWrapper(t, "acp-large")
	p := NewACPProvider(ACPProviderSpec{ID: "large", Label: "Large", Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{})
	_, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "fail"}, newRecordingSink())
	var rpcErr *stdiorpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32603 {
		t.Fatalf("err = %v (%T), want the prompt's error response", err, err)
	}
	if !strings.Contains(err.Error(), `acp session/prompt: Internal error ({"details":"model quota exceeded"})`) {
		t.Fatalf("message = %q, want the error data", err.Error())
	}
}
