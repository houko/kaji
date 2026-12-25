package state

import (
	"sort"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceScrubRow is a contiguous time range in the activity scrubber. Ranges are newest first and end is exclusive.
type WorkspaceScrubRow struct {
	ID    string
	Title string
	Start time.Time
	End   time.Time
}

// Contains reports whether at belongs to this row's half-open range.
func (r WorkspaceScrubRow) Contains(at time.Time) bool {
	return !at.Before(r.Start) && (r.End.IsZero() || at.Before(r.End))
}

// WorkspaceScrubColumn is the all-workspaces column or one project's column.
type WorkspaceScrubColumn struct {
	ProjectID string
	Title     string
}

// WorkspaceScrubGrid is Alma's activity scrubber model. Counts and First are indexed as [row][column]. First holds the newest workspace in a cell.
type WorkspaceScrubGrid struct {
	Rows    []WorkspaceScrubRow
	Columns []WorkspaceScrubColumn
	Counts  [][]int
	First   [][]string
}

// MaxCount is the largest cell count, useful for normalizing a heatmap's color scale.
func (g WorkspaceScrubGrid) MaxCount() int {
	maxCount := 0
	for _, row := range g.Counts {
		for _, count := range row {
			if count > maxCount {
				maxCount = count
			}
		}
	}
	return maxCount
}

// NearestFilled finds the closest non-empty row in column, preferring the row above when tied.
func (g WorkspaceScrubGrid) NearestFilled(row, column int) int {
	if len(g.Rows) == 0 || column < 0 || column >= len(g.Columns) {
		return -1
	}
	row = min(max(row, 0), len(g.Rows)-1)
	for distance := 0; distance < len(g.Rows); distance++ {
		for _, candidate := range []int{row - distance, row + distance} {
			if candidate >= 0 && candidate < len(g.Rows) && g.Counts[candidate][column] > 0 {
				return candidate
			}
		}
	}
	return -1
}

// WorkspaceAt returns the newest workspace in a cell, or an empty string when the cell is empty.
func (g WorkspaceScrubGrid) WorkspaceAt(row, column int) string {
	if row < 0 || row >= len(g.First) || column < 0 || column >= len(g.Columns) {
		return ""
	}
	return g.First[row][column]
}

// BuildWorkspaceScrubGrid creates daily ranges near now and monthly ranges further back, like Alma's agent scrubber. A zero UpdatedAt is kept in an Earlier row.
func BuildWorkspaceScrubGrid(workspaces []protocol.Workspace, now time.Time, maxProjects int) WorkspaceScrubGrid {
	if maxProjects < 1 {
		maxProjects = 6
	}
	current := now.Local()
	oldest := time.Time{}
	hasUndated := false
	countsByProject := map[string]int{}
	projectIDs := make([]string, 0)
	for _, workspace := range workspaces {
		if workspace.UpdatedAt.IsZero() {
			hasUndated = true
			continue
		}
		at := workspace.UpdatedAt.In(current.Location())
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if workspace.ProjectID != "" {
			if countsByProject[workspace.ProjectID] == 0 {
				projectIDs = append(projectIDs, workspace.ProjectID)
			}
			countsByProject[workspace.ProjectID]++
		}
	}
	sort.Slice(projectIDs, func(i, j int) bool {
		left, right := countsByProject[projectIDs[i]], countsByProject[projectIDs[j]]
		if left != right {
			return left > right
		}
		return projectIDs[i] < projectIDs[j]
	})
	if len(projectIDs) > maxProjects {
		projectIDs = projectIDs[:maxProjects]
	}
	columns := make([]WorkspaceScrubColumn, 0, len(projectIDs)+1)
	columns = append(columns, WorkspaceScrubColumn{Title: "All"})
	for _, projectID := range projectIDs {
		columns = append(columns, WorkspaceScrubColumn{ProjectID: projectID, Title: projectID})
	}
	rows := scrubRows(oldest, hasUndated, current)
	counts := make([][]int, len(rows))
	first := make([][]string, len(rows))
	for i := range rows {
		counts[i] = make([]int, len(columns))
		first[i] = make([]string, len(columns))
	}
	ordered := append([]protocol.Workspace(nil), workspaces...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return workspaceTime(ordered[i], current).After(workspaceTime(ordered[j], current))
	})
	for _, workspace := range ordered {
		at := workspaceTime(workspace, current)
		row := -1
		for i, candidate := range rows {
			if workspace.UpdatedAt.IsZero() {
				if candidate.ID == "undated" {
					row = i
				}
			} else if candidate.Contains(at) {
				row = i
			}
			if row >= 0 {
				break
			}
		}
		if row < 0 {
			continue
		}
		for column := range columns {
			if column > 0 && columns[column].ProjectID != workspace.ProjectID {
				continue
			}
			counts[row][column]++
			if first[row][column] == "" {
				first[row][column] = workspace.ID
			}
		}
	}
	keptRows := make([]WorkspaceScrubRow, 0, len(rows))
	keptCounts := make([][]int, 0, len(rows))
	keptFirst := make([][]string, 0, len(rows))
	for i, row := range rows {
		if counts[i][0] == 0 {
			continue
		}
		keptRows = append(keptRows, row)
		keptCounts = append(keptCounts, counts[i])
		keptFirst = append(keptFirst, first[i])
	}
	return WorkspaceScrubGrid{Rows: keptRows, Columns: columns, Counts: keptCounts, First: keptFirst}
}

func workspaceTime(workspace protocol.Workspace, location time.Time) time.Time {
	if workspace.UpdatedAt.IsZero() {
		return time.Time{}
	}
	return workspace.UpdatedAt.In(location.Location())
}

func scrubRows(oldest time.Time, hasUndated bool, now time.Time) []WorkspaceScrubRow {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	day := func(offset int) time.Time { return today.AddDate(0, 0, -offset) }
	rows := []WorkspaceScrubRow{{ID: "today", Title: "Today", Start: day(0), End: time.Time{}}}
	rows[0].End = time.Time{}
	rows = append(rows, WorkspaceScrubRow{ID: "yesterday", Title: "Yesterday", Start: day(1), End: day(0)})
	for offset := 2; offset <= 6; offset++ {
		date := day(offset)
		rows = append(rows, WorkspaceScrubRow{ID: "day" + date.Format("20060102"), Title: date.Format("Mon"), Start: date, End: day(offset - 1)})
	}
	end := day(6)
	month := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0)
	for guard := 0; guard < 120 && (oldest.IsZero() || end.After(oldest)); guard++ {
		start := month
		rows = append(rows, WorkspaceScrubRow{ID: "month" + start.Format("200601"), Title: start.Format("Jan 2006"), Start: start, End: end})
		end = start
		month = month.AddDate(0, -1, 0)
	}
	if hasUndated {
		rows = append(rows, WorkspaceScrubRow{ID: "undated", Title: "Earlier", Start: time.Time{}, End: time.Time{}})
	}
	return rows
}
