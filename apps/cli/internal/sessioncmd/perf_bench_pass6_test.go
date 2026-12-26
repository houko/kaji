//go:build !js

package sessioncmd

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"text/tabwriter"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func makeRichBenchmarkTimelineRows(n int) []protocol.TimelineRow {
	rows := make([]protocol.TimelineRow, n)
	body := strings.Repeat("Investigated the root cause across handlers and updated the cache layer. ", 8)
	for i := range rows {
		seq := int64(i + 1)
		switch i % 5 {
		case 0:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:             protocol.TimelineUserMessage,
					Text:             fmt.Sprintf("Task %d: optimize module %d", i, i%10),
					CheckpointRef:    "refs/kaji/cp/start",
					EndCheckpointRef: "refs/kaji/cp/end",
					TurnDiff:         &protocol.TurnDiffStat{Additions: 42, Deletions: 11, Files: 3},
				},
			}
		case 1:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:           protocol.TimelineAssistantMessage,
					Text:           body,
					TurnModel:      "claude-sonnet-4-5",
					TurnDurationMs: 2450,
					TurnUsage: &protocol.SessionUsage{
						InputTokens:       12500,
						CachedInputTokens: 9200,
						OutputTokens:      640,
						TotalCostUSD:      0.0425,
					},
				},
			}
		case 2:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					ToolName:   "Bash",
					ToolStatus: protocol.ToolCallCompleted,
					Detail: &protocol.ToolCallDetail{
						Type:    protocol.ToolDetailShell,
						Command: fmt.Sprintf("go test -run TestModule%d ./packages/...", i),
					},
				},
			}
		case 3:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:     protocol.TimelineModelBackup,
					Text:     "claude stopped, and codex goes on: rate limit",
					Handover: &protocol.ModelHandover{FromModel: "claude-sonnet-4-5", ToModel: "gpt-5.3", Error: "rate limit"},
				},
			}
		default:
			rows[i] = protocol.TimelineRow{
				Sequence: seq,
				Item: protocol.TimelineItem{
					Type:      protocol.TimelineError,
					ErrorCode: "turn_repeated",
					Text:      "Stopped after repeating Read 12 times",
					Repeat:    &protocol.TurnRepeat{Tool: "Read", Calls: 12},
				},
			}
		}
	}
	return rows
}

func BenchmarkTimelineWriterHistoryJSON_Rich(b *testing.B) {
	rows := makeRichBenchmarkTimelineRows(400)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tw := newTimelineWriter(io.Discard, "", true, false)
		tw.writeHistory(rows)
	}
}

func BenchmarkUsageHistoryWrite(b *testing.B) {
	since := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	groups := make([]protocol.UsageTotal, 30)
	for i := range groups {
		groups[i] = protocol.UsageTotal{
			Key:               since.AddDate(0, 0, i).Format(time.DateOnly),
			Turns:             12 + i*3,
			InputTokens:       int64(45000 + i*1200),
			CachedInputTokens: int64(180000 + i*5000),
			OutputTokens:      int64(8500 + i*300),
			CostUSD:           float64(i%7) * 0.45,
		}
	}
	var buf bytes.Buffer
	buf.Grow(4096)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		writeUsageHistory(&buf, groups, "day", &since)
	}
}

func BenchmarkUsageHistoryDayKey(b *testing.B) {
	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.Local)
	rows := make([]protocol.UsageHistoryRow, 2000)
	for i := range rows {
		rows[i] = protocol.UsageHistoryRow{
			Start:             base.Add(time.Duration(i) * 20 * time.Minute),
			Provider:          "claude",
			Model:             "claude-sonnet-4-5",
			Turns:             1,
			InputTokens:       500,
			CachedInputTokens: 2000,
			OutputTokens:      150,
			CostUSD:           0.01,
		}
	}
	history := protocol.UsageHistory{Rows: rows}
	keyFn := usageHistoryKeys["day"]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		totals := history.Totals(keyFn)
		if len(totals) == 0 {
			b.Fatal("empty totals")
		}
	}
}

func TestUsageHistoryWriteParity(t *testing.T) {
	since := time.Date(2026, 2, 1, 0, 0, 0, 0, time.Local)
	groups := []protocol.UsageTotal{
		{Key: "日本語プロジェクト", Turns: 12, InputTokens: 123456, CachedInputTokens: 987654, OutputTokens: 4321, CostUSD: 12.345},
		{Key: "api", Turns: 1, InputTokens: 0, CachedInputTokens: 0, OutputTokens: 0, CostUSD: 0},
	}
	var got bytes.Buffer
	writeUsageHistory(&got, groups, "project", &since)

	var want bytes.Buffer
	tw := tabwriter.NewWriter(&want, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintf(tw, "%s\tTURNS\tINPUT\tCACHED\tOUTPUT\tCOST\t\n", strings.ToUpper("project"))
	total := protocol.UsageTotal{Key: "total"}
	for _, g := range groups {
		cost := "-"
		if g.CostUSD > 0 {
			cost = fmt.Sprintf("$%.2f", g.CostUSD)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\t\n", g.Key, g.Turns, g.InputTokens, g.CachedInputTokens, g.OutputTokens, cost)
		total.Turns += g.Turns
		total.InputTokens += g.InputTokens
		total.CachedInputTokens += g.CachedInputTokens
		total.OutputTokens += g.OutputTokens
		total.CostUSD += g.CostUSD
	}
	fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t$%.2f\t\n", total.Key, total.Turns, total.InputTokens, total.CachedInputTokens, total.OutputTokens, total.CostUSD)
	_ = tw.Flush()
	fmt.Fprintf(&want, "Recorded since %s.\n", since.Local().Format(time.DateOnly))

	if got.String() != want.String() {
		t.Fatalf("writeUsageHistory mismatch:\ngot:\n%s\nwant:\n%s", got.String(), want.String())
	}
}
