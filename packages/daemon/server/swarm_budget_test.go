//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBudgetStopsPaintersAndTheirPointers lets a painting swarm run out of time in the middle of its picture: every pointer leaves, and the board neither moves nor is saved again.
func TestBudgetStopsPaintersAndTheirPointers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := startTestDaemon(t, t.TempDir())
	liftLoadCap(t, d)
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.SwarmMaxMinutes = 1 }); err != nil {
		t.Fatal(err)
	}
	// Three seconds of work are over long before the thirty parts of the picture.
	d.sessions.SetSwarmBudgetClock(50*time.Millisecond, 3*time.Second)
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{})
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: home, Title: "Studio"})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: home, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "Paint a sunset with a swarm"}); err != nil {
		t.Fatal(err)
	}
	most := 0
	waitFor(t, 60*time.Second, "the message", func() bool {
		if board, err := d.canvases.Get(lead.ID); err == nil {
			_, here := board.Waiting()
			most = max(most, here)
		}
		return len(leadHeard(t, d, lead.ID)) > 0
	})
	if heard := leadHeard(t, d, lead.ID); len(heard) != 1 || !strings.Contains(heard[0], "Swarm time limit reached (1 min)") || !strings.Contains(heard[0], "was stopped") || !strings.Contains(heard[0], "was not started") {
		t.Fatalf("heard %q", heard)
	}
	if most < 2 {
		t.Fatalf("at most %d pointers painted", most)
	}
	board, err := d.canvases.Get(lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the pointers to leave", func() bool { _, here := board.Waiting(); return here == 0 })
	time.Sleep(200 * time.Millisecond) // the last frame
	clock := board.Whole().T
	mark := []byte(`{"mark":true}`)
	if err := d.store.SaveCanvas(lead.ID, mark); err != nil {
		t.Fatal(err)
	}
	// A board that still ticked would save at least every 5 seconds.
	time.Sleep(6 * time.Second)
	if saved, err := d.store.LoadCanvas(lead.ID); err != nil || string(saved) != string(mark) || board.Whole().T != clock {
		t.Fatalf("the board of a swarm that is over goes on: %d to %d ms, saved %.60s, %v", clock, board.Whole().T, saved, err)
	}
}
