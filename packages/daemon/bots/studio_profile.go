package bots

import (
	"errors"
	"fmt"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const studioProfileAccount = "profile"

// loadStudioProfile reads the company profile. The caller holds accountMu. A host that has never saved one reports the default company at revision zero.
func (s *Service) loadStudioProfile() (protocol.StudioProfile, error) {
	var p protocol.StudioProfile
	if err := s.deps.Store.StudioAccount(studioProfileAccount, &p); err != nil {
		return p, err
	}
	if p.Revision == 0 {
		return protocol.DefaultStudioProfile(), nil
	}
	return p, nil
}

// StudioProfile returns the current company profile.
func (s *Service) StudioProfile() (protocol.StudioProfile, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	return s.loadStudioProfile()
}

// SetStudioProfile saves the company profile. It refuses a company smaller than the staff and open work already placed in it, so no employee or assignment is left on a floor or desk that no longer exists.
func (s *Service) SetStudioProfile(v protocol.StudioProfile) (protocol.StudioProfile, error) {
	if err := v.Validate(); err != nil {
		return v, err
	}
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	staff, err := s.StudioStaff()
	if err != nil {
		return v, err
	}
	// The practice office's demo leads move with the floors as part of the save.
	practice, err := s.practiceLeads(staff)
	if err != nil {
		return v, err
	}
	for _, e := range staff {
		if _, demo := practice[e.ID]; demo && e.Seat == 0 {
			continue
		}
		if e.Level >= v.Floors {
			return v, fmt.Errorf("%s works on %dF; move them before closing that floor", e.Name, e.Level+1)
		}
		if e.Seat > v.Hires {
			return v, fmt.Errorf("%s holds specialist desk %d in %s; move them before reducing desks", e.Name, e.Seat, e.Room)
		}
	}
	open, err := s.ListItems(protocol.BotItemListRequest{})
	if err != nil {
		return v, err
	}
	if i := slices.IndexFunc(open, func(it protocol.BotItem) bool { return it.Studio != nil && it.Studio.Level >= v.Floors }); i >= 0 {
		return v, fmt.Errorf("%q is still open on %dF; finish or close it before closing that floor", open[i].Title, open[i].Studio.Level+1)
	}
	if i := slices.IndexFunc(open, func(it protocol.BotItem) bool {
		return it.Studio != nil && deskTeam(it.Studio) && it.Studio.Seats > v.Hires
	}); i >= 0 {
		return v, fmt.Errorf("%q is still open with %d specialists; finish or close it before reducing desks", open[i].Title, open[i].Studio.Seats)
	}
	s.accountMu.Lock()
	var old protocol.StudioProfile
	if err := s.deps.Store.StudioAccount(studioProfileAccount, &old); err != nil {
		s.accountMu.Unlock()
		return v, err
	}
	if old.Revision != v.Revision {
		s.accountMu.Unlock()
		if old.Revision == 0 {
			old = protocol.DefaultStudioProfile()
		}
		return old, errors.New("company profile changed, refresh before editing")
	}
	if _, err := s.seatPracticeLeads(v, staff); err != nil {
		s.accountMu.Unlock()
		return old, err
	}
	v.Revision++
	err = s.deps.Store.SaveStudioAccount(studioProfileAccount, v)
	s.accountMu.Unlock()
	if err != nil {
		return old, err
	}
	if s.deps.OnStudioProfile != nil {
		s.deps.OnStudioProfile(v)
	}
	return v, nil
}

// deskTeam reports whether a mission's specialists sit at the desks of one room. Swarm members are assignment-scoped and a delivery crew spans three departments, so neither is bounded by the desks per room.
func deskTeam(m *protocol.StudioMission) bool {
	return !m.NativeSwarm && !m.Swarm && !m.Delivery
}

// studioKind returns the company type a mission was dispatched under. Missions saved before company types existed belong to the game studio.
func studioKind(m *protocol.StudioMission) string {
	if _, ok := protocol.StudioKindSpecs[m.Kind]; ok {
		return m.Kind
	}
	return protocol.StudioKindGame
}

// workLanguage names the language a prompt asks sessions to write in: the company's work language when the mission has one, otherwise the language of the named reader, such as "the CEO's language".
func workLanguage(m *protocol.StudioMission, reader string) string {
	if name := protocol.StudioLanguageName(m.Language); name != "" {
		return name
	}
	return "the " + reader + "'s language"
}
