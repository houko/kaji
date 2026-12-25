//go:build !js

package providers

import (
	"os/exec"
	"reflect"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCodexMcpConfig(t *testing.T) {
	servers := map[string]protocol.McpServerConfig{
		"kaji": {Type: "http", URL: "http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1", Headers: map[string]string{"Authorization": "Bearer tok"}},
		"docs": {Type: "stdio", Command: "docs-mcp", Args: []string{"--stdio"}, Env: map[string]string{"A": "1"}},
	}
	cfg := codexMcpConfig(servers)
	want := map[string]any{
		"mcp_servers.kaji": map[string]any{"url": "http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1", "http_headers": map[string]string{"Authorization": "Bearer tok"}},
		"mcp_servers.docs": map[string]any{"command": "docs-mcp", "args": []string{"--stdio"}, "env": map[string]string{"A": "1"}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config mismatch:\n got %#v\nwant %#v", cfg, want)
	}

	dotted := codexMcpConfig(map[string]protocol.McpServerConfig{"a.b": {Type: "http", URL: "http://x"}})
	if _, ok := dotted["mcp_servers"]; !ok || len(dotted) != 1 {
		t.Fatalf("a dotted server name needs the whole table: %#v", dotted)
	}
	if codexMcpConfig(nil) != nil {
		t.Fatal("no servers should produce no config")
	}

	args := codexMcpConfigArgs(servers)
	wantArgs := []string{
		"-c", `mcp_servers.docs={args = ['--stdio'], command = 'docs-mcp', env = {A = '1'}}`,
		"-c", `mcp_servers.kaji={http_headers = {Authorization = 'Bearer tok'}, url = 'http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1'}`,
	}
	if !slices.Equal(args, wantArgs) {
		t.Fatalf("args mismatch:\n got %q\nwant %q", args, wantArgs)
	}
}

func TestApplyTurnEnvKeepsExistingEnv(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Env = []string{"BASE=1"}
	applyTurnEnv(cmd, map[string]string{"KAJI_SESSION_ID": "se-1", "KAJI_SESSION_CWD": "/w"})
	want := []string{"BASE=1", "KAJI_SESSION_CWD=/w", "KAJI_SESSION_ID=se-1"}
	if !slices.Equal(cmd.Env, want) {
		t.Fatalf("env: %q", cmd.Env)
	}

	inherit := exec.Command("true")
	applyTurnEnv(inherit, map[string]string{"KAJI_SESSION_ID": "se-2"})
	if len(inherit.Env) == 0 || inherit.Env[len(inherit.Env)-1] != "KAJI_SESSION_ID=se-2" {
		t.Fatalf("inherited env should gain the session id: %d entries", len(inherit.Env))
	}

	untouched := exec.Command("true")
	applyTurnEnv(untouched, nil)
	if untouched.Env != nil {
		t.Fatal("no extra env should leave the command inheriting the daemon env")
	}
}

func TestCodexSupportsSteering(t *testing.T) {
	var p Provider = NewCodexProvider(protocol.ProviderUserConf{})
	sp, ok := p.(SteeringProvider)
	if !ok || !sp.SupportsSteering() {
		t.Fatal("codex should report steering support")
	}
	if sp, ok := Provider(NewMuseProvider(protocol.ProviderUserConf{})).(SteeringProvider); !ok || !sp.SupportsSteering() {
		t.Fatal("muse should report steering support")
	}
	if _, ok := Provider(NewMockProvider()).(SteeringProvider); ok {
		t.Fatal("the demo provider cannot steer")
	}
}
