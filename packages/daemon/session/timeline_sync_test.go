//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTimelinePagingFreshnessAndStaleEpoch(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		t.Fatal(err)
	}
	ag, err := mgr.Create(protocol.CreateSessionRequest{
		WorkspaceID: "ws-1",
		Cwd:         t.TempDir(),
		Config:      protocol.SessionConfig{Provider: "demo", Mode: "default"},
		Prompt:      "First prompt",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "Second prompt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WaitForFinish(ctx, ag.ID); err != nil {
		t.Fatal(err)
	}

	tail, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionTail, Limit: 1, WholeTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(tail.Rows) < 2 || tail.Rows[0].Item.Type != protocol.TimelineUserMessage || tail.Rows[0].Item.Text != "Second prompt" {
		t.Fatalf("whole-turn tail should start at the last prompt: %+v", tail.Rows[0].Item)
	}
	if !tail.HasOlder || tail.HasNewer || tail.EndCursor == nil || tail.EndCursor.Seq != tail.LastSequence {
		t.Fatalf("tail metadata: %+v", tail)
	}

	older, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionBefore, Cursor: tail.StartCursor, WholeTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	if older.HasOlder || !older.HasNewer || older.Rows[0].Sequence != 1 || older.Rows[len(older.Rows)-1].Sequence != tail.StartCursor.Seq-1 {
		t.Fatalf("before page should cover the first turn exactly: %+v", older)
	}

	head := *tail.EndCursor
	if fresh, snap := mgr.TimelineFreshness(ag.ID, head); fresh != protocol.TimelineCurrent || snap == nil {
		t.Fatalf("cursor at head should be current, got %s", fresh)
	}
	behind := protocol.TimelineCursor{Epoch: head.Epoch, Seq: head.Seq - 1}
	if fresh, _ := mgr.TimelineFreshness(ag.ID, behind); fresh != protocol.TimelineBehind {
		t.Fatalf("cursor before head should be behind, got %s", fresh)
	}
	caughtUp, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionAfter, Cursor: &behind})
	if err != nil {
		t.Fatal(err)
	}
	if caughtUp.Reset || len(caughtUp.Rows) != 1 || caughtUp.HasNewer || caughtUp.EndCursor.Seq != head.Seq {
		t.Fatalf("after page: %+v", caughtUp)
	}

	prompts, err := mgr.ListTimelinePrompts(ag.ID)
	if err != nil || len(prompts.Prompts) != 2 || prompts.Prompts[1].Preview != "Second prompt" {
		t.Fatalf("prompts: %+v %v", prompts, err)
	}

	if _, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: ag.ID, ToSequence: older.Rows[len(older.Rows)-1].Sequence}); err != nil {
		t.Fatal(err)
	}
	if fresh, _ := mgr.TimelineFreshness(ag.ID, head); fresh != protocol.TimelineBehind {
		t.Fatal("a cursor from the previous epoch must be behind")
	}
	reset, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: protocol.TimelineDirectionAfter, Cursor: &head, WholeTurns: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reset.Reset || !reset.StaleCursor || reset.Direction != protocol.TimelineDirectionTail || reset.Epoch != head.Epoch+1 {
		t.Fatalf("stale cursor should get a reset tail: %+v", reset)
	}
	if last := reset.Rows[len(reset.Rows)-1]; last.Sequence != older.Rows[len(older.Rows)-1].Sequence {
		t.Fatalf("reset tail should end at the rewind point, got %d", last.Sequence)
	}

	if _, err := mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: ag.ID, Direction: "sideways"}); err == nil {
		t.Fatal("unknown direction must fail")
	}
}
