//go:build !js

package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agent/locks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLockTools(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "list_locks") {
		t.Fatal("lock tools without a lock table")
	}
	srv.deps.Locks = locks.New(locks.Deps{
		Save:     srv.st.SaveAgentLock,
		Delete:   srv.st.DeleteAgentLock,
		Agent:    am.Get,
		Deliver:  am.NotifyLock,
		RepoRoot: func(context.Context, string) (string, bool) { return "/src/app", true },
	})
	t.Cleanup(srv.deps.Locks.Close)
	if ext := srv.ToolNames(""); !slices.Contains(ext, "list_locks") || slices.Contains(ext, "acquire_lock") || slices.Contains(ext, "release_lock") {
		t.Fatalf("only agents hold locks: %v", ext)
	}
	if _, ok := toolPermissions["list_locks"]; !ok {
		t.Fatal("list_locks has no principal permission")
	}

	var ids []string
	for range 2 {
		ag, err := am.Create(protocol.CreateAgentRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.AgentConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ag.ID)
	}
	a, b := connect(t, srv, ids[0]), connect(t, srv, ids[1])
	var res protocol.AgentLockAcquireResult
	call(t, a, "acquire_lock", map[string]any{"reason": "merge"}, &res)
	if !res.Acquired || res.Lock.Holder.AgentID != ids[0] {
		t.Fatalf("acquire: %+v", res)
	}
	call(t, b, "acquire_lock", nil, &res)
	if res.Acquired || res.Position != 1 {
		t.Fatalf("wait: %+v", res)
	}
	var list []agentSummary
	call(t, a, "list_agents", nil, &list)
	if i := slices.IndexFunc(list, func(s agentSummary) bool { return s.AgentID == ids[1] }); i < 0 || list[i].AwaitingLock != "app" {
		t.Fatalf("list_agents does not show the wait: %+v", list)
	}
	var released protocol.AgentLockReleaseResult
	call(t, a, "release_lock", nil, &released)
	if !released.Released || released.Next == nil || released.Next.AgentID != ids[1] {
		t.Fatalf("release: %+v", released)
	}
	var held []protocol.AgentLock
	call(t, b, "list_locks", nil, &held)
	if len(held) != 1 || held[0].Holder.AgentID != ids[1] {
		t.Fatalf("list: %+v", held)
	}
}
