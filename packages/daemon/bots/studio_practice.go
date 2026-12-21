//go:build !js

package bots

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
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

// practiceBriefs rotate daily, keyed by company type and work language. A company without a work language rehearses in Simplified Chinese.
var practiceBriefs = map[string]map[string][5]string{
	protocol.StudioKindGame: {
		"zh-Hans": {
			"新手引导演练 · 从首次进入到完成第一项任务",
			"发布演练 · 验证版本交接和回退流程",
			"运营演练 · 整理反馈并检查次日留存指标",
			"客服演练 · 复现问题并安排修复验收",
			"版本复盘演练 · 检查交付范围和资源消耗",
		},
		"en": {
			"Onboarding drill · from first launch to the first completed quest",
			"Release drill · verify the build handoff and rollback",
			"Live operations drill · sort player feedback and check day-one retention",
			"Player support drill · reproduce an issue and schedule the fix review",
			"Version retrospective drill · review the delivered scope and resource use",
		},
		"ja": {
			"オンボーディング演習 · 初回起動から最初のクエスト完了まで",
			"リリース演習 · ビルドの引き継ぎとロールバックを確認",
			"運営演習 · フィードバックを整理し翌日継続率を確認",
			"プレイヤーサポート演習 · 不具合を再現し修正確認を手配",
			"バージョン振り返り演習 · 納品範囲とリソース消費を確認",
		},
	},
	protocol.StudioKindSoftware: {
		"zh-Hans": {
			"新用户引导演练 · 从注册到完成第一项操作",
			"发布演练 · 验证版本交接和回滚流程",
			"运营演练 · 整理用户反馈并检查周活跃指标",
			"客服演练 · 复现工单问题并安排修复验收",
			"版本复盘演练 · 检查交付范围和资源消耗",
		},
		"en": {
			"Onboarding drill · from sign-up to the first completed action",
			"Release drill · verify the version handoff and rollback",
			"Operations drill · sort user feedback and check weekly active use",
			"Customer support drill · reproduce a ticket and schedule the fix review",
			"Version retrospective drill · review the delivered scope and resource use",
		},
		"ja": {
			"オンボーディング演習 · 登録から最初の操作完了まで",
			"リリース演習 · バージョンの引き継ぎとロールバックを確認",
			"運用演習 · ユーザーの声を整理し週間アクティブ数を確認",
			"カスタマーサポート演習 · 問い合わせを再現し修正確認を手配",
			"バージョン振り返り演習 · 納品範囲とリソース消費を確認",
		},
	},
	protocol.StudioKindAgency: {
		"zh-Hans": {
			"客户启动演练 · 从需求简报到第一版提案",
			"交付演练 · 验证设计稿交接和回退版本",
			"客户运营演练 · 整理客户反馈并检查活动效果",
			"客户支持演练 · 复现客户问题并安排修改验收",
			"项目复盘演练 · 检查交付范围和资源消耗",
		},
		"en": {
			"Client kickoff drill · from the brief to the first proposal",
			"Delivery drill · verify the design handoff and fallback version",
			"Account drill · sort client feedback and check campaign results",
			"Client support drill · reproduce a client issue and schedule the revision review",
			"Project retrospective drill · review the delivered scope and resource use",
		},
		"ja": {
			"クライアント始動演習 · ブリーフから最初の提案まで",
			"納品演習 · デザインの引き継ぎと差し戻し版を確認",
			"アカウント運営演習 · クライアントの声を整理しキャンペーン成果を確認",
			"クライアントサポート演習 · 問題を再現し修正確認を手配",
			"プロジェクト振り返り演習 · 納品範囲とリソース消費を確認",
		},
	},
	protocol.StudioKindContent: {
		"zh-Hans": {
			"栏目策划演练 · 从选题到完成第一期大纲",
			"发布演练 · 验证成片交接和撤回流程",
			"运营演练 · 整理观众反馈并检查完播率指标",
			"观众支持演练 · 复现播放问题并安排修复验收",
			"栏目复盘演练 · 检查交付范围和资源消耗",
		},
		"en": {
			"Format drill · from the topic pitch to the first episode outline",
			"Publishing drill · verify the final cut handoff and takedown steps",
			"Channel drill · sort viewer feedback and check completion rate",
			"Viewer support drill · reproduce a playback issue and schedule the fix review",
			"Series retrospective drill · review the delivered scope and resource use",
		},
		"ja": {
			"企画演習 · テーマ提案から第一話の構成まで",
			"公開演習 · 完成版の引き継ぎと取り下げ手順を確認",
			"チャンネル運営演習 · 視聴者の声を整理し完走率を確認",
			"視聴者サポート演習 · 再生の問題を再現し修正確認を手配",
			"シリーズ振り返り演習 · 納品範囲とリソース消費を確認",
		},
	},
}

// practiceObjectives is the long-term objective of the practice office for each company type and work language.
var practiceObjectives = map[string]map[string]string{
	protocol.StudioKindGame: {
		"zh-Hans": "每天完成一次内部协作演练，记录交付、风险和复盘结论。",
		"en":      "Run one internal collaboration drill every day and record the delivery, risks and retrospective conclusions.",
		"ja":      "毎日一回社内連携の演習を行い、成果物、リスク、振り返りの結論を記録する。",
	},
	protocol.StudioKindSoftware: {
		"zh-Hans": "每天完成一次产品团队协作演练，记录交付、风险和复盘结论。",
		"en":      "Run one product team drill every day and record the delivery, risks and retrospective conclusions.",
		"ja":      "毎日一回プロダクトチームの演習を行い、成果物、リスク、振り返りの結論を記録する。",
	},
	protocol.StudioKindAgency: {
		"zh-Hans": "每天完成一次客户项目协作演练，记录交付、风险和复盘结论。",
		"en":      "Run one client project drill every day and record the delivery, risks and retrospective conclusions.",
		"ja":      "毎日一回クライアント案件の演習を行い、成果物、リスク、振り返りの結論を記録する。",
	},
	protocol.StudioKindContent: {
		"zh-Hans": "每天完成一次内容制作协作演练，记录交付、风险和复盘结论。",
		"en":      "Run one content production drill every day and record the delivery, risks and retrospective conclusions.",
		"ja":      "毎日一回コンテンツ制作の演習を行い、成果物、リスク、振り返りの結論を記録する。",
	},
}

// practiceScript returns the day's practice brief and the objective for the company's type and work language.
func practiceScript(p protocol.StudioProfile, day int) (brief, objective string) {
	kind := p.Kind
	if _, ok := practiceBriefs[kind]; !ok {
		kind = protocol.StudioKindGame
	}
	lang := p.Language
	if _, ok := practiceBriefs[kind][lang]; !ok {
		lang = "zh-Hans"
	}
	briefs := practiceBriefs[kind][lang]
	return briefs[day%len(briefs)], practiceObjectives[kind][lang]
}

// practiceSeats maps the handle of each practice lead to the cycle stage whose seat it takes under profile. When few floors make two stages share a seat, the lead recruited for the earlier stage covers both and the later stage has no lead of its own.
func practiceSeats(profile protocol.StudioProfile) map[string]int {
	out := map[string]int{}
	seated := map[string]bool{}
	for i, stage := range protocol.StudioCycle {
		seat := fmt.Sprintf("%s/%d", stage.Room, profile.StageLevel(i))
		if !seated[seat] {
			seated[seat] = true
			out[fmt.Sprintf("practice-%02d", i)] = i
		}
	}
	return out
}

// practiceLeads maps the employee ID of each seated practice lead to its bot handle.
func (s *Service) practiceLeads(staff []protocol.StudioEmployee) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range staff {
		if e.Seat != 0 {
			continue
		}
		b, ok, err := s.deps.Store.GetBot(e.ID)
		if err != nil {
			return nil, err
		}
		if ok && b.Provider == "demo" && strings.HasPrefix(b.Handle, practicePrefix) {
			out[e.ID] = b.Handle
		}
	}
	return out, nil
}

// seatPracticeLeads moves the practice office's demo leads to the seats their stages take under profile, so the practice company follows the floors the owner sets. A lead whose stage now shares an earlier stage's seat, or whose seat a real employee holds, gives up its seat. It returns the staff as saved. The caller holds studioMu.
func (s *Service) seatPracticeLeads(profile protocol.StudioProfile, staff []protocol.StudioEmployee) ([]protocol.StudioEmployee, error) {
	leads, err := s.practiceLeads(staff)
	if err != nil || len(leads) == 0 {
		return staff, err
	}
	seats := practiceSeats(profile)
	stages := map[string]int{}
	for id, handle := range leads {
		stage, seated := seats[handle]
		if !seated {
			stage = -1
		}
		stages[id] = stage
	}
	var moved []protocol.StudioEmployee
	var freed []string
	now := time.Now().UTC()
	for _, e := range staff {
		stage, practice := stages[e.ID]
		if !practice || e.Seat != 0 {
			continue
		}
		if stage < 0 {
			freed = append(freed, e.ID)
			continue
		}
		room, level := protocol.StudioCycle[stage].Room, profile.StageLevel(stage)
		if e.Room == room && e.Level == level {
			continue
		}
		// Practice leads never share a target seat, so only a real employee can hold the one this lead moves to.
		taken := false
		for _, o := range staff {
			_, other := stages[o.ID]
			taken = taken || !other && o.Room == room && o.Level == level && o.Seat == 0
		}
		if taken {
			freed = append(freed, e.ID)
			continue
		}
		e.Room, e.Level, e.Upper, e.UpdatedAt = room, level, level > 0, now
		moved = append(moved, e)
	}
	for _, id := range freed {
		if err := s.deps.Store.DeleteStudioLead(id); err != nil {
			return staff, err
		}
	}
	if err := s.deps.Store.SaveStudioEmployees(moved); err != nil {
		return staff, err
	}
	if len(freed) == 0 && len(moved) == 0 {
		return staff, nil
	}
	return s.StudioStaff()
}

// practiceTeam seats one demo lead for every cycle seat. When few floors make two stages share a seat, the lead recruited for the earlier stage covers both. Leads seated under another floor count move to their stage's seat first.
func (s *Service) practiceTeam(profile protocol.StudioProfile) (protocol.Bot, error) {
	var manager protocol.Bot
	staff, err := s.StudioStaff()
	if err != nil {
		return manager, err
	}
	if staff, err = s.seatPracticeLeads(profile, staff); err != nil {
		return manager, err
	}
	off := false
	seats := practiceSeats(profile)
	for i, stage := range protocol.StudioCycle {
		handle := fmt.Sprintf("practice-%02d", i)
		if _, ok := seats[handle]; !ok {
			continue
		}
		level := profile.StageLevel(i)
		b, ok, err := s.deps.Store.GetBot(handle)
		if err != nil {
			return manager, err
		}
		if !ok {
			b, err = s.CreateBot(protocol.BotCreateRequest{Handle: handle, Name: profile.Lead(i), Purpose: cycleGoals[i], IsPrimary: i == 0, Provider: "demo", Model: "kaji-fast", PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
			if err != nil {
				return manager, err
			}
		}
		if b.Paused || b.Provider != "demo" || b.Model != "kaji-fast" || b.PermissionMode != protocol.BotPermAsk {
			return manager, fmt.Errorf("practice lead %s paused or changed", handle)
		}
		for _, e := range staff {
			if e.Room == stage.Room && e.Level == level && e.Seat == 0 && (e.ID != b.ID || e.OffDuty) {
				return manager, fmt.Errorf("practice seat %s unavailable", handle)
			}
		}
		if err := s.registerLead(b, stage.Room, level, staff); err != nil {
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
	profile, err := s.StudioProfile()
	if err != nil {
		return err
	}
	if active || latest >= today || latest != "" && now.Hour() < profile.PracticeHour {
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
	gm, err := s.practiceTeam(profile)
	if err != nil {
		return err
	}
	brief, objective := practiceScript(profile, now.YearDay())
	order := protocol.StudioOrder{Company: true, Managed: true, AutoResume: true, Enqueue: true, BotID: gm.ID, Room: "product", Brief: brief, Seats: 1, Objective: objective}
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
