//go:build !js

package bots

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The morning plan identifies the first unfinished handoff per project. Keep a completed project only for the period in which it finished.
func studioReport(now time.Time, period string, items []protocol.BotItem) protocol.StudioReport {
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if period == "week" {
		start = start.AddDate(0, 0, -(int(now.Weekday())+6)%7)
	}
	result := protocol.StudioReport{At: now, Period: period}
	current := make(map[string]int, min(len(items), 64))
	for i := range items {
		it := &items[i]
		m := it.Studio
		if m == nil || m.ManagerID == "" || m.Cycle == "" {
			continue
		}
		for _, c := range m.Charges {
			if !c.At.Before(start) && !c.At.After(now) {
				result.USD += c.USD
				if c.Provider != "demo" && c.USD == 0 {
					result.Unpriced++
				}
			}
		}
		for _, check := range m.PastChecks {
			if !check.FinishedAt.Before(start) && !check.FinishedAt.After(now) {
				result.Checked++
				if check.Passed {
					result.Passed++
				}
			}
		}
		if e := m.Evidence; e != nil && e.ExitCode != nil && !e.FinishedAt.Before(start) && !e.FinishedAt.After(now) {
			result.Checked++
			if e.Passed() {
				result.Passed++
			}
		}
		if m.Phase == "returned" {
			continue
		}
		if it.Status == protocol.BotItemClosed {
			if it.UpdatedAt.Before(start) || it.UpdatedAt.After(now) {
				continue
			}
			if m.Phase == "review" {
				result.Completed++
			}
		}
		if oldIdx, ok := current[m.Cycle]; !ok {
			current[m.Cycle] = i
		} else {
			old := &items[oldIdx]
			if old.Status == protocol.BotItemClosed && (it.Status != protocol.BotItemClosed || m.Stage > old.Studio.Stage) ||
				old.Status != protocol.BotItemClosed && it.Status != protocol.BotItemClosed && m.Stage < old.Studio.Stage {
				current[m.Cycle] = i
			}
		}
	}
	result.Jobs = make([]protocol.StudioProgress, 0, len(current))
	var detailArena strings.Builder
	var spanBuf [128][2]int
	var spans [][2]int
	if len(current) <= len(spanBuf) {
		spans = spanBuf[:0]
	} else {
		spans = make([][2]int, 0, len(current))
	}
	for _, idx := range current {
		it := &items[idx]
		m := it.Studio
		detail := cmp.Or(it.WaitReason, m.DecisionReason, it.Summary)
		if m.Evidence != nil && m.Evidence.Failure != "" {
			detail = m.Evidence.Failure
		}
		job := protocol.StudioProgress{
			ItemID: it.ID, Title: excerptRunes(it.Title, 100), Stage: m.Stage, Lead: m.Lead, Status: it.Status, Phase: m.Phase,
		}
		if len(detail) <= 200 {
			job.Detail = detail
			spans = append(spans, [2]int{-1, -1})
		} else {
			if detailArena.Cap() == 0 {
				detailArena.Grow(len(current) * 204)
			}
			start := detailArena.Len()
			writeExcerptRunes(&detailArena, detail, 200)
			spans = append(spans, [2]int{start, detailArena.Len()})
		}
		result.Jobs = append(result.Jobs, job)
	}
	if detailArena.Len() > 0 {
		buf := detailArena.String()
		for i, sp := range spans {
			if sp[0] >= 0 {
				result.Jobs[i].Detail = buf[sp[0]:sp[1]]
			}
		}
	}
	slices.SortFunc(result.Jobs, func(a, b protocol.StudioProgress) int {
		if a.Status == protocol.BotItemNeedsYou && b.Status != a.Status {
			return -1
		}
		if b.Status == protocol.BotItemNeedsYou && a.Status != b.Status {
			return 1
		}
		return cmp.Compare(a.ItemID, b.ItemID)
	})
	return result
}

func (s *Service) StudioReports() ([]protocol.StudioReport, error) {
	items, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return nil, err
	}
	history, err := s.deps.Store.StudioReports()
	if err != nil {
		return nil, err
	}
	return append([]protocol.StudioReport{studioReport(time.Now(), "live", items)}, history...), nil
}

// Store each local checkpoint once, even across restarts. Never backdate a missed morning meeting.
func (s *Service) recordReports(now time.Time) {
	if now.Hour() < 9 || !s.botsEnabled() {
		return
	}
	period := "morning"
	if now.Hour() >= 18 {
		period = "evening"
	}
	key := now.Format("2006-01-02") + period
	if s.lastReport == key {
		return
	}
	items, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return
	}
	periods := []string{period}
	if period == "evening" && now.Weekday() == time.Friday {
		periods = append(periods, "week")
	}
	for _, p := range periods {
		report := studioReport(now, p, items)
		if p == "morning" {
			var op protocol.StudioOperations
			studioFindings(&op, items)
			report.Minutes = op.Minutes
		}
		if len(report.Jobs) > 0 {
			if err := s.deps.Store.SaveStudioReport(report); err != nil {
				return
			}
		}
	}
	s.lastReport = key
}
