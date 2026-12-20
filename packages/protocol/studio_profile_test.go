package protocol

import "testing"

func TestDefaultStudioProfileValid(t *testing.T) {
	p := DefaultStudioProfile()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Headcount() != StudioFloors*StudioAssignableRooms*(1+MaxStudioHires) {
		t.Fatalf("headcount %d", p.Headcount())
	}
	for i := range StudioCycle {
		if p.StageLevel(i) != StudioCycle[i].Level || p.Lead(i) != DefaultStudioLeads[i] {
			t.Fatalf("stage %d moved in the default company", i)
		}
	}
}

func TestStudioProfileStageLevel(t *testing.T) {
	p := DefaultStudioProfile()
	p.Floors = 3
	for i, stage := range StudioCycle {
		if got := p.StageLevel(i); got > 2 || (stage.Level <= 2 && got != stage.Level) {
			t.Fatalf("stage %d on level %d", i, got)
		}
	}
	p.Floors = 1
	for i := range StudioCycle {
		if p.StageLevel(i) != 0 {
			t.Fatalf("stage %d left 1F", i)
		}
	}
}

func TestStudioProfileValidate(t *testing.T) {
	bad := []func(*StudioProfile){
		func(p *StudioProfile) { p.Kind = "bakery" },
		func(p *StudioProfile) { p.Language = "fr" },
		func(p *StudioProfile) { p.Floors = 0 },
		func(p *StudioProfile) { p.Floors = StudioFloors + 1 },
		func(p *StudioProfile) { p.Hires = 0 },
		func(p *StudioProfile) { p.Hires = 1; p.Seats = 2 },
		func(p *StudioProfile) { p.TurnMinutes = 0 },
		func(p *StudioProfile) { p.CheckMinutes = MaxStudioCheckMinutes + 1 },
		func(p *StudioProfile) { p.Repairs = 0 },
		func(p *StudioProfile) { p.SwarmMembers = 1 },
		func(p *StudioProfile) { p.SwarmParallel = p.SwarmMembers + 1 },
		func(p *StudioProfile) { p.PracticeHour = 24 },
		func(p *StudioProfile) { p.Leads = p.Leads[:3] },
		func(p *StudioProfile) { p.Leads[2] = " Luna" },
		func(p *StudioProfile) { p.Leads[2] = "" },
	}
	for i, edit := range bad {
		p := DefaultStudioProfile()
		edit(&p)
		if p.Validate() == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
}

func TestStudioKindSpecsComplete(t *testing.T) {
	game := StudioKindSpecs[StudioKindGame]
	for _, kind := range StudioKinds {
		spec, ok := StudioKindSpecs[kind]
		if !ok || spec.Noun == "" {
			t.Fatalf("company type %s has no wording", kind)
		}
		for room := range game.Disciplines {
			for level := 1; level < StudioFloors; level++ {
				if StudioDiscipline(kind, room, level) == "" {
					t.Fatalf("%s has no discipline for %s on level %d", kind, room, level)
				}
			}
		}
		if len(spec.Disciplines) != len(game.Disciplines) {
			t.Fatalf("%s names %d rooms", kind, len(spec.Disciplines))
		}
	}
}
