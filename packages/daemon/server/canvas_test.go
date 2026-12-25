//go:build !js

package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDemoSwarmPaintsWhileAClientWatches runs the whole way without a model: a demo agent starts a swarm with its tools, every worker paints its part, and a client follows pointers and strokes.
func TestDemoSwarmPaintsWhileAClientWatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := startTestDaemon(t, t.TempDir())
	liftLoadCap(t, d)

	var mu sync.Mutex
	points, lines, most := 0, 0, 0
	here, named := map[int]bool{}, map[string]bool{}
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientDesktop}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		var ev protocol.CanvasFrameEvent
		if sm.Type != protocol.MsgCanvasFrameEvent || json.Unmarshal(sm.Data, &ev) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if ev.Frame.Width > 0 {
			points, lines = 0, 0
		}
		for _, w := range ev.Frame.Workers {
			here[w.ID], named[w.SessionID] = !w.Gone, true
			if w.Gone {
				delete(here, w.ID)
			}
		}
		most = max(most, len(here))
		lines += len(ev.Frame.Lines)
		for _, ink := range ev.Frame.Ink {
			points += len(ink.Points) / 2
		}
	}})
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: home, Title: "Studio"})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: home, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	watch := protocol.CanvasRequest{SessionID: lead.ID}
	if err := cl.Call(ctx, protocol.MsgCanvasWatchReq, watch, nil); err == nil {
		t.Fatal("watching a session without a canvas works")
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "Paint a small sunset with a swarm"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the canvas", func() bool {
		snap, _ := d.sessions.Get(lead.ID)
		return snap.Labels[protocol.LabelCanvas] == lead.ID
	})
	if err := cl.Call(ctx, protocol.MsgCanvasWatchReq, watch, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 90*time.Second, "the results", func() bool { return len(leadHeard(t, d, lead.ID)) > 0 })
	if heard := leadHeard(t, d, lead.ID); len(heard) != 1 || !strings.Contains(heard[0], "Painted Lighthouse.") {
		t.Fatalf("heard %q", heard)
	}
	board, err := d.canvases.Get(lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the last pointers to leave", func() bool { _, n := board.Waiting(); return n == 0 })
	whole := board.Whole()
	want := 0
	for _, ink := range whole.Ink {
		want += len(ink.Points) / 2
	}
	waitFor(t, 5*time.Second, "the last frame", func() bool { mu.Lock(); defer mu.Unlock(); return points == want && len(here) == 0 })
	mu.Lock()
	t.Logf("%d workers, at most %d pointers at once, %d strokes, %d points, %d s", len(whole.Workers), most, lines, points, whole.T/1000)
	if lines != len(whole.Lines) || lines < 60 || most < 2 || len(named) != len(whole.Workers) {
		t.Errorf("the client saw %d of %d strokes, %d pointers, %d of %d painters", lines, len(whole.Lines), most, len(named), len(whole.Workers))
	}
	mu.Unlock()

	// Painters get the brush, the lead only looks.
	for id, draws := range map[string]bool{lead.ID: false, whole.Workers[0].SessionID: true} {
		names := strings.Join(d.mcp.ToolNames(id), " ")
		if !strings.Contains(names, "canvas_look") || strings.Contains(names, "canvas_draw") != draws {
			t.Errorf("tools of %s: %s", id, names)
		}
	}
	if err := cl.Call(ctx, protocol.MsgCanvasUnwatchReq, watch, nil); err != nil {
		t.Fatal(err)
	}
}
