//go:build !js

package usage

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDurationWindowNames(t *testing.T) {
	cases := map[int64]WindowName{
		18000:  {ID: "five_hour", Label: "5-hour", ShortLabel: "5h"},
		604800: {ID: "weekly", Label: "Weekly", ShortLabel: "wk"},
		86400:  {ID: "86400s", Label: "1-day", ShortLabel: "1d"},
		90:     {ID: "90s", Label: "90-second", ShortLabel: "90s"},
	}
	for secs, want := range cases {
		if got := DurationWindow(secs); got != want {
			t.Errorf("DurationWindow(%d) = %+v, want %+v", secs, got, want)
		}
	}
	unknown := WindowName{ID: "unknown_primary", Label: "Primary limit"}
	if got := ReportedWindow(0, unknown, "", ""); got != unknown {
		t.Errorf("zero duration must use the neutral name, got %+v", got)
	}
	if got := ReportedWindow(18000, unknown, "limit:spark", "Spark"); got.ID != "limit:spark:five_hour" || got.ShortLabel != "Spark 5h" {
		t.Errorf("unexpected scoped window: %+v", got)
	}
}

func TestObserveMergesIntoCachedSnapshot(t *testing.T) {
	svc := NewService(nil)
	fetched := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	svc.cached = []protocol.UsageSnapshot{
		{Provider: "claude", Status: "ok", Plan: "Max", UsedPercent: 10, ResetAt: "old", FetchedAt: fetched, Metrics: []protocol.UsageMetric{
			{ID: "five_hour", Label: "5-hour window", UsedPercent: 10, ResetAt: "old", DurationSeconds: 18000},
			{ID: "weekly", Label: "7-day window", UsedPercent: 5, ResetAt: "w"},
			{ID: "weekly_opus", Label: "Opus weekly", UsedPercent: 3},
		}},
		{Provider: "codex", Status: "unavailable"},
	}
	svc.cachedAt = fetched

	snap, ok := svc.Observe(Observation{Provider: "claude", Windows: []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 42, ResetAt: "new"},
		{ID: "weekly", UsedPercent: 20},
	}})
	if !ok {
		t.Fatal("expected the observation to merge")
	}
	if snap.UsedPercent != 42 || snap.ResetAt != "new" || !snap.FetchedAt.After(fetched) {
		t.Fatalf("headline not updated from the first window: %+v", snap)
	}
	if m := snap.Metrics; m[0].UsedPercent != 42 || m[0].Label != "5-hour window" || m[1].UsedPercent != 20 || m[1].ResetAt != "w" || m[2].UsedPercent != 3 {
		t.Fatalf("unexpected merged metrics: %+v", m)
	}
	if !svc.cachedAt.Equal(fetched) {
		t.Fatal("an observation must keep the cache's fetch time so the next refresh still polls")
	}

	if _, ok := svc.Observe(Observation{Provider: "claude", Windows: []protocol.UsageMetric{{ID: "unknown", UsedPercent: 1}}}); ok {
		t.Fatal("an observation naming no known window must change nothing")
	}
	if _, ok := svc.Observe(Observation{Provider: "codex", Plan: "pro", Balances: []protocol.UsageMetric{{ID: "credits", Used: 1}}}); ok {
		t.Fatal("an unavailable snapshot must not take observations")
	}
	if _, ok := svc.Observe(Observation{Provider: "cursor", Windows: []protocol.UsageMetric{{ID: "five_hour", UsedPercent: 1}}}); ok {
		t.Fatal("a provider without a cached snapshot must not take observations")
	}
}

func TestObserveUpsertsBalancesAndPlan(t *testing.T) {
	svc := NewService(nil)
	svc.cached = []protocol.UsageSnapshot{{Provider: "codex", Status: "ok", Plan: "plus", Metrics: []protocol.UsageMetric{
		{ID: "five_hour", UsedPercent: 1},
		{ID: "credits", Label: "Credits balance", Used: 3, Unit: "credits"},
	}}}
	snap, ok := svc.Observe(Observation{Provider: "codex", Plan: "pro", Balances: []protocol.UsageMetric{
		{ID: "credits", Label: "Credits balance", Used: 9, Unit: "credits"},
		{ID: "bonus", Label: "Bonus", Used: 2, Unit: "credits"},
	}})
	if !ok || snap.Plan != "pro" || len(snap.Metrics) != 3 || snap.Metrics[1].Used != 9 || snap.Metrics[2].ID != "bonus" {
		t.Fatalf("unexpected merge: ok=%v %+v", ok, snap)
	}
	if _, ok := svc.Observe(Observation{Provider: "codex", Plan: "pro"}); ok {
		t.Fatal("an unchanged plan alone must change nothing")
	}
	if snap, ok := svc.Observe(Observation{Provider: "codex", Plan: "team"}); !ok || snap.Plan != "team" {
		t.Fatalf("a new plan must merge: ok=%v %+v", ok, snap)
	}
}
