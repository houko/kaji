//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// setProfile saves an edited copy of the current company profile.
func setProfile(t *testing.T, s *Service, edit func(*protocol.StudioProfile)) protocol.StudioProfile {
	t.Helper()
	p, err := s.StudioProfile()
	if err != nil {
		t.Fatal(err)
	}
	edit(&p)
	saved, err := s.SetStudioProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// orderService accepts queued orders. Enqueuing never starts a session or a checkout, so the dependencies only need to exist.
func orderService(t *testing.T) (*Service, protocol.Bot) {
	t.Helper()
	s, _ := newTestBotsService(t)
	t.Cleanup(s.studio.Wait)
	s.deps.Sessions = &session.Manager{}
	s.deps.CreateWorkspace = func(context.Context, protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		return protocol.CreateWorkspaceResponse{}, errors.New("no checkouts in this test")
	}
	b, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	return s, b
}

func TestSetStudioProfile(t *testing.T) {
	s, _ := newTestBotsService(t)
	var events []protocol.StudioProfile
	s.deps.OnStudioProfile = func(p protocol.StudioProfile) { events = append(events, p) }
	p, err := s.StudioProfile()
	if err != nil || p.Revision != 0 || p.Kind != protocol.StudioKindGame || p.Floors != protocol.StudioFloors {
		t.Fatalf("fresh profile %+v %v", p, err)
	}
	p.Kind, p.Language = protocol.StudioKindSoftware, "ja"
	saved, err := s.SetStudioProfile(p)
	if err != nil || saved.Revision != 1 || len(events) != 1 || events[0].Kind != protocol.StudioKindSoftware {
		t.Fatalf("saved %+v events %+v %v", saved, events, err)
	}
	if current, err := s.SetStudioProfile(p); err == nil || current.Revision != 1 || !strings.Contains(err.Error(), "refresh") {
		t.Fatalf("stale revision accepted: %+v %v", current, err)
	}
	if _, err := s.SetStudioProfile(protocol.StudioProfile{Revision: 1}); err == nil {
		t.Fatal("invalid profile accepted")
	}

	top, err := s.Employ(protocol.StudioEmployee{Level: 4, Room: "design", Name: "Ari", Skill: "Concept art", Seat: 3})
	if err != nil {
		t.Fatal(err)
	}
	shrink := saved
	shrink.Floors = 3
	if _, err := s.SetStudioProfile(shrink); err == nil || !strings.Contains(err.Error(), "5F") {
		t.Fatalf("closed a staffed floor: %v", err)
	}
	fewer := saved
	fewer.Hires, fewer.Seats = 2, 2
	if _, err := s.SetStudioProfile(fewer); err == nil || !strings.Contains(err.Error(), "desk 3") {
		t.Fatalf("removed an occupied desk: %v", err)
	}
	top.Level, top.Seat = 1, 1
	if _, err := s.Employ(top); err != nil {
		t.Fatal(err)
	}

	open, err := s.deps.Store.SaveBotItem(protocol.BotItem{ID: "studio-open", Title: "Polish the trailer", Status: protocol.BotItemPlanned, Source: "studio", Studio: &protocol.StudioMission{Room: "marketing", Level: 3, Upper: true, Seats: 3, Phase: "queued"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStudioProfile(shrink); err == nil || !strings.Contains(err.Error(), "Polish the trailer") {
		t.Fatalf("closed a floor with open work: %v", err)
	}
	if _, err := s.SetStudioProfile(fewer); err == nil || !strings.Contains(err.Error(), "3 specialists") {
		t.Fatalf("removed desks an open team needs: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("refused changes were announced: %+v", events)
	}
	open.Status = protocol.BotItemClosed
	if _, err := s.deps.Store.SaveBotItem(open); err != nil {
		t.Fatal(err)
	}
	shrink.Hires, shrink.Seats = 2, 2
	saved, err = s.SetStudioProfile(shrink)
	if err != nil || saved.Revision != 2 || saved.Floors != 3 || len(events) != 2 || events[1].Revision != 2 {
		t.Fatalf("shrink %+v events %d %v", saved, len(events), err)
	}
	if got, err := s.StudioProfile(); err != nil || got.Revision != 2 || got.Floors != 3 || got.Language != "ja" {
		t.Fatalf("reloaded %+v %v", got, err)
	}
}

func TestStudioOrderProfileDefaults(t *testing.T) {
	s, b := orderService(t)
	setProfile(t, s, func(p *protocol.StudioProfile) {
		p.Kind, p.Language = protocol.StudioKindAgency, "en"
		p.Floors, p.Hires, p.Seats = 3, 2, 1
		p.TurnMinutes, p.CheckMinutes, p.Repairs = 45, 10, 2
		p.SwarmMembers, p.SwarmParallel = 6, 3
	})
	order := func(req protocol.StudioOrder) (protocol.BotItem, error) {
		req.BotID, req.Enqueue, req.Hold = b.ID, true, true
		if req.Room == "" {
			req.Room = "design"
		}
		req.Brief = "Refresh the brand"
		return s.StudioOrder(t.Context(), req)
	}
	team, err := order(protocol.StudioOrder{})
	if err != nil {
		t.Fatal(err)
	}
	// An unmanaged turn keeps no limit; the profile's turn timeout is for managed work.
	if m := team.Studio; m.Seats != 1 || m.TurnMinutes != 0 || m.TurnLimit() != 0 || m.CheckMinutes != 10 || m.Repairs != 2 || m.Kind != protocol.StudioKindAgency || m.Language != "en" {
		t.Fatalf("team defaults %+v", m)
	}
	managed, err := s.StudioOrder(t.Context(), protocol.StudioOrder{Company: true, Managed: true, Enqueue: true, Room: "product", Brief: "Ship sign-in", BotID: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if m := managed.Studio; m.ManagerID == "" || m.TurnMinutes != 45 || m.TurnLimit() != 45*time.Minute {
		t.Fatalf("managed turn timeout %+v", m)
	}
	explicit, err := order(protocol.StudioOrder{Seats: 2, TurnMinutes: 5, CheckMinutes: 3, Repairs: 1})
	if err != nil {
		t.Fatal(err)
	}
	if m := explicit.Studio; m.Seats != 2 || m.TurnMinutes != 5 || m.CheckMinutes != 3 || m.Repairs != 1 {
		t.Fatalf("explicit settings replaced %+v", m)
	}
	swarm, err := order(protocol.StudioOrder{NativeSwarm: true})
	if err != nil {
		t.Fatal(err)
	}
	if m := swarm.Studio; m.Seats != 6 || m.Parallelism != 3 {
		t.Fatalf("swarm defaults %+v", m)
	}
	small, err := order(protocol.StudioOrder{NativeSwarm: true, Seats: 2})
	if err != nil || small.Studio.Parallelism != 2 {
		t.Fatalf("parallelism above the team size: %+v %v", small.Studio, err)
	}
	if _, err := order(protocol.StudioOrder{Seats: 3}); err == nil || !strings.Contains(err.Error(), "1–2") {
		t.Fatalf("team above the desks per room: %v", err)
	}
	if _, err := order(protocol.StudioOrder{Level: 3}); err == nil || !strings.Contains(err.Error(), "invalid floor") {
		t.Fatalf("order on a missing floor: %v", err)
	}
	if upper, err := order(protocol.StudioOrder{Level: 2}); err != nil || upper.Studio.Level != 2 {
		t.Fatalf("top floor refused: %v", err)
	}
	setProfile(t, s, func(p *protocol.StudioProfile) { p.Kind, p.Language = protocol.StudioKindContent, "zh-Hans" })
	if cur, ok, err := s.deps.Store.GetBotItem(team.ID); err != nil || !ok || cur.Studio.Kind != protocol.StudioKindAgency || cur.Studio.Language != "en" {
		t.Fatalf("profile change rewrote dispatched work: %+v %v", cur.Studio, err)
	}
}

func TestStudioEmployProfileCaps(t *testing.T) {
	s, _ := newTestBotsService(t)
	setProfile(t, s, func(p *protocol.StudioProfile) { p.Floors, p.Hires, p.Seats = 2, 1, 1 })
	hire := protocol.StudioEmployee{Room: "design", Name: "Ari", Skill: "Concept art"}
	for _, bad := range []protocol.StudioEmployee{{Level: 2}, {Seat: 2}} {
		e := hire
		e.Level, e.Seat = bad.Level, bad.Seat
		if _, err := s.Employ(e); err == nil {
			t.Fatalf("employed outside the company: %+v", bad)
		}
	}
	first, err := s.Employ(hire)
	if err != nil || first.Seat != 1 {
		t.Fatal(first, err)
	}
	if _, err := s.Employ(hire); err == nil || !strings.Contains(err.Error(), "occupied") {
		t.Fatalf("hired beyond the desks per room: %v", err)
	}
	upper := hire
	upper.Level = 1
	if e, err := s.Employ(upper); err != nil || e.Level != 1 || e.Seat != 1 {
		t.Fatal(e, err)
	}

	item, err := s.deps.Store.SaveBotItem(protocol.BotItem{ID: "studio-hire", Title: "Logo", Status: protocol.BotItemInProgress, Source: "studio", Studio: &protocol.StudioMission{Room: "engineering", Seats: 2, Hires: []protocol.StudioHire{{Role: "Engineer", Task: "a"}, {Role: "Reviewer", Task: "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	run := studioRun{s: s, ctx: t.Context(), item: item}
	if err := run.staffTeam(); !errors.Is(err, errNoSpecialists) {
		t.Fatalf("automatic hiring ignored the desks per room: %v", err)
	}
	if staff, err := s.StudioStaff(); err != nil || len(staff) != 2 {
		t.Fatalf("a refused team kept its hires: %+v %v", staff, err)
	}
}

func TestStationBriefKinds(t *testing.T) {
	game := &protocol.StudioMission{Room: "product", Level: 2, Upper: true}
	want := "You lead Engine in a game studio. Work within this discipline on the brief. Coordinate dependencies, verify outcomes and state evidence. Never publish or deploy."
	if got := stationBrief(game); got != want {
		t.Fatalf("game wording changed: %q", got)
	}
	tagged := *game
	tagged.Kind = protocol.StudioKindGame
	if stationBrief(&tagged) != want {
		t.Fatal("game kind differs from an untyped mission")
	}
	if got := stationBrief(&protocol.StudioMission{Room: "product"}); got != "Prepare the game showcase brief, audience, feature priorities and demo flow." {
		t.Fatalf("game 1F wording changed: %q", got)
	}
	for _, kind := range protocol.StudioKinds {
		noun := protocol.StudioKindNoun(kind)
		for room := range studios {
			for level := range protocol.StudioFloors {
				m := &protocol.StudioMission{Kind: kind, Room: room, Level: level, Upper: level > 0}
				brief := stationBrief(m)
				if kind != protocol.StudioKindGame && (!strings.Contains(brief, "in a "+noun) || strings.Contains(brief, "game")) {
					t.Fatalf("%s %s %dF: %q", kind, room, level+1, brief)
				}
			}
			ground := stationBrief(&protocol.StudioMission{Kind: kind, Room: room})
			if room != "ops" && stationBrief(&protocol.StudioMission{Kind: kind, Room: room, Upper: true}) == ground {
				t.Fatalf("%s %s has no upper-storey wording", kind, room)
			}
		}
		for stage := range protocol.StudioCycle {
			brief := stationBrief(&protocol.StudioMission{Kind: kind, Cycle: "c", Stage: stage, Room: protocol.StudioCycle[stage].Room})
			if kind != protocol.StudioKindGame && !strings.Contains(brief, "in a "+noun) {
				t.Fatalf("%s stage %d does not name the business: %q", kind, stage, brief)
			}
		}
	}
	if got := stationBrief(&protocol.StudioMission{Kind: protocol.StudioKindSoftware, Room: "engineering", Level: 2, Upper: true}); !strings.HasPrefix(got, "You lead Frontend in a software company.") {
		t.Fatalf("software discipline: %q", got)
	}
}

func TestStudioWorkLanguage(t *testing.T) {
	if got := workLanguage(&protocol.StudioMission{}, "CEO"); got != "the CEO's language" {
		t.Fatal(got)
	}
	if got := workLanguage(&protocol.StudioMission{Language: "ja"}, "owner"); got != "Japanese" {
		t.Fatal(got)
	}
	if got := workLanguage(&protocol.StudioMission{Language: "zh-Hans"}, "CEO"); got != "Simplified Chinese" {
		t.Fatal(got)
	}
}

// cycleStages returns the saved stages of the only cycle, in order.
func cycleStages(t *testing.T, s *Service) []protocol.BotItem {
	t.Helper()
	list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	stages := make([]protocol.BotItem, len(protocol.StudioCycle))
	for _, it := range list {
		if m := it.Studio; m != nil && m.Cycle != "" {
			stages[m.Stage] = it
		}
	}
	for i, it := range stages {
		if it.Studio == nil {
			t.Fatalf("stage %d missing", i)
		}
	}
	return stages
}

func TestStudioCycleOnFewFloors(t *testing.T) {
	for _, floors := range []int{1, 3} {
		t.Run(string(rune('0'+floors)), func(t *testing.T) {
			s, b := orderService(t)
			profile := setProfile(t, s, func(p *protocol.StudioProfile) {
				p.Floors, p.Kind, p.Language = floors, protocol.StudioKindSoftware, "zh-Hans"
				p.Leads[1], p.Leads[4] = "Ayame", "Kenji"
			})
			if _, err := s.StudioOrder(t.Context(), protocol.StudioOrder{Company: true, Enqueue: true, RecruitHeads: true, Room: "product", Brief: "Ship sign-in", BotID: b.ID}); err != nil {
				t.Fatal(err)
			}
			stages := cycleStages(t, s)
			for i, it := range stages {
				m := it.Studio
				if m.Level != profile.StageLevel(i) || m.Upper != (m.Level > 0) || m.Kind != protocol.StudioKindSoftware || m.Language != "zh-Hans" || m.Seats != profile.Seats || m.TurnMinutes != 0 {
					t.Fatalf("stage %d: %+v", i, m)
				}
				if i > 0 && m.Fallback != "" {
					t.Fatalf("stage %d fell back to the manager: %s", i, m.Fallback)
				}
			}
			staff, err := s.StudioStaff()
			if err != nil {
				t.Fatal(err)
			}
			heads := len(protocol.StudioCycle) - 1
			shared := floors < 3
			if shared {
				heads--
			}
			if len(staff) != heads {
				t.Fatalf("%d heads on %d floors: %+v", len(staff), floors, staff)
			}
			product, release := stages[1], stages[4]
			if shared != (product.BotID == release.BotID) || product.Studio.Lead != "Ayame" {
				t.Fatalf("product stages: %s/%s and %s/%s", product.BotID, product.Studio.Lead, release.BotID, release.Studio.Lead)
			}
			if !shared && release.Studio.Lead != "Kenji" {
				t.Fatalf("acceptance head %q", release.Studio.Lead)
			}
		})
	}
}

func TestDailyPracticeOnFewFloors(t *testing.T) {
	for _, floors := range []int{1, 3} {
		t.Run(string(rune('0'+floors)), func(t *testing.T) {
			s, _ := newTestBotsService(t)
			s.deps.StudioPractice = true
			profile := setProfile(t, s, func(p *protocol.StudioProfile) {
				p.Floors, p.Kind, p.Language, p.PracticeHour = floors, protocol.StudioKindContent, "en", 14
			})
			now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
			if err := s.practiceStep(now); err != nil {
				t.Fatal(err)
			}
			stages := cycleStages(t, s)
			brief, objective := practiceScript(profile, now.YearDay())
			for i, it := range stages {
				if it.Studio.Level != profile.StageLevel(i) || it.Title != brief || it.Studio.Kind != protocol.StudioKindContent {
					t.Fatalf("stage %d: %q %+v", i, it.Title, it.Studio)
				}
			}
			if m := stages[0].Studio.Mandate; m == nil || m.Objective != objective || !strings.HasPrefix(objective, "Run one content production drill") {
				t.Fatalf("objective %+v", m)
			}
			if shared := floors < 3; shared != (stages[1].BotID == stages[4].BotID) {
				t.Fatalf("product stages on %d floors: %s and %s", floors, stages[1].BotID, stages[4].BotID)
			}
			// The next day's practice waits for the configured opening hour.
			for _, it := range stages {
				it.Status = protocol.BotItemClosed
				it.Studio.Phase = "review"
				if _, err := s.deps.Store.SaveBotItem(it); err != nil {
					t.Fatal(err)
				}
			}
			before, after := now.Add(22*time.Hour), now.Add(23*time.Hour)
			if err := s.practiceStep(before); err != nil {
				t.Fatal(err)
			}
			if list, _ := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true}); len(list) != len(protocol.StudioCycle) {
				t.Fatalf("practice opened before %d:00", profile.PracticeHour)
			}
			if err := s.practiceStep(after); err != nil {
				t.Fatal(err)
			}
			if list, _ := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true}); len(list) != 2*len(protocol.StudioCycle) {
				t.Fatalf("practice did not open at %d:00", profile.PracticeHour)
			}
		})
	}
}

// TestPracticeLeadsFollowFloors: the practice office's demo leads move with the floor count, so a grown company rehearses every stage with its own lead and a shrinking one never has to move them by hand.
func TestPracticeLeadsFollowFloors(t *testing.T) {
	s, _ := newTestBotsService(t)
	s.deps.StudioPractice = true
	profile := setProfile(t, s, func(p *protocol.StudioProfile) { p.Floors, p.PracticeHour = 1, 0 })
	day := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
	closeAll := func() {
		t.Helper()
		list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list {
			if it.Status != protocol.BotItemClosed {
				it.Status, it.Studio.Phase = protocol.BotItemClosed, "review"
				if _, err := s.deps.Store.SaveBotItem(it); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	seats := func() map[string]string {
		t.Helper()
		staff, err := s.StudioStaff()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range staff {
			b, err := s.GetBot(e.ID)
			if err != nil {
				t.Fatal(err)
			}
			out[b.Handle] = fmt.Sprintf("%s/%d", e.Room, e.Level)
		}
		return out
	}
	want := func(p protocol.StudioProfile) map[string]string {
		out := map[string]string{}
		for handle, stage := range practiceSeats(p) {
			out[handle] = fmt.Sprintf("%s/%d", protocol.StudioCycle[stage].Room, p.StageLevel(stage))
		}
		return out
	}
	if err := s.practiceStep(day); err != nil {
		t.Fatal(err)
	}
	if got := seats(); !maps.Equal(got, want(profile)) {
		t.Fatalf("one floor: %v", got)
	}
	closeAll()

	profile = setProfile(t, s, func(p *protocol.StudioProfile) { p.Floors = protocol.StudioFloors })
	grown := want(profile)
	delete(grown, "practice-04")
	if got := seats(); !maps.Equal(got, grown) {
		t.Fatalf("leads stayed on their old floors: %v", got)
	}
	day = day.Add(24 * time.Hour)
	if err := s.practiceStep(day); err != nil {
		t.Fatal(err)
	}
	if got := seats(); !maps.Equal(got, want(profile)) {
		t.Fatalf("five floors: %v", got)
	}
	list, err := s.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	staged := 0
	for _, it := range list {
		if it.Studio == nil || it.Studio.Cycle != practicePrefix+day.Format("2006-01-02") {
			continue
		}
		staged++
		lead, err := s.GetBot(it.BotID)
		if err != nil {
			t.Fatal(err)
		}
		if it.Studio.Fallback != "" || lead.Handle != fmt.Sprintf("practice-%02d", it.Studio.Stage) {
			t.Fatalf("stage %d ran on %s: %q", it.Studio.Stage, lead.Handle, it.Studio.Fallback)
		}
	}
	if staged != len(protocol.StudioCycle) {
		t.Fatalf("second practice opened %d stages", staged)
	}
	closeAll()

	// A real head on the seat a practice lead would move to keeps it.
	real, err := s.CreateBot(protocol.BotCreateRequest{Name: "Rin", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	staff, err := s.StudioStaff()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.registerLead(real, "design", 1, staff); err != nil {
		t.Fatal(err)
	}
	profile = setProfile(t, s, func(p *protocol.StudioProfile) { p.Floors = 2 })
	shrunk := want(profile)
	delete(shrunk, "practice-02")
	shrunk[real.Handle] = "design/1"
	if got := seats(); !maps.Equal(got, shrunk) {
		t.Fatalf("two floors: %v", got)
	}
}

func TestPracticeScripts(t *testing.T) {
	game := protocol.DefaultStudioProfile()
	if brief, objective := practiceScript(game, 0); brief != "新手引导演练 · 从首次进入到完成第一项任务" || objective != "每天完成一次内部协作演练，记录交付、风险和复盘结论。" {
		t.Fatalf("game practice changed: %q %q", brief, objective)
	}
	for _, kind := range protocol.StudioKinds {
		for _, lang := range protocol.StudioLanguages {
			p := game
			p.Kind, p.Language = kind, lang
			seen := map[string]bool{}
			for day := range 5 {
				brief, objective := practiceScript(p, day)
				// The demo team plans a QA-only crew for briefs that mention tests.
				if brief == "" || objective == "" || seen[brief] || strings.Contains(strings.ToLower(brief), "test") || strings.Contains(brief, "测试") {
					t.Fatalf("%s/%s day %d: %q %q", kind, lang, day, brief, objective)
				}
				seen[brief] = true
			}
		}
	}
}
