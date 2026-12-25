//go:build !js

package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedTurns appends turns of one prompt followed by replies rows each, all sharing the turn's id.
func seedTurns(t *testing.T, st *Store, sessionID string, turns, replies int) {
	t.Helper()
	for i := 1; i <= turns; i++ {
		turn := fmt.Sprintf("turn-%02d", i)
		if _, err := st.AppendTimelineRow(sessionID, 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: turn, Text: fmt.Sprintf("Prompt %02d\nmore", i)}); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < replies; j++ {
			if _, err := st.AppendTimelineRow(sessionID, 1, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: turn, Text: "reply"}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestFetchTimelineTailAndBefore(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seedTurns(t, st, "se-1", 10, 4) // 50 rows, turn k spans seq 5k-4 .. 5k

	rows, hasOlder, err := st.FetchTimelineTail("se-1", 3, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Sequence != 48 || rows[2].Sequence != 50 || !hasOlder {
		t.Fatalf("tail: got %d rows from %d, hasOlder=%v", len(rows), rows[0].Sequence, hasOlder)
	}

	rows, hasOlder, err = st.FetchTimelineTail("se-1", 3, true)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Sequence != 46 || rows[0].Item.Type != protocol.TimelineUserMessage || len(rows) != 5 || !hasOlder {
		t.Fatalf("whole-turn tail should start at the turn's prompt (46), got %d rows from %d", len(rows), rows[0].Sequence)
	}

	rows, hasOlder, err = st.FetchTimelineBefore("se-1", 46, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Sequence != 41 || rows[len(rows)-1].Sequence != 45 || !hasOlder {
		t.Fatalf("whole-turn before page: got %d..%d hasOlder=%v", rows[0].Sequence, rows[len(rows)-1].Sequence, hasOlder)
	}

	rows, hasOlder, err = st.FetchTimelineBefore("se-1", 6, 40, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || rows[0].Sequence != 1 || hasOlder {
		t.Fatalf("first page: got %d rows from %d hasOlder=%v", len(rows), rows[0].Sequence, hasOlder)
	}

	if err := st.RetireTimelineAfter("se-1", 45); err != nil {
		t.Fatal(err)
	}
	head, err := st.TimelineHeadSeq("se-1")
	if err != nil || head != 45 {
		t.Fatalf("head after retire: %d %v", head, err)
	}
	if newer, _ := st.HasTimelineRowsAfter("se-1", 45); newer {
		t.Fatal("retired rows must not count as newer")
	}
	if err := st.RetireTimelineRow("ag-1", 44); err != nil {
		t.Fatal(err)
	}
	if seqs, err := st.RetiredTimelineSeqs("ag-1", 2); err != nil || len(seqs) != 0 {
		t.Fatalf("retired in another epoch: %v %v", seqs, err)
	}
	if seqs, err := st.RetiredTimelineSeqs("ag-1", 1); err != nil || len(seqs) < 2 || seqs[0] != 44 || seqs[1] != 46 {
		t.Fatalf("retired: %v %v", seqs, err)
	}
}

func TestFetchTimelineTailWholeTurnsWithoutTurnIDs(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// Rows without turn ids fall back to "a human prompt starts a turn".
	for i := 0; i < 3; i++ {
		_, _ = st.AppendTimelineRow("se-2", 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "q"})
		for j := 0; j < 150; j++ {
			_, _ = st.AppendTimelineRow("se-2", 1, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: fmt.Sprint(j)})
		}
	}
	rows, hasOlder, err := st.FetchTimelineTail("se-2", 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 151 || rows[0].Item.Type != protocol.TimelineUserMessage || !hasOlder {
		t.Fatalf("expected the whole last turn (151 rows), got %d from %s", len(rows), rows[0].Item.Type)
	}
}

func TestListTimelinePromptsAndBoundedRows(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seedTurns(t, st, "se-3", 3, 1)
	row, err := st.AppendTimelineRow("se-3", 1, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "c1", Detail: &protocol.ToolCallDetail{Output: strings.Repeat("o", 1<<20)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(row.Item.Detail.Output) > protocol.TimelineToolCallBudget {
		t.Fatalf("appended row not bounded: %d bytes", len(row.Item.Detail.Output))
	}
	row.Item.Detail.Output = strings.Repeat("u", 1<<20)
	if err := st.UpdateTimelineRow(row); err != nil {
		t.Fatal(err)
	}
	rows, _, _, err := st.FetchTimeline("se-3", row.Sequence-1, 10, false)
	if err != nil || len(rows) != 1 || len(rows[0].Item.Detail.Output) > protocol.TimelineToolCallBudget {
		t.Fatalf("updated row not bounded: %v", err)
	}

	prompts, err := st.ListTimelinePrompts("se-3")
	if err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 3 || prompts[0].Sequence != 1 || prompts[2].Sequence != 5 {
		t.Fatalf("prompts: %+v", prompts)
	}
}
