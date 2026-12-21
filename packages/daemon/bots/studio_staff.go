//go:build !js

package bots

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errNoSpecialists = errors.New("no available specialists")

func (s *Service) StudioStaff() ([]protocol.StudioEmployee, error) {
	return s.deps.Store.StudioStaff()
}

// Employ changes a permanent home seat. Running assignments own their participants until the turn has settled.
func (s *Service) Employ(e protocol.StudioEmployee) (protocol.StudioEmployee, error) {
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	var empty protocol.StudioEmployee
	profile, err := s.StudioProfile()
	if err != nil {
		return empty, err
	}
	if e.Upper && e.Level == 0 {
		e.Level = 1
	}
	if e.Level < 0 || e.Level >= profile.Floors {
		return empty, fmt.Errorf("invalid floor, the company has %d", profile.Floors)
	}
	e.Upper = e.Level > 0
	e.Provider, e.Model = strings.TrimSpace(e.Provider), strings.TrimSpace(e.Model)
	if len(e.Provider) > 80 || len(e.Model) > 160 || strings.ContainsAny(e.Provider+e.Model, "\r\n\x00") || e.Provider == "demo" {
		return empty, errors.New("invalid employee model")
	}
	e.Name, e.Skill = strings.TrimSpace(e.Name), strings.TrimSpace(e.Skill)
	if !s.botsEnabled() || studios[e.Room] == "" || e.Name == "" || e.Skill == "" || len([]rune(e.Name)) > 40 || len([]rune(e.Skill)) > 120 || e.Look < 0 || e.Look >= 24 || e.Seat < 0 {
		return empty, errors.New("invalid employee details")
	}
	if e.Seat > profile.Hires {
		return empty, fmt.Errorf("each room has %d specialist desks", profile.Hires)
	}
	staff, err := s.StudioStaff()
	if err != nil {
		return empty, err
	}
	var prior protocol.StudioEmployee
	var taken [protocol.MaxStudioHires + 1]bool
	for _, p := range staff {
		if p.ID == e.ID {
			prior = p
			continue
		}
		if p.Level == e.Level && p.Room == e.Room {
			taken[p.Seat] = true
		}
	}
	now := time.Now().UTC()
	if e.ID != "" {
		if prior.ID == "" || !prior.UpdatedAt.Equal(e.UpdatedAt) {
			return empty, errors.New("employee changed, refresh the company")
		}
		if prior.Seat == 0 && (e.Seat != 0 || e.Name != prior.Name) {
			return empty, errors.New("rename a manager in Bots")
		}
		live, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemInProgress})
		if err != nil {
			return empty, err
		}
		for _, it := range live {
			if it.Studio == nil {
				continue
			}
			for seat := 0; seat <= len(it.Studio.Hires); seat++ {
				if it.StudioEmployeeID(seat) == e.ID {
					return empty, errors.New("employee is on assignment")
				}
			}
		}
		e.HiredAt = prior.HiredAt
	} else {
		e.ID = "employee-" + uuid.NewString()
		e.HiredAt = now
	}
	if e.Seat == 0 && (prior.ID == "" || prior.Seat != 0) {
		for i := 1; i <= profile.Hires; i++ {
			if !taken[i] {
				e.Seat = i
				break
			}
		}
		if e.Seat == 0 {
			return empty, errors.New("all specialist seats are occupied")
		}
	}
	if taken[e.Seat] {
		return empty, errors.New("seat already occupied")
	}
	e.UpdatedAt = now
	return e, s.deps.Store.SaveStudioEmployee(e)
}

// The first manager becomes the department head. A visiting manager retains their home department.
func (s *Service) registerLead(b protocol.Bot, room string, level int, staff []protocol.StudioEmployee) error {
	occupied := false
	for _, p := range staff {
		if p.ID == b.ID {
			return nil
		}
		occupied = occupied || p.Level == level && p.Room == room && p.Seat == 0
	}
	if occupied {
		return nil
	}
	now := time.Now().UTC()
	return s.deps.Store.SaveStudioEmployee(protocol.StudioEmployee{ID: b.ID, Level: level, Upper: level > 0, Room: room, Name: b.Name, Skill: room, Look: protocol.DefaultStudioLeadLook(room, b.Name), HiredAt: now, UpdatedAt: now})
}

type roleExperience struct {
	accepted int
	familiar int
	verified int
}

// Keep role experience across projects. A long-term goal also rewards continuity and first-pass checks on that project.
func (x roleExperience) score() int {
	return min(10, x.accepted) + min(3, x.familiar) + min(2, x.verified)
}

func staffExperience(accepted []protocol.BotItem, current *protocol.StudioMission) map[[2]string]roleExperience {
	scores := map[[2]string]roleExperience{}
	for _, it := range accepted {
		m := it.Studio
		if m == nil || m.Phase != "review" || it.Status != protocol.BotItemClosed {
			continue
		}
		same := current.Mandate != nil && current.ProjectID != "" && m.ProjectID == current.ProjectID && m.Provider != "demo"
		for _, h := range m.Hires {
			if h.EmployeeID == "" || h.Report == "" {
				continue
			}
			key := [2]string{h.EmployeeID, strings.ToLower(h.Role)}
			x := scores[key]
			x.accepted++
			if same {
				x.familiar++
				if m.Mandate != nil && m.Feedback == "" && m.ReworkReason == "" && len(m.PastChecks) == 0 && m.Evidence.Passed() {
					x.verified++
				}
			}
			scores[key] = x
		}
	}
	return scores
}

// Bind planned roles to on-duty specialists, recruiting only vacant seats. A job title may change without replacing the person.
func (r *studioRun) staffTeam() error {
	s := r.s
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	staff, err := s.StudioStaff()
	if err != nil {
		return err
	}
	live, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemInProgress})
	if err != nil {
		return err
	}
	busy := map[string]bool{}
	for _, it := range live {
		if it.Studio != nil && it.ID != r.item.ID {
			for _, h := range it.Studio.Hires {
				busy[h.EmployeeID] = true
			}
		}
	}
	accepted, err := s.ListItems(protocol.BotItemListRequest{Status: protocol.BotItemClosed, IncludeClosed: true})
	if err != nil {
		return err
	}
	experience := staffExperience(accepted, r.item.Studio)
	profile, err := s.StudioProfile()
	if err != nil {
		return err
	}
	prior := len(staff)
	for i := range r.item.Studio.Hires {
		h := &r.item.Studio.Hires[i]
		if h.EmployeeID != "" {
			busy[h.EmployeeID] = true
			continue
		}
		room := r.item.Studio.Room
		if h.Department != "" {
			room = h.Department
		}
		level := r.item.Studio.Level
		if r.item.Studio.ManagerID != "" && r.item.Studio.Room == "engineering" {
			for i, stage := range protocol.StudioCycle {
				if stage.Room == room {
					level = profile.StageLevel(i)
					break
				}
			}
		}
		var candidate protocol.StudioEmployee
		best := -1
		var taken [protocol.MaxStudioHires + 1]bool
		for _, e := range staff {
			if e.Level != level || e.Room != room || e.Seat == 0 {
				continue
			}
			taken[e.Seat] = true
			if e.OffDuty || busy[e.ID] {
				continue
			}
			score := experience[[2]string{e.ID, strings.ToLower(h.Role)}].score()
			if strings.EqualFold(e.Skill, h.Role) {
				score += 5
			}
			if score > best {
				candidate, best = e, score
			}
		}
		if candidate.ID == "" {
			seat := 1
			for seat <= profile.Hires && taken[seat] {
				seat++
			}
			if seat > profile.Hires && r.item.Studio.NativeSwarm {
				// Assignment-scoped members never consume permanent office seats.
				h.EmployeeID = fmt.Sprintf("%s-member-%d", r.item.ID, i+1)
				h.Name = fmt.Sprintf("#%02d", i+1)
				h.Skill, h.Department = h.Role, room
				continue
			}
			if seat > profile.Hires {
				return fmt.Errorf("%s has %w", room, errNoSpecialists)
			}
			now := time.Now().UTC()
			candidate = protocol.StudioEmployee{ID: "employee-" + uuid.NewString(), Name: specialistName(staff), Skill: h.Role, Level: level, Upper: level > 0, Room: room, Seat: seat, Look: protocol.DefaultStudioHireLook(room, staff), HiredAt: now, UpdatedAt: now}
			staff = append(staff, candidate)
		}
		h.EmployeeID, h.Name, h.Skill, h.Department = candidate.ID, candidate.Name, candidate.Skill, room
		if r.bot.Provider != "demo" {
			h.Provider, h.Model = candidate.Provider, candidate.Model
		}
		busy[candidate.ID] = true
	}
	if err := s.deps.Store.SaveStudioEmployees(staff[prior:]); err != nil {
		return err
	}
	return r.saveSnapshot()
}

// Assign a persistent name independently of the role on the first brief.
func specialistName(staff []protocol.StudioEmployee) string {
	names := [...]string{"Ren", "Nora", "Ivo", "Mina", "Emi", "Leon", "Sora", "Mae", "Rin", "Kai", "Jun", "Theo", "Rui", "Ena", "Faye", "Nico", "Rio", "Noel", "Aya", "Arlo", "Hana", "Rei", "Kei", "Yuna", "Jin", "Elle", "Finn", "Mei", "Lio", "Naomi", "Haru", "Aoi", "Ellis", "Zoe", "Lou", "Mio"}
	for _, name := range names {
		found := false
		for _, e := range staff {
			if strings.EqualFold(e.Name, name) {
				found = true
				break
			}
		}
		if !found {
			return name
		}
	}
	return fmt.Sprintf("Crew %d", len(staff)+1)
}
