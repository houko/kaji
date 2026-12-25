package state

import (
	"sort"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	TimelineToday     = "Today"
	TimelineYesterday = "Yesterday"
	TimelineWeek      = "Previous 7 Days"
	TimelineEarlier   = "Earlier"
)

// WorkspaceTimelineSection classifies a workspace by its last update, using local calendar boundaries like Alma's agent timeline.
func WorkspaceTimelineSection(at, now time.Time) string {
	if at.IsZero() {
		return TimelineEarlier
	}
	current := now.Local()
	date := at.In(current.Location())
	today := time.Date(current.Year(), current.Month(), current.Day(), 0, 0, 0, 0, current.Location())
	day := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, current.Location())
	switch {
	case !day.Before(today):
		return TimelineToday
	case !day.Before(today.AddDate(0, 0, -1)):
		return TimelineYesterday
	case !day.Before(today.AddDate(0, 0, -6)):
		return TimelineWeek
	default:
		return TimelineEarlier
	}
}

// BuildWorkspaceTimelineSections groups workspaces newest-first and keeps each group ordered by activity.
func BuildWorkspaceTimelineSections(workspaces []protocol.Workspace, now time.Time) []SidebarSection {
	order := []string{TimelineToday, TimelineYesterday, TimelineWeek, TimelineEarlier}
	groups := make(map[string][]protocol.Workspace, len(order))
	for _, workspace := range workspaces {
		key := WorkspaceTimelineSection(workspace.UpdatedAt, now)
		groups[key] = append(groups[key], workspace)
	}
	var sections []SidebarSection
	for _, key := range order {
		rows := groups[key]
		if len(rows) == 0 {
			continue
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].UpdatedAt.After(rows[j].UpdatedAt) })
		sections = append(sections, SidebarSection{Kind: "timeline", Key: "timeline:" + key, Name: key, Workspaces: rows})
	}
	return sections
}
