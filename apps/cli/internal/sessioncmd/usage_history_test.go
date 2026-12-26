//go:build !js

package sessioncmd

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageHistoryTable(t *testing.T) {
	days := protocol.UsageHistoryDays(time.Date(2026, 3, 2, 15, 0, 0, 0, time.Local), 3)
	history := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{
		{Start: days[0], Provider: "codex", Project: "app", Turns: 2, InputTokens: 100, CachedInputTokens: 900, OutputTokens: 10},
		{Start: days[2], Provider: "claude", Model: "opus", Turns: 1, InputTokens: 400, OutputTokens: 40, CostUSD: 1.5},
		{Start: days[2], Provider: "codex", Project: "app", Turns: 1, InputTokens: 50, OutputTokens: 5},
	}}
	for by, want := range map[string]string{
		"day":      "2026-02-28 2026-03-02",
		"provider": "codex claude",
		"model":    "codex/default claude/opus",
		"project":  "app -",
	} {
		var keys []string
		for _, g := range history.Totals(usageHistoryKeys[by]) {
			keys = append(keys, g.Key)
		}
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("by %s: %q, want %q", by, got, want)
		}
	}
	totals := history.Totals(usageHistoryKeys["provider"])
	protocol.SortUsageTotals(totals)
	var out strings.Builder
	writeUsageHistory(&out, totals, "provider", &days[0])
	want := `  PROVIDER  TURNS  INPUT  CACHED  OUTPUT   COST
    claude      1    400       0      40  $1.50
     codex      3    150     900      15      -
     total      4    550     900      55  $1.50
Recorded since 2026-02-28.
`
	if out.String() != want {
		t.Errorf("table:\n%s\nwant:\n%s", out.String(), want)
	}
}
