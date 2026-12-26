package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A jump reads as many pages as it takes to reach the message, and says so when the message is gone.
func TestJumpReadsBackToTheMessage(t *testing.T) {
	jump := func(t *testing.T, target int64, pages ...[]protocol.TimelineRow) (revealed int64, toasts int) {
		t.Helper()
		s, d, q := newPromptTestState(t)
		s.tsync, s.timelines = newTimelineSync(), map[string]*core.Signal[[]protocol.TimelineRow]{}
		s.tsync.windows["se-1"] = &timelineWindow{epoch: 1, endSeq: 12}
		s.TimelineSignal("se-1").Set(seqRows(11, 12))
		view := s.TimelineView("se-1")
		view.Loaded.Set(true)
		view.HasOlder.Set(len(pages) > 0)
		count := countToasts(s)
		s.JumpToTimelinePrompt("se-1", target)
		for i, rows := range pages {
			var asked protocol.FetchTimelineRequest
			req := d.next(t, &asked)
			held := s.TimelineSignal("se-1").GetUntracked()
			if asked.Direction != protocol.TimelineDirectionBefore || asked.Cursor.Seq != held[0].Sequence {
				t.Fatalf("page %d: asked %+v of %d rows from %d", i, asked, len(held), held[0].Sequence)
			}
			d.answerWith(req, protocol.FetchTimelineResponse{SessionID: "se-1", Epoch: 1, Rows: rows, HasOlder: i < len(pages)-1})
			q.drainUntil(t, "the page", func() bool { return len(s.TimelineSignal("se-1").GetUntracked()) == len(held)+len(rows) })
		}
		q.drain()
		if view.LoadingOlder.GetUntracked() {
			t.Fatal("still reading")
		}
		return view.RevealSeq.GetUntracked(), count()
	}
	for _, c := range []struct {
		name     string
		target   int64
		pages    [][]protocol.TimelineRow
		revealed int64
		toasts   int
	}{
		{name: "on screen", target: 11, revealed: 11},
		{name: "one page back", target: 6, pages: [][]protocol.TimelineRow{seqRows(5, 6, 10)}, revealed: 6},
		{name: "several pages back", target: 3, pages: [][]protocol.TimelineRow{seqRows(9, 10), seqRows(6, 8), seqRows(2, 3)}, revealed: 3},
		{name: "taken back meanwhile", target: 7, pages: [][]protocol.TimelineRow{seqRows(9, 10), seqRows(6, 8)}, toasts: 1},
		{name: "before the first message", target: 1, pages: [][]protocol.TimelineRow{seqRows(9, 10)}, toasts: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if revealed, toasts := jump(t, c.target, c.pages...); revealed != c.revealed || toasts != c.toasts {
				t.Errorf("revealed %d with %d notices, want %d with %d", revealed, toasts, c.revealed, c.toasts)
			}
		})
	}
}
