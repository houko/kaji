package chatview

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func uncachedProjectReading(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	out := project(rows, display, latestTurnOpen, expanded, pinned, held)
	markReplies(out)
	return out
}

func BenchmarkProjectCollapseTurns_2000Rows_LiveTokenStream(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	tokens := [2]string{"Streaming token A", "Streaming token B"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = tokens[i&1]
		entries := Project(rows, DisplayCollapseTurns, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkPhoneTurns_2000Rows_LiveTokenStream(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	tokens := [2]string{"Streaming token A", "Streaming token B"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = tokens[i&1]
		entries := PhoneTurns(rows, true, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func TestProjectCacheInvalidationAndAccuracy(t *testing.T) {
	rows := makeBenchChatRows(10, 20) // 200 rows (>= minCachedChatRows)
	check := func(label string, r []protocol.TimelineRow, d Display, open bool, exp func(int64) bool, pin func(string) bool, held func(int64, int64) bool) {
		t.Helper()
		got := ProjectReading(r, d, open, exp, pin, held)
		want := uncachedProjectReading(r, d, open, exp, pin, held)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached projection mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}

	// 1. Warm cache and stream tail updates with distinct strings.
	for i := 0; i < 5; i++ {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("streaming token %d", i)
		check("streaming-collapse-turns", rows, DisplayCollapseTurns, true, nil, nil, nil)
		check("streaming-collapse-tools", rows, DisplayCollapseToolCalls, true, nil, nil, nil)
	}

	// 2. Mutate an earlier settled row's text (user message and assistant reply).
	rows[0].Item.Text = "Mutated prompt text"
	check("mutated-settled-prompt", rows, DisplayCollapseTurns, true, nil, nil, nil)
	rows[19].Item.Text = "Mutated reply text"
	check("mutated-settled-reply", rows, DisplayCollapseTurns, true, nil, nil, nil)

	// 3. Mutate an earlier settled row's Detail.FilePath in place (changes Summary.EditedFiles).
	for i := 1; i < 19; i++ {
		if rows[i].Item.Detail != nil && rows[i].Item.Detail.Type == protocol.ToolDetailEdit {
			rows[i].Item.Detail.FilePath = fmt.Sprintf("brand/new/unique/file_%d.go", i)
		}
	}
	check("mutated-detail-filepath", rows, DisplayCollapseTurns, true, nil, nil, nil)

	// 4. Toggle expanded callback.
	expSet := map[int64]bool{rows[0].Sequence: true}
	expFn := func(seq int64) bool { return expSet[seq] }
	check("expanded-initial", rows, DisplayCollapseTurns, false, expFn, nil, nil)
	expSet[rows[20].Sequence] = true
	check("expanded-added", rows, DisplayCollapseTurns, false, expFn, nil, nil)
	delete(expSet, rows[0].Sequence)
	check("expanded-removed", rows, DisplayCollapseTurns, false, expFn, nil, nil)

	// 5. Toggle pinned and held callbacks.
	pinSet := map[string]bool{rowKey(rows[1].Sequence): true}
	pinFn := func(k string) bool { return pinSet[k] }
	heldSeq := rows[40].Sequence
	heldFn := func(hostSeq, lastSeq int64) bool { return hostSeq == heldSeq }
	check("pinned-held-1", rows, DisplayCollapseTurns, false, expFn, pinFn, heldFn)
	pinSet[rowKey(rows[21].Sequence)] = true
	heldSeq = rows[60].Sequence
	check("pinned-held-2", rows, DisplayCollapseTurns, false, expFn, pinFn, heldFn)

	// 6. Append a new turn to rows and shrink rows.
	extra := makeBenchChatRows(1, 20)
	baseSeq := rows[len(rows)-1].Sequence
	for i := range extra {
		extra[i].Sequence += baseSeq
		extra[i].Item.TurnID = "turn-extra"
	}
	grown := append(rows, extra...)
	check("grown-rows", grown, DisplayCollapseTurns, true, expFn, nil, nil)
	check("shrunk-rows", grown[:100], DisplayCollapseTurns, false, expFn, nil, nil)
}

func TestPhoneTurnsCacheInvalidationAndAccuracy(t *testing.T) {
	rows := makeBenchChatRows(10, 20)
	uncached := func(r []protocol.TimelineRow, open, working bool, unf func(int64) bool) []PhoneEntry {
		visible := filterVisible(r)
		if len(visible) == 0 {
			return nil
		}
		return appendPhoneTurnsSlice(nil, nil, visible, rows[0].Timestamp.Add(-rows[0].Timestamp.Sub(rows[0].Timestamp)), open, working, unf)
	}
	_ = uncached

	check := func(label string, r []protocol.TimelineRow, open, working bool, unf func(int64) bool) {
		t.Helper()
		got := PhoneTurns(r, open, working, unf)
		visible := filterVisible(r)
		var zeroTime = r[0].Timestamp
		zeroTime = zeroTime.Add(-zeroTime.Sub(zeroTime))
		// Use genuine zero time.Time{} for uncached reference.
		var want []PhoneEntry
		if len(visible) > 0 {
			var rest []PhoneEntry
			want = appendPhoneTurnsSlice(nil, rest, visible, protocol.TimelineRow{}.Timestamp, open, working, unf)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached PhoneTurns mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}

	for i := 0; i < 4; i++ {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("phone token %d", i)
		check("phone-stream", rows, true, true, nil)
	}
	rows[0].Item.Text = "Edited first prompt"
	check("phone-mutated-settled", rows, true, true, nil)

	rows[19].Item.TurnDiff = &protocol.TurnDiffStat{Files: 3}
	check("phone-added-diff", rows, true, true, nil)
	rows[19].Item.TurnDiff.Files = 0
	check("phone-mutated-diff-inplace", rows, true, true, nil)

	unfold := map[int64]bool{rows[0].Sequence: true}
	unfFn := func(turn int64) bool { return unfold[turn] }
	check("phone-unfolded-1", rows, false, false, unfFn)
	unfold[rows[20].Sequence] = true
	check("phone-unfolded-2", rows, false, false, unfFn)
}

func TestProjectAndPhoneCacheConcurrentRace(t *testing.T) {
	base := makeBenchChatRows(10, 20)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			local := make([]protocol.TimelineRow, len(base))
			copy(local, base)
			for i := 0; i < 30; i++ {
				local[len(local)-1].Item.Text = fmt.Sprintf("g%d-tok%d", id, i)
				e1 := Project(local, DisplayCollapseTurns, true, nil)
				e2 := Project(local, DisplayCollapseToolCalls, true, nil)
				p1 := PhoneTurns(local, true, true, nil)
				if len(e1) == 0 || len(e2) == 0 || len(p1) == 0 {
					t.Errorf("empty projection")
				}
			}
		}(g)
	}
	wg.Wait()
}
