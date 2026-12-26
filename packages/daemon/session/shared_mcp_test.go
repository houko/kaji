//go:build !js

package session

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSharedMcpServersReachEverySession(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	// recordingProvider takes no MCP servers.
	reg.Register(&recordingProvider{id: "alpha"})
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	shared := protocol.McpServerConfig{Type: "http", URL: "https://example.com/shared"}
	own := protocol.McpServerConfig{Type: "stdio", Command: "own"}
	mgr.SetSharedMcpServers(func(ws, _ string) map[string]protocol.McpServerConfig {
		if ws != "ws-1" {
			return nil
		}
		return map[string]protocol.McpServerConfig{"docs": shared, "search": shared}
	})
	servers := func(workspace, provider string, configured map[string]protocol.McpServerConfig) map[string]protocol.McpServerConfig {
		t.Helper()
		ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: workspace, Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: provider, McpServers: configured}})
		if err != nil {
			t.Fatal(err)
		}
		return mgr.turnMcpServers(ag)
	}
	want := map[string]protocol.McpServerConfig{"docs": shared, "search": shared}
	if got := servers("ws-1", "demo", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("a session without servers of its own gets %+v", got)
	}
	want = map[string]protocol.McpServerConfig{"docs": own, "search": shared}
	if got := servers("ws-1", "demo", map[string]protocol.McpServerConfig{"docs": own}); !reflect.DeepEqual(got, want) {
		t.Errorf("the session's own server does not win: %+v", got)
	}
	if got := servers("ws-2", "demo", nil); len(got) != 0 {
		t.Errorf("a session of another workspace gets %+v", got)
	}
	if got := servers("ws-1", "alpha", nil); len(got) != 0 {
		t.Errorf("an agent that takes no MCP servers gets %+v", got)
	}
}
