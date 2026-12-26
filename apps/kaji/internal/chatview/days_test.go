package chatview

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDayBreaks(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*3600)
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, tokyo).UTC() }
	row := func(key string, when time.Time) Entry {
		return Entry{Key: key, Row: protocol.TimelineRow{Timestamp: when}}
	}
	entries := []Entry{
		row("a", at(20, 23)),
		{Key: "summary", Kind: EntryTurnSummary},
		row("b", at(21, 0)),
		row("c", at(21, 8)),
		// A clock that went back does not begin a day.
		row("d", at(20, 22)),
		{Key: "e", Kind: EntryToolGroup, Calls: []protocol.TimelineRow{{Timestamp: at(24, 9)}, {Timestamp: at(25, 1)}}},
		row("f", at(24, 23)),
	}
	got := DayBreaks(entries, tokyo)
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, []string{"b", "e"}) || !got["e"].Equal(at(24, 9)) {
		t.Fatalf("got %v", got)
	}
	if got := DayBreaks(entries[2:4], tokyo); got != nil {
		t.Errorf("one day has the breaks %v", got)
	}
}
