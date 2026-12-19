//go:build !js

package bots

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/yldm/kaji/packages/protocol"
)

func parseStudioStrategy(text, current string) (*protocol.StudioStrategy, error) {
	var next protocol.StudioStrategy
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	invalid := errors.New("invalid strategy, review the settlement without starting new work")
	if dec.Decode(&next) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	next.Reason = strings.TrimSpace(next.Reason)
	next.Brief = strings.Join(strings.Fields(next.Brief), " ")
	next.Criteria = strings.TrimSpace(next.Criteria)
	if next.Reason == "" || len([]rune(next.Reason)) > 600 || strings.ContainsRune(next.Brief+next.Reason+next.Criteria, 0) {
		return nil, invalid
	}
	switch next.Action {
	case "complete", "hold":
		if next.Brief != "" || next.Criteria != "" {
			return nil, invalid
		}
	case "propose":
		if next.Brief == "" || len([]rune(next.Brief)) > 300 || next.Criteria == "" || len([]rune(next.Criteria)) > 800 || strings.EqualFold(next.Brief, strings.Join(strings.Fields(current), " ")) {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	return &next, nil
}

// Only an explicitly scoped project at financial review can spend one planning turn. Never rerun it after a restart or recheck.
func (r *studioRun) planNextCycle() error {
	m := r.item.Studio
	if m.Provider != "demo" {
		if m.BaseTree == "" || m.Evidence == nil || m.Evidence.Failure != "" {
			return errors.New("missing settlement evidence")
		}
		if err := r.s.validateStudioTree(r.item); err != nil {
			return err
		}
	}
	gm, err := r.s.studioManager(m)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{
		"objective": m.Mandate.Objective, "round": m.Mandate.Round, "currentBrief": r.item.Title, "criteria": m.Criteria,
		"settlement": excerptRunes(r.item.Summary, 3500), "acceptedRecords": m.Resources,
		"priorRoundsUSD": m.Mandate.SettledUSD, "reportedRoundUSD": m.PriorUSD + m.SpentUSD(), "roundBudgetUSD": m.BudgetUSD,
	})
	if err != nil {
		return err
	}
	a, err := r.managerSession(gm)
	if err != nil {
		return err
	}
	m.StrategyUsed, m.Phase, m.ActiveID = true, "reviewing", a.ID
	if err := r.save(); err != nil {
		return err
	}
	reply, err := r.turn(a.ID, "[Studio strategy]\nEvaluate the owner objective from the local evidence. Identify the most important remaining unmet need. Cite a concrete result, check or gap in reason. Never invent metrics. Choose complete for a met objective, hold for missing evidence or a decision, propose only for one distinct local deliverable. Never request external actions. Return only JSON with action (complete, hold or propose) and reason (max 600 characters). Only propose includes brief (max 300) and measurable criteria (max 800). Use the owner's language.\n"+string(data))
	if err != nil {
		// A rejected reservation made no request. Never retry a strategy turn that actually started.
		if errors.Is(err, ErrStudioTurnLimit) {
			m.StrategyUsed = false
		}
		return err
	}
	if _, err = r.s.studioManager(m); err != nil {
		return err
	}
	if err = r.s.validateStudioTree(r.item); err != nil {
		return err
	}
	m.Strategy, err = parseStudioStrategy(reply, r.item.Title)
	if err == nil && m.Evidence != nil {
		m.StrategyTree = m.Evidence.Tree
	}
	return err
}

// The request carries only the owner's budget. Take the proposal and all execution settings from the checked, current settlement.
func (s *Service) fundNextCycle(item protocol.BotItem, budget float64) (protocol.BotItem, error) {
	var empty protocol.BotItem
	m := item.Studio
	if !s.botsEnabled() || m.OwnerReview || m.ManagerID == "" || m.Mandate == nil || m.Cycle == "" || m.Stage != len(protocol.StudioCycle)-1 || m.NextCycle != "" || m.Strategy == nil || m.Strategy.Action != "propose" || m.Phase != "review" || item.Status != protocol.BotItemNeedsYou {
		return empty, errors.New("no current proposal awaiting approval")
	}
	if !protocol.ValidStudioBudget(budget) || (m.Provider != "demo" && budget <= 0) {
		return empty, errors.New("set a new project budget")
	}
	if m.Provider != "demo" && (m.StrategyTree == "" || m.Evidence == nil || m.Evidence.Tree != m.StrategyTree) {
		return empty, errors.New("proposal no longer matches the approved checkout")
	}
	if err := s.validateDelivery(item); err != nil {
		return empty, err
	}
	gm, err := s.studioManager(m)
	if err != nil {
		return empty, err
	}
	mandate := *m.Mandate
	mandate.Round++
	mandate.SettledUSD += m.PriorUSD + m.SpentUSD()
	now := time.Now().UTC()
	order := protocol.StudioOrder{Company: true, Managed: true, Enqueue: true, BotID: gm.ID, Room: "product", ProjectID: m.ProjectID, Brief: m.Strategy.Brief, Criteria: m.Strategy.Criteria, Check: mandate.Check, BudgetUSD: budget, Seats: m.Seats, AutoResume: m.AutoResume}
	base := &protocol.StudioMission{Mandate: &mandate, Previous: item.ID, Provider: gm.Provider, Model: gm.Model, QueuePermission: gm.PermissionMode, Phase: "queued", QueuedAt: &now, Priority: m.Priority, ProjectID: order.ProjectID, Criteria: order.Criteria, Seats: order.Seats, Check: order.Check, BudgetUSD: budget, AutoResume: order.AutoResume}
	return s.startCycle(order, gm, base, &item, "")
}
