package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// runFakeCodexInstructionsServer answers a turn with the instructions its thread was started or resumed with. Its configuration has developer instructions of its own.
func runFakeCodexInstructionsServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	told := map[string]any{}
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		result := map[string]any{}
		switch msg.Method {
		case "config/read":
			result["config"] = map[string]any{"developer_instructions": "From config.toml."}
		case "thread/start", "thread/resume":
			var params map[string]any
			_ = json.Unmarshal(msg.Params, &params)
			for _, k := range []string{"baseInstructions", "developerInstructions"} {
				if v, ok := params[k]; ok {
					told[k] = v
				}
			}
			result["thread"] = map[string]any{"id": "codex-app-1"}
		case "turn/start":
			result["turn"] = map[string]any{"id": "turn-1"}
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		if msg.Method == "turn/start" {
			text, _ := json.Marshal(told)
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "item/agentMessage/delta", "params": map[string]any{"delta": string(text)}})
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "turn-1", "status": "completed"}}})
		}
	}
}

// Kaji's instructions join the ones Codex works by and the user's own, on a new thread and on a resumed one; without any, the thread stays as configured.
func TestCodexKeepsItsOwnInstructions(t *testing.T) {
	resume := &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: "codex-app-1"}
	const both = `{"developerInstructions":"From config.toml.\n\nFrom Kaji."}`
	for name, tc := range map[string]struct {
		prompt string
		resume *protocol.SessionPersistenceHandle
		want   string
	}{
		"start":                      {prompt: "From Kaji.", want: both},
		"resume":                     {prompt: "From Kaji.", resume: resume, want: both},
		"start without instructions": {want: `{}`},
		"resume without":             {resume: resume, want: `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server-instructions")})
			sink := newRecordingSink()
			if _, err := cx.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "go", SystemPrompt: tc.prompt, Resume: tc.resume}, sink); err != nil {
				t.Fatal(err)
			}
			if sink.assistant != tc.want {
				t.Fatalf("thread was told %s, want %s", sink.assistant, tc.want)
			}
		})
	}
}
