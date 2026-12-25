//go:build !js

package server_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBackgroundWorkAndSubagentRPCs(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("daemon start failed: %v", err)
	}
	defer d.Close()

	var mu sync.Mutex
	var subagentRows []protocol.SessionStreamEvent
	// Broadcast delivery: subagent rows stream during the first turn, before an owned timeline subscription could be attached.
	cl := client.New(client.Options{URL: d.WSURL(), BroadcastDelivery: true}, client.EventHandlers{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			if ev.Type == protocol.StreamSubagentTimeline {
				mu.Lock()
				subagentRows = append(subagentRows, ev)
				mu.Unlock()
			}
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("client connect failed: %v", err)
	}
	defer cl.Close()

	cwd := t.TempDir()
	parent, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: "ws", Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Keep the watcher running in the background"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, parent.ID, 10000); err != nil {
		t.Fatal(err)
	}

	bg, err := cl.ListBackgroundWork(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bg.Items) != 1 || bg.Items[0].Command == "" || bg.Items[0].StopToken == "" {
		t.Fatalf("unexpected background work %+v", bg.Items)
	}
	if _, err := cl.StopBackgroundWork(ctx, parent.ID, bg.Items[0].ID, "stale-token"); err == nil {
		t.Fatal("stop with a stale token must fail")
	}
	stop, err := cl.StopBackgroundWork(ctx, parent.ID, bg.Items[0].ID, bg.Items[0].StopToken)
	if err != nil || !stop.Stopped {
		t.Fatalf("stop = %+v, %v", stop, err)
	}
	if bg, _ = cl.ListBackgroundWork(ctx, parent.ID); len(bg.Items) != 0 {
		t.Fatalf("stopped work still listed: %+v", bg.Items)
	}

	subs, err := cl.ListProviderSubagents(ctx, parent.ID, false)
	if err != nil || len(subs.Subagents) != 1 {
		t.Fatalf("list subagents = %+v, %v", subs, err)
	}
	sub := subs.Subagents[0]
	tl, err := cl.FetchProviderSubagentTimeline(ctx, protocol.ProviderSubagentTimelineRequest{ParentSessionID: parent.ID, SubagentID: sub.ID})
	if err != nil || len(tl.Rows) == 0 {
		t.Fatalf("subagent timeline = %+v, %v", tl, err)
	}
	mu.Lock()
	streamed := len(subagentRows)
	mu.Unlock()
	if streamed == 0 {
		t.Fatal("subagent timeline rows were not streamed to clients")
	}

	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: "ws", Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Title: "child"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.ArchiveFinishedSubagents(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ArchivedSessionIDs) != 1 || res.ArchivedSessionIDs[0] != child.ID || len(res.DismissedSubagentIDs) != 1 {
		t.Fatalf("archive finished = %+v", res)
	}

	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: "ws", Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parent.ID, Title: "other"}})
	if err != nil {
		t.Fatal(err)
	}
	detached, err := cl.DetachSession(ctx, other.ID)
	if err != nil || detached.ParentSessionID != "" {
		t.Fatalf("detach = %+v, %v", detached, err)
	}
}
