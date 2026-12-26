package client

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeRealisticStreamEventWire() ([]byte, []byte) {
	ev := protocol.SessionStreamEvent{
		Type:      protocol.StreamTimeline,
		SessionID: "se-1",
		TurnID:    "turn-42",
		Delta:     "func handle(w http.ResponseWriter) {\n\tw.Write([]byte(\"ok\\n\"))\n}\n",
		Timestamp: time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC),
		Row: &protocol.TimelineRow{
			SessionID: "se-1",
			Epoch:     1,
			Sequence:  101,
			Timestamp: time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC),
			Item: protocol.TimelineItem{
				Type:           protocol.TimelineAssistantMessage,
				ID:             "msg-101",
				TurnID:         "turn-42",
				Text:           "Here is the fix:\n```go\nfunc handle(w http.ResponseWriter) {\n\tw.Write([]byte(\"ok\\n\"))\n}\n```\n",
				TurnModel:      "claude-sonnet-4-5",
				TurnDurationMs: 1420,
				Streaming:      true,
			},
		},
	}
	evData, _ := json.Marshal(ev)
	smBytes, _ := json.Marshal(protocol.SessionMessage{Type: protocol.MsgSessionStreamEvent, Data: evData})
	wire, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	return evData, wire
}

func BenchmarkParseFastStreamEvent_StreamingRealistic(b *testing.B) {
	evData, _ := makeRealisticStreamEventWire()
	var ev protocol.SessionStreamEvent
	b.SetBytes(int64(len(evData)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !parseFastStreamEvent(evData, &ev) {
			if err := json.Unmarshal(evData, &ev); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkClientEventDispatch_StreamingRealistic(b *testing.B) {
	_, wire := makeRealisticStreamEventWire()
	done := make(chan struct{}, 1)
	var count int
	target := 0
	cl, tr := connectBenchClient(b, EventHandlers{
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			count++
			if count == target {
				done <- struct{}{}
			}
		},
	})
	defer cl.Close()

	b.ReportAllocs()
	b.ResetTimer()
	target = b.N
	count = 0
	if b.N > 0 {
		go func() {
			for i := 0; i < b.N; i++ {
				tr.readCh <- benchFrame{typ: websocket.MessageText, data: wire}
			}
		}()
		<-done
	}
	b.StopTimer()
}

func TestParseFastStreamEventParityPass6(t *testing.T) {
	ts := time.Date(2026, 12, 26, 10, 0, 0, 123456000, time.UTC)
	cases := []protocol.SessionStreamEvent{
		{
			Type:      protocol.StreamTimeline,
			SessionID: "se-1",
			TurnID:    "turn-42",
			Delta:     "line1\n\t\"quoted\" \\slash/ \b\f\r end",
			Timestamp: ts,
			Row: &protocol.TimelineRow{
				SessionID: "se-1",
				Epoch:     2,
				Sequence:  99,
				Retired:   true,
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:             protocol.TimelineAssistantMessage,
					ID:               "msg-99",
					TurnID:           "turn-42",
					Text:             "hello\n\"world\"\\path",
					TurnModel:        "claude-sonnet-4-5",
					TurnDurationMs:   2500,
					Streaming:        true,
					CheckpointRef:    "refs/kaji/a",
					EndCheckpointRef: "refs/kaji/b",
					Severity:         "warning",
					FromProvider:     "claude",
					ToProvider:       "codex",
					PluginID:         "plug-1",
					Title:            "Title\nLine",
					VisualID:         "vis-1",
					VisualHeight:     480,
					Interrupted:      protocol.TurnInterruptedStopped,
				},
			},
		},
		{
			Type:      protocol.StreamTimeline,
			SessionID: "se-2",
			Timestamp: ts,
			Row: &protocol.TimelineRow{
				SessionID: "se-2",
				Sequence:  1,
				Timestamp: ts,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     "c1",
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
				},
			},
		},
	}
	for i, tc := range cases {
		raw, err := json.Marshal(tc)
		if err != nil {
			t.Fatal(err)
		}
		var got, want protocol.SessionStreamEvent
		if !parseFastStreamEvent(raw, &got) {
			t.Fatalf("case %d: expected fast path hit for %s", i, raw)
		}
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("case %d mismatch:\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}
	// Verify \uXXXX escape cleanly falls back without error.
	var ev protocol.SessionStreamEvent
	if parseFastStreamEvent([]byte(`{"type":"timeline","sessionId":"s","delta":"\u003cscript\u003e"}`), &ev) {
		t.Fatal("expected unicode escape to fall back to encoding/json")
	}
}
