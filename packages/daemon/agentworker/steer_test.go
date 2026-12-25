//go:build !js

package agentworker

import (
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
)

func TestFinishedTurnHandsBackTheMessagesNobodyRead(t *testing.T) {
	turn := &workerTurn{id: "turn-1", steer: make(chan string, steerBacklog)}
	w := &worker{turns: map[string]*workerTurn{turn.id: turn}}
	w.cond = sync.NewCond(&w.mu)
	for _, text := range []string{"two", "three"} {
		if err := w.steer(steerParams{TurnID: turn.id, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	w.finish(turn, providers.TurnResult{Undelivered: []string{"one"}}, nil)
	raw, err := json.Marshal(w.log)
	if err != nil {
		t.Fatal(err)
	}
	var log []entry
	if err := json.Unmarshal(raw, &log); err != nil {
		t.Fatal(err)
	}
	if len(log) != 1 || log[0].result() == nil || !slices.Equal(log[0].result().Undelivered, []string{"one", "two", "three"}) {
		t.Fatalf("log = %s", raw)
	}
	if err := w.steer(steerParams{TurnID: turn.id, Text: "four"}); err == nil {
		t.Fatal("a finished turn must refuse messages, so the daemon queues them")
	}
}
