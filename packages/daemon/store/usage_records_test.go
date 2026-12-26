//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageHistory(t *testing.T) {
	st := openSearchStore(t)
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	starts := []time.Time{day, day.AddDate(0, 0, 1), day.AddDate(0, 0, 2)}
	if h, err := st.UsageHistory(starts); err != nil || h.Since != nil || len(h.Rows) != 0 {
		t.Fatalf("empty history = %+v, %v", h, err)
	}
	save := func(id, provider string, at time.Time, in, cached, out int, cost float64) {
		t.Helper()
		if err := st.SaveUsageRecord(UsageRecord{TurnID: id, SessionID: "s", Provider: provider, EndedAt: at, Usage: protocol.SessionUsage{InputTokens: in, CachedInputTokens: cached, OutputTokens: out}, CostUSD: cost}); err != nil {
			t.Fatal(err)
		}
	}
	save("before", "codex", day.Add(-time.Second), 1000, 0, 0, 0)
	save("a", "codex", day, 10, 5, 1, 0)
	save("b", "codex", starts[1].Add(-time.Second), 20, 5, 2, 0)
	save("c", "claude", starts[1], 100, 0, 3, 0.5)
	save("c", "claude", starts[1], 100, 0, 3, 0.5)
	save("d", "claude", starts[2].AddDate(0, 3, 0), 7, 0, 0, 0)
	h, err := st.UsageHistory(starts)
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.UsageHistoryRow{
		{Start: starts[0], Provider: "codex", Turns: 2, InputTokens: 30, CachedInputTokens: 10, OutputTokens: 3},
		{Start: starts[1], Provider: "claude", Turns: 1, InputTokens: 100, OutputTokens: 3, CostUSD: 0.5},
		{Start: starts[2], Provider: "claude", Turns: 1, InputTokens: 7},
	}
	if len(h.Rows) != len(want) || !h.Since.Equal(day.Add(-time.Second)) {
		t.Fatalf("history = %+v", h)
	}
	for i := range want {
		if h.Rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, h.Rows[i], want[i])
		}
	}
	if u, err := st.UsageTokens(); err != nil || u["codex"].InputTokens != 1030 || u["claude"].OutputTokens != 3 {
		t.Errorf("totals = %+v, %v", u, err)
	}
}

func TestUsageHistoryOutlivesTheProject(t *testing.T) {
	st := openSearchStore(t)
	project, err := st.SaveProject(protocol.Project{ID: "p1", Name: "app", Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.SaveWorkspace(protocol.Workspace{ID: "w1", ProjectID: project.ID, Title: "w", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsageRecord(UsageRecord{TurnID: "a", WorkspaceID: ws.ID, Provider: "codex", EndedAt: time.Now(), Usage: protocol.SessionUsage{InputTokens: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(project.ID); err != nil {
		t.Fatal(err)
	}
	h, err := st.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
	if err != nil || len(h.Rows) != 1 || h.Rows[0].ProjectID != project.ID || h.Rows[0].Project != "app" {
		t.Fatalf("history = %+v, %v", h, err)
	}
}
