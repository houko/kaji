//go:build !js

package state

import (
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
