package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceTimelineSectionUsesCalendarBoundaries(t *testing.T) {
	zone := time.FixedZone("JST", 9*60*60)
	now := time.Date(2026, time.December, 26, 1, 0, 0, 0, zone)
	tests := []struct {
		name string
		at   time.Time
		want string
	}{
		{"today", time.Date(2026, time.December, 26, 0, 1, 0, 0, zone), TimelineToday},
		{"yesterday", time.Date(2026, time.December, 25, 23, 59, 0, 0, zone), TimelineYesterday},
		{"week", time.Date(2026, time.December, 20, 12, 0, 0, 0, zone), TimelineWeek},
		{"earlier", time.Date(2026, time.December, 19, 23, 59, 0, 0, zone), TimelineEarlier},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := WorkspaceTimelineSection(test.at, now); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestBuildWorkspaceTimelineSectionsSortsRowsAndOmitsEmptyGroups(t *testing.T) {
	zone := time.FixedZone("JST", 9*60*60)
	now := time.Date(2026, time.December, 26, 1, 0, 0, 0, zone)
	rows := []protocol.Workspace{
		{ID: "old", UpdatedAt: now.AddDate(0, 0, -8)},
		{ID: "newer", UpdatedAt: now.Add(-time.Minute)},
		{ID: "older", UpdatedAt: now.Add(-30 * time.Minute)},
	}
	sections := BuildWorkspaceTimelineSections(rows, now)
	if len(sections) != 2 || sections[0].Name != TimelineToday || sections[1].Name != TimelineEarlier {
		t.Fatalf("unexpected sections: %#v", sections)
	}
	if sections[0].Workspaces[0].ID != "newer" || sections[0].Workspaces[1].ID != "older" {
		t.Fatalf("today rows are not newest first: %#v", sections[0].Workspaces)
	}
}
