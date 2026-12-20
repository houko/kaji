//go:build !js

package bots

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm/kaji/packages/protocol"
)

const (
	practicePrefix = "practice-"
	// One worker and one review per stage, a manager decision on every stage except release and finance, and one final strategy.
	practiceTurns = 2*len(protocol.StudioCycle) + len(protocol.StudioCycle) - 2 + 1
)

// StartPractice arms the scheduler only after the dedicated daemon has successfully bound its socket.
func (s *Service) StartPractice(report func(error)) {
	s.practiceStart <- report
}

var practiceBriefs = []string{
	"新手引导演练 · 从首次进入到完成第一项任务",
	"发布演练 · 验证版本交接和回退流程",
	"运营演练 · 整理反馈并检查次日留存指标",
	"客服演练 · 复现问题并安排修复验收",
	"版本复盘演练 · 检查交付范围和资源消耗",
}

func (s *Service) practiceTeam() (protocol.Bot, error) {
	var manager protocol.Bot
	staff, err := s.StudioStaff()
	if err != nil {
		return manager, err
	}
	off := false
	for i, stage := range protocol.StudioCycle {
		handle := fmt.Sprintf("practice-%02d", i)
		b, ok, err := s.deps.Store.GetBot(handle)
		if err != nil {
			return manager, err
		}
		if !ok {
			b, err = s.CreateBot(protocol.BotCreateRequest{Handle: handle, Name: cycleLeads[i], Purpose: cycleGoals[i], IsPrimary: i == 0, Provider: "demo", Model: "kaji-fast", PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
			if err != nil {
				return manager, err
			}
		}
		if b.Paused || b.Provider != "demo" || b.Model != "kaji-fast" || b.PermissionMode != protocol.BotPermAsk {
			return manager, fmt.Errorf("practice lead %s paused or changed", handle)
		}
		for _, e := range staff {
			if e.Room == stage.Room && e.Level == stage.Level && e.Seat == 0 && (e.ID != b.ID || e.OffDuty) {
				return manager, fmt.Errorf("practice seat %s unavailable", handle)
			}
		}
		if err := s.registerLead(b, stage.Room, stage.Level, staff); err != nil {
			return manager, err
		}
		if i == 0 {
			manager = b
		}
	}
	return manager, nil
}

// The day key is persisted in the same transaction as every stage. Restarting or missing a day never triggers a backlog of duplicate cycles.
func (s *Service) practiceStep(now time.Time) error {
	if !s.deps.StudioPractice || !s.botsEnabled() {
		return nil
	}
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	items, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		return err
	}
	today := practicePrefix + now.Format("2006-01-02")
	latest := ""
	var pending *protocol.BotItem
	active := false
	for i, it := range items {
		m := it.Studio
		if m == nil || !strings.HasPrefix(m.Cycle, practicePrefix) {
			continue
		}
		latest = max(latest, m.Cycle)
		if it.Status == protocol.BotItemClosed {
			continue
		}
		active = true
		if m.OwnerReview || m.Feedback != "" || m.Provider != "demo" || m.ProjectID != "" {
			return nil
		}
		if it.Status == protocol.BotItemNeedsYou {
			if pending != nil {
				return nil
			}
			pending = &items[i]
		}
	}
	if pending != nil {
		return s.reviewPractice(*pending)
	}
	if active || latest >= today || latest != "" && now.Hour() < 9 {
		return nil
	}
	limits, err := s.studioAccounts(now)
	if err != nil {
		return err
	}
	if limits.Limits.PracticePaused {
		return nil
	}
	if limits.Limits.Revision == 0 {
		if _, err = s.SetStudioLimits(protocol.StudioLimits{DailyTurns: 40}); err != nil {
			return err
		}
	} else if n := limits.Limits.DailyTurns; n > 0 && n-limits.Ledger.Days[limits.Today] < practiceTurns {
		return nil
	}
	gm, err := s.practiceTeam()
	if err != nil {
		return err
	}
	brief := practiceBriefs[now.YearDay()%len(practiceBriefs)]
	order := protocol.StudioOrder{Company: true, Managed: true, AutoResume: true, Enqueue: true, BotID: gm.ID, Room: "product", Brief: brief, Seats: 1, Objective: "每天完成一次内部协作演练，记录交付、风险和复盘结论。"}
	at := now.UTC()
	base := &protocol.StudioMission{Provider: gm.Provider, Model: gm.Model, QueuePermission: gm.PermissionMode, Phase: "queued", QueuedAt: &at, Seats: order.Seats, AutoResume: true}
	_, err = s.startCycle(order, gm, base, nil, today)
	return err
}

func (s *Service) reviewPractice(it protocol.BotItem) error {
	m := it.Studio
	if m.Evidence != nil && m.Evidence.Failure != "" {
		return nil
	}
	if m.Phase != "review" || m.Decision != "escalate" || m.DecisionReason != "" || m.ManagerID == "" || m.Check != "" || m.BaseTree != "" || m.BudgetReached() || it.Summary == "" {
		return nil
	}
	if m.Stage != protocol.StudioReleaseStage && (m.Stage != protocol.StudioFinanceStage || m.Strategy == nil) {
		return nil
	}
	gm, err := s.studioManager(m)
	if err != nil {
		return err
	}
	if gm.Handle != "practice-00" || gm.Provider != "demo" {
		return errors.New("unexpected practice manager")
	}
	ws, ok, err := s.deps.Store.GetWorkspace(it.WorkspaceID)
	if err != nil {
		return err
	}
	if !ok || ws.Archived || filepath.Dir(ws.Cwd) != filepath.Clean(s.deps.HomeDir) || !strings.HasPrefix(filepath.Base(ws.Cwd), "studio-") {
		return errors.New("outside practice workspace")
	}
	if err = s.validateDelivery(it); err != nil {
		return err
	}
	it.Status = protocol.BotItemClosed
	_, err = s.saveItem(it)
	return err
}
