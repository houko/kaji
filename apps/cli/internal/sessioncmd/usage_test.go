//go:build !js

package sessioncmd

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWriteUsage(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)
	in := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	clock := func(d time.Duration) string { return now.Add(d).Format("2006-01-02 15:04") }
	var out strings.Builder
	writeUsage(&out, []protocol.UsageSnapshot{
		{Label: "Claude Code", Status: "ok", Plan: "Max", UsedPercent: 42, Sessions: 3, FetchedAt: now, Metrics: []protocol.UsageMetric{
			{Label: "5-hour", UsedPercent: 42, ResetAt: in(130 * time.Minute)},
			{Label: "Weekly", UsedPercent: 7.5, ResetAt: in(75 * time.Hour)},
			{Label: "Weekly Opus"},
			{Label: "Sessions", Used: 3, Unit: "sessions"},
			{Label: "Credits balance", Used: 12, Unit: "credits"},
		}},
		{Label: "Codex", Status: "error", Error: "The sign-in has expired", FetchedAt: now.Add(-2 * time.Hour), Metrics: []protocol.UsageMetric{
			{Label: "5-hour", UsedPercent: 99, ResetAt: in(-time.Minute)},
			{Label: "Weekly", UsedPercent: 20, ResetAt: in(30 * time.Second)},
		}},
		{Label: "Kimi", Status: "error", Error: "The provider answered\n500", FetchedAt: now, Metrics: []protocol.UsageMetric{{Label: "Input tokens", Used: 9, Unit: "tokens"}}},
		{Label: "Grok", Status: "unavailable", Error: "No Grok credentials found", FetchedAt: now},
	}, now)
	want := []string{
		"Claude Code    ok           42.0%  $0.0000  sessions=3  Max",
		"  5-hour                    42.0%  resets in 2h10m (" + clock(130*time.Minute) + ")",
		"  Weekly                     7.5%  resets in 3d3h (" + clock(75*time.Hour) + ")",
		"  Weekly Opus                0.0%",
		"Codex          error         0.0%  $0.0000  sessions=0  ",
		"  5-hour                        -  reset at " + clock(-time.Minute),
		"  Weekly                    20.0%  resets in 1m (" + clock(30*time.Second) + ")",
		"  reading failed: The sign-in has expired; the limits above were read at " + clock(-2*time.Hour),
		"Kimi           error         0.0%  $0.0000  sessions=0  ",
		"  reading failed at " + clock(0) + ": The provider answered 500",
		"Grok           unavailable   0.0%  $0.0000  sessions=0  ",
		"  No Grok credentials found",
	}
	got := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	for i := range max(len(got), len(want)) {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d = %q, want %q", i+1, g, w)
		}
	}
}
