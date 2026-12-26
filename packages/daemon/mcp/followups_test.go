//go:build !js

package mcp

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFollowUpToAChildWakesTheParent sends more work with send_session_message to a child whose first round the parent already heard about.
func TestFollowUpToAChildWakesTheParent(t *testing.T) {
	for _, to := range []string{"child", "group"} {
		t.Run(to, func(t *testing.T) {
			srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
			lead, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
			if err != nil {
				t.Fatal(err)
			}
			finished := func() int {
				tl, err := am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: lead.ID, Limit: 200})
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, r := range tl.Rows {
					if r.Item.ToolName == "session_finished" {
						n++
					}
				}
				return n
			}
			hears := func(want int) {
				t.Helper()
				for deadline := time.Now().Add(10 * time.Second); finished() < want; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("the parent was told %d times, want %d", finished(), want)
					}
				}
				waitSettled(t, am, lead.ID)
			}
			cs := connect(t, srv, lead.ID)
			var child sessionSummary
			call(t, cs, "create_session", map[string]any{"provider": "demo", "title": "Child", "prompt": "say hello"}, &child)
			hears(1)
			waitSettled(t, am, child.SessionID)

			target := child.SessionID
			if to == "group" {
				target = "@children"
			}
			call(t, cs, "send_session_message", map[string]any{"session_id": target, "text": "say hello again"}, nil)
			hears(2)
			waitSettled(t, am, child.SessionID)
			if n, subs := finished(), am.FinishSubscriptions(lead.ID); n != 2 || len(subs) != 0 {
				t.Fatalf("the parent was told %d times and still follows %+v", n, subs)
			}
		})
	}
}

// TestMessageToTheParentDoesNotFollowIt has a child report to its parent, which is no work the child waits for.
func TestMessageToTheParentDoesNotFollowIt(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	lead, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), CallerSessionID: lead.ID, Config: protocol.SessionConfig{Provider: "demo", Title: "Child"}})
	if err != nil {
		t.Fatal(err)
	}
	// The parent is in the middle of a turn, so its end cannot use a subscription up before the check.
	if _, err := am.SendMessage(protocol.SendSessionMessageRequest{SessionID: lead.ID, Text: "hang forever"}); err != nil {
		t.Fatal(err)
	}
	call(t, connect(t, srv, child.ID), "send_session_message", map[string]any{"session_id": lead.ID, "text": "half done"}, nil)
	if snap, _ := am.Get(lead.ID); len(snap.QueuedMessages) != 1 {
		t.Fatalf("the report is not waiting: %+v", snap.QueuedMessages)
	}
	if subs := am.FinishSubscriptions(child.ID); len(subs) != 0 {
		t.Fatalf("the child follows its parent: %+v", subs)
	}
	if err := am.Abort(lead.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := am.WaitForFinish(t.Context(), lead.ID); err != nil {
		t.Fatal(err)
	}
}
