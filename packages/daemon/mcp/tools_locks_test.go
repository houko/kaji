//go:build !js

package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/session/locks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLockTools(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "list_locks") {
		t.Fatal("lock tools without a lock table")
	}
	srv.deps.Locks = locks.New(locks.Deps{
		Save:     srv.st.SaveSessionLock,
		Delete:   srv.st.DeleteSessionLock,
		Session:  am.Get,
		Deliver:  am.NotifyLock,
		RepoRoot: func(context.Context, string) (string, bool) { return "/src/app", true },
	})
	t.Cleanup(srv.deps.Locks.Close)
	if ext := srv.ToolNames(""); !slices.Contains(ext, "list_locks") || slices.Contains(ext, "acquire_lock") || slices.Contains(ext, "release_lock") {
		t.Fatalf("only sessions hold locks: %v", ext)
	}
	if _, ok := toolPermissions["list_locks"]; !ok {
		t.Fatal("list_locks has no principal permission")
	}

	var ids []string
	for range 2 {
		ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ag.ID)
	}
	a, b := connect(t, srv, ids[0]), connect(t, srv, ids[1])
	var res protocol.SessionLockAcquireResult
	call(t, a, "acquire_lock", map[string]any{"reason": "merge"}, &res)
	if !res.Acquired || res.Lock.Holder.SessionID != ids[0] {
		t.Fatalf("acquire: %+v", res)
	}
	call(t, b, "acquire_lock", nil, &res)
	if res.Acquired || res.Position != 1 {
		t.Fatalf("wait: %+v", res)
	}
	var list []sessionSummary
	call(t, a, "list_sessions", nil, &list)
	if i := slices.IndexFunc(list, func(s sessionSummary) bool { return s.SessionID == ids[1] }); i < 0 || list[i].AwaitingLock != "app" {
		t.Fatalf("list_sessions does not show the wait: %+v", list)
	}
	var released protocol.SessionLockReleaseResult
	call(t, a, "release_lock", nil, &released)
	if !released.Released || released.Next == nil || released.Next.SessionID != ids[1] {
		t.Fatalf("release: %+v", released)
	}
	var held []protocol.SessionLock
	call(t, b, "list_locks", nil, &held)
	if len(held) != 1 || held[0].Holder.SessionID != ids[1] {
		t.Fatalf("list: %+v", held)
	}
}
