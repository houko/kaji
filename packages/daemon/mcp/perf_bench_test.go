//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchServer(b *testing.B, cfg protocol.DaemonConfig) *Server {
	b.Helper()
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { st.Close() })
	reg := providers.NewPracticeRegistry()
	b.Cleanup(func() { reg.Close() })
	am, err := session.NewManager(st, reg)
	if err != nil {
		b.Fatal(err)
	}
	gitSvc := git.NewService()
	profMgr := profiles.NewManager(st)
	return NewServer(st, am, gitSvc, ExtendedDeps{
		Profiles: profMgr,
		Ops:      &fakeOps{},
		Config:   func() protocol.DaemonConfig { return cfg },
		ReadDir:  func(context.Context, string) error { return nil },
	})
}

func benchPresetPrincipal(b *testing.B, preset protocol.MCPClientPreset) protocol.AccessPrincipal {
	b.Helper()
	perms, maxMode, err := protocol.MCPClientPresetGrant(preset)
	if err != nil {
		b.Fatal(err)
	}
	return protocol.AccessPrincipal{
		ID:             "pr-" + string(preset),
		Name:           string(preset),
		Permissions:    perms,
		Kind:           protocol.PrincipalKindMCPClient,
		MaxSessionMode: maxMode,
	}
}

func BenchmarkSessionServerBuild(b *testing.B) {
	srv := newBenchServer(b, protocol.DaemonConfig{})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := srv.SessionServer("")
		if s == nil {
			b.Fatal("nil server")
		}
	}
}

func BenchmarkPrincipalSessionServerBuild(b *testing.B) {
	srv := newBenchServer(b, protocol.DaemonConfig{})
	read := benchPresetPrincipal(b, protocol.MCPClientRead)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := srv.PrincipalSessionServer(read)
		if s == nil {
			b.Fatal("nil server")
		}
	}
}

func BenchmarkToolNames(b *testing.B) {
	srv := newBenchServer(b, protocol.DaemonConfig{})
	read := benchPresetPrincipal(b, protocol.MCPClientRead)
	b.Run("owner", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			names := srv.ToolNames("")
			if len(names) == 0 {
				b.Fatal("empty")
			}
		}
	})
	b.Run("principal_read", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			names := srv.PrincipalToolNames(read)
			if len(names) == 0 {
				b.Fatal("empty")
			}
		}
	})
}

func BenchmarkDeferredToolSearch(b *testing.B) {
	cfg := protocol.DaemonConfig{
		Providers: map[string]protocol.ProviderUserConf{
			"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
		},
	}
	srv := newBenchServer(b, cfg)
	// Create a dummy demo session so callerID resolves to the deferred policy.
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-bench",
		Cwd:         b.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Bench"},
	})
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	st, ct := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(a.ID).Connect(ctx, st, nil); err != nil {
		b.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "bench", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer cs.Close()

	queries := []string{"terminal capture", "schedule cron", "browser screenshot", "pull request merge"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "tool_search",
			Arguments: map[string]any{"query": queries[i%len(queries)]},
		})
		if err != nil || res.IsError {
			b.Fatalf("tool_search failed: err=%v res=%+v", err, res)
		}
	}
}

func BenchmarkPrincipalAuthorizeAndCheckReadDir(b *testing.B) {
	read := benchPresetPrincipal(b, protocol.MCPClientRead)
	c := &catalog{
		principal: &read,
		resolvePrincipal: func(id string) (protocol.AccessPrincipal, bool) {
			return read, true
		},
		readDir: func(context.Context, string) error { return nil },
	}
	type gitStatusIn struct {
		Cwd string `json:"cwd"`
	}
	type listAgentsIn struct {
		WorkspaceID string `json:"workspace_id,omitempty"`
	}
	ctx := context.Background()
	withCwd := gitStatusIn{Cwd: "/tmp/repo"}
	withoutCwd := listAgentsIn{WorkspaceID: "ws-1"}

	b.Run("with_cwd", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := c.authorize("git_status"); err != nil {
				b.Fatal(err)
			}
			if err := c.checkReadDir(ctx, "git_status", withCwd); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("without_cwd", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := c.authorize("list_sessions"); err != nil {
				b.Fatal(err)
			}
			if err := c.checkReadDir(ctx, "list_sessions", withoutCwd); err != nil {
				b.Fatal(err)
			}
		}
	})
	// Keep json import used if needed
	_ = json.RawMessage{}
}

func BenchmarkPrincipalAuthorizeAndCheckReadDirTyped(b *testing.B) {
	read := benchPresetPrincipal(b, protocol.MCPClientRead)
	c := &catalog{
		principal: &read,
		resolvePrincipal: func(id string) (protocol.AccessPrincipal, bool) {
			return read, true
		},
		readDir: func(context.Context, string) error { return nil },
	}
	type gitStatusIn struct {
		Cwd string `json:"cwd"`
	}
	type listAgentsIn struct {
		WorkspaceID string `json:"workspace_id,omitempty"`
	}
	ctx := context.Background()
	withCwd := gitStatusIn{Cwd: "/tmp/repo"}
	withoutCwd := listAgentsIn{WorkspaceID: "ws-1"}
	withSpec := lookupCwdFieldSpec(reflect.TypeFor[gitStatusIn]())
	withoutSpec := lookupCwdFieldSpec(reflect.TypeFor[listAgentsIn]())

	b.Run("with_cwd", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := authorizeAndCheckReadDirTyped(c, ctx, "git_status", protocol.PermWorkspaceRead, true, true, &withCwd, withSpec); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("without_cwd", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := authorizeAndCheckReadDirTyped(c, ctx, "list_sessions", protocol.PermWorkspaceRead, true, false, &withoutCwd, withoutSpec); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestToolNamesCacheIsolationAndInvalidation(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := providers.NewPracticeRegistry()
	defer reg.Close()
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	cfg := protocol.DaemonConfig{}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Ops:    &fakeOps{},
		Config: func() protocol.DaemonConfig { return cfg },
	})

	owner1 := srv.ToolNames("")
	if len(owner1) == 0 {
		t.Fatal("expected owner tools")
	}
	savedFirst := owner1[0]
	owner1[0] = "mutated_tool_name"
	owner2 := srv.ToolNames("")
	if owner2[0] != savedFirst {
		t.Fatalf("cache was mutated through returned slice: got %q want %q", owner2[0], savedFirst)
	}

	cfg.DisabledKajiToolGroups = []string{protocol.KajiToolGroupSchedules}
	owner3 := srv.ToolNames("")
	if slices.Contains(owner3, "create_schedule") {
		t.Fatal("disabled schedule group still present in cached ToolNames")
	}

	readPerms, readMode, err := protocol.MCPClientPresetGrant(protocol.MCPClientRead)
	if err != nil {
		t.Fatal(err)
	}
	writePerms, writeMode, err := protocol.MCPClientPresetGrant(protocol.MCPClientSupervised)
	if err != nil {
		t.Fatal(err)
	}
	pRead := protocol.AccessPrincipal{ID: "p1", Permissions: readPerms, MaxSessionMode: readMode}
	pWrite := protocol.AccessPrincipal{ID: "p1", Permissions: writePerms, MaxSessionMode: writeMode}
	if slices.Contains(srv.PrincipalToolNames(pRead), "create_session") {
		t.Fatal("read principal should not see create_session")
	}
	if !slices.Contains(srv.PrincipalToolNames(pWrite), "create_session") {
		t.Fatal("write principal should see create_session")
	}
}

func TestExtractCwdEquivalence(t *testing.T) {
	type plainCwd struct {
		Cwd string `json:"cwd"`
	}
	type omitCwd struct {
		Cwd string `json:"cwd,omitempty"`
	}
	type ptrCwd struct {
		Cwd *string `json:"cwd,omitempty"`
	}
	type noCwd struct {
		ID string `json:"id"`
	}
	empty := ""
	val := "/tmp/ws"

	cases := []struct {
		name        string
		in          any
		wantCwd     string
		wantPresent bool
	}{
		{"plain_nonempty", plainCwd{Cwd: "/a"}, "/a", true},
		{"plain_empty", plainCwd{Cwd: ""}, "", true},
		{"omit_nonempty", omitCwd{Cwd: "/b"}, "/b", true},
		{"omit_empty", omitCwd{Cwd: ""}, "", false},
		{"ptr_nil", ptrCwd{Cwd: nil}, "", false},
		{"ptr_empty", ptrCwd{Cwd: &empty}, "", true},
		{"ptr_val", ptrCwd{Cwd: &val}, "/tmp/ws", true},
		{"no_cwd", noCwd{ID: "x"}, "", false},
		{"map_cwd", map[string]any{"cwd": "/m"}, "/m", true},
		{"map_no_cwd", map[string]any{"id": "x"}, "", false},
	}
	for _, tc := range cases {
		got, present, err := extractCwd(tc.in)
		if err != nil || present != tc.wantPresent || got != tc.wantCwd {
			t.Fatalf("%s: got=(%q,%v,%v) want=(%q,%v,nil)", tc.name, got, present, err, tc.wantCwd, tc.wantPresent)
		}
	}
}

func TestToolSearchFastPathAndParity(t *testing.T) {
	cfg := protocol.DaemonConfig{
		Providers: map[string]protocol.ProviderUserConf{
			"demo": {KajiTools: &protocol.KajiToolsPolicy{Mode: protocol.KajiToolsModeDeferred}},
		},
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := providers.NewPracticeRegistry()
	defer reg.Close()
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, am, git.NewService(), ExtendedDeps{
		Ops:    &fakeOps{},
		Config: func() protocol.DaemonConfig { return cfg },
	})
	a, err := srv.sessions.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Prompt:      "hi",
		Config:      protocol.SessionConfig{Provider: "demo", Title: "Test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	stT, ctT := sdkmcp.NewInMemoryTransports()
	if _, err := srv.SessionServer(a.ID).Connect(ctx, stT, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ctT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	// Verify schemas are exposed in ListTools.
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sawSearch, sawCall bool
	for _, tool := range list.Tools {
		if tool.Name == "tool_search" && tool.InputSchema != nil {
			sawSearch = true
		}
		if tool.Name == "tool_call" && tool.InputSchema != nil {
			sawCall = true
		}
	}
	if !sawSearch || !sawCall {
		t.Fatalf("missing tool schemas: search=%v call=%v", sawSearch, sawCall)
	}

	// Empty query returns tool error.
	res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tool_search", Arguments: map[string]any{"query": "   "}})
	if err != nil || !res.IsError {
		t.Fatalf("expected error on empty query: err=%v res=%+v", err, res)
	}

	// Escaped query exercises json.Unmarshal fallback and still matches valid JSON response.
	res, err = cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tool_search", Arguments: map[string]any{"query": "terminal\t\"capture\""}})
	if err != nil || res.IsError {
		t.Fatalf("escaped query failed: err=%v res=%+v", err, res)
	}
	var parsed toolSearchResponse
	tc := res.Content[0].(*sdkmcp.TextContent)
	if err := json.Unmarshal([]byte(tc.Text), &parsed); err != nil {
		t.Fatalf("invalid tool_search JSON: %v\n%s", err, tc.Text)
	}
	if len(parsed.Tools) == 0 || parsed.Tools[0].Name != "capture_terminal" || len(parsed.Tools[0].InputSchema) == 0 {
		t.Fatalf("unexpected search results: %+v", parsed.Tools)
	}

	// tool_call with null arguments works cleanly.
	res, err = cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "tool_call", Arguments: map[string]any{"name": "list_schedules", "arguments": nil}})
	if err != nil || res.IsError {
		t.Fatalf("tool_call null args failed: err=%v res=%+v", err, res)
	}
}
