//go:build unix && !js

package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func kajiMcp(agent string) map[string]protocol.McpServerConfig {
	return map[string]protocol.McpServerConfig{"kaji": {Type: "http", URL: "http://127.0.0.1:1/mcp?callerAgentId=" + agent, Headers: map[string]string{"Authorization": "Bearer token-" + agent}}}
}

func TestOpenCode2TurnsRunOverACPWithTheAgentsMcpServers(t *testing.T) {
	t.Setenv("OPENCODE_SERVER_URL", "")
	t.Setenv("KAJI_OPENCODE_TRANSPORT", "")
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("FAKE_CALLS", calls)
	bin := writeHelperWrapper(t, "opencode-v2")
	for name, tc := range map[string]struct {
		conf   protocol.ProviderUserConf
		launch LaunchOverride
	}{
		"default binary":  {conf: protocol.ProviderUserConf{BinaryPath: bin}},
		"profile command": {launch: LaunchOverride{Command: []string{bin}}},
	} {
		t.Run(name, func(t *testing.T) {
			oc := NewOpenCodeProvider(tc.conf)
			res, err := oc.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", McpServers: kajiMcp("a"), Launch: tc.launch}, newRecordingSink())
			want := "hi|kaji http://127.0.0.1:1/mcp?callerAgentId=a Authorization=Bearer token-a"
			if err != nil || res.LastText != want {
				t.Fatalf("reply = %q, %v; want %q", res.LastText, err, want)
			}
			if res.Persistence == nil || res.Persistence.Provider != "opencode" || res.Persistence.SessionID != "ses_2" {
				t.Fatalf("persistence = %+v", res.Persistence)
			}
		})
	}

	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	session := &protocol.AgentPersistenceHandle{Provider: "opencode", SessionID: "ses_2"}
	res, err := oc.Compact(context.Background(), CompactRequest{TurnRequest: TurnRequest{Cwd: t.TempDir(), Resume: session, SystemPrompt: "rules"}}, newRecordingSink())
	if err != nil || res.LastText != "/compact|" {
		t.Fatalf("compact prompt = %q, %v", res.LastText, err)
	}
	if _, err := oc.RewindConversation(context.Background(), RewindRequest{Mode: "both", Session: session, DropTurns: 1}); !errors.Is(err, ErrRewindUnsupported) {
		t.Fatalf("rewind err = %v, want ErrRewindUnsupported", err)
	}
}

// Reopening a session must not repeat the earlier conversation as output of the new turn, whichever call the agent offers.
func TestACPResumeDoesNotRepeatHistory(t *testing.T) {
	for name, tc := range map[string]struct{ noResume, method string }{
		"resume":    {"", "session/resume"},
		"load only": {"1", "session/load"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("FAKE_CALLS", calls)
			t.Setenv("FAKE_NO_RESUME", tc.noResume)
			p := NewACPProvider(ACPProviderSpec{ID: "x", Label: "X", Command: writeHelperWrapper(t, "opencode-v2"), Args: []string{"acp"}}, protocol.ProviderUserConf{})
			sink := newRecordingSink()
			res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "next", Resume: &protocol.AgentPersistenceHandle{SessionID: "ses_2"}}, sink)
			if err != nil || res.LastText != "next|" || sink.assistant != "next|" {
				t.Fatalf("reply = %q, streamed %q, %v", res.LastText, sink.assistant, err)
			}
			got, _ := os.ReadFile(calls)
			if want := "initialize\n" + tc.method + "\nsession/prompt\n"; string(got) != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

// writeFakeOpenCode1 writes an OpenCode 1 stand-in that appends each server's and run's agent id and inline config to a log. Its server announces itself without listening, so turns go on to `run`.
func writeFakeOpenCode1(t *testing.T) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	bin = filepath.Join(dir, "opencode")
	script := fmt.Sprintf(`#!/bin/sh
[ "$1" = --version ] && { echo 1.19.6; exit 0; }
printf '%%s\t%%s\t%%s\n' "$1" "$KAJI_AGENT_ID" "$OPENCODE_CONFIG_CONTENT" >> %q
[ "$1" = run ] && { echo '{"type":"text","sessionID":"ses_1","part":{"text":"ok"}}'; exit 0; }
echo "opencode server listening on http://127.0.0.1:$3"
exec sleep 600
`, log)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func TestOpenCode1McpTurnsGetTheirOwnProcess(t *testing.T) {
	t.Setenv("OPENCODE_SERVER_URL", "")
	t.Setenv("KAJI_OPENCODE_TRANSPORT", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"theme":"x","mcp":{"mine":{"type":"local","command":["m"]}}}`)
	bin, log := writeFakeOpenCode1(t)
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	for _, agent := range []string{"a", "b"} {
		res, err := oc.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", McpServers: kajiMcp(agent), Env: map[string]string{"KAJI_AGENT_ID": agent}}, newRecordingSink())
		if err != nil || res.LastText != "ok" {
			t.Fatalf("turn of %s: %q, %v", agent, res.LastText, err)
		}
	}
	oc.mu.Lock()
	left, shared := len(oc.serves), oc.srvCmd
	oc.mu.Unlock()
	if left != 0 || shared != nil {
		t.Fatalf("servers left after the turns: %d, shared %v", left, shared)
	}
	data, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 {
		t.Fatalf("log = %q, want a server and a run per agent", lines)
	}
	for i, line := range lines {
		f := strings.SplitN(line, "\t", 3)
		agent, cmd := []string{"a", "a", "b", "b"}[i], []string{"serve", "run"}[i%2]
		if f[0] != cmd || f[1] != agent {
			t.Fatalf("line %d = %q, want %s of agent %s", i, line, cmd, agent)
		}
		var cfg struct {
			Theme string                    `json:"theme"`
			Mcp   map[string]map[string]any `json:"mcp"`
		}
		if err := json.Unmarshal([]byte(f[2]), &cfg); err != nil {
			t.Fatal(err)
		}
		kaji := cfg.Mcp["kaji"]
		headers, _ := kaji["headers"].(map[string]any)
		if cfg.Theme != "x" || cfg.Mcp["mine"] == nil || kaji["type"] != "remote" || kaji["oauth"] != false || headers["Authorization"] != "Bearer token-"+agent {
			t.Fatalf("config of %s = %s", agent, f[2])
		}
	}
}

func TestOpenCodeMcpConfig(t *testing.T) {
	got, err := openCodeMcpConfig("", map[string]protocol.McpServerConfig{
		"files": {Type: "stdio", Command: "srv", Args: []string{"-x"}, Env: map[string]string{"K": "v"}},
		"open":  {Type: "http", URL: "https://example.com/mcp"},
	})
	want := `{"mcp":{"files":{"command":["srv","-x"],"enabled":true,"environment":{"K":"v"},"type":"local"},"open":{"enabled":true,"type":"remote","url":"https://example.com/mcp"}}}`
	if err != nil || got != want {
		t.Fatalf("config = %s, %v", got, err)
	}
	if _, err := openCodeMcpConfig("{ // comment", nil); err == nil {
		t.Fatal("an unreadable inline config must be reported, not replaced")
	}
}
