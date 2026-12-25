//go:build !js

package server_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func waitGate(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func nodeStatus(ctx context.Context, t *testing.T, cl *client.Client) protocol.DaemonStatus {
	t.Helper()
	var st protocol.DaemonStatus
	if err := cl.Call(ctx, protocol.MsgDaemonStatusReq, nil, &st); err != nil {
		t.Fatal(err)
	}
	if st.ServerID == "" || st.Version == "" || st.StartedAt.IsZero() {
		t.Fatalf("daemon.status lacks what clients show: %+v", st)
	}
	return st
}

func TestDaemonBusyAndPrepareRestart(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { d.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var mu sync.Mutex
	var pushed []protocol.DaemonBusy
	cl := connectTestClient(t, ctx, d, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			var b protocol.DaemonBusy
			if sm.Type == protocol.MsgDaemonBusyChanged && json.Unmarshal(sm.Data, &b) == nil {
				mu.Lock()
				pushed = append(pushed, b)
				mu.Unlock()
			}
		},
	})
	if !cl.ServerInfo().Features.UpdateGate || cl.ServerInfo().ProtocolVersion != protocol.ProtocolVersion {
		t.Fatalf("server info = %+v", cl.ServerInfo())
	}
	busy := func() protocol.DaemonBusy {
		t.Helper()
		b, err := cl.DaemonBusy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if b := busy(); b.Busy || b.RunningTurns != 0 || len(b.Reasons) != 0 {
		t.Fatalf("fresh daemon busy = %+v", b)
	}

	// A turn waiting at its permission prompt is running work; an idle session is not.
	idle, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Docs pass"}})
	if err != nil {
		t.Fatal(err)
	}
	working, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Migrate storage"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	var b protocol.DaemonBusy
	waitGate(t, "the running turn to count", func() bool {
		b = busy()
		return b.Busy && b.RunningTurns == 1 && b.PendingPermissions == 1
	})
	if len(b.Work) != 1 || b.Work[0].Kind != protocol.BusyWorkTurn || b.Work[0].ID != working.ID || b.Work[0].Title != "Migrate storage" {
		t.Fatalf("busy work = %+v", b.Work)
	}
	if len(b.Reasons) != 1 || b.Reasons[0] != "1 running session turn" {
		t.Fatalf("busy reasons = %v", b.Reasons)
	}
	waitGate(t, "daemon.busy.changed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(pushed) > 0 && pushed[len(pushed)-1].Busy
	})

	// A deadline that passes while the turn runs answers not ready and releases the hold.
	res, err := cl.PrepareRestart(ctx, time.Now().Add(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if res.Ready || !res.Busy.Busy {
		t.Fatalf("prepare past the deadline = %+v", res)
	}
	if b := busy(); b.PreparingRestart {
		t.Fatal("the hold outlived its deadline")
	}

	// While a prepare waits, new prompts queue instead of starting a turn.
	done := make(chan protocol.DaemonPrepareRestartResponse, 1)
	go func() {
		res, err := cl.PrepareRestart(ctx, time.Now().Add(30*time.Second))
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	waitGate(t, "the hold", func() bool { return busy().PreparingRestart })
	if !nodeStatus(ctx, t, cl).Draining {
		t.Fatal("daemon.status does not say that the daemon is draining during the hold")
	}
	snap, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: idle.ID, Text: "write the changelog"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status == protocol.SessionStatusRunning || len(snap.QueuedMessages) != 1 {
		t.Fatalf("prompt during the hold: status %s, queue %d", snap.Status, len(snap.QueuedMessages))
	}
	select {
	case res := <-done:
		t.Fatalf("prepare answered while a turn runs: %+v", res)
	case <-time.After(300 * time.Millisecond):
	}

	// Once the running turn ends the daemon is idle and the prepare answers ready, still holding.
	if err := cl.AbortSession(ctx, working.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if !res.Ready || res.Busy.Busy || !res.Busy.PreparingRestart {
			t.Fatalf("prepare once idle = %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("prepare did not answer once the daemon was idle")
	}
	if ag, err := cl.GetSession(ctx, idle.ID); err != nil || len(ag.QueuedMessages) != 1 {
		t.Fatalf("queued prompt after ready: %+v, %v", ag.QueuedMessages, err)
	}
	// A workflow run started now would be cut short by the restart, so the hold refuses it.
	if _, err := cl.RunWorkflow(ctx, "wf-any", "", nil); err == nil || !strings.Contains(err.Error(), "preparing to restart") {
		t.Fatalf("workflow run during the hold: %v", err)
	}

	// Cancel releases the hold and the queued prompt runs.
	if _, err := cl.CancelPrepareRestart(ctx); err != nil {
		t.Fatal(err)
	}
	waitGate(t, "the held prompt to run after cancel", func() bool {
		ag, err := cl.GetSession(ctx, idle.ID)
		return err == nil && len(ag.QueuedMessages) == 0 && ag.LastUserText == "write the changelog"
	})
	if b := busy(); b.PreparingRestart {
		t.Fatal("the hold outlived cancel")
	}
	if nodeStatus(ctx, t, cl).Draining {
		t.Fatal("daemon.status still says that the daemon is draining after cancel")
	}
	waitGate(t, "the session to settle", func() bool { return !busy().Busy })

	// A prompt held when the daemon restarts runs on the next daemon.
	if res, err := cl.PrepareRestart(ctx, time.Now().Add(10*time.Second)); err != nil || !res.Ready {
		t.Fatalf("prepare on an idle daemon = %+v, %v", res, err)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: idle.ID, Text: "tag the release"}); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	next := connectTestClient(t, ctx, d, client.EventHandlers{})
	waitGate(t, "the held prompt to run on the next daemon", func() bool {
		ag, err := next.GetSession(ctx, idle.ID)
		return err == nil && len(ag.QueuedMessages) == 0 && ag.LastUserText == "tag the release"
	})
}
