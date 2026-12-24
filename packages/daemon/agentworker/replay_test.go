//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
)

// textSink passes on the text of a turn.
type textSink struct {
	providers.EventSink
	text chan string
}

func (s textSink) OnAssistantDelta(text string) { s.text <- text }

// The agent manager resumes the turn and the session from different goroutines, so the turn's may come first and catch up before the session is there.
func TestEndOfTheReplayWaitsForTheSession(t *testing.T) {
	acked := make(chan struct{}, 1)
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 2, "build": "b", "turns": []obj{{"id": "turn-1"}}}, nil)
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "assistant", "turnId": "turn-1", "text": "before"}, {"seq": 2, "kind": "replayed"}})
		case "ack":
			acked <- struct{}{}
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := textSink{text: make(chan string, 1)}
	go func() { _, _ = host.ResumeTurn(ctx, providers.TurnRequest{AgentID: "a", TurnID: "turn-1"}, sink) }()
	select {
	case <-sink.text:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn's events must reach it before the session is resumed")
	}
	select {
	case <-acked:
		t.Fatal("the end of the replay was applied before anyone could hear of it")
	case <-time.After(300 * time.Millisecond):
	}
	drained := make(chan struct{})
	host.ResumeSession(providers.TurnRequest{AgentID: "a"}, func() { close(drained) })
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("the end of the replay must be reported, or the agent holds its prompts for good")
	}
}
