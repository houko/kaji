//go:build !js

package sessioncmd

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWaitedFor(t *testing.T) {
	for want, w := range map[string]protocol.ControlNeedsInput{
		"under 1m":     {AgeSeconds: 59},
		"9m":           {AgeSeconds: 9*60 + 59},
		"10m (stuck)":  {AgeSeconds: 600, Stuck: true},
		"3h0m (stuck)": {AgeSeconds: 3 * 3600, Stuck: true},
	} {
		if got := waitedFor(w); got != want {
			t.Errorf("%d seconds: %q, want %q", w.AgeSeconds, got, want)
		}
	}
}

func TestHostDetailRows(t *testing.T) {
	got := hostDetailRows([]protocol.ControlDigestHost{{Name: "quiet", Details: &protocol.HostDetails{Providers: []protocol.HookProvider{{ID: "claude", Ready: true}}, Update: &protocol.AutoUpdateStatus{State: protocol.AutoUpdateCurrent}}}, {Name: "unknown"}, {Name: "alpha", Details: &protocol.HostDetails{
		ConfigError:  "bad line 3",
		Providers:    []protocol.HookProvider{{ID: "codex", Name: "Codex"}},
		Auth:         []protocol.HookAuth{{Name: "GitHub", Error: "GitHub refuses the token"}},
		Queue:        []protocol.HookPlacement{{Title: "Fix it", Reasons: []string{"beta is full", "gamma is offline"}}},
		Swarms:       []protocol.SwarmSummary{{SwarmID: "sw1", Queued: 2, Running: 1, Done: 3}},
		CloudNodes:   []protocol.CloudNode{{ID: "n1", Spec: protocol.CloudNodeSpec{Provider: "aws"}, Phase: protocol.CloudNodeFailed, Error: "no capacity"}},
		CloudBudgets: []protocol.HookCloud{{Provider: "aws", Budget: &protocol.CloudBudget{DailyUSD: 10, SpentUSD: 4.5}}},
	}}})
	want := [][]string{
		{"alpha", "config.yaml", "bad line 3"},
		{"alpha", "Codex", "cannot be used: not ready"},
		{"alpha", "GitHub", "GitHub refuses the token"},
		{"alpha", "Fix it", "waits for a host: beta is full; gamma is offline"},
		{"alpha", "swarm sw1", "2 queued, 1 running, 3 done"},
		{"alpha", "cloud node n1 at aws", "failed: no capacity"},
		{"alpha", "cloud budget of aws", "4.50 of 10.00 USD used today"},
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("rows = %q\nwant %q", got, want)
	}
}
