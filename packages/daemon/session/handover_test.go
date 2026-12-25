//go:build !js

package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn that ends hands over to the queued message a moment later, and the session reads as idle in between. Waiting in that gap must report the queued message's turn, not the one that just ended.
func TestWaitForFinishHoldsDuringQueueHandover(t *testing.T) {
	mgr, _ := newTestManager(t)
	got := make(chan protocol.WaitForFinishResponse, 1)
	var once sync.Once
	mgr.Subscribe("gap", Listener{OnTurnSettled: func(ev TurnSettled) {
		if !ev.Continues {
			return
		}
		once.Do(func() {
			// Turn listeners run inside the gap; staying here keeps it open while the waiter looks at the session.
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, _ := mgr.WaitForFinish(ctx, ev.Session.ID)
				got <- res
			}()
			time.Sleep(100 * time.Millisecond)
		})
	}})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "first task"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "second task"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent.QueuedMessages) != 1 {
		t.Fatalf("queue = %+v, want the message behind the running turn", sent.QueuedMessages)
	}
	select {
	case res := <-got:
		if res.TimedOut || !strings.Contains(res.LastMessage, "second task") {
			t.Fatalf("wait = timedOut %v, %q", res.TimedOut, res.LastMessage)
		}
	case <-time.After(25 * time.Second):
		t.Fatal("the wait never returned")
	}
}
