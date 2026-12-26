//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeRecaps is a recap generator that records its requests and answers with text or err; during runs while it writes.
type fakeRecaps struct {
	mu     sync.Mutex
	reqs   []RecapRequest
	text   string
	err    error
	during func()
}

func (f *fakeRecaps) generate(_ context.Context, req RecapRequest) (string, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	if f.during != nil {
		f.during()
	}
	return f.text, f.err
}

func recapText(mgr *Manager, id string) string {
	snap, _ := mgr.Get(id)
	if r := snap.CurrentRecap(); r != nil {
		return r.Text
	}
	return ""
}

func TestRecapOfAQuietSession(t *testing.T) {
	ctx := context.Background()
	gen := &fakeRecaps{text: " I fixed the retry test; next I need your answer on the timeout. "}
	mgr, st := newRewindTestManager(t, &recordingProvider{id: "plain"})
	mgr.SetRecapGenerator(gen.generate, time.Hour)
	ag := runTurns(t, mgr, "plain", "fix the retry test", "and the timeout?")

	mgr.WriteRecap(ctx, ag.ID)
	if len(gen.reqs) != 0 {
		t.Fatal("a session that worked a moment ago needs no recap")
	}
	mgr.SetRecapGenerator(gen.generate, 0)
	mgr.WriteRecap(ctx, ag.ID)
	if got := recapText(mgr, ag.ID); got != "I fixed the retry test; next I need your answer on the timeout." {
		t.Fatalf("recap = %q", got)
	}
	if h := gen.reqs[0].History; !strings.Contains(h, "[User] fix the retry test") || !strings.Contains(h, "[User] and the timeout?") || gen.reqs[0].Provider != "plain" {
		t.Fatalf("request = %+v", gen.reqs[0])
	}
	if saved, _, _ := st.GetSession(ag.ID); saved.Recap == nil {
		t.Fatal("the recap is lost with a restart")
	}
	if rows := activeRows(t, mgr, ag.ID); strings.Contains(rows[len(rows)-1].Item.Text, "retry test;") {
		t.Fatal("the recap must stay out of the timeline")
	}
	mgr.WriteRecap(ctx, ag.ID)
	if len(gen.reqs) != 1 {
		t.Fatalf("%d recaps for one end of the conversation", len(gen.reqs))
	}

	// The next turn outdates the recap, and its end gets one of its own.
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "thirty seconds"}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	if got := recapText(mgr, ag.ID); got != "" {
		t.Fatalf("an outdated recap still shows: %q", got)
	}
	gen.text = "I set the timeout."
	mgr.WriteRecap(ctx, ag.ID)
	if got := recapText(mgr, ag.ID); got != "I set the timeout." {
		t.Fatalf("recap = %q", got)
	}
}

func TestRecapIsLeftOut(t *testing.T) {
	ctx := context.Background()
	t.Run("one question and its answer", func(t *testing.T) {
		gen := &fakeRecaps{text: "Said hello."}
		mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
		mgr.SetRecapGenerator(gen.generate, 0)
		ag := runTurns(t, mgr, "plain", "hello")
		mgr.WriteRecap(ctx, ag.ID)
		if len(gen.reqs) != 0 {
			t.Fatal("everything there is to know is on screen")
		}
	})
	t.Run("the model fails", func(t *testing.T) {
		gen := &fakeRecaps{err: errors.New("no model")}
		mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
		mgr.SetRecapGenerator(gen.generate, 0)
		ag := runTurns(t, mgr, "plain", "one", "two")
		mgr.WriteRecap(ctx, ag.ID)
		mgr.WriteRecap(ctx, ag.ID)
		if len(gen.reqs) != 1 || recapText(mgr, ag.ID) != "" {
			t.Fatalf("%d tries, recap %q", len(gen.reqs), recapText(mgr, ag.ID))
		}
	})
	t.Run("the session goes on meanwhile", func(t *testing.T) {
		gen := &fakeRecaps{text: "Too late."}
		mgr, _ := newRewindTestManager(t, &recordingProvider{id: "plain"})
		mgr.SetRecapGenerator(gen.generate, 0)
		ag := runTurns(t, mgr, "plain", "one", "two")
		gen.during = func() {
			if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "three"}); err != nil {
				t.Error(err)
			}
			waitTurnFinished(t, mgr, ag.ID)
		}
		mgr.WriteRecap(ctx, ag.ID)
		if snap, _ := mgr.Get(ag.ID); snap.Recap != nil {
			t.Fatalf("a recap of what is over: %+v", snap.Recap)
		}
	})
}
