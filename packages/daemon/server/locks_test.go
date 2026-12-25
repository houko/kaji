//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionLocksAcrossWorktreesAndRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	repo := filepath.Join(t.TempDir(), "app")
	other := filepath.Join(t.TempDir(), "feature")
	gitIn(t, "", "init", "-q", "-b", "main", repo)
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	gitIn(t, repo, "worktree", "add", "-q", "-b", "feature", other)

	home := t.TempDir()
	start := func() (*server.Daemon, *client.Client) {
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		return d, cl
	}
	d, cl := start()
	create := func(cwd string) string {
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		return ag.ID
	}
	a, b := create(repo), create(other)

	first, err := cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{SessionID: a, Reason: "merge"})
	if err != nil || !first.Acquired {
		t.Fatalf("first: %+v %v", first, err)
	}
	second, err := cl.AcquireSessionLock(ctx, protocol.SessionLockRequest{SessionID: b})
	if err != nil || second.Acquired || second.Position != 1 || second.Lock.Repo != first.Lock.Repo {
		t.Fatalf("a worktree shares the lock of its repository: %+v %v", second, err)
	}

	cl.Close()
	d.Close()
	_, cl = start()
	defer cl.Close()
	list, err := cl.ListSessionLocks(ctx)
	if err != nil || len(list) != 1 || list[0].Holder.SessionID != a || list[0].Holder.Reason != "merge" || len(list[0].Queue) != 1 {
		t.Fatalf("after a restart: %+v %v", list, err)
	}

	if _, err := cl.ArchiveSession(ctx, a, true); err != nil {
		t.Fatal(err)
	}
	for {
		tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: b, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(tl.Rows, func(r protocol.TimelineRow) bool { return r.Item.ToolName == "lock_granted" }) {
			break
		}
		if ctx.Err() != nil {
			raw, _ := json.Marshal(tl.Rows)
			t.Fatalf("the waiting session was not woken: %s", raw)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if list, err = cl.ListSessionLocks(ctx); err != nil || len(list) != 1 || list[0].Holder.SessionID != b {
		t.Fatalf("after archiving the holder: %+v %v", list, err)
	}
	res, err := cl.ReleaseSessionLock(ctx, protocol.SessionLockRequest{Cwd: repo})
	if err != nil || !res.Released || res.Next != nil {
		t.Fatalf("user release: %+v %v", res, err)
	}
}
