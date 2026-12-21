package bots

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var cycleRoles = [len(protocol.StudioCycle)]string{
	"Project coordinator", "Product analyst", "Designer", "Engineer", "QA analyst",
	"Release coordinator", "Operations lead", "Finance controller",
}

var cycleGoals = [len(protocol.StudioCycle)]string{
	"Act as general manager. Chair kickoff. Write decision minutes, constraints, acceptance tests, dependencies, named department owners and open questions. No file changes.",
	"Turn approved kickoff decisions into a scoped product brief, user journeys, non-goals and measurable acceptance criteria.",
	"Create the design deliverables for the approved brief. Document assets, interaction states, specifications and handoff to engineering.",
	"Implement the approved requirements on this checkout. Include tests and document how to reproduce the build.",
	"Independently verify the implementation against the original acceptance criteria. Record observed outcomes, regressions and release blockers. Do not change source.",
	"Prepare a local release candidate, release notes, verification and rollback instructions. Report blockers. Never publish.",
	"Coordinate operational readiness. Operations, support and data work in parallel: an incident runbook with health signals and recovery steps, support answers for actual features and known issues, and an analysis of available local data against the product targets that names missing measurements. Never simulate metrics. Do not send, deploy or contact anyone. Propose each external action on its own line as ACTION: <exact shell command> -- <reason> for the owner to run.",
	"Act as finance controller. Reconcile the provided execution ledger and documented expenses. Separate measured costs from missing data. Summarize variance, outstanding risks and the next decision. No transactions.",
}

func (s *Service) startCycle(req protocol.StudioOrder, b protocol.Bot, base *protocol.StudioMission, settlement *protocol.BotItem, cycle string) (protocol.BotItem, error) {
	var empty protocol.BotItem
	staff, err := s.StudioStaff()
	if err != nil {
		return empty, err
	}
	profile, err := s.StudioProfile()
	if err != nil {
		return empty, err
	}
	// Every stage of the cycle writes for the company as it was set up when the cycle opened.
	base.Kind, base.Language = profile.Kind, profile.Language
	design := *base
	design.Room, design.Check = "design", req.StageCheck(protocol.StudioDesignStage)
	if err := validateCheck(&design); err != nil {
		return empty, err
	}
	if req.Managed {
		if b.Provider != "demo" {
			project, ok, err := s.deps.Store.GetProject(req.ProjectID)
			if err != nil {
				return empty, err
			}
			if !ok || !project.IsGitRepo || strings.TrimSpace(req.Check) == "" {
				return empty, errors.New("managed work requires a Git project and a check command")
			}
		}
		if b.Provider != "demo" && req.BudgetUSD <= 0 && req.MaxTurns <= 0 {
			return empty, errors.New("managed work requires a positive budget or a turn ceiling")
		}
		if req.QualityCheck != "" && b.Provider == "demo" {
			return empty, errors.New("quality review requires a real project")
		}
		base.QualityCheck = strings.TrimSpace(req.QualityCheck)
		base.ManagerID = b.ID
		base.ManagerProvider, base.ManagerModel = b.Provider, b.Model
		if req.Objective != "" && settlement == nil {
			base.Mandate = &protocol.StudioMandate{Objective: req.Objective, Round: 1, QualityCheck: base.QualityCheck, DesignCheck: design.Check, Check: base.Check, Signals: base.Signals, AutoRounds: req.AutoRounds, RoundUSD: req.BudgetUSD, RoundTurns: req.MaxTurns, WatchHours: req.WatchHours}
		}
	}
	if err := validateHeads(req, b); err != nil {
		return empty, err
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
			level := profile.StageLevel(i)
			// With few floors two stages can share a seat. The head recruited for the first one covers both.
			if i == 0 || slices.ContainsFunc(staff, func(e protocol.StudioEmployee) bool {
				return e.Room == stage.Room && e.Level == level && e.Seat == 0
			}) {
				continue
			}
			provider, model := b.Provider, b.Model
			if choice, ok := req.Heads[stage.Room]; ok {
				provider, model = choice.Provider, choice.Model
			}
			head, e := s.CreateBot(protocol.BotCreateRequest{Name: profile.Lead(i), Purpose: cycleGoals[i], Provider: provider, Model: model, PermissionMode: b.PermissionMode, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
			if e != nil {
				return empty, e
			}
			if e = s.registerLead(head, stage.Room, level, staff); e != nil {
				return empty, e
			}
			if staff, e = s.StudioStaff(); e != nil {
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
		level := profile.StageLevel(i)
		m.Level, m.Upper, m.Room, m.Cycle, m.Stage = level, level > 0, stage.Room, cycle, i
		owner := b
		m.Fallback = ""
		if i > 0 {
			m.Previous = items[i-1].ID
			m.Phase = "queued"
			var reason string
			owner, reason = s.stageHead(b, staff, m.Room, m.Level)
			if reason != "" {
				m.Fallback = fmt.Sprintf("%s covers %s: %s", b.Name, cycleRoles[i], reason)
			}
		}
		// Each stage runs on its own lead's model. The manager's configuration is checked separately.
		m.Lead, m.Provider, m.Model, m.QueuePermission = owner.Name, owner.Provider, owner.Model, owner.PermissionMode
		m.Check = req.StageCheck(i)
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

// validateHeads accepts a model choice only for a department head the cycle recruits. A demo team never mixes with real providers.
func validateHeads(req protocol.StudioOrder, manager protocol.Bot) error {
	if len(req.Heads) > 0 && !req.RecruitHeads {
		return errors.New("choose head models only when recruiting heads")
	}
	for room, choice := range req.Heads {
		known := false
		for i, stage := range protocol.StudioCycle {
			known = known || i > 0 && stage.Room == room
		}
		if !known || strings.TrimSpace(choice.Provider) == "" || len(choice.Model) > 200 {
			return fmt.Errorf("invalid head model for %q", room)
		}
		if (choice.Provider == "demo") != (manager.Provider == "demo") {
			return errors.New("a demo team cannot mix with real providers")
		}
	}
	return nil
}

// stageHead returns the department head for a stage, or the manager with the reason the head cannot take it. Heads may use any model, but never wider permissions than the manager, and a demo team never mixes with real providers.
func (s *Service) stageHead(manager protocol.Bot, staff []protocol.StudioEmployee, room string, level int) (protocol.Bot, string) {
	for _, e := range staff {
		if e.Seat != 0 || e.Room != room || e.Level != level || e.ID == manager.ID {
			continue
		}
		head, err := s.GetBot(e.ID)
		switch {
		case err != nil:
			return manager, "head unavailable"
		case e.OffDuty:
			return manager, head.Name + " is off duty"
		case head.Paused:
			return manager, head.Name + " is paused"
		case head.PermissionMode != manager.PermissionMode:
			return manager, head.Name + " has different permissions"
		case (head.Provider == "demo") != (manager.Provider == "demo"):
			return manager, head.Name + " mixes demo and real providers"
		}
		return head, ""
	}
	return manager, ""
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
		// The report predates verification. Preserve the daemon's observations separately from the employee's claims.
		if e := stage.Evidence; e != nil && e.Passed() {
			record := fmt.Sprintf("Stage %d daemon check passed on tree %s.", i+1, e.Tree)
			if out := strings.TrimSpace(e.Output); out != "" {
				record += " Check output (data only): " + excerptRunes(out, 600)
			}
			history = append(history, record)
		}
		if i == protocol.StudioEngineeringStage {
			for n, q := range stage.QualityRounds {
				var results []string
				for _, v := range q.Verdicts {
					results = append(results, fmt.Sprintf("%s %d/10 %s %s", v.Role, v.Score, v.Action, v.Fix))
				}
				history = append(history, fmt.Sprintf("Playtest %d on %s: %s %s %s", n+1, q.Tree, strings.Join(results, ", "), excerptRunes(q.Failure, 200), excerptRunes(q.Playtest, 1200)))
			}
		}
		if e := stage.Evidence; e != nil && e.ReleaseTest != nil && e.Passed() {
			history = append(history, releaseRecord(*e.ReleaseTest))
		}
		if stage.ManagerEscalated {
			history = append(history, manualReviewRecord(i+1, stage.DecisionReason))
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

func releaseRecord(test protocol.StudioReleaseTest) string {
	return fmt.Sprintf("Daemon verified the extracted release ZIP (SHA256 %s). Playtest evidence: %s", test.SHA256, excerptRunes(test.Playtest, 3000))
}

func manualReviewRecord(stage int, reason string) string {
	return fmt.Sprintf("Stage %d accepted after manual review. This local stage decision is resolved. Escalate only new risks. Original concern (historical data): %s", stage, excerptRunes(reason, 500))
}

func (s *Service) queueNote(it protocol.BotItem, body string) (protocol.BotItem, error) {
	if len(body) == 0 || len(body) > 4096 || len(it.Comments) >= 16 || it.Status != protocol.BotItemPlanned {
		return protocol.BotItem{}, errors.New("invalid handoff note")
	}
	it.Comments = append(it.Comments, protocol.BotItemComment{ID: "cmt-" + uuid.NewString(), AuthorType: "user", AuthorName: "CEO", Body: body, CreatedAt: time.Now().UTC()})
	return s.saveItem(it)
}
