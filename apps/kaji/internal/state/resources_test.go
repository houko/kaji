package state

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPressureDismissal(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*3600)
	now := time.Date(2026, 12, 3, 22, 30, 0, 0, loc)
	episode := &protocol.HostPressure{Kind: protocol.PressureMemory, Since: now.Add(-time.Minute)}

	clear := NewPressureDismissal(episode, PressureHideUntilClear, now)
	if !PressureDismissed(clear, episode, now.Add(48*time.Hour)) {
		t.Fatal("until-clear hides the episode for as long as it lasts")
	}
	next := &protocol.HostPressure{Kind: protocol.PressureMemory, Since: now.Add(time.Hour)}
	if PressureDismissed(clear, next, now.Add(2*time.Hour)) {
		t.Fatal("a new episode shows the notice again")
	}
	other := &protocol.HostPressure{Kind: protocol.PressureDisk, Since: episode.Since}
	if PressureDismissed(clear, other, now) {
		t.Fatal("a different problem shows the notice again")
	}

	hour := NewPressureDismissal(episode, PressureHideHour, now)
	if !PressureDismissed(hour, episode, now.Add(59*time.Minute)) || PressureDismissed(hour, episode, now.Add(time.Hour)) {
		t.Fatal("an hour's dismissal ends after an hour")
	}

	tomorrow := NewPressureDismissal(episode, PressureHideTomorrow, now)
	if want := time.Date(2026, 12, 4, 0, 0, 0, 0, loc); !tomorrow.Until.Equal(want) {
		t.Fatalf("tomorrow = %v, want the next local midnight %v", tomorrow.Until, want)
	}

	// The dismissal is persisted as JSON; the episode start must still match after the round trip.
	b, err := json.Marshal(hour)
	if err != nil {
		t.Fatal(err)
	}
	var restored PressureDismissal
	if err := json.Unmarshal(b, &restored); err != nil || !PressureDismissed(restored, episode, now) {
		t.Fatalf("restored dismissal %+v no longer matches: %v", restored, err)
	}
	if PressureDismissed(PressureDismissal{}, nil, now) {
		t.Fatal("no pressure is never dismissed")
	}
}

func TestGroupResourceUsage(t *testing.T) {
	projects := []protocol.Project{{ID: "p1", Name: "acme-shop"}}
	workspaces := []protocol.Workspace{
		{ID: "ws-a", ProjectID: "p1", Title: "checkout"},
		{ID: "ws-b", ProjectID: "p1", Title: "search"},
	}
	usage := []protocol.ResourceUsage{
		{Kind: protocol.ResourceKindTerminal, ID: "t1", Name: "zsh", WorkspaceID: "ws-a", MemoryBytes: 10, CPUPercent: 90},
		{Kind: protocol.ResourceKindSession, ID: "a1", Name: "Fix cart", WorkspaceID: "ws-a", MemoryBytes: 300, CPUPercent: 5},
		{Kind: protocol.ResourceKindScript, ID: "web", Name: "web", WorkspaceID: "ws-b", MemoryBytes: 500, CPUPercent: 1},
		{Kind: protocol.ResourceKindSession, ID: "a2", Name: "Orphan", WorkspaceID: "gone", MemoryBytes: 900},
	}
	groups := GroupResourceUsage(usage, workspaces, projects, ResourceSortMemory)
	if len(groups) != 3 || groups[0].Key != "ws-b" || groups[1].Key != "ws-a" || groups[2].Key != "" {
		t.Fatalf("groups by memory = %+v, want search, checkout, then rows without a workspace", groups)
	}
	if g := groups[1]; g.Project != "acme-shop" || g.Title != "checkout" || g.Memory != 310 || g.Usage[0].ID != "a1" {
		t.Fatalf("checkout group = %+v", g)
	}
	byCPU := GroupResourceUsage(usage, workspaces, projects, ResourceSortCPU)
	if byCPU[0].Key != "ws-a" || byCPU[0].Usage[0].ID != "t1" {
		t.Fatalf("groups by CPU = %+v, want the busy terminal first", byCPU)
	}
	byName := GroupResourceUsage(usage, workspaces, projects, ResourceSortName)
	if byName[0].Title != "checkout" || byName[0].Usage[0].Name != "Fix cart" || byName[2].Key != "" {
		t.Fatalf("groups by name = %+v", byName)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[uint64]string{
		512:               "512 B",
		1536:              "1.5 KB",
		300 << 20:         "300 MB",
		5*(1<<30) + 1<<29: "5.5 GB",
		2 << 40:           "2.0 TB",
	}
	for n, want := range cases {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}
