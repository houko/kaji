package state

import (
	"testing"

	"github.com/yldm/kaji/pkg/protocol"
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
