package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestClampAgentMode(t *testing.T) {
	cases := []struct{ mode, ceiling, want string }{
		{"full-access", AgentModeDefault, AgentModeDefault},
		{"bypassPermissions", AgentModeDefault, AgentModeDefault},
		{"", AgentModeDefault, AgentModeDefault},
		{"default", AgentModeDefault, AgentModeDefault},
		{"plan", AgentModeDefault, AgentModePlan},
		{"default", AgentModePlan, AgentModePlan},
		{"read-only", AgentModePlan, "read-only"},
		{"", AgentModePlan, AgentModePlan},
		{"full-access", AgentModeFullAccess, "full-access"},
		{"yolo", AgentModeFullAccess, "yolo"},
		{"", AgentModeFullAccess, ""},
	}
	for _, c := range cases {
		if got := ClampAgentMode(c.mode, c.ceiling); got != c.want {
			t.Errorf("ClampAgentMode(%q, %q) = %q, want %q", c.mode, c.ceiling, got, c.want)
		}
	}
}

func TestAgentModeCeilingNeedsWorkspaceManage(t *testing.T) {
	full := AccessPrincipal{MaxAgentMode: AgentModeFullAccess, Permissions: []DaemonPermission{PermWorkspaceRead, PermWorkspaceWrite}}
	if got := full.AgentModeCeiling(); got != AgentModeDefault {
		t.Fatalf("full access without workspace.manage must fall back to default, got %s", got)
	}
	full.Permissions = append(full.Permissions, PermWorkspaceManage)
	if got := full.AgentModeCeiling(); got != AgentModeFullAccess {
		t.Fatalf("got %s", got)
	}
	device := AccessPrincipal{Permissions: []DaemonPermission{PermWorkspaceWrite}}
	if got := device.AgentModeCeiling(); got != AgentModeDefault {
		t.Fatalf("paired devices without workspace.manage get default, got %s", got)
	}
	plan := AccessPrincipal{MaxAgentMode: AgentModePlan, Permissions: AllDaemonPermissions}
	if got := plan.AgentModeCeiling(); got != AgentModePlan {
		t.Fatalf("an explicit plan ceiling wins, got %s", got)
	}
}

func TestMCPClientPresets(t *testing.T) {
	for _, p := range MCPClientPresets {
		perms, _, err := MCPClientPresetGrant(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := MCPClientPresetFor(perms); got != p {
			t.Fatalf("round trip of %s gave %q", p, got)
		}
	}
	if _, _, err := MCPClientPresetGrant("owner"); err == nil {
		t.Fatal("unknown presets must be rejected")
	}
}

func TestPrincipalExpired(t *testing.T) {
	now := time.Now()
	past, future := now.Add(-time.Second), now.Add(time.Hour)
	if (AccessPrincipal{}).Expired(now) {
		t.Fatal("principals without expiry never expire")
	}
	if !(AccessPrincipal{ExpiresAt: &past}).Expired(now) || (AccessPrincipal{ExpiresAt: &future}).Expired(now) {
		t.Fatal("expiry comparison is wrong")
	}
}

func TestBuildMCPClientCommands(t *testing.T) {
	const url, token = "https://kaji.example.com/mcp/agents", "kji_mcp_abc-123_x"
	cmds := BuildMCPClientCommands(url, token)
	if cmds.Claude != "claude mcp add --transport http kaji https://kaji.example.com/mcp/agents --header 'Authorization: Bearer kji_mcp_abc-123_x'" {
		t.Fatalf("claude: %s", cmds.Claude)
	}
	if cmds.Codex != "export KAJI_MCP_TOKEN=kji_mcp_abc-123_x && codex mcp add kaji --url https://kaji.example.com/mcp/agents --bearer-token-env-var KAJI_MCP_TOKEN" {
		t.Fatalf("codex: %s", cmds.Codex)
	}
	var generic struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(cmds.Generic), &generic); err != nil {
		t.Fatal(err)
	}
	entry := generic.MCPServers["kaji"]
	if entry.Type != "http" || entry.URL != url || entry.Headers["Authorization"] != "Bearer "+token {
		t.Fatalf("generic: %s", cmds.Generic)
	}
	quoted := BuildMCPClientCommands("http://127.0.0.1:7000/mcp/agents?name=it's", token)
	if !strings.Contains(quoted.Claude, `"http://127.0.0.1:7000/mcp/agents?name=it's"`) {
		t.Fatalf("single quotes must be escaped: %s", quoted.Claude)
	}
}

func TestResolveAgentMode(t *testing.T) {
	modes := func(ids ...string) []AgentMode {
		out := make([]AgentMode, len(ids))
		for i, id := range ids {
			out[i].ID = id
		}
		return out
	}
	kaji := modes("default", "auto", "plan", "full-access")
	muse := modes("onRequest", "promptUnmatched", "denyUnmatched", "allowAll")
	opencode := modes("build", "auto", "plan")
	cases := []struct {
		modes      []AgentMode
		mode, want string
	}{
		{kaji, "full-access", "full-access"},
		{kaji, "auto", "auto"},
		{kaji, "yolo", ""},
		{muse, "full-access", "allowAll"},
		{muse, "plan", "denyUnmatched"},
		{muse, "default", "onRequest"},
		{muse, "promptUnmatched", "promptUnmatched"},
		{muse, "bogus", ""},
		{opencode, "default", "build"},
		// The auto beside build is Kaji's reviewed mode, which is not full access.
		{opencode, "full-access", ""},
		{modes("agent", "auto", "ask"), "full-access", "agent"},
		{modes("read-only", "auto"), "full-access", "auto"},
		{modes("read-only", "auto"), "plan", "read-only"},
		{modes("Default", "YOLO"), "full-access", "YOLO"},
		{nil, "default", ""},
	}
	for _, c := range cases {
		if got := ResolveAgentMode(c.modes, c.mode); got != c.want {
			t.Errorf("ResolveAgentMode(%v, %q) = %q, want %q", c.modes, c.mode, got, c.want)
		}
	}
}
