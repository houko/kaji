package bots

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/packages/protocol"
)

var cycleStages = []struct {
	room  string
	level int
	goal  string
}{
	{"meeting", 0, "Act as general manager. Chair kickoff. Write decision minutes, constraints, acceptance tests, dependencies, named department owners and open questions. No file changes."},
	{"product", 0, "Turn approved kickoff decisions into a scoped product brief, user journeys, non-goals and measurable acceptance criteria."},
	{"design", 0, "Create the design deliverables for the approved brief. Document assets, interaction states, specifications and handoff to engineering."},
	{"engineering", 0, "Implement the approved requirements on this checkout. Include tests and document how to reproduce the build."},
	{"product", 4, "Independently verify the implementation against the original acceptance criteria. Record observed outcomes, regressions and release blockers. Do not change source."},
	{"launch", 4, "Prepare a local release candidate, release notes, verification and rollback instructions. Report blockers. Never publish."},
	{"ops", 4, "Inspect local operational readiness, health signals and recovery procedures. Prepare an incident runbook."},
	{"support", 0, "Draft support answers for actual features, known issues, reproduction steps and escalation contacts. Do not send."},
	{"data", 4, "Analyze available local usage and test data against product targets. Report missing measurements explicitly. Never simulate metrics."},
	{"data", 0, "Act as finance controller. Reconcile the provided execution ledger and documented expenses. Separate measured costs from missing data. Summarize variance, outstanding risks and the next decision. No transactions."},
}

func (s *Service) startCycle(req protocol.StudioOrder, b protocol.Bot, base *protocol.StudioMission) (protocol.BotItem, error) {
	var empty protocol.BotItem
	staff, err := s.StudioStaff()
	if err != nil {
		return empty, err
	}
	if req.RecruitHeads {
		// Validate the engineering gate before provisioning any persistent seats.
		engineering := *base
		engineering.Room = "engineering"
		if err := validateCheck(&engineering); err != nil {
			return empty, err
		}
		names := [10]string{"", "Aya", "Luna", "Ken", "Rei", "Sora", "Akira", "Hana", "Ren", "Nao"}
		off := false
		for i, stage := range cycleStages {
			if i == 0 || slices.ContainsFunc(staff, func(e protocol.StudioEmployee) bool {
				return e.Room == stage.room && e.Level == stage.level && e.Seat == 0
			}) {
				continue
			}
			head, e := s.CreateBot(protocol.BotCreateRequest{Name: names[i], Purpose: stage.goal, Provider: b.Provider, Model: b.Model, PermissionMode: b.PermissionMode, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
			if e != nil {
				return empty, e
			}
			if e = s.registerLead(head, stage.room, stage.level, staff); e != nil {
				return empty, e
			}
		}
		staff, err = s.StudioStaff()
		if err != nil {
			return empty, err
		}
	}
	cycle := "cycle-" + uuid.NewString()
	items := make([]protocol.BotItem, 0, len(cycleStages))
	for i, stage := range cycleStages {
		m := *base
		m.Level, m.Upper, m.Room, m.Cycle, m.Stage = stage.level, stage.level > 0, stage.room, cycle, i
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
	if err := s.deps.Store.SaveStudioCycle(items); err != nil {
		return empty, err
	}
	if s.deps.OnItemChanged != nil {
		for _, it := range items {
			s.deps.OnItemChanged(it)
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
			if c.USD == 0 {
				unpriced++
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
				if c.USD == 0 {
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
