//go:build !js

package bots

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/yldm/kaji/packages/protocol"
)

// The daemon owns the run. Closing a view or disconnecting a client must not stop it.
// Call with studioMu held and one studio wait group slot reserved.
func (s *Service) launchStudio(r *studioRun, saved protocol.BotItem, previous string, verifyOnly bool) {
	r.item = saved
	snapshot := *saved.Studio
	snapshot.Steps = slices.Clone(snapshot.Steps)
	snapshot.Tasks = slices.Clone(snapshot.Tasks)
	snapshot.Hires = slices.Clone(snapshot.Hires)
	snapshot.Charges = slices.Clone(snapshot.Charges)
	r.item.Studio = &snapshot
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	s.studioCancels[saved.ID] = cancel
	go func() {
		defer s.studio.Done()
		defer cancel()
		var err error
		if verifyOnly {
			err = r.verify()
		} else {
			err = r.execute(previous)
		}
		s.studioMu.Lock()
		defer s.studioMu.Unlock()
		delete(s.studioCancels, saved.ID)
		if err != nil {
			if cur, ok, _ := s.deps.Store.GetBotItem(saved.ID); ok && cur.Status == protocol.BotItemInProgress {
				s.stopStudio(cur, err)
			}
		}
	}()
}

func (s *Service) StudioControl(req protocol.StudioControl) (protocol.BotItem, error) {
	var empty protocol.BotItem
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	item, ok, err := s.deps.Store.GetBotItem(req.ItemID)
	if err != nil {
		return empty, err
	}
	if !ok || item.Studio == nil || !item.UpdatedAt.Equal(req.UpdatedAt) {
		return empty, errors.New("assignment changed, refresh before continuing")
	}
	m := item.Studio
	if req.Action == "stop" {
		cancel := s.studioCancels[item.ID]
		if cancel == nil || item.Status != protocol.BotItemInProgress {
			return empty, errors.New("assignment no longer active")
		}
		cancel()
		return item, nil
	}
	if s.studioCancels[item.ID] != nil || item.Status != protocol.BotItemNeedsYou {
		return empty, errors.New("assignment unavailable")
	}
	verifyOnly := req.Action == "recheck"
	switch req.Action {
	case "resume":
		if m.Phase != "stopped" {
			return empty, errors.New("only interrupted assignments can resume")
		}
		if req.BudgetUSD != 0 {
			if !m.NativeSwarm || !protocol.ValidStudioBudget(req.BudgetUSD) || req.BudgetUSD <= m.BudgetUSD {
				return empty, errors.New("invalid budget increase")
			}
			m.BudgetUSD = req.BudgetUSD
		}
		if m.BudgetReached() {
			return empty, errBudget
		}
		verifyOnly = item.Summary != "" && m.Check != ""
	case "recheck":
		if m.Phase != "review" || m.ProjectID == "" {
			return empty, errors.New("project is not ready for checks")
		}
		if req.Check != "" {
			m.Check = strings.TrimSpace(req.Check)
		}
		if err := validateCheck(m); err != nil {
			return empty, err
		}
	default:
		return empty, errors.New("unknown studio action")
	}
	ws, ok, err := s.deps.Store.GetWorkspace(item.WorkspaceID)
	if err != nil {
		return empty, err
	}
	if !ok || ws.Archived || m.ProjectID != "" && m.ProjectID != ws.ProjectID {
		return empty, errors.New("workspace unavailable")
	}
	b, err := s.GetBot(item.BotID)
	if err != nil {
		return empty, err
	}
	if !s.botsEnabled() || b.Paused || b.Provider != m.Provider || m.Model != "" && b.Model != m.Model {
		return empty, errors.New("manager paused or configuration changed")
	}
	active, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemInProgress})
	if err != nil {
		return empty, err
	}
	for _, other := range active {
		if other.Studio == nil {
			continue
		}
		if other.BotID == item.BotID || other.WorkspaceID == item.WorkspaceID {
			return empty, errors.New("team or checkout already active")
		}
		occupied, exists, e := s.deps.Store.GetWorkspace(other.WorkspaceID)
		if e != nil {
			return empty, e
		}
		if exists && occupied.Cwd == ws.Cwd {
			return empty, errors.New("checkout already active")
		}
		for _, h := range m.Hires {
			if h.EmployeeID != "" && slices.ContainsFunc(other.Studio.Hires, func(v protocol.StudioHire) bool { return v.EmployeeID == h.EmployeeID }) {
				return empty, errors.New("employee already on assignment")
			}
		}
	}
	previous := ""
	if !verifyOnly {
		if s.deps.Agents == nil {
			return empty, errors.New("agents unavailable")
		}
		staff, err := s.StudioStaff()
		if err != nil {
			return empty, err
		}
		for _, e := range staff {
			if e.OffDuty && (e.ID == b.ID || slices.ContainsFunc(m.Hires, func(h protocol.StudioHire) bool { return h.EmployeeID == e.ID })) {
				return empty, errors.New("team member off duty")
			}
		}
		ids := []string{item.AgentID}
		for _, h := range m.Hires {
			if h.AgentID != "" {
				ids = append(ids, h.AgentID)
			}
		}
		for _, id := range ids {
			a, ok := s.deps.Agents.Get(id)
			if !ok || a.Archived || a.WorkspaceID != ws.ID || a.Cwd != ws.Cwd || a.Status == protocol.AgentStatusRunning || a.ActiveTurnID != "" {
				return empty, errors.New("employee unavailable or still running")
			}
		}
		if m.Previous != "" {
			prior, found, e := s.deps.Store.GetBotItem(m.Previous)
			if e != nil {
				return empty, e
			}
			if !found || prior.WorkspaceID != ws.ID {
				return empty, errors.New("previous milestone unavailable")
			}
			previous = prior.Title + "\n" + prior.Summary
		}
	}
	s.mu.Lock()
	select {
	case <-s.stopCh:
		s.mu.Unlock()
		return empty, errors.New("studio closed")
	default:
	}
	s.studio.Add(1)
	s.mu.Unlock()
	item.Status, item.WaitReason = protocol.BotItemInProgress, ""
	m.Phase, m.ActiveID, m.Evidence = "planning", "", nil
	if verifyOnly {
		m.Phase = "checking"
	}
	saved, err := s.saveItem(item)
	if err != nil {
		s.studio.Done()
		return empty, err
	}
	s.launchStudio(&studioRun{s: s, ws: ws, bot: b}, saved, previous, verifyOnly)
	return saved, nil
}
