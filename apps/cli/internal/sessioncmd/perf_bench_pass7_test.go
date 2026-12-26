//go:build !js

package sessioncmd

import (
	"io"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeStreamBenchEvents(historyCount, deltaCount int) ([]protocol.TimelineRow, []protocol.SessionStreamEvent) {
	history := makeRichBenchmarkTimelineRows(historyCount)
	events := make([]protocol.SessionStreamEvent, deltaCount)
	var acc strings.Builder
	seq := int64(historyCount + 1)
	for i := range events {
		delta := "token chunk with some code `x := 1` and text "
		if i%40 == 0 && i > 0 {
			seq++
			acc.Reset()
		}
		acc.WriteString(delta)
		events[i] = protocol.SessionStreamEvent{
			Type:  protocol.StreamTimeline,
			Delta: delta,
			Row: &protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:      protocol.TimelineAssistantMessage,
					ID:        "msg-stream",
					TurnID:    "turn-stream",
					Text:      acc.String(),
					Streaming: true,
				},
			},
		}
	}
	return history, events
}

func BenchmarkTimelineWriterStream_Text(b *testing.B) {
	history, events := makeStreamBenchEvents(100, 400)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tw := newTimelineWriter(io.Discard, "", false, false)
		tw.rememberRows(history)
		for j := range events {
			tw.handle(events[j])
		}
		tw.closeChain()
	}
}

func BenchmarkTimelineWriterStream_JSON(b *testing.B) {
	history, events := makeStreamBenchEvents(100, 400)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tw := newTimelineWriter(io.Discard, "", true, false)
		tw.rememberRows(history)
		for j := range events {
			tw.handle(events[j])
		}
		tw.closeChain()
	}
}
