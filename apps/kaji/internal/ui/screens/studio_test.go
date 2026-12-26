package screens

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func studioItem(id, room string, status protocol.BotItemStatus, phase, active string, age int) protocol.BotItem {
	return protocol.BotItem{ID: id, BotID: "bot-" + id, SessionID: "lead-" + id, WorkspaceID: "ws", Status: status, CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(age) * time.Minute),
		Studio: &protocol.StudioMission{Room: room, Lead: "Lead " + id, Phase: phase, ActiveID: active, Hires: []protocol.StudioHire{{Role: "Frontend", SessionID: "h1-" + id}, {Role: "Backend", SessionID: "h2-" + id}, {Role: "Pending"}, {Role: "Extra", SessionID: "h4-" + id}}}}
}

func roomTitle(r companydata.StudioRoom) string { return r.ID }

func crewByRoom(t *testing.T, crews *[12]studio.Crew, room string) studio.Crew {
	t.Helper()
	for _, c := range crews {
		if c.Room == room {
			return c
		}
	}
	t.Fatalf("no crew for %s", room)
	return studio.Crew{}
}

func TestSwarmOfficePreservesGroupSizes(t *testing.T) {
	it := studioItem("many", "product", protocol.BotItemInProgress, "building", "", 0)
	m := it.Studio
	m.NativeSwarm = true
	m.Hires = nil
	for i := range 64 {
		group := "Development"
		if i >= 39 {
			group = "Art"
		}
		if i >= 60 {
			group = "QA"
		}
		if i >= 63 {
			group = "Release"
		}
		m.Hires = append(m.Hires, protocol.StudioHire{Group: group, Name: group})
		status := "queued"
		if i < 8 {
			status = "running"
		}
		m.Tasks = append(m.Tasks, protocol.StudioTask{Status: status})
	}
	// A company with fewer specialist desks seats fewer people per room, so the overflow moves to more wings.
	for hires := 1; hires <= protocol.MaxStudioHires; hires++ {
		for level := range protocol.StudioFloors {
			m.Level = level
			seen := map[int]bool{}
			running := 0
			wings := swarmWings(m, hires)
			if hires > 1 && len(wings) > len(swarmWings(m, hires-1)) {
				t.Fatalf("hires %d: %d wings", hires, len(wings))
			}
			for _, wing := range wings {
				crews := wingCrews(it, wing, roomTitle)
				occupied := map[int]bool{}
				for _, pod := range wing {
					c := crews[pod.room]
					if occupied[pod.room] || len(pod.people) > studio.DeskCapacity(m.Level, c.Room, hires) || len(pod.people) > 1+hires || c.Headcount() != len(pod.people) {
						t.Fatal(pod)
					}
					occupied[pod.room] = true
					if pod.total != map[string]int{"Development": 39, "Art": 21, "QA": 3, "Release": 1}[pod.group] {
						t.Fatal(pod)
					}
					for seat, i := range pod.people {
						if seen[i] || c.Working[seat] != (i < 8) {
							t.Fatal(i)
						}
						seen[i] = true
					}
					running += pod.running
				}
			}
			if len(seen) != 64 || running != 8 {
				t.Fatal(len(seen), running)
			}
		}
	}
}

func TestStudioCrews(t *testing.T) {
	if len(companydata.Rooms) != 12 {
		t.Fatalf("Floor.Crews holds 12 rooms, the studio has %d", len(companydata.Rooms))
	}
	items := []protocol.BotItem{
		studioItem("eng", "engineering", protocol.BotItemInProgress, "building", "h2-eng", 1),
		studioItem("prod-old", "product", protocol.BotItemInProgress, "building", "", 1),
		studioItem("prod", "product", protocol.BotItemInProgress, "planning", "lead-prod", 2),
		studioItem("data", "data", protocol.BotItemNeedsYou, "review", "", 1),
		studioItem("ops", "ops", protocol.BotItemInProgress, "review", "", 1),
		studioItem("design", "design", protocol.BotItemClosed, "review", "", 1),
		studioItem("launch", "launch", protocol.BotItemNeedsYou, "stopped", "", 1),
		studioItem("mkt", "marketing", protocol.BotItemWaiting, "building", "", 1),
		studioItem("sup", "support", protocol.BotItemPlanned, "planning", "", 1),
		{ID: "plain", Status: protocol.BotItemInProgress},
	}
	resting := []protocol.Bot{{ID: "b1", Name: "Ava"}, {ID: "b2", Name: "Bo"}, {ID: "b3", Name: "Cy"}, {ID: "b4", Name: "Di"}, {ID: "b5", Name: "Ed"}}
	crews := studioCrews(items, resting, "", "Mira", roomTitle)
	for i, c := range crews {
		if c.Room != companydata.Rooms[i].ID || c.Title != companydata.Rooms[i].ID {
			t.Errorf("crew %d is %q titled %q, want rooms[] order", i, c.Room, c.Title)
		}
	}

	eng := crewByRoom(t, crews, "engineering")
	if eng.Active != 2 || eng.Phase != "building" || eng.NeedsYou {
		t.Errorf("engineering = %+v, want hire 2 building", eng)
	}
	if eng.Names != [4]string{"Lead eng", "Frontend", "Backend", ""} || eng.Keys != [4]string{"bot-eng", "h1-eng", "h2-eng", ""} {
		t.Errorf("engineering seats %v keys %v", eng.Names, eng.Keys)
	}
	if prod := crewByRoom(t, crews, "product"); prod.Active != 0 || prod.Phase != "planning" || prod.Names[0] != "Lead prod" {
		t.Errorf("product = %+v, want the newest assignment with the lead active", prod)
	}
	if data := crewByRoom(t, crews, "data"); !data.NeedsYou || data.Phase != "review" || data.Active != -1 {
		t.Errorf("needs_you room = %+v", data)
	}
	if ops := crewByRoom(t, crews, "ops"); !ops.NeedsYou {
		t.Errorf("review phase must need the CEO: %+v", ops)
	}
	for _, room := range []string{"security", "meeting"} {
		if c := crewByRoom(t, crews, room); c.Headcount() != 0 || c.Keys != [4]string{} || c.NeedsYou || c.Phase != "" {
			t.Errorf("%s should be empty, got %+v", room, c)
		}
	}
	for _, room := range []string{"marketing", "support"} {
		if c := crewByRoom(t, crews, room); c.Phase != "" || c.Headcount() != 3 || c.NeedsYou {
			t.Errorf("%s waits idle, got %+v", room, c)
		}
	}
	lounge := crewByRoom(t, crews, "lounge")
	if lounge.Names != [4]string{"Ava", "Bo", "Cy", "Di"} || lounge.Keys != [4]string{"b1", "b2", "b3", "b4"} || lounge.Phase != "rest" {
		t.Errorf("lounge = %+v", lounge)
	}
	lobby := crewByRoom(t, crews, "lobby")
	if lobby.Names[0] == "" || lobby.Keys[0] != "" || lobby.Phase != "reception" || lobby.Headcount() != 1 {
		t.Errorf("lobby = %+v", lobby)
	}

	empty := studioCrews(nil, nil, "", "Mira", roomTitle)
	if c := crewByRoom(t, empty, "lobby"); c.Names[0] == "" {
		t.Error("reception is staffed even without data")
	}
	if c := crewByRoom(t, empty, "lounge"); c.Headcount() != 0 {
		t.Errorf("lounge without staff = %+v", c)
	}
}

func TestStudioCrewsProjectScope(t *testing.T) {
	a := studioItem("a", "design", protocol.BotItemInProgress, "building", "", 1)
	a.Studio.ProjectID = "p1"
	b := studioItem("b", "design", protocol.BotItemInProgress, "planning", "", 2)
	b.Studio.ProjectID = "p2"
	items := []protocol.BotItem{a, b}
	if c := crewByRoom(t, studioCrews(items, nil, "p1", "Mira", roomTitle), "design"); c.Names[0] != "Lead a" {
		t.Errorf("project p1 shows %q", c.Names[0])
	}
	if c := crewByRoom(t, studioCrews(items, nil, "p3", "Mira", roomTitle), "design"); c.Headcount() != 0 {
		t.Errorf("another project's work leaked in: %+v", c)
	}
	if c := crewByRoom(t, studioCrews(items, nil, "", "Mira", roomTitle), "design"); c.Names[0] != "Lead b" {
		t.Errorf("without a project the newest of every workspace wins, got %q", c.Names[0])
	}
}

func TestStudioCrewMemo(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	items := core.NewSignalFunc(cx, []protocol.BotItem{studioItem("eng", "engineering", protocol.BotItemInProgress, "building", "", 1)}, nil)
	project := core.NewSignal(cx, "")
	other := core.NewSignal(cx, 0)
	runs := 0
	memo := crewMemo(cx, func() []protocol.BotItem { runs++; return items.Get() }, func() []protocol.Bot { return nil }, project.Get, func() string { return "Mira" }, roomTitle)
	first := memo.Get()
	other.Set(1)
	for range 5 {
		memo.Get()
	}
	if runs != 1 {
		t.Fatalf("crews rebuilt %d times without a change", runs)
	}
	if len(first) != 12 {
		t.Fatalf("crews = %d", len(first))
	}
	// A new snapshot with the same seats rebuilds once but keeps the published crews.
	items.Set([]protocol.BotItem{studioItem("eng", "engineering", protocol.BotItemInProgress, "building", "", 1)})
	if memo.Get() != first || runs != 2 {
		t.Errorf("equal crews replaced the published array (runs %d)", runs)
	}
	items.Set([]protocol.BotItem{studioItem("eng", "engineering", protocol.BotItemNeedsYou, "review", "", 1)})
	if next := memo.Get(); next == first || !crewByRoom(t, next, "engineering").NeedsYou {
		t.Error("a status change must publish new crews")
	}
	if *first != *studioCrews([]protocol.BotItem{studioItem("eng", "engineering", protocol.BotItemInProgress, "building", "", 1)}, nil, "", "Mira", roomTitle) {
		t.Error("a published crews array was mutated")
	}
}

func TestStudioFixtureOffByDefault(t *testing.T) {
	if StudioFixture() {
		t.Skip("built with kajistudiofixture")
	}
	in := []protocol.BotItem{{ID: "x"}}
	if got := withStudioFixture(in); len(got) != 1 {
		t.Errorf("release builds must not inject items: %v", got)
	}
}

func TestStudioFixtureFillsEveryRoom(t *testing.T) {
	if !StudioFixture() {
		t.Skip("run with -tags kajistudiofixture")
	}
	items, bots := withStudioFixture(nil), withStudioFixtureBots(nil)
	crews := studioCrews(items, bots, "", "Mira", roomTitle)
	phases := map[string]bool{}
	needs := false
	for _, c := range crews {
		if c.Headcount() == 0 {
			t.Errorf("%s is empty in the fixture", c.Room)
		}
		phases[c.Phase] = true
		needs = needs || c.NeedsYou
	}
	for _, p := range []string{"planning", "building", "reviewing", "review", "", "rest", "reception"} {
		if !phases[p] {
			t.Errorf("the fixture has no room in phase %q", p)
		}
	}
	if !needs || len(items) != 10 {
		t.Errorf("fixture items %d, needs you %v", len(items), needs)
	}
}

func TestOfficeRetainsStaffAndEscalatesFailures(t *testing.T) {
	done := studioItem("done", "design", protocol.BotItemClosed, "review", "", 1)
	failed := studioItem("fail", "engineering", protocol.BotItemNeedsYou, "stopped", "", 2)
	waiting := studioItem("check", "ops", protocol.BotItemNeedsYou, "review", "", 3)
	bots := []protocol.Bot{{ID: waiting.BotID, Name: waiting.Studio.Lead}, {ID: done.BotID, Name: done.Studio.Lead}, {ID: failed.BotID, Name: failed.Studio.Lead}}
	floor := studioCrews([]protocol.BotItem{done, failed, waiting}, bots, "", "Mira", roomTitle)
	if c := crewByRoom(t, floor, "design"); c.Headcount() != 3 || c.Phase != "idle" || c.NeedsYou {
		t.Errorf("accepted team lost: %+v", c)
	}
	if c := crewByRoom(t, floor, "engineering"); c.Phase != "stopped" || !c.NeedsYou || c.Active != -1 {
		t.Errorf("failure hidden: %+v", c)
	}
	if c := crewByRoom(t, floor, "lounge"); c.Headcount() != 0 {
		t.Errorf("staff in two places: %+v", c)
	}
}

func TestStudioReviewDay(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 30, 0, 0, time.FixedZone("JST", 9*3600))
	signed := studioItem("accepted", "product", protocol.BotItemClosed, "review", "", 3)
	signed.UpdatedAt = now.UTC()
	old := studioItem("earlier", "design", protocol.BotItemClosed, "review", "", 1)
	old.UpdatedAt = now.UTC().Add(-time.Hour)
	returned := studioItem("revision", "engineering", protocol.BotItemClosed, "returned", "", 2)
	returned.UpdatedAt = now.UTC()
	list := []protocol.BotItem{signed, old, returned}
	if got := summarizeOffice(list, nil, now); got.today != 1 || got.decisions != 0 || got.running != 0 {
		t.Fatalf("wrong sign-off count: %+v", got)
	}
	if got := acceptedStages(officeMilestones(list, "ws")); got != 2 {
		t.Fatalf("returned work counted toward acceptance: %d", got)
	}
}

func TestOfficeScopeAndInbox(t *testing.T) {
	a := studioItem("a", "design", protocol.BotItemNeedsYou, "stopped", "", 1)
	b := studioItem("b", "design", protocol.BotItemClosed, "review", "", 2)
	c := studioItem("c", "design", protocol.BotItemInProgress, "building", "h1-c", 3)
	c.WorkspaceID = "other"
	list := []protocol.BotItem{b, c, a}
	desks := officeDesks(companydata.OfficeItems(list, "ws"))
	if desks["design"].ID != "a" {
		t.Fatalf("a newer closed or unrelated job masked an exception: %v", desks)
	}
	b.Studio.Previous = a.ID
	if got := officeDesks(companydata.OfficeItems(list, "ws"))["design"]; got.ID != "b" {
		t.Fatalf("completed retry left stale alert: %v", got)
	}
	sessions := []protocol.SessionSnapshot{{ID: c.Studio.ActiveID, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "ask"}}}}
	shown := officeAttention(list, sessions, "approval")
	if shown[1].Status != protocol.BotItemNeedsYou || shown[1].WaitReason != "approval" || list[1].Status != protocol.BotItemInProgress {
		t.Fatal("approval must be a derived status")
	}
	now := time.Date(2026, 12, 16, 0, 30, 0, 0, time.FixedZone("JST", 9*3600))
	c.Studio.Charges = []protocol.StudioCharge{{At: now.UTC(), USD: 1.25}, {At: now.Add(-time.Hour), USD: 4}}
	got := summarizeOffice(shown, nil, now)
	if got.cost != 1.25 || got.running != 0 || got.blocked != 0 || got.decisions != 1 {
		t.Fatalf("summary: %+v", got)
	}
}

func TestOfficeEmployeeHandoff(t *testing.T) {
	a := studioItem("a", "design", protocol.BotItemClosed, "review", "", 1)
	b := studioItem("b", "engineering", protocol.BotItemInProgress, "planning", "lead-b", 2)
	b.BotID = a.BotID
	b.Studio.Hires[0].Role = " FRONTEND "
	if a.StudioEmployeeID(1) != b.StudioEmployeeID(1) || a.Studio.Hires[0].SessionID == b.Studio.Hires[0].SessionID {
		t.Fatal("handoff lost identity or reused a conversation")
	}
	b.Studio.Hires[1].Role = "Frontend"
	if b.StudioEmployeeID(1) == b.StudioEmployeeID(2) {
		t.Fatal("duplicate roles collapsed")
	}
	floor := studioCrews([]protocol.BotItem{a, b}, nil, "", "Mira", roomTitle)
	seen := map[string]string{}
	for _, room := range floor {
		for _, id := range room.Employees {
			if id == "" {
				continue
			}
			if old := seen[id]; old != "" {
				t.Errorf("%s is in both %s and %s", id, old, room.Room)
			}
			seen[id] = room.Room
		}
	}
	if seen[a.BotID] != "engineering" || seen[a.StudioEmployeeID(1)] != "engineering" {
		t.Fatal("handoff has no destination")
	}
}

func TestOfficeShiftAndRoster(t *testing.T) {
	it := studioItem("closed", "design", protocol.BotItemClosed, "review", "", 1)
	items := []protocol.BotItem{it}
	staff := officeRoster(items, []protocol.Bot{{ID: it.BotID, Name: it.Studio.Lead}})
	if len(staff) != 4 {
		t.Fatalf("expected one lead and three actual conversations, got %+v", staff)
	}
	floor := studioCrews(items, nil, "", "Mira", roomTitle)
	off := map[string]string{it.BotID: it.ID}
	absent := officeAttendance(floor, off)
	if crewByRoom(t, absent, "design").Names[0] != "" || crewByRoom(t, floor, "design").Names[0] == "" {
		t.Fatal("off-duty employee still seated or state mutated")
	}
	next := studioItem("new", "design", protocol.BotItemInProgress, "planning", "lead-new", 2)
	next.BotID = it.BotID
	if got := crewByRoom(t, officeAttendance(studioCrews(append(items, next), nil, "", "Mira", roomTitle), off), "design"); got.Names[0] == "" || got.Active != 0 {
		t.Fatal("new assignment did not restore lead")
	}
}

func TestOfficeInboxHidesRetriedFailuresOnly(t *testing.T) {
	a := studioItem("original", "ops", protocol.BotItemNeedsYou, "stopped", "", 1)
	b := studioItem("review", "launch", protocol.BotItemNeedsYou, "review", "", 2)
	c := studioItem("latest", "ops", protocol.BotItemInProgress, "building", "lead-latest", 3)
	c.Studio.Previous = a.ID
	summary := summarizeOffice([]protocol.BotItem{a, b, c}, nil, time.Now())
	if summary.running != 1 || summary.decisions != 1 || summary.blocked != 0 {
		t.Errorf("summary %+v", summary)
	}
}

func TestOfficeRosterAfterRetry(t *testing.T) {
	failed := studioItem("failed", "ops", protocol.BotItemNeedsYou, "stopped", "", 1)
	retry := studioItem("retry", "ops", protocol.BotItemClosed, "review", "", 2)
	retry.BotID = failed.BotID
	retry.Studio.Previous = failed.ID
	items := []protocol.BotItem{failed, retry}
	staff := officeRoster(items, nil)
	if len(staff) != 4 {
		t.Fatalf("retry changed the team size to %d", len(staff))
	}
	for _, person := range staff {
		if person.item.ID != retry.ID {
			t.Errorf("%s still points to %s after the retry was accepted", person.key, person.item.ID)
		}
	}
	if items[0].Studio.Phase != "stopped" || items[0].Status != protocol.BotItemNeedsYou {
		t.Fatal("building the roster changed the original failure")
	}
}

func TestStudioDepartmentAttendance(t *testing.T) {
	it := studioItem("a", "product", protocol.BotItemInProgress, "building", "h1-a", 1)
	m := it.Studio
	m.Delivery = true
	m.Steps = []protocol.StudioStep{{Room: "meeting", SessionID: "h1-a"}}
	m.Hires = m.Hires[:1]
	m.Hires[0].EmployeeID, m.Hires[0].Department = "ada", "design"
	staff := []protocol.StudioEmployee{{ID: it.BotID, Name: "Ken", Room: "product"}, {ID: "ada", Name: "Ada", Room: "design", Seat: 2, Look: 7}}
	items := []protocol.BotItem{it}
	check := func(scoped []protocol.BotItem, want string, seat int) {
		t.Helper()
		floor := officeStaffFloor(studioCrews(scoped, nil, "", "Mira", roomTitle), staff, items, scoped)
		found := 0
		for _, c := range floor {
			for n, id := range c.Employees {
				if id != "ada" {
					continue
				}
				found++
				if c.Room != want || n != seat || c.Names[n] != "Ada" || c.Looks[n] != 8 || (len(scoped) > 0 && c.Active != n) {
					t.Fatalf("incorrect employee placement: %+v", c)
				}
			}
		}
		if (want == "" && found != 0) || (want != "" && found != 1) {
			t.Fatalf("expected %q, found %d copies", want, found)
		}
	}
	check(items, "meeting", 1)
	m.Steps[0].Room = "design"
	check(items, "design", 2)
	check(nil, "", 0)
	items[0].Status = protocol.BotItemClosed
	check(nil, "design", 2)
	staff[1].OffDuty = true
	check(nil, "", 0)
}

func TestOfficeLeadBeforeRosterRefresh(t *testing.T) {
	it := studioItem("new-lead", "engineering", protocol.BotItemInProgress, "planning", "", 1)
	it.Studio.Lead = "Ken"
	items := []protocol.BotItem{it}
	base := studioCrews(items, nil, "", "Mira", roomTitle)
	if c := crewByRoom(t, base, "engineering"); c.Looks[0] != 8 {
		t.Fatalf("missing preview while loading roster: %v", c.Looks)
	}
	staff := []protocol.StudioEmployee{{ID: it.BotID, Name: "Ken", Room: "engineering", Look: 21}}
	if c := crewByRoom(t, officeStaffFloor(base, staff, items, items), "engineering"); c.Looks[0] != 22 {
		t.Fatalf("saved style lost: %v", c.Looks)
	}
}

func TestOfficePreviewDoesNotHireOrChangeFaces(t *testing.T) {
	empty := studioCrews(nil, nil, "", "Mira", roomTitle)
	original := *empty
	for i, r := range companydata.Rooms {
		if !r.Assignable() {
			continue
		}
		f := studio.Floor{Room: r.ID, Crews: empty}
		previewOfficeLead(&f, i, r.Name)
		it := studioItem("first", r.ID, protocol.BotItemInProgress, "planning", "", 1)
		it.Studio.Lead = r.Name
		c := crewByRoom(t, studioCrews([]protocol.BotItem{it}, nil, "", "Mira", roomTitle), r.ID)
		if f.Names[0] != r.Name || f.Crews[i].Headcount() != 0 || f.Crews[i].Looks[0] != c.Looks[0] || c.Looks[0] < 1 || c.Looks[0] > 24 {
			t.Errorf("%s preview %+v first assignment %+v", r.ID, f.Crews[i], c)
		}
		if *empty != original {
			t.Fatal("preview mutated the live roster")
		}
	}
}

func TestOfficeParallelPermission(t *testing.T) {
	it := studioItem("a", "product", protocol.BotItemInProgress, "building", "", 1)
	m := it.Studio
	m.Delivery = true
	m.Steps = []protocol.StudioStep{{Room: "design", Report: "done"}}
	m.Hires[1].EmployeeID = "worker"
	m.Tasks = []protocol.StudioTask{{Status: "running", SessionID: "other"}, {EmployeeID: "worker", SessionID: "task", Status: "running"}}
	items := []protocol.BotItem{it}
	staff := []protocol.StudioEmployee{{ID: "worker", Name: "Ada", Room: "engineering", Seat: 2}}
	flagged := officeAttention(items, []protocol.SessionSnapshot{{ID: "task", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "pending"}}}}, "review")
	if flagged[0].Status != protocol.BotItemNeedsYou || flagged[0].Studio.ActiveID != "task" || m.ActiveID != "" {
		t.Fatal("approval lost or source item changed")
	}
	floor := officeStaffFloor(studioCrews(flagged, nil, "", "Mira", roomTitle), staff, items, flagged)
	assignWorkloads(floor, staff, flagged)
	c := crewByRoom(t, floor, "engineering")
	if c.Workload.Running != 1 || c.Workload.Tasks != 1 || crewByRoom(t, floor, "product").Workload.Running != 1 {
		t.Fatal("parallel work attributed to the wrong desk")
	}
	assignWorkloads(floor, nil, nil)
	if crewByRoom(t, floor, "engineering").Workload.Tasks != 0 {
		t.Fatal("stale screen after changing project")
	}
	if c.Keys[2] != "task" || c.Job != it.ID || c.Report.Running != 2 {
		t.Fatal("desk did not route to task", c)
	}
}

func TestStudioStoreyBindings(t *testing.T) {
	old := companydata.OfficeFloors{Products: [protocol.StudioFloors]string{"main", "existing"}}
	for _, c := range []struct {
		ws    string
		upper bool
		level int
	}{{"main", false, 0}, {"existing", false, 1}, {"another", true, 1}, {"", false, 0}} {
		if got := old.LevelFor(protocol.BotItem{WorkspaceID: c.ws, Studio: &protocol.StudioMission{Upper: c.upper}}); got != c.level {
			t.Errorf("%s opened on level %d", c.ws, got)
		}
	}
	var people []protocol.StudioEmployee
	for level := range protocol.StudioFloors {
		people = append(people, protocol.StudioEmployee{ID: string(rune('a' + level)), Room: "design", Seat: 1, Level: level, Upper: level > 0})
	}
	for _, p := range people {
		got := FloorStaff(people, p.Level)
		if len(got) != 1 || got[0].ID != p.ID {
			t.Fatal(got)
		}
	}
}

func TestScopedWorkstation(t *testing.T) {
	it := studioItem("work", "engineering", protocol.BotItemInProgress, "building", "session", 1)
	it.Number = 41
	it.Studio.Tasks = []protocol.StudioTask{{Status: "running"}, {Status: "integrated"}, {Status: "blocked"}}
	code := 1
	it.Studio.Evidence = &protocol.StudioEvidence{Tree: "123456789", ExitCode: &code, Output: "failed", Diff: protocol.TurnDiffStat{Files: 2, Additions: 3, Deletions: 1}}
	var c studio.Crew
	seatCrew(&c, it)
	r := c.Report
	if r.Number != 41 || r.Running != 1 || r.Integrated != 1 || r.Blocked != 1 || r.Check != "EXIT 1" || r.Files != 2 || r.Added != 3 || r.Removed != 1 || r.Revision != "12345678" || r.Output[3] != "failed" {
		t.Fatal(r)
	}
	row := protocol.TimelineRow{Timestamp: it.CreatedAt, SessionID: "session", Item: protocol.TimelineItem{Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Output: "one\ntwo\nthree\nfour\nfive"}}}
	other, old, retired := row, row, row
	other.SessionID = "different"
	old.Timestamp = it.CreatedAt.Add(-time.Minute)
	retired.Retired = true
	applyScreenActivity(&r, it, []protocol.TimelineRow{other, old, retired})
	if r != c.Report {
		t.Fatal("unrelated output")
	}
	applyScreenActivity(&r, it, []protocol.TimelineRow{row})
	if r.Source != "TERMINAL" || r.Output[0] != "two" || r.Output[3] != "five" {
		t.Fatal(r)
	}
	row.Item.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, NewString: "return next"}
	applyScreenActivity(&r, it, []protocol.TimelineRow{row})
	if r.Source != "EDIT" || r.Output[3] != "return next" {
		t.Fatal(r)
	}
}

func TestLiveBoardSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 5, 0, 0, time.FixedZone("JST", 9*3600))
	run := studioItem("run", "engineering", protocol.BotItemInProgress, "building", "", 1)
	run.Studio.Upper = true
	failed := studioItem("failed", "product", protocol.BotItemNeedsYou, "stopped", "", 2)
	run.Studio.Previous = failed.ID
	check := studioItem("check", "product", protocol.BotItemNeedsYou, "review", "", 3)
	done := studioItem("done", "product", protocol.BotItemClosed, "review", "", 4)
	done.UpdatedAt = now.Add(-time.Minute).UTC()
	older := studioItem("older", "product", protocol.BotItemClosed, "review", "", 5)
	older.UpdatedAt = now.Add(-time.Hour)
	list := []protocol.BotItem{failed, run, check, older, done, {}}
	s := wallSnapshot(list, companydata.OfficeFloors{}, protocol.DefaultStudioProfile(), summarizeOffice(list, nil, now), now)
	if s.floor[1][4] != 1 || s.floor[0][3] != 1 || s.floor[0][2] != 0 || s.week[5] != 1 || s.week[6] != 1 || s.recent[0].ID != "done" {
		t.Fatalf("incorrect live summary %+v", s)
	}
	run.Status = protocol.BotItemClosed
	run.Studio.Phase = "review"
	run.UpdatedAt = now
	list[1] = run
	s = wallSnapshot(list, companydata.OfficeFloors{}, protocol.DefaultStudioProfile(), summarizeOffice(list, nil, now), now)
	if s.floor[1][4] != 0 || s.week[6] != 2 || s.recent[0].ID != "run" {
		t.Fatal("stale snapshot after completion")
	}
}

func TestWallFloorOccupancy(t *testing.T) {
	people := []protocol.StudioEmployee{{Level: 1, Room: "design", Seat: 0}, {Level: 1, Room: "design", Seat: 0}, {Level: 1, Room: "design", Seat: 1, OffDuty: true}, {Level: 2, Room: "lounge"}, {Level: 9, Room: "design"}}
	floors := wallOccupancy(people, protocol.DefaultStudioProfile())
	guest := wallOccupancy(append(people, protocol.StudioEmployee{Level: 1, Room: "design", Seat: 3}), protocol.DefaultStudioProfile())
	if guest[1].occupied != 2 || guest[1].capacity != floors[1].capacity+1 {
		t.Fatal("guest chair missing from occupancy")
	}
	for i, f := range floors {
		want := 0
		if i == 1 {
			want = 1
		}
		if f.capacity <= 0 || f.occupied != want {
			t.Fatalf("level %d: %+v", i, f)
		}
	}
}

// A small company counts only its active floors, and each room only its lead's seat and the specialist desks the company has.
func TestWallOccupancyFollowsProfile(t *testing.T) {
	p := protocol.DefaultStudioProfile()
	p.Floors, p.Hires = 3, 1
	people := []protocol.StudioEmployee{{Level: 1, Room: "design", Seat: 0}, {Level: 1, Room: "design", Seat: 1}, {Level: 4, Room: "design", Seat: 0}}
	desks := wallOccupancy(people, p)
	full := wallOccupancy(people, protocol.DefaultStudioProfile())
	for level, f := range desks {
		if level >= p.Floors {
			if f != (floorDesks{}) {
				t.Fatalf("hidden floor %dF counts %+v", level+1, f)
			}
			continue
		}
		want := 0
		for _, r := range companydata.Rooms {
			want += min(studio.DeskCapacity(level, r.ID, protocol.MaxStudioHires), 2)
		}
		if f.capacity != want || f.capacity > full[level].capacity {
			t.Fatalf("%dF capacity %d, want %d", level+1, f.capacity, want)
		}
	}
	if desks[1].occupied != 2 || full[4].occupied != 1 {
		t.Fatalf("occupancy %+v / %+v", desks, full)
	}
	s := wallSnapshot(nil, companydata.OfficeFloors{}, p, officeSummary{}, time.Now())
	if s.floors != 3 || s.kind != p.Kind {
		t.Fatalf("snapshot floors %d kind %q", s.floors, s.kind)
	}
}

func TestTowerEntrance(t *testing.T) {
	if easeTower(-1) != 0 || easeTower(0) != 0 || easeTower(1) != 1 || easeTower(2) != 1 {
		t.Fatal("entrance must hold before and after its interval")
	}
	for i := range 60 {
		if easeTower(float32(i)/60) > easeTower(float32(i+1)/60) {
			t.Fatal("entrance reversed")
		}
	}
}

func TestStudioCycleAccounting(t *testing.T) {
	it := studioItem("first", "design", protocol.BotItemClosed, "review", "", 1)
	start := it.CreatedAt
	it.Studio.StartedAt = &start
	it.UpdatedAt = start.Add(45 * time.Second)
	it.Studio.PriorUSD = 5
	it.Studio.Charges = []protocol.StudioCharge{{USD: 1.25}, {}}
	it.Studio.BudgetUSD = 6.25
	if !it.Studio.BudgetReached() {
		t.Fatal("missing carry")
	}
	var a studioAccounts
	a.record(it)
	it.Studio.Phase = "returned"
	a.record(it)
	if a.accepted != 1 || a.revisions != 1 || a.elapsed != 45*time.Second || a.unpriced != 2 || a.usd != 2.5 || a.turns != 4 {
		t.Fatalf("ledger: %+v", a)
	}
	it.Studio.Phase = "queue-error"
	it.Status = protocol.BotItemNeedsYou
	if companydata.OfficePriority(it) != 2 {
		t.Fatal("dispatch error not escalated")
	}
}

func TestNetworkRevisionsKeepHandoffOrder(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	stage := func(id, room, prev, phase string, n, age int) protocol.BotItem {
		it := studioItem(id, room, protocol.BotItemClosed, phase, "", age)
		it.Studio.Cycle, it.Studio.Stage, it.Studio.Previous = "game", n, prev
		it.Studio.Charges = []protocol.StudioCharge{{USD: 1}}
		return it
	}
	items := []protocol.BotItem{
		stage("product", "product", "", "review", 1, 1),
		stage("draft", "design", "product", "returned", 2, 2),
		stage("build", "engineering", "final", "review", 3, 3),
		stage("revision", "design", "draft", "returned", 2, 4),
		stage("final", "design", "revision", "review", 2, 5),
	}
	rows := networkRows(cx, items, func(string) string { return "project" }, func(id string, _ int) string { return id })
	if len(rows) != 3 || rows[1].id != "final" || rows[1].network[0] != "product" || rows[1].detail != "$3.000" || rows[2].network[0] != "design" {
		t.Fatalf("wrong handoff order, source or cost: %+v", rows)
	}
	if items[4].Studio.Previous != "revision" || len(items[4].Studio.Charges) != 1 {
		t.Fatal("modified stored revision")
	}
}

func TestCompanyApprovalsByStage(t *testing.T) {
	var list []protocol.BotItem
	for i, s := range protocol.StudioCycle {
		it := studioItem("test", s.Room, protocol.BotItemClosed, "review", "", i)
		it.Studio.Cycle, it.Studio.Stage, it.Studio.Level = "company", i, s.Level
		list = append(list, it)
	}
	last := protocol.StudioFinanceStage
	list[last].Studio.Cycle = "other"
	list[1].Status = protocol.BotItemInProgress
	list = append(list, list[0])
	got := projectProgress(list, list[0])
	if got.Progress() != fmt.Sprintf("%d / %d", last-1, last+1) || !got.Stages[4] || got.Stages[1] || !got.Stages[protocol.StudioOperationsStage] || got.Stages[last] {
		t.Fatal(got)
	}
}

// TestRoomLeadFollowsProfile: a room's lead takes the head name the owner set for the cycle stage seated there, the lobby greets visitors with the general manager, and a room no stage uses keeps its own lead.
func TestRoomLeadFollowsProfile(t *testing.T) {
	room := func(id string) companydata.StudioRoom {
		t.Helper()
		i := slices.IndexFunc(companydata.Rooms, func(r companydata.StudioRoom) bool { return r.ID == id })
		if i < 0 {
			t.Fatalf("no room %s", id)
		}
		return companydata.Rooms[i]
	}
	p := protocol.DefaultStudioProfile()
	p.Leads[0], p.Leads[1], p.Leads[2], p.Leads[4] = "Hana", "Aki", "Yui", "Rei"
	for _, c := range []struct {
		room  string
		level int
		want  string
	}{{"lobby", 2, "Hana"}, {"meeting", 0, "Hana"}, {"product", 1, "Aki"}, {"product", 4, "Rei"}, {"design", 3, "Yui"}, {"design", 0, "Luna"}, {"marketing", 2, "Luna"}} {
		if got := roomLead(p, room(c.room), c.level); got != c.want {
			t.Fatalf("%s on %dF: %q, want %q", c.room, c.level+1, got, c.want)
		}
	}
	// On one floor every stage sits on 1F, and the earlier of two stages sharing a room names its lead.
	p.Floors = 1
	if got := roomLead(p, room("design"), 0); got != "Yui" {
		t.Fatalf("design on a one-floor company: %q", got)
	}
	if got := roomLead(p, room("product"), 0); got != "Aki" {
		t.Fatalf("product on a one-floor company: %q", got)
	}
	if c := crewByRoom(t, studioCrews(nil, nil, "", "Hana", roomTitle), "lobby"); c.Names[0] != "Hana" || c.Phase != "reception" {
		t.Fatalf("reception %+v", c)
	}
}
