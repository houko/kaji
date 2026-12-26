//go:build !js

package agentworker

import (
	"sync"
	"testing"
)

func BenchmarkWorkerSettle_10000Entries(b *testing.B) {
	const n = 10000
	base := make([]entry, n)
	for i := range n {
		base[i] = entry{Seq: uint64(i + 1), Kind: kindAssistant, TurnID: "turn-1", Text: "tok "}
	}
	w := &worker{
		turns:     make(map[string]*workerTurn),
		asks:      make(map[string]chan answerParams),
		subagents: make(map[string]bool),
	}
	w.cond = sync.NewCond(&w.mu)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		w.turns["turn-1"] = &workerTurn{id: "turn-1", done: true}
		w.order = append(w.order[:0], "turn-1")
		w.log = append(w.log[:0], base...)
		w.settle("turn-1")
		if len(w.log) != 0 {
			b.Fatalf("expected empty log, got %d", len(w.log))
		}
	}
}

func BenchmarkClientActivityLocked(b *testing.B) {
	c := &client{
		turns:     map[string]*clientTurn{"turn-2": {id: "turn-2"}, "turn-1": {id: "turn-1"}},
		unclaimed: map[string]bool{"turn-3": true},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		act := c.activityLocked()
		if act.turnID != "turn-1" {
			b.Fatalf("got %+v", act)
		}
	}
}
