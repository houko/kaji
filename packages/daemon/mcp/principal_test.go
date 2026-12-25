//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func presetPrincipal(t *testing.T, preset protocol.MCPClientPreset) protocol.AccessPrincipal {
	t.Helper()
	perms, maxMode, err := protocol.MCPClientPresetGrant(preset)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.AccessPrincipal{ID: "pr-" + string(preset), Name: string(preset), Permissions: perms, Kind: protocol.PrincipalKindMCPClient, MaxSessionMode: maxMode}
}

func connectPrincipal(t *testing.T, srv *Server, p protocol.AccessPrincipal) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.PrincipalSessionServer(p).Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func callErr(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("%s should fail", name)
	}
	return res.Content[0].(*sdkmcp.TextContent).Text
}

func TestEveryToolIsClassifiedForPrincipals(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	for _, name := range srv.ToolNames("") {
		if _, ok := toolPermissions[name]; !ok {
			t.Errorf("tool %s has no principal permission; classify it in toolPermissions", name)
		}
	}
}

func TestPrincipalToolFilteringPerPreset(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	read := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientRead))
	for _, want := range []string{"list_sessions", "get_session_status", "get_session_activity", "list_workspaces", "list_schedules", "git_status", "search_chats"} {
		if !slices.Contains(read, want) {
			t.Fatalf("read preset lacks %s: %v", want, read)
		}
	}
	for _, gone := range []string{"create_session", "send_session_prompt", "respond_to_permission", "create_schedule", "send_terminal_keys", "kill_session"} {
		if slices.Contains(read, gone) {
			t.Fatalf("read preset must not list %s", gone)
		}
	}

	supervised := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientSupervised))
	for _, want := range []string{"list_sessions", "create_session", "send_session_prompt", "send_session_message", "wait_for_session", "stop_session", "respond_to_permission"} {
		if !slices.Contains(supervised, want) {
			t.Fatalf("supervised preset lacks %s: %v", want, supervised)
		}
	}
	for _, gone := range []string{"create_schedule", "create_heartbeat", "run_workflow", "kill_session", "create_workspace", "send_terminal_keys"} {
		if slices.Contains(supervised, gone) {
			t.Fatalf("supervised preset must not list %s", gone)
		}
	}

	full := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientFull))
	for _, want := range []string{"create_schedule", "create_heartbeat", "run_workflow", "kill_session", "create_workspace", "send_terminal_keys"} {
		if !slices.Contains(full, want) {
			t.Fatalf("full preset lacks %s: %v", want, full)
		}
	}
}

func TestPrincipalSessionModeCeiling(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))

	var created sessionSummary
	call(t, cs, "create_session", map[string]any{"provider": "demo", "cwd": dir, "modeId": "full-access", "initialPrompt": "hi"}, &created)
	if created.Mode != protocol.SessionModeDefault {
		t.Fatalf("full-access should clamp to default for a supervised client, got %q", created.Mode)
	}
	waitSettled(t, am, created.SessionID)

	var mode map[string]any
	call(t, cs, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "bypassPermissions"}, &mode)
	if mode["newMode"] != protocol.SessionModeDefault {
		t.Fatalf("provider approval-skipping modes clamp too: %v", mode)
	}
	call(t, cs, "set_session_mode", map[string]any{"sessionId": created.SessionID, "modeId": "plan"}, &mode)
	if mode["newMode"] != protocol.SessionModePlan {
		t.Fatalf("modes below the ceiling pass through: %v", mode)
	}

	// An approval-skipping session someone else started cannot be steered by a supervised client.
	owned, err := am.Create(protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess}})
	if err != nil {
		t.Fatal(err)
	}
	if msg := callErr(t, cs, "send_session_prompt", map[string]any{"sessionId": owned.ID, "prompt": "rm -rf"}); !strings.Contains(msg, "above this client's maximum") {
		t.Fatalf("unexpected error: %s", msg)
	}
	if msg := callErr(t, cs, "set_session_goal", map[string]any{"sessionId": owned.ID, "objective": "rm -rf"}); !strings.Contains(msg, "above this client's maximum") {
		t.Fatalf("unexpected goal error: %s", msg)
	}

	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	call(t, full, "create_session", map[string]any{"provider": "demo", "cwd": dir, "modeId": "full-access"}, &created)
	if created.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("a full access client keeps full-access, got %q", created.Mode)
	}
	waitSettled(t, am, created.SessionID)
}

func TestPrincipalCallerOnlyDefaults(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	msg := callErr(t, cs, "create_heartbeat", map[string]any{"prompt": "check in", "every": "1h"})
	if !strings.Contains(msg, "only available to sessions running inside Kaji") {
		t.Fatalf("unexpected error: %s", msg)
	}
}

func TestPrincipalRecheckedOnEveryCall(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	p := presetPrincipal(t, protocol.MCPClientSupervised)
	live := p
	revoked := false
	srv.deps.Principal = func(id string) (protocol.AccessPrincipal, bool) {
		if revoked || id != p.ID {
			return protocol.AccessPrincipal{}, false
		}
		return live, true
	}
	cs := connectPrincipal(t, srv, p)
	call(t, cs, "list_sessions", map[string]any{}, nil)

	// Narrowing the grant to read only takes effect for the open session.
	live.Permissions = []protocol.DaemonPermission{protocol.PermWorkspaceRead}
	if msg := callErr(t, cs, "create_session", map[string]any{"provider": "demo", "cwd": t.TempDir()}); !strings.Contains(msg, "permission denied") {
		t.Fatalf("unexpected error: %s", msg)
	}
	revoked = true
	if msg := callErr(t, cs, "list_sessions", map[string]any{}); !strings.Contains(msg, "revoked") {
		t.Fatalf("unexpected error: %s", msg)
	}
}

// TestReadOnlyPrincipalNamesOnlyReadableDirectories calls every tool a read-only client gets that takes a path, so a tool added later fails here unless checkReadDir covers its argument.
func TestReadOnlyPrincipalNamesOnlyReadableDirectories(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	refused := errors.New("directory refused")
	srv.deps.ReadDir = func(context.Context, string) error { return refused }
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientRead))
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Matched against recorded timelines, never read from disk.
	recorded := map[string]string{"find_sessions": "path"}
	checked := 0
	for _, tool := range tools.Tools {
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type any `json:"type"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for name := range schema.Properties {
			namesPath := slices.ContainsFunc([]string{"cwd", "dir", "directory", "path", "paths", "root", "folder"}, func(s string) bool { return strings.HasSuffix(strings.ToLower(name), s) })
			if !namesPath || recorded[tool.Name] == name {
				continue
			}
			args := map[string]any{}
			for _, req := range schema.Required {
				switch schema.Properties[req].Type {
				case "integer", "number":
					args[req] = 1
				default:
					args[req] = "x"
				}
			}
			args[name] = t.TempDir()
			if msg := callErr(t, cs, tool.Name, args); !strings.Contains(msg, refused.Error()) {
				t.Errorf("%s.%s is not checked for a read-only client: %s", tool.Name, name, msg)
			}
			checked++
		}
	}
	if checked < 3 {
		t.Fatalf("only %d path arguments found; git_status, pull_request_read and ci_logs take one", checked)
	}
}
