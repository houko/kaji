package bots

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/packages/protocol"
)

var cycleLeads = [len(protocol.StudioCycle)]string{"Mira", "Aya", "Luna", "Ken", "Rei", "Sora", "Akira", "Hana", "Ren", "Nao"}

var cycleRoles = [len(protocol.StudioCycle)]string{
	"Project coordinator", "Product analyst", "Designer", "Engineer", "QA analyst",
	"Release coordinator", "Operations engineer", "Support specialist", "Data analyst", "Finance controller",
}

var cycleGoals = [...]string{
	"Act as general manager. Chair kickoff. Write decision minutes, constraints, acceptance tests, dependencies, named department owners and open questions. No file changes.",
	"Turn approved kickoff decisions into a scoped product brief, user journeys, non-goals and measurable acceptance criteria.",
	"Create the design deliverables for the approved brief. Document assets, interaction states, specifications and handoff to engineering.",
	"Implement the approved requirements on this checkout. Include tests and document how to reproduce the build.",
	"Independently verify the implementation against the original acceptance criteria. Record observed outcomes, regressions and release blockers. Do not change source.",
	"Prepare a local release candidate, release notes, verification and rollback instructions. Report blockers. Never publish.",
	"Inspect local operational readiness, health signals and recovery procedures. Prepare an incident runbook.",
	"Draft support answers for actual features, known issues, reproduction steps and escalation contacts. Do not send.",
	"Analyze available local usage and test data against product targets. Report missing measurements explicitly. Never simulate metrics.",
	"Act as finance controller. Reconcile the provided execution ledger and documented expenses. Separate measured costs from missing data. Summarize variance, outstanding risks and the next decision. No transactions.",
}

func (s *Service) startCycle(req protocol.StudioOrder, b protocol.Bot, base *protocol.StudioMission, settlement *protocol.BotItem, cycle string) (protocol.BotItem, error) {
	var empty protocol.BotItem
	staff, err := s.StudioStaff()
	if err != nil {
		return empty, err
	}
	if req.Managed {
		if b.Provider != "demo" {
			project, ok, err := s.deps.Store.GetProject(req.ProjectID)
			if err != nil {
				return empty, err
			}
			if !ok || !project.IsGitRepo || req.BudgetUSD <= 0 || strings.TrimSpace(req.Check) == "" {
				return empty, errors.New("managed work requires a Git project, a check command and a positive budget")
			}
		}
		base.ManagerID = b.ID
		if req.Objective != "" && settlement == nil {
			base.Mandate = &protocol.StudioMandate{Objective: req.Objective, Round: 1, Check: base.Check}
		}
	}
	if req.RecruitHeads {
		// Validate the engineering gate before provisioning any persistent seats.
		engineering := *base
		engineering.Room = "engineering"
		if err := validateCheck(&engineering); err != nil {
			return empty, err
		}

		off := false
		for i, stage := range protocol.StudioCycle {
			if i == 0 || slices.ContainsFunc(staff, func(e protocol.StudioEmployee) bool {
				return e.Room == stage.Room && e.Level == stage.Level && e.Seat == 0
			}) {
				continue
			}
			head, e := s.CreateBot(protocol.BotCreateRequest{Name: cycleLeads[i], Purpose: cycleGoals[i], Provider: b.Provider, Model: b.Model, PermissionMode: b.PermissionMode, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
			if e != nil {
				return empty, e
			}
			if e = s.registerLead(head, stage.Room, stage.Level, staff); e != nil {
				return empty, e
			}
		}
		staff, err = s.StudioStaff()
		if err != nil {
			return empty, err
		}
	}
	if cycle == "" {
		cycle = "cycle-" + uuid.NewString()
	}
	items := make([]protocol.BotItem, 0, len(protocol.StudioCycle))
	for i, stage := range protocol.StudioCycle {
		m := *base
		m.Level, m.Upper, m.Room, m.Cycle, m.Stage = stage.Level, stage.Level > 0, stage.Room, cycle, i
		owner := b
		if i > 0 {
			m.Previous = items[i-1].ID
			m.Phase = "queued"
			for _, e := range staff {
				if e.Seat != 0 || e.Room != m.Room || e.Level != m.Level || e.OffDuty {
					continue
				}
				head, err := s.GetBot(e.ID)
				if err == nil && !head.Paused && head.Provider == b.Provider && head.Model == b.Model && head.PermissionMode == b.PermissionMode {
					owner = head
				}
				break
			}
		}
		m.Lead = owner.Name
		if i < 3 || i > 5 {
			m.Check = ""
		}
		if err := validateCheck(&m); err != nil {
			return empty, err
		}
		items = append(items, protocol.BotItem{ID: "studio-" + uuid.NewString(), BotID: owner.ID, AssigneeType: "bot", AssigneeID: owner.ID, Title: req.Brief, Status: protocol.BotItemPlanned, Source: "studio", Studio: &m})
	}
	// Snapshot the actual assignments, including any fallback to the cycle manager.
	owners := make([]string, len(items))
	for i, it := range items {
		owners[i] = fmt.Sprintf("%s: %q", cycleRoles[i], it.Studio.Lead)
	}
	items[0].Studio.Resources = []string{"Assigned stage owners in order: " + strings.Join(owners, ", ")}
	// Commit owner sign-off and the full next queue together under studioMu.
	if settlement != nil {
		settlement.Status = protocol.BotItemClosed
		settlement.Studio.NextCycle = cycle
		items = append(items, *settlement)
	}
	if err := s.deps.Store.SaveStudioCycle(items); err != nil {
		return empty, err
	}
	if s.deps.OnItemChanged != nil {
		for _, it := range items {
			s.deps.OnItemChanged(it)
		}
	}
	if req.Managed {
		select {
		case s.reportWake <- struct{}{}:
		default:
		}
	}
	s.wakeQueue()
	return items[0], nil
}

func (s *Service) cycleHistory(m *protocol.StudioMission) ([]string, error) {
	var history []string
	var spent float64
	var turns, unpriced int
	id := m.Previous
	for i := m.Stage - 1; i >= 0; i-- {
		it, ok, err := s.deps.Store.GetBotItem(id)
		if err != nil {
			return nil, err
		}
		if !ok || it.Studio == nil || it.Studio.Cycle != m.Cycle || it.Studio.Stage != i || it.Studio.Phase != "review" || it.Status != protocol.BotItemClosed {
			return nil, errors.New("incomplete approved cycle history")
		}
		stage := it.Studio
		spent += stage.SpentUSD()
		for _, c := range stage.Charges {
			turns++
			if c.Provider != "demo" && c.USD == 0 {
				unpriced++
			}
		}
		if m.Mandate != nil {
			checked, passed := 0, 0
			for _, c := range stage.PastChecks {
				checked++
				if c.Passed {
					passed++
				}
			}
			if e := stage.Evidence; e != nil && e.ExitCode != nil {
				checked++
				if e.Passed() {
					passed++
				}
			}
			if checked > 0 {
				history = append(history, fmt.Sprintf("Stage %d: %d of %d recorded checks passed.", i+1, passed, checked))
			}
		}
		summary := []rune(it.Summary)
		history = append(history, fmt.Sprintf("%d. %s / %s: %s", i+1, stage.Room, stage.Lead, string(summary[:min(1500, len(summary))])))
		id = stage.Previous
		for stage.Feedback != "" {
			old, ok, e := s.deps.Store.GetBotItem(id)
			if e != nil || !ok || old.Studio == nil || old.Studio.Phase != "returned" {
				return nil, errors.New("missing revision source")
			}
			stage = old.Studio
			spent += stage.SpentUSD()
			for _, c := range stage.Charges {
				turns++
				if c.Provider != "demo" && c.USD == 0 {
					unpriced++
				}
			}
			id = stage.Previous
		}
	}
	return append(history, fmt.Sprintf("Approved stages: %d turns, recorded USD %.4f, %d turns with zero or unknown cost.", turns, spent, unpriced)), nil
}

func (s *Service) queueNote(it protocol.BotItem, body string) (protocol.BotItem, error) {
	if len(body) == 0 || len(body) > 4096 || len(it.Comments) >= 16 || it.Status != protocol.BotItemPlanned {
		return protocol.BotItem{}, errors.New("invalid handoff note")
	}
	it.Comments = append(it.Comments, protocol.BotItemComment{ID: "cmt-" + uuid.NewString(), AuthorType: "user", AuthorName: "CEO", Body: body, CreatedAt: time.Now().UTC()})
	return s.saveItem(it)
}
