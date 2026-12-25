//go:build !js

package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A message that did not reach its turn waits in the queue again, so its row leaves the conversation until it is sent.
func TestRetiredRowLeavesTheConversation(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	send := func(seq int64, retired bool) {
		s.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &protocol.TimelineRow{SessionID: "se-1", Epoch: 1, Sequence: seq, Retired: retired, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "[Steer] now"}}})
	}
	send(1, false)
	send(2, false)
	send(2, true)
	send(3, true)
	if rows := s.TimelineSignal("se-1").GetUntracked(); len(rows) != 1 || rows[0].Sequence != 1 {
		t.Fatalf("rows = %+v", rows)
	}
}

// The event that takes a row back never reaches a client that was away; the page it catches up with names the row instead.
func TestCatchUpRemovesARowTakenBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		page protocol.FetchTimelineResponse
		want []int64
	}{
		{"with newer rows", protocol.FetchTimelineResponse{Rows: seqRows(4), RetiredSequences: []int64{2}}, []int64{1, 3, 4}},
		{"nothing newer", protocol.FetchTimelineResponse{RetiredSequences: []int64{2}}, []int64{1, 3}},
		{"already gone", protocol.FetchTimelineResponse{RetiredSequences: []int64{9}}, []int64{1, 2, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSessionSplitTestState(t)
			held := seqRows(1, 2, 3)
			sig := s.TimelineSignal("se-impl")
			sig.Set(held)
			s.applyTimelinePage("se-impl", tc.page)
			var got []int64
			for _, r := range sig.GetUntracked() {
				got = append(got, r.Sequence)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rows = %v, want %v", got, tc.want)
			}
			if held[1].Sequence != 2 {
				t.Fatalf("the rows shown before were changed in place: %+v", held)
			}
		})
	}
}
