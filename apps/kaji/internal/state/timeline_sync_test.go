package state

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seqRows(seqs ...int64) []protocol.TimelineRow {
	out := make([]protocol.TimelineRow, 0, len(seqs))
	for _, s := range seqs {
		out = append(out, protocol.TimelineRow{Sequence: s, Item: protocol.TimelineItem{Text: "held"}})
	}
	return out
}

func TestMergeTimelineRowsUpsertsInSequenceOrder(t *testing.T) {
	held := seqRows(3, 4, 7)
	page := []protocol.TimelineRow{
		{Sequence: 4, Item: protocol.TimelineItem{Text: "updated"}},
		{Sequence: 5},
		{Sequence: 8},
	}
	got := mergeTimelineRows(held, page)
	want := []int64{3, 4, 5, 7, 8}
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i, s := range want {
		if got[i].Sequence != s {
			t.Fatalf("row %d: seq %d, want %d", i, got[i].Sequence, s)
		}
	}
	if got[1].Item.Text != "updated" {
		t.Fatalf("held row not replaced: %q", got[1].Item.Text)
	}
	if held[1].Item.Text != "held" {
		t.Fatal("merge mutated the held slice")
	}
}

func TestSettledSeqRefetchesRowsThatMayHaveChanged(t *testing.T) {
	rows := seqRows(10, 11, 12)
	rows[1].Item.ToolStatus = protocol.ToolCallRunning
	w := &timelineWindow{epoch: 1, endSeq: 12, unsettledFrom: firstUnsettledSeq(rows)}
	if got := w.settledSeq(); got != 10 {
		t.Fatalf("settled cursor %d, want 10 (before the running tool)", got)
	}
	rows[1].Item.ToolStatus = protocol.ToolCallCompleted
	w.unsettledFrom = firstUnsettledSeq(rows)
	if got := w.settledSeq(); got != 12 {
		t.Fatalf("settled cursor %d, want the window end 12", got)
	}
}

func TestMergeTimelineRowsKeepsRowsThatSettledLive(t *testing.T) {
	held := seqRows(3, 4)
	held[1].Item.ToolStatus = protocol.ToolCallCompleted
	page := []protocol.TimelineRow{{Sequence: 4, Item: protocol.TimelineItem{ToolStatus: protocol.ToolCallRunning}}}
	got := mergeTimelineRows(held, page)
	if got[1].Item.ToolStatus != protocol.ToolCallCompleted {
		t.Fatalf("a page read before the tool finished overwrote it: %q", got[1].Item.ToolStatus)
	}
}

func TestKeepLiveTimelineRowsCompletesFirstTail(t *testing.T) {
	// The tail was read at seq 11; while it was in flight seq 11 settled and seq 12 arrived live.
	page := seqRows(10, 11)
	for i := range page {
		page[i].Epoch = 2
	}
	page[1].Item.Streaming = true
	held := []protocol.TimelineRow{
		{Epoch: 2, Sequence: 11, Item: protocol.TimelineItem{Text: "final"}},
		{Epoch: 2, Sequence: 12, Item: protocol.TimelineItem{Text: "live"}},
		{Epoch: 1, Sequence: 13, Item: protocol.TimelineItem{Text: "old epoch"}},
	}
	got := keepLiveTimelineRows(page, held, 2, 11)
	if len(got) != 3 || got[2].Sequence != 12 {
		t.Fatalf("got %+v, want rows 10, 11, 12", got)
	}
	if got[1].Item.Text != "final" || got[1].Item.Streaming {
		t.Fatalf("settled live row not kept: %+v", got[1].Item)
	}
	if page[1].Item.Text != "held" {
		t.Fatal("keepLiveTimelineRows mutated the page")
	}
	if empty := keepLiveTimelineRows(nil, held[:2], 2, 0); len(empty) != 2 {
		t.Fatalf("an empty tail dropped live rows: %d", len(empty))
	}
}

// A chat without rows counts as empty only once its history was read, which a failed read is not.
func TestTimelineLoadedOnceRead(t *testing.T) {
	s := newSessionSplitTestState(t)
	loaded := func() bool { return s.TimelineView("se-impl").Loaded.GetUntracked() }
	if loaded() {
		t.Fatal("loaded before the first answer")
	}
	// A client that never connected refuses every request.
	offline := client.New(client.Options{URL: "ws://127.0.0.1:1"}, client.EventHandlers{})
	s.loadTimelineTail(offline, "se-impl")
	if loaded() {
		t.Fatal("loaded after a failed read")
	}
	s.installTimelineTail(nil, "se-impl", protocol.FetchTimelineResponse{Epoch: 1})
	if !loaded() {
		t.Fatal("not loaded after an empty answer")
	}
	s.restoreTimelineSync(offline)
	if !loaded() {
		t.Fatal("a reconnect made a read history unread")
	}
	s.forgetTimeline("se-impl")
	if loaded() {
		t.Fatal("still loaded after the session was deleted")
	}
}

// A read that the lost connection failed is made up for once the daemon says that the chat is current.
func TestReconnectClearsAFailedCatchUp(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.tsync = newTimelineSync()
	s.tsync.opened["se-1"] = true
	s.tsync.windows["se-1"] = &timelineWindow{epoch: 1, endSeq: 5}
	status := func() TimelineSyncStatus {
		q.drain()
		return s.TimelineView("se-1").Status.GetUntracked()
	}
	live, lost := s.client, client.New(client.Options{URL: "ws://127.0.0.1:1"}, client.EventHandlers{})
	s.client = lost
	s.scheduleTimelineRetry(lost, "se-1")
	if got := status(); got != TimelineSyncFailed {
		t.Fatalf("the failed read shows as %q", got)
	}

	s.client = live
	restored := make(chan struct{})
	go func() {
		defer close(restored)
		s.restoreTimelineSync(live)
	}()
	var asked protocol.SetTimelineSubscriptionRequest
	req := d.next(t, &asked)
	if asked.Cursors["se-1"].Seq != 5 {
		t.Fatalf("asked with %+v", asked)
	}
	d.answerWith(req, protocol.SetTimelineSubscriptionResponse{SubscriptionID: "sub", SessionIDs: asked.SessionIDs, Timelines: map[string]protocol.TimelineFreshness{"se-1": protocol.TimelineCurrent}})
	<-restored
	if got := status(); got != TimelineSynced {
		t.Fatalf("a current chat still shows %q", got)
	}
	// What the lost connection still had to say comes too late.
	s.scheduleTimelineRetry(lost, "se-1")
	if got := status(); got != TimelineSynced {
		t.Fatalf("the connection that was replaced shows %q", got)
	}
}

func TestConversationFileName(t *testing.T) {
	for title, want := range map[string]string{
		"Fix the login":              "Fix the login.md",
		" a/b: \\c?\n\t<d>|\"e\" * ": "a b c d e.md",
		"..":                         "conversation.md",
		"":                           "conversation.md",
		".env is read twice...":      "env is read twice.md",
		strings.Repeat("会話", 60):     strings.Repeat("会話", 40) + ".md",
	} {
		if got := conversationFileName(title); got != want {
			t.Errorf("conversationFileName(%q) = %q, want %q", title, got, want)
		}
	}
}
