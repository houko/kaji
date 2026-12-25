package state

import (
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	TimelineToday     = "Today"
	TimelineYesterday = "Yesterday"
	TimelineWeek      = "Previous 7 Days"
	TimelineEarlier   = "Earlier"
)

var timelineSectionOrder = [4]string{TimelineToday, TimelineYesterday, TimelineWeek, TimelineEarlier}

func timelineBucket(at, today, yesterday, week time.Time) int {
	if at.IsZero() {
		return 3
	}
	switch {
	case !at.Before(today):
		return 0
	case !at.Before(yesterday):
		return 1
	case !at.Before(week):
		return 2
	default:
		return 3
	}
}

// WorkspaceTimelineSection classifies a workspace by its last update, using local calendar boundaries like Alma's agent timeline.
func WorkspaceTimelineSection(at, now time.Time) string {
	if at.IsZero() {
		return TimelineEarlier
	}
	current := now.Local()
	loc := current.Location()
	today := time.Date(current.Year(), current.Month(), current.Day(), 0, 0, 0, 0, loc)
	return timelineSectionOrder[timelineBucket(at, today, today.AddDate(0, 0, -1), today.AddDate(0, 0, -6))]
}

// BuildWorkspaceTimelineSections groups workspaces newest-first and keeps each group ordered by activity.
func BuildWorkspaceTimelineSections(workspaces []protocol.Workspace, now time.Time) []SidebarSection {
	if len(workspaces) == 0 {
		return nil
	}
	current := now.Local()
	loc := current.Location()
	today := time.Date(current.Year(), current.Month(), current.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	week := today.AddDate(0, 0, -6)

	type wsTimeKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	var counts [4]int
	bucketOf := make([]uint8, len(workspaces))
	for i := range workspaces {
		b := timelineBucket(workspaces[i].UpdatedAt, today, yesterday, week)
		bucketOf[i] = uint8(b)
		counts[b]++
	}
	keySlab := make([]wsTimeKey, len(workspaces))
	var buckets [4][]wsTimeKey
	off := 0
	nonEmpty := 0
	for b := 0; b < 4; b++ {
		if counts[b] > 0 {
			buckets[b] = keySlab[off : off : off+counts[b]]
			off += counts[b]
			nonEmpty++
		}
	}
	for i, b := range bucketOf {
		t := workspaces[i].UpdatedAt
		buckets[b] = append(buckets[b], wsTimeKey{idx: i, sec: t.Unix(), nsec: int32(t.Nanosecond())})
	}
	wsSlab := make([]protocol.Workspace, len(workspaces))
	wsOff := 0
	sections := make([]SidebarSection, 0, nonEmpty)
	for b, key := range timelineSectionOrder {
		rows := buckets[b]
		if len(rows) == 0 {
			continue
		}
		if len(rows) > 1 {
			slices.SortStableFunc(rows, func(a, b wsTimeKey) int {
				if a.sec != b.sec {
					if b.sec < a.sec {
						return -1
					}
					return 1
				}
				if a.nsec != b.nsec {
					if b.nsec < a.nsec {
						return -1
					}
					return 1
				}
				return 0
			})
		}
		wsSlice := wsSlab[wsOff : wsOff+len(rows) : wsOff+len(rows)]
		for i, k := range rows {
			wsSlice[i] = workspaces[k.idx]
		}
		wsOff += len(rows)
		sections = append(sections, SidebarSection{Kind: "timeline", Key: "timeline:" + key, Name: key, Workspaces: wsSlice})
	}
	return sections
}
