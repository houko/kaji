//go:build !js

package bots

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// watching reports whether a settled round keeps watching its project signals: the strategy found nothing to fund yet, and the owner left pre-approved rounds for when the signals move.
func watching(it protocol.BotItem) bool {
	m := it.Studio
	return m != nil && it.Status == protocol.BotItemNeedsYou && m.ManagerID != "" && !m.OwnerReview && m.Cycle != "" && m.Stage == protocol.StudioFinanceStage &&
		m.Phase == "review" && m.NextCycle == "" && m.Signals != "" && m.Mandate != nil && m.Mandate.WatchHours > 0 && m.Mandate.AutoRounds > 0 &&
		m.Strategy != nil && (m.Strategy.Action == "complete" || m.Strategy.Action == "hold")
}

// watchDue measures the interval from the last reading, or from the settlement when there was none.
func watchDue(it protocol.BotItem, now time.Time) bool {
	last := it.UpdatedAt
	if w := it.Studio.WatchedAt; w != nil {
		last = *w
	}
	return now.Sub(last) >= time.Duration(it.Studio.Mandate.WatchHours)*time.Hour
}

// watchStep re-reads the signals of every due project. Unchanged signals only record the reading; changed signals reopen the strategy review, which can spend a pre-approved round.
func (s *Service) watchStep(now time.Time) {
	if !s.botsEnabled() {
		return
	}
	items, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemNeedsYou})
	if err != nil {
		return
	}
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	for _, it := range items {
		if !watching(it) || !watchDue(it, now) || s.studioCancels[it.ID] != nil {
			continue
		}
		ws, ok, err := s.deps.Store.GetWorkspace(it.WorkspaceID)
		if err != nil || !ok || ws.Archived || ws.ProjectID != it.Studio.ProjectID {
			continue
		}
		id, command, guard := it.ID, it.Studio.Signals, it.Studio.BaseTree != ""
		_ = s.startStudioJob("watch/"+id, 6*time.Minute, func(ctx context.Context) {
			report, err := s.runSignals(ctx, ws, command, guard)
			s.studioMu.Lock()
			defer s.studioMu.Unlock()
			cur, ok, e := s.deps.Store.GetBotItem(id)
			if e != nil || !ok || !watching(cur) || s.studioCancels[id] != nil {
				return
			}
			at := time.Now().UTC()
			mark := func() {
				fresh, ok, e := s.deps.Store.GetBotItem(id)
				if e == nil && ok && watching(fresh) {
					fresh.Studio.WatchedAt = &at
					_, _ = s.saveItem(fresh)
				}
			}
			// A failing or editing command is not a change in the project. Try again at the next interval.
			if err != nil || report == cur.Studio.SignalReport {
				mark()
				return
			}
			m := cur.Studio
			m.WatchedAt = &at
			m.Strategy, m.StrategyUsed, m.StrategyTree = nil, false, ""
			m.Decision, m.DecisionReason = "", ""
			if _, err := s.relaunchStudio(cur, "resume-review", true); err != nil {
				mark()
			}
		})
	}
}
