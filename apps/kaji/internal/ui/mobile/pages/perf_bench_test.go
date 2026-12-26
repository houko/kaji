//go:build !js

package pages

import (
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// BenchmarkPhoneControlFrozen500 measures controlView.frozen and controlFront on 500 control rows & 100 deck items.
func BenchmarkPhoneControlFrozen500(b *testing.B) {
	rows := make([]state.ControlRow, 500)
	updated := make([]state.ControlRow, 500)
	for i := range 500 {
		rows[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", i)}
		updated[i] = state.ControlRow{Key: fmt.Sprintf("row-%04d", 499-i)}
	}
	tasks := make([]state.HomeDispatch, 100)
	updatedTasks := make([]state.HomeDispatch, 100)
	for i := range 100 {
		tasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", i)}
		updatedTasks[i] = state.HomeDispatch{Key: fmt.Sprintf("task-%04d", 99-i)}
	}
	deck := make([]state.ControlRequest, 100)
	lastDeck := make([]state.ControlRequest, 100)
	for i := range 100 {
		lastDeck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", i)}
		deck[i] = state.ControlRequest{Key: fmt.Sprintf("req-%04d", 99-i)}
	}
	v := controlView{Rows: rows, Tasks: tasks, Deck: lastDeck, Front: "req-missing"}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f := v.frozen(updated, updatedTasks)
		front := controlFront(v, deck, "req-also-missing")
		if len(f.Rows) != 500 || front == "" {
			b.Fatal("unexpected result")
		}
	}
}

func TestPhoneControlFrozenAndFront(t *testing.T) {
	v := controlView{
		Rows:  []state.ControlRow{{Key: "a", Kind: state.AttentionIdle}, {Key: "b", Kind: state.AttentionIdle}},
		Tasks: []state.HomeDispatch{{Key: "t1", Text: "old"}},
		Deck:  []state.ControlRequest{{Key: "d1"}, {Key: "d2"}, {Key: "d3"}},
		Front: "d2",
	}
	f := v.frozen(
		[]state.ControlRow{{Key: "b", Kind: state.AttentionWorking}, {Key: "b", Kind: state.AttentionFailed}},
		[]state.HomeDispatch{{Key: "t1", Text: "new"}},
	)
	if f.Rows[0].Key != "a" || f.Rows[0].Kind != state.AttentionIdle || f.Rows[1].Kind != state.AttentionWorking || f.Tasks[0].Text != "new" {
		t.Fatalf("unexpected frozen view: %+v", f)
	}
	if got := controlFront(v, []state.ControlRequest{{Key: "d3"}, {Key: "d1"}}, ""); got != "d3" {
		t.Fatalf("controlFront = %q, want d3", got)
	}
}
