//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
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
	snapshot.PastChecks = slices.Clone(snapshot.PastChecks)
	r.item.Studio = &snapshot
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	s.studioCancels[saved.ID] = cancel
	go func() {
		defer s.studio.Done()
		defer cancel()
		var err error
		if verifyOnly && snapshot.Phase == "reviewing" {
			err = r.manageReview()
		} else if verifyOnly {
			err = r.verify()
		} else {
			err = r.execute(previous)
		}
		s.studioMu.Lock()
		defer s.studioMu.Unlock()
		delete(s.studioCancels, saved.ID)
		if err != nil {
			if cur, ok, _ := s.deps.Store.GetBotItem(saved.ID); ok && cur.Status == protocol.BotItemInProgress {
				// Leave a completed handoff recoverable when the daemon itself shuts down.
				select {
				case <-s.stopCh:
					if canResumeHandoff(cur.Studio) {
						return
					}
				default:
				}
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
	if req.Action == "fund-next" {
		return s.fundNextCycle(item, req.BudgetUSD, req.MaxTurns, false)
	}
	if req.Action == "takeover" {
		return s.takeOverCompany(item)
	}
	if req.Action == "handoff" {
		return s.handoffStudio(item)
	}
	if req.Action == "open-pr" {
		return s.openChangeRequest(item)
	}
	if req.Action == "run-action" || req.Action == "dismiss-action" {
		return s.controlAction(item, req.Action, req.ActionID)
	}
	if m.QueuedAt != nil && m.StartedAt == nil {
		if req.Action == "note" {
			return s.queueNote(item, req.Assignment)
		}
		return s.editQueue(item, req.Action)
	}
	if req.Action == "restore-start" || req.Action == "restore-result" {
		if m.Phase != "review" || m.ProjectID == "" || m.Evidence == nil || s.deps.CreateWorkspace == nil {
			return empty, errors.New("review a project version first")
		}
		version, commit := "start", m.StartCheckpoint
		if req.Action == "restore-result" {
			version, commit = "result", m.Evidence.Checkpoint
		}
		if commit == "" {
			return empty, errors.New("missing checkpoint")
		}
		if m.Restored[commit] != "" {
			return item, nil
		}
		ws, found, err := s.deps.Store.GetWorkspace(item.WorkspaceID)
		if err != nil {
			return empty, err
		}
		if !found || ws.Archived || ws.ProjectID != m.ProjectID {
			return empty, errors.New("project unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		created, err := s.deps.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: m.ProjectID, Cwd: ws.Cwd, CreateWorktree: true, BranchName: fmt.Sprintf("studio/restore-%s-%.12s-%.12s", version, item.ID, commit), BaseBranch: commit, ParentWorkspaceID: ws.ID, Title: fmt.Sprintf("%s · %.8s", version, commit), TitleSource: protocol.TitleSourceUser})
		if err != nil {
			return empty, err
		}
		if created.Workspace.ID == "" || created.Workspace.Cwd == ws.Cwd || created.Workspace.Kind != protocol.WorkspaceKindWorktree {
			return empty, errors.New("expected an isolated checkout")
		}
		if m.Restored == nil {
			m.Restored = map[string]string{}
		}
		m.Restored[commit] = created.Workspace.ID
		return s.saveItem(item)
	}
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
	switch req.Action {
	case "reinforce", "transfer", "replace", "release", "rework", "capacity":
		if !m.NativeSwarm || m.Phase != "stopped" || item.Summary != "" || s.studioCancels[item.ID] != nil {
			return empty, errors.New("pause an active swarm before adjusting the team")
		}
		clone := *m
		clone.Tasks = slices.Clone(m.Tasks)
		clone.Hires = slices.Clone(m.Hires)
		if err := adjustTeam(item.ID, &clone, req); err != nil {
			return empty, err
		}
		item.Studio = &clone
		return s.saveItem(item)
	}
	resumeReview := req.Action == "resume-review"
	verifyOnly := req.Action == "recheck" || resumeReview
	switch req.Action {
	case "resume", "resume-checkpoint":
		if req.Action == "resume-checkpoint" {
			if !canResumeHandoff(m) {
				return empty, errors.New("no safe checkpoint")
			}
			m.Recoveries++
		}
		m.CheckpointReady = false
		if m.Phase != "stopped" {
			return empty, errors.New("only interrupted assignments can resume")
		}
		if req.BudgetUSD != 0 {
			if (!m.NativeSwarm && m.Cycle == "") || !protocol.ValidStudioBudget(req.BudgetUSD) || req.BudgetUSD <= m.BudgetUSD {
				return empty, errors.New("invalid budget increase")
			}
			m.BudgetUSD = req.BudgetUSD
		}
		if req.MaxTurns != 0 {
			if m.Cycle == "" && !m.NativeSwarm || req.MaxTurns <= m.MaxTurns || req.MaxTurns > protocol.MaxStudioTurns {
				return empty, errors.New("invalid turn ceiling increase")
			}
			m.MaxTurns = req.MaxTurns
		}
		if m.BudgetReached() {
			return empty, errBudget
		}
		verifyOnly = item.Summary != "" && (m.Check != "" || m.ManagerID != "")
	case "resume-review":
		// Reuse the checked tree. A quota interruption must not rerun a shell command.
		if req.Check != "" || m.ManagerID == "" || m.OwnerReview || m.ManagerEscalated || m.DecisionReason != ErrStudioTurnLimit.Error() || m.Evidence == nil || m.Evidence.Tree == "" || m.BaseTree == "" || m.BudgetReached() {
			return empty, errors.New("no interrupted manager review")
		}
		if err := s.validateDelivery(item); err != nil {
			return empty, err
		}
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
	return s.relaunchStudio(item, req.Action, verifyOnly)
}

// relaunchStudio restarts a settled assignment on its own checkout and team after the caller changed what it should do. The caller holds studioMu.
func (s *Service) relaunchStudio(item protocol.BotItem, action string, verifyOnly bool) (protocol.BotItem, error) {
	var empty protocol.BotItem
	m := item.Studio
	resumeReview := action == "resume-review"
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
	if !s.botsEnabled() || b.Paused || b.Provider != m.Provider || m.Model != "" && b.Model != m.Model || m.QueuedAt != nil && m.QueuePermission != b.PermissionMode {
		return empty, errors.New("manager paused or configuration changed")
	}
	if action == "resume-checkpoint" && m.ManagerID != "" && m.Provider != "demo" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		tree, err := git.SnapshotTree(ctx, ws.Cwd)
		if err != nil {
			return empty, err
		}
		if m.ResumeTree == "" || tree != m.ResumeTree {
			return empty, errors.New("checkout changed since the last handoff, review before resuming")
		}
	}
	if m.ManagerID != "" && !m.OwnerReview {
		if _, err := s.studioManager(m); err != nil {
			return empty, err
		}
	}
	active, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemInProgress})
	if err != nil {
		return empty, err
	}
	for _, other := range active {
		if other.Studio == nil {
			continue
		}
		if other.WorkspaceID == item.WorkspaceID {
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
	if studioBotLoad(active, item.BotID) >= protocol.StudioBotConcurrency {
		return empty, fmt.Errorf("manager already leads %d assignments", protocol.StudioBotConcurrency)
	}
	previous := ""
	if !verifyOnly {
		if s.deps.Sessions == nil {
			return empty, errors.New("sessions unavailable")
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
		ids := []string{item.SessionID}
		for _, h := range m.Hires {
			if h.SessionID != "" {
				ids = append(ids, h.SessionID)
			}
		}
		for _, id := range ids {
			a, ok := s.deps.Sessions.Get(id)
			if !ok || a.Archived || a.WorkspaceID != ws.ID || a.Cwd != ws.Cwd || a.Status == protocol.SessionStatusRunning || a.ActiveTurnID != "" {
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
	m.Phase, m.ActiveID, m.ResumeTree = "planning", "", ""
	if resumeReview {
		m.Phase = "reviewing"
	} else {
		archiveStudioCheck(m)
		if verifyOnly {
			m.Phase = "checking"
		}
	}
	saved, err := s.saveItem(item)
	if err != nil {
		s.studio.Done()
		return empty, err
	}
	s.launchStudio(&studioRun{s: s, ws: ws, bot: b}, saved, previous, verifyOnly)
	return saved, nil
}

// Apply changes to a private snapshot. Never renumber a checkout that has started.
func adjustTeam(item string, m *protocol.StudioMission, req protocol.StudioControl) error {
	n := len(m.Tasks)
	if n < 2 || len(m.Hires) != n {
		return errors.New("no editable team")
	}
	if req.Action == "capacity" {
		if req.Parallelism < 1 || req.Parallelism > n {
			return errors.New("invalid parallelism")
		}
		m.Parallelism = req.Parallelism
		return nil
	}
	i := req.Member - 1
	group := strings.Join(strings.Fields(req.Group), " ")
	role, title := strings.TrimSpace(req.Role), strings.TrimSpace(req.Assignment)
	if len([]rune(group)) > 32 || len([]rune(role)) > 64 || len([]rune(title)) > 1000 {
		return errors.New("assignment fields too long")
	}
	if req.Action != "reinforce" && (i < 0 || i >= n) {
		return errors.New("invalid member number")
	}
	m.RosterRevision++
	id := fmt.Sprintf("%s-member-r%d", item, m.RosterRevision)
	switch req.Action {
	case "reinforce":
		if n >= protocol.MaxSwarmMembers || group == "" || title == "" || role == "" {
			return errors.New("provide a group, role and assignment within team capacity")
		}
		for j, k := range req.DependsOn {
			if k < 1 || k > n || slices.Contains(req.DependsOn[:j], k) {
				return errors.New("invalid prerequisite")
			}
		}
		m.Hires = append(m.Hires, protocol.StudioHire{Group: group, Role: role, Task: title, Skill: role, Department: m.Room, EmployeeID: id, Name: fmt.Sprintf("#%02d", n+1), DependsOn: req.DependsOn})
		m.Tasks = append(m.Tasks, protocol.StudioTask{Title: title, EmployeeID: id, Status: "queued", DependsOn: req.DependsOn})
	case "release":
		if n <= 2 || m.Tasks[i].WorkspaceID != "" || m.Tasks[i].Status != "queued" {
			return errors.New("only an unstarted assignment can be withdrawn")
		}
		for j := i + 1; j < n; j++ {
			t := &m.Tasks[j]
			if t.WorkspaceID != "" || slices.Contains(t.DependsOn, i+1) {
				return errors.New("cannot renumber active work or discard a prerequisite")
			}
			t.DependsOn = slices.Clone(t.DependsOn)
			for k, dep := range t.DependsOn {
				if dep > i+1 {
					t.DependsOn[k]--
				}
			}
			m.Hires[j].DependsOn = t.DependsOn
			if m.Hires[j].Name == fmt.Sprintf("#%02d", j+1) {
				m.Hires[j].Name = fmt.Sprintf("#%02d", j)
			}
		}
		m.Tasks = slices.Delete(m.Tasks, i, i+1)
		m.Hires = slices.Delete(m.Hires, i, i+1)
	case "transfer":
		if group == "" {
			return errors.New("enter a destination group")
		}
		m.Hires[i].Group = group
	case "replace", "rework":
		t := &m.Tasks[i]
		if t.Status == "integrated" {
			return errors.New("integrated work requires a revision")
		}
		for _, dep := range m.Tasks {
			if slices.Contains(dep.DependsOn, i+1) && dep.WorkspaceID != "" {
				return errors.New("rework the dependent assignment first")
			}
		}
		h := &m.Hires[i]
		if req.Action == "replace" {
			h.EmployeeID, h.Name, h.Provider, h.Model = id, fmt.Sprintf("#%02d", i+1), "", ""
			if role != "" {
				h.Role, h.Skill = role, role
			}
			if group != "" {
				h.Group = group
			}
		}
		if title != "" {
			h.Task = title
		}
		h.SessionID, h.Report = "", ""
		*t = protocol.StudioTask{Title: h.Task, EmployeeID: h.EmployeeID, DependsOn: t.DependsOn, Status: "queued"}
	default:
		return errors.New("unknown roster adjustment")
	}
	m.Seats = len(m.Tasks)
	m.Parallelism = min(m.Parallelism, m.Seats)
	if req.Action != "rework" {
		m.Quotas = ""
		m.Minutes = ""
		for i := range m.Tasks {
			m.Tasks[i].Proposal = ""
		}
	}
	routes := teamTasks(m.Hires)
	for j, route := range routes {
		t := &m.Tasks[j]
		t.Lead, t.Reviewer = route.Lead, route.Reviewer
		// A reviewer may now have a different target.
		if req.Action != "rework" || j == routes[i].Reviewer-1 {
			t.PeerReview = ""
		}
	}
	return nil
}
