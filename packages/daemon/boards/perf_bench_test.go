//go:build !js

package boards

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeBenchCards(n int) []protocol.BoardCard {
	statuses := []protocol.WorkspaceBoardStatus{
		protocol.BoardDone,
		protocol.BoardInReview,
		protocol.BoardTodo,
		protocol.BoardInProgress,
	}
	base := time.Unix(1_800_000_000, 0).UTC()
	cards := make([]protocol.BoardCard, n)
	for i := range n {
		st := statuses[i%len(statuses)]
		// Make most cards unstarted Todo for PickAutoRun.
		if i%2 == 0 {
			st = protocol.BoardTodo
		}
		c := protocol.BoardCard{
			ID:        fmt.Sprintf("card-%04d", i),
			BoardID:   "brd-bench",
			Title:     fmt.Sprintf("Task %d", i),
			Status:    st,
			Order:     float64(n-i) * 100,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}
		if st == protocol.BoardInProgress {
			ts := base
			c.StartedAt = &ts
		}
		cards[i] = c
	}
	return cards
}

func BenchmarkPickAutoRun_500Cards(b *testing.B) {
	cards := makeBenchCards(500)
	// Ensure fewer in-progress than concurrency.
	for i := range cards {
		if cards[i].Status == protocol.BoardInProgress {
			cards[i].Status = protocol.BoardDone
			cards[i].StartedAt = nil
		}
	}
	cards[0].Status = protocol.BoardInProgress
	ts := time.Unix(1_800_000_000, 0)
	cards[0].StartedAt = &ts

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c, ok := PickAutoRun(cards, 3)
		if !ok || c.ID == "" {
			b.Fatal("expected card")
		}
	}
}

func BenchmarkSortCards_500Cards(b *testing.B) {
	orig := makeBenchCards(500)
	buf := make([]protocol.BoardCard, len(orig))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(buf, orig)
		SortCards(buf)
	}
}

func BenchmarkSortCards_500Cards_AlreadySorted(b *testing.B) {
	cards := makeBenchCards(500)
	SortCards(cards)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		SortCards(cards)
	}
}
