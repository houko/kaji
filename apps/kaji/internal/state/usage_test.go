package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComputeUsagePace(t *testing.T) {
	reset := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	window := func(used float64) protocol.UsageMetric {
		return protocol.UsageMetric{ID: "five_hour", UsedPercent: used, ResetAt: reset.Format(time.RFC3339), DurationSeconds: 5 * 3600}
	}
	start := reset.Add(-5 * time.Hour)
	at := func(d time.Duration) time.Time { return start.Add(d) }

	// 60% used after 2h of a 5h window projects 150%: runs out after 3h20m.
	p := ComputeUsagePace(window(60), at(2*time.Hour), at(2*time.Hour))
	if p.Kind != UsagePaceRunsOut || !p.At.Equal(at(2*time.Hour+80*time.Minute)) {
		t.Fatalf("want runs out at +3h20m, got %+v", p)
	}
	if got := ComputeUsagePace(window(38), at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceTight {
		t.Fatalf("38%% after 2h projects 95%%: want tight, got %v", got)
	}
	if got := ComputeUsagePace(window(20), at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceOnTrack {
		t.Fatalf("want on track, got %v", got)
	}
	if got := ComputeUsagePace(window(100), at(time.Hour), at(time.Hour)).Kind; got != UsagePaceReached {
		t.Fatalf("want reached, got %v", got)
	}
	// Too little of the window elapsed to forecast (minimum is 1% of 5h = 3 minutes).
	if got := ComputeUsagePace(window(5), at(2*time.Minute), at(2*time.Minute)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown for an early sample, got %v", got)
	}
	// A passed reset expires the estimate.
	if got := ComputeUsagePace(window(60), at(2*time.Hour), reset.Add(time.Minute)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown after reset, got %v", got)
	}
	if got := ComputeUsagePace(window(60), time.Time{}, at(2*time.Hour)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown without a reading time, got %v", got)
	}
	noDuration := window(60)
	noDuration.DurationSeconds = 0
	if got := ComputeUsagePace(noDuration, at(2*time.Hour), at(2*time.Hour)).Kind; got != UsagePaceUnknown {
		t.Fatalf("want unknown without a window length, got %v", got)
	}
}

func TestUsageWindowToneAndDefaultPins(t *testing.T) {
	m := protocol.UsageMetric{ID: "weekly", UsedPercent: 50}
	if UsageWindowTone(m, UsagePace{Kind: UsagePaceRunsOut}) != UsageToneDanger || UsageWindowTone(m, UsagePace{}) != UsageToneDefault {
		t.Fatal("unexpected tone for a 50% window")
	}
	if UsageWindowTone(protocol.UsageMetric{UsedPercent: 75}, UsagePace{}) != UsageToneWarning || UsageWindowTone(protocol.UsageMetric{UsedPercent: 95}, UsagePace{}) != UsageToneDanger {
		t.Fatal("unexpected threshold tones")
	}
	pins := defaultUsagePins([]protocol.UsageSnapshot{
		{Provider: "claude", Status: "ok", Metrics: []protocol.UsageMetric{
			{ID: "five_hour", UsedPercent: 10, Summary: true},
			{ID: "weekly_opus", UsedPercent: 3},
			{ID: "credits", Used: 4, Unit: "credits", Summary: true},
		}},
		{Provider: "codex", Status: "unavailable", Metrics: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 1, Summary: true}}},
	})
	if len(pins) != 1 || pins[0] != (UsagePin{Provider: "claude", WindowID: "five_hour"}) {
		t.Fatalf("unexpected default pins: %+v", pins)
	}
}

func TestKeptUsageStaysPinned(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	kept := protocol.UsageSnapshot{Provider: "claude", Status: "error", ErrorCode: protocol.UsageErrorRateLimited, Metrics: []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 97, ResetAt: "2026-12-02T11:59:00Z", Summary: true},
		{ID: "weekly", UsedPercent: 38, ResetAt: "2026-12-06T00:00:00Z", Summary: true},
	}}
	if pins := defaultUsagePins([]protocol.UsageSnapshot{kept}); len(pins) != 2 {
		t.Fatalf("a failed reading unpinned the windows it kept: %+v", pins)
	}
	if !UsageKept(kept) || UsageKept(protocol.UsageSnapshot{Status: "error", Metrics: []protocol.UsageMetric{{Label: "Sessions", Used: 1}}}) || UsageKept(protocol.UsageSnapshot{Status: "ok", Metrics: kept.Metrics}) {
		t.Fatal("only a failed reading that carries earlier windows is kept")
	}
	if !UsageWindowReset(kept.Metrics[0], now) || UsageWindowReset(kept.Metrics[1], now) || UsageWindowReset(protocol.UsageMetric{UsedPercent: 5}, now) {
		t.Fatal("a window has reset once its reset time has passed")
	}
}
