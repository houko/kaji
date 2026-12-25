//go:build !js

package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func studioRound(m *protocol.StudioMission) string {
	if m.Mandate == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprintf("%d  %s", m.Mandate.Round, cmdutil.OneLine(m.Mandate.Objective, 100)))
}

func studioChanges(m *protocol.StudioMission) string {
	if m.Evidence == nil || m.Evidence.Diff.Files == 0 {
		return ""
	}
	d := m.Evidence.Diff
	return fmt.Sprintf("%d file(s), +%d -%d", d.Files, d.Additions, d.Deletions)
}

func studioRepairs(m *protocol.StudioMission) string {
	if m.RepairsUsed == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d used", m.RepairsUsed, m.RepairLimit())
}

func studioQuality(rounds []protocol.StudioQualityRound) string {
	var b strings.Builder
	for i, r := range rounds {
		fmt.Fprintf(&b, "Round %d\n", i+1)
		if r.Failure != "" {
			fmt.Fprintf(&b, "   failed: %s\n", cmdutil.FirstLine(r.Failure))
		}
		for _, v := range r.Verdicts {
			fmt.Fprintf(&b, "   %s  %d/10  %s\n", v.Role, v.Score, cmdutil.FirstLine(v.Observation))
			if v.Fix != "" {
				fmt.Fprintf(&b, "      fix: %s\n", cmdutil.FirstLine(v.Fix))
			}
		}
	}
	return b.String()
}

// studioUnpriced tells how many turns are missing from a sum, as subscription turns report no cost.
func studioUnpriced(s protocol.StudioSpend) string {
	if s.Unpriced == 0 {
		return ""
	}
	return fmt.Sprintf(", %d without a price", s.Unpriced)
}

func printStudioDepartments(op protocol.StudioOperations) {
	rooms := slices.Collect(maps.Keys(op.Ledger.Departments))
	for room := range op.Limits.Departments {
		if !slices.Contains(rooms, room) {
			rooms = append(rooms, room)
		}
	}
	slices.Sort(rooms)
	if len(rooms) == 0 {
		return
	}
	rows := make([][]string, len(rooms))
	for i, room := range rooms {
		s, limit := op.Ledger.Departments[room], "-"
		if usd := op.Limits.Departments[room]; usd > 0 {
			limit = fmt.Sprintf("$%.2f", usd)
		}
		rows[i] = []string{room, fmt.Sprintf("$%.2f", s.USD), fmt.Sprintf("%d%s", s.Turns, studioUnpriced(s)), limit}
	}
	fmt.Println()
	cmdutil.PrintTable([]string{"DEPARTMENT", "SPENT", "TURNS", "LIMIT"}, rows)
}

func printStudioFindings(title string, list []protocol.StudioFinding) {
	if len(list) == 0 {
		return
	}
	rows := make([][]string, len(list))
	for i, f := range list {
		rows[i] = []string{f.ItemID, f.Kind, cmdutil.FirstLine(f.Title), cmdutil.FirstLine(f.Detail)}
	}
	fmt.Println()
	if title != "" {
		fmt.Println(title)
	}
	cmdutil.PrintTable([]string{"ITEM", "KIND", "TITLE", "DETAIL"}, rows)
}
