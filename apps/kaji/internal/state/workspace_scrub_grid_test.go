package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildWorkspaceScrubGridCountsProjectsAndKeepsNewest(t *testing.T) {
	zone := time.FixedZone("JST", 9*60*60)
	now := time.Date(2026, time.December, 26, 10, 0, 0, 0, zone)
	items := []protocol.Workspace{
		{ID: "old", ProjectID: "docs", UpdatedAt: now.AddDate(0, 0, -8)},
		{ID: "new", ProjectID: "docs", UpdatedAt: now.Add(-time.Hour)},
		{ID: "other", ProjectID: "app", UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "undated"},
	}
	g := BuildWorkspaceScrubGrid(items, now, 6)
	if len(g.Columns) != 3 || g.Columns[1].ProjectID != "docs" || g.Columns[2].ProjectID != "app" {
		t.Fatalf("unexpected columns: %#v", g.Columns)
	}
	if len(g.Rows) != 3 || g.Rows[0].ID != "today" || g.Rows[1].ID != "month202611" || g.Rows[2].ID != "undated" {
		t.Fatalf("unexpected rows: %#v", g.Rows)
	}
	if g.Counts[0][0] != 2 || g.Counts[0][1] != 1 || g.Counts[0][2] != 1 {
		t.Fatalf("unexpected today counts: %#v", g.Counts[0])
	}
	if g.WorkspaceAt(0, 1) != "new" || g.WorkspaceAt(2, 0) != "undated" {
		t.Fatalf("unexpected cell selection: %q %q", g.WorkspaceAt(0, 1), g.WorkspaceAt(2, 0))
	}
}

func TestWorkspaceScrubGridNearestFilledPrefersEarlierRow(t *testing.T) {
	grid := WorkspaceScrubGrid{
		Rows:    []WorkspaceScrubRow{{ID: "a"}, {ID: "b"}, {ID: "c"}},
		Columns: []WorkspaceScrubColumn{{Title: "All"}},
		Counts:  [][]int{{0}, {2}, {0}},
		First:   [][]string{{}, {"ws"}, {}},
	}
	if got := grid.NearestFilled(2, 0); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
	if got := grid.NearestFilled(0, 4); got != -1 {
		t.Fatalf("got %d for an invalid column, want -1", got)
	}
}
