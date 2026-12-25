//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// streamProbe is a running turn whose provider is the test, with everything it sent to the clients.
type streamProbe struct {
	t      *testing.T
	mgr    *Manager
	sink   *managerSink
	events []protocol.SessionStreamEvent
}

func newStreamProbe(t *testing.T) *streamProbe {
	t.Helper()
	mgr, _, _ := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	p := &streamProbe{t: t, mgr: mgr}
	t.Cleanup(mgr.Subscribe("probe", Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) { p.events = append(p.events, ev) }}))
	la, _ := mgr.lookup(ag.ID)
	p.sink = mgr.newSink(la, ag, "turn-1")
	return p
}

// stored returns the text of each row as the database has it.
func (p *streamProbe) stored() []string {
	p.t.Helper()
	rows, _, _, err := p.mgr.store.FetchTimeline(p.sink.sessionID, 0, 100, false)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Item.Text+r.Item.ToolName)
	}
	return out
}

func (p *streamProbe) deltas() string {
	var b strings.Builder
	for _, ev := range p.events {
		b.WriteString(ev.Delta)
	}
	return b.String()
}

func TestLongReplyIsSentAndSavedAtAPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		var want strings.Builder
		saves, last := 0, ""
		for i := range 2500 {
			piece := fmt.Sprintf("%03d ", i%1000)
			want.WriteString(piece)
			p.sink.OnAssistantDelta(piece)
			if got := strings.Join(p.stored(), "|"); got != last {
				saves, last = saves+1, got
			}
			time.Sleep(2 * time.Millisecond)
		}
		p.sink.finalize(1, "m", nil)
		// The reply took five seconds.
		t.Logf("%d saves and %d broadcasts", saves, len(p.events))
		if saves > 12 || len(p.events) > 130 {
			t.Fatalf("%d saves and %d broadcasts", saves, len(p.events))
		}
		if got := p.deltas(); got != want.String() {
			t.Fatalf("the pieces sent do not add up to the reply: %d of %d bytes", len(got), want.Len())
		}
		if got := p.events[len(p.events)-1].Row.Item; got.Text != want.String() || got.Streaming {
			t.Fatalf("last row sent: %d of %d bytes, streaming %v", len(got.Text), want.Len(), got.Streaming)
		}
		if got := p.stored(); len(got) != 1 || got[0] != want.String() {
			t.Fatalf("saved %d rows", len(got))
		}
	})
}

func TestTextHeldBackArrivesWithoutMoreOfIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnAssistantDelta("Hel")
		if p.deltas() != "Hel" || p.stored()[0] != "Hel" {
			t.Fatalf("the first piece must not wait: sent %q, saved %q", p.deltas(), p.stored())
		}
		p.sink.OnAssistantDelta("lo")
		time.Sleep(textSendInterval)
		synctest.Wait()
		if p.deltas() != "Hello" {
			t.Fatalf("sent %q", p.deltas())
		}
		time.Sleep(textSaveInterval)
		synctest.Wait()
		if got := p.stored(); got[0] != "Hello" {
			t.Fatalf("saved %q", got)
		}
		if len(p.events) != 2 {
			t.Fatalf("%d broadcasts", len(p.events))
		}
	})
}

// Whatever follows a piece of text finds all of it sent and saved.
func TestTextIsPassedOnBeforeWhatFollowsIt(t *testing.T) {
	for name, follow := range map[string]func(p *streamProbe){
		"tool":       func(p *streamProbe) { p.sink.OnToolCallStart("c-1", "Bash", nil) },
		"todos":      func(p *streamProbe) { p.sink.OnTodos([]protocol.TodoItem{{ID: "1"}}) },
		"notice":     func(p *streamProbe) { p.sink.OnNotice("info", "note") },
		"reasoning":  func(p *streamProbe) { p.sink.OnReasoningDelta("why") },
		"end":        func(p *streamProbe) { p.sink.finalize(1, "m", nil) },
		"new daemon": func(p *streamProbe) { p.sink.leave() },
		"page": func(p *streamProbe) {
			_, _ = p.mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: p.sink.sessionID})
		},
		"shutdown": func(p *streamProbe) { p.mgr.SaveText() },
		"question": func(p *streamProbe) {
			snap, _ := p.mgr.Get(p.sink.sessionID)
			req := p.mgr.turnRequest(p.sink.la, snap, "", nil, "turn-1", p.sink)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = req.AskQuestion(ctx, protocol.SessionQuestionRequest{})
		},
		"permission": func(p *streamProbe) {
			snap, _ := p.mgr.Get(p.sink.sessionID)
			req := p.mgr.turnRequest(p.sink.la, snap, "", nil, "turn-1", p.sink)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = req.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newStreamProbe(t)
				p.sink.OnAssistantDelta("Hel")
				p.sink.OnAssistantDelta("lo")
				follow(p)
				if got := p.stored(); got[0] != "Hello" {
					t.Fatalf("saved %q", got)
				}
				if len(p.events) < 2 || p.events[1].Row.Item.Text != "Hello" || p.events[1].Delta != "lo" {
					t.Fatalf("the text must be the next thing sent: %+v", p.events)
				}
			})
		})
	}
}

func TestTextAndToolsKeepTheirOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnReasoningDelta("think ")
		p.sink.OnReasoningDelta("hard")
		p.sink.OnAssistantDelta("one ")
		p.sink.OnAssistantDelta("two")
		p.sink.OnToolCallStart("c-1", "Bash", nil)
		p.sink.OnAssistantDelta("three ")
		p.sink.OnAssistantDelta("four")
		p.sink.finalize(1, "m", nil)
		if got := strings.Join(p.stored(), "|"); got != "think hard|one two|Bash|three four" {
			t.Fatalf("saved %q", got)
		}
		if got := p.deltas(); got != "think hardone twothree four" {
			t.Fatalf("sent %q", got)
		}
		settled := false
		for _, ev := range p.events {
			settled = settled || ev.Row.Item.Type == protocol.TimelineReasoning && !ev.Row.Item.Streaming
		}
		if !settled {
			t.Fatal("the clients never learn that the reasoning ended")
		}
	})
}

// The previous daemon was killed before it saved the end of the text. Its worker tells the turn from the start again.
func TestResumedTurnCompletesTextThatWasNotSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnAssistantDelta("Hel")
		rows, err := p.mgr.store.TurnRows(p.sink.sessionID, "turn-1")
		if err != nil {
			t.Fatal(err)
		}
		snap, _ := p.mgr.Get(p.sink.sessionID)
		next := p.mgr.newSink(p.sink.la, snap, "turn-1")
		next.resume(rows)
		p.events = nil
		next.OnAssistantDelta("Hello")
		next.OnAssistantDelta(" wor")
		next.OnAssistantDelta("ld")
		next.finalize(1, "m", nil)
		if got := p.stored(); len(got) != 1 || got[0] != "Hello world" {
			t.Fatalf("saved %q", got)
		}
		if got := p.deltas(); got != "lo world" {
			t.Fatalf("sent %q after what the clients had", got)
		}
	})
}

func TestSecretSplitAcrossPiecesStaysMasked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const value = "tok-1234567890"
		p := newStreamProbe(t)
		p.sink.red = secrets.NewRedactor(map[string]string{"API_TOKEN": value})
		for _, piece := range []string{"use tok-12", "34567", "890 now"} {
			p.sink.OnAssistantDelta(piece)
			time.Sleep(textSaveInterval)
			synctest.Wait()
			if got := strings.Join(p.stored(), "") + p.deltas(); strings.Contains(got, "tok-") {
				t.Fatalf("the start of the secret got out: %q", got)
			}
		}
		p.sink.finalize(1, "m", nil)
		if want := "use " + protocol.RedactedMarker("API_TOKEN") + " now"; p.stored()[0] != want || p.deltas() != want {
			t.Fatalf("saved %q, sent %q, want %q", p.stored(), p.deltas(), want)
		}
	})
}
