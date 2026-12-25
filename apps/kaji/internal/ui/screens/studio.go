package screens

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// studioSwarmLead stands for AGY's own swarm where a lead is picked.
const studioSwarmLead = "agy-swarm"

type roomKind int

const (
	roomStage  roomKind = iota // one milestone of the product pipeline
	roomDesk                   // a department that takes assignments outside the pipeline
	roomLobby                  // reception: an overview of every department
	roomLounge                 // resting staff; takes no assignments
)

type studioRoom struct {
	id, name     string
	title, pitch func(*core.Scope) string
	icon         func() *core.SVG
	kind         roomKind
}

func (r studioRoom) assignable() bool { return r.kind == roomStage || r.kind == roomDesk }

// roomLead names the head of room r on floor level in company p: the general manager at reception, the configured head of the first cycle stage seated in the room on that floor, and the room's own lead name in a room no stage uses there.
func roomLead(p protocol.StudioProfile, r studioRoom, level int) string {
	if r.kind == roomLobby {
		return p.Lead(0)
	}
	for i, stage := range protocol.StudioCycle {
		if stage.Room == r.id && p.StageLevel(i) == level {
			return p.Lead(i)
		}
	}
	return r.name
}

var rooms = []studioRoom{
	{"lobby", "Mira", locales.StudioLobby, locales.StudioWelcome, lucide.ConciergeBell, roomLobby},
	{"product", "Mira", locales.StudioProduct, locales.StudioPitch, lucide.NotebookPen, roomStage},
	{"design", "Luna", locales.StudioDesign, locales.StudioSketch, lucide.Palette, roomStage},
	{"engineering", "Ken", locales.StudioEngineering, locales.StudioBuild, lucide.Hammer, roomStage},
	{"launch", "Luna", locales.StudioLaunch, locales.StudioShip, lucide.Rocket, roomStage},
	{"data", "Ken", locales.StudioData, locales.StudioMeasure, lucide.ChartLine, roomDesk},
	{"marketing", "Luna", locales.StudioMarketing, locales.StudioPromote, lucide.Megaphone, roomDesk},
	{"support", "Mira", locales.StudioSupport, locales.StudioHelp, lucide.Headset, roomDesk},
	{"ops", "Ken", locales.StudioOps, locales.StudioRun, lucide.Server, roomDesk},
	{"security", "Luna", locales.StudioSecurity, locales.StudioGuard, lucide.ShieldCheck, roomDesk},
	{"meeting", "Mira", locales.StudioMeeting, locales.StudioAgenda, lucide.Presentation, roomDesk},
	{"lounge", "Ken", locales.StudioLounge, locales.StudioRest, lucide.Coffee, roomLounge},
}

// Room IDs remain stable across project history. Floor-specific names and responsibilities follow the same IDs as the scene.
var levelLabels = [protocol.StudioFloors][13]func(*core.Scope) string{
	{locales.StudioGround},
	{locales.StudioLevel2Title, locales.StudioLevel2Lobby, locales.StudioLevel2Product, locales.StudioLevel2Design, locales.StudioLevel2Engineering, locales.StudioLevel2Launch, locales.StudioLevel2Data, locales.StudioLevel2Marketing, locales.StudioLevel2Support, locales.StudioLevel2Ops, locales.StudioLevel2Security, locales.StudioLevel2Meeting, locales.StudioLevel2Lounge},
	{locales.StudioLevel3Title, locales.StudioLevel3Lobby, locales.StudioLevel3Product, locales.StudioLevel3Design, locales.StudioLevel3Engineering, locales.StudioLevel3Launch, locales.StudioLevel3Data, locales.StudioLevel3Marketing, locales.StudioLevel3Support, locales.StudioLevel3Ops, locales.StudioLevel3Security, locales.StudioLevel3Meeting, locales.StudioLevel3Lounge},
	{locales.StudioLevel4Title, locales.StudioLevel4Lobby, locales.StudioLevel4Product, locales.StudioLevel4Design, locales.StudioLevel4Engineering, locales.StudioLevel4Launch, locales.StudioLevel4Data, locales.StudioLevel4Marketing, locales.StudioLevel4Support, locales.StudioLevel4Ops, locales.StudioLevel4Security, locales.StudioLevel4Meeting, locales.StudioLevel4Lounge},
	{locales.StudioLevel5Title, locales.StudioLevel5Lobby, locales.StudioLevel5Product, locales.StudioLevel5Design, locales.StudioLevel5Engineering, locales.StudioLevel5Launch, locales.StudioLevel5Data, locales.StudioLevel5Marketing, locales.StudioLevel5Support, locales.StudioLevel5Ops, locales.StudioLevel5Security, locales.StudioLevel5Meeting, locales.StudioLevel5Lounge},
}

// kilnRoom reports whether a room of a company type offers the kiln 3D modelling tool. A game studio and a content studio model in 3D: characters, showcase pieces and sets on the 1F, 2F and 4F design floors and environments or sets in the 4F engineering room. A design agency models only in its 4F "3D and packaging" room, and a software company makes no 3D assets, so it never offers the tool. An unknown type reads as a game studio.
func kilnRoom(kind, room string, level int) bool {
	switch kind {
	case protocol.StudioKindSoftware:
		return false
	case protocol.StudioKindAgency:
		return level == 3 && room == "engineering"
	}
	return room == "design" && (level == 0 || level == 1 || level == 3) || level == 3 && room == "engineering"
}

var departmentPitches = [protocol.StudioFloors][12]func(*core.Scope) string{
	{},
	{locales.StudioLevel2LobbyPitch, locales.StudioLevel2ProductPitch, locales.StudioLevel2DesignPitch, locales.StudioLevel2EngineeringPitch, locales.StudioLevel2LaunchPitch, locales.StudioLevel2DataPitch, locales.StudioLevel2MarketingPitch, locales.StudioLevel2SupportPitch, locales.StudioLevel2OpsPitch, locales.StudioLevel2SecurityPitch, locales.StudioLevel2MeetingPitch, locales.StudioLevel2LoungePitch},
	{locales.StudioLevel3LobbyPitch, locales.StudioLevel3ProductPitch, locales.StudioLevel3DesignPitch, locales.StudioLevel3EngineeringPitch, locales.StudioLevel3LaunchPitch, locales.StudioLevel3DataPitch, locales.StudioLevel3MarketingPitch, locales.StudioLevel3SupportPitch, locales.StudioLevel3OpsPitch, locales.StudioLevel3SecurityPitch, locales.StudioLevel3MeetingPitch, locales.StudioLevel3LoungePitch},
	{locales.StudioLevel4LobbyPitch, locales.StudioLevel4ProductPitch, locales.StudioLevel4DesignPitch, locales.StudioLevel4EngineeringPitch, locales.StudioLevel4LaunchPitch, locales.StudioLevel4DataPitch, locales.StudioLevel4MarketingPitch, locales.StudioLevel4SupportPitch, locales.StudioLevel4OpsPitch, locales.StudioLevel4SecurityPitch, locales.StudioLevel4MeetingPitch, locales.StudioLevel4LoungePitch},
	{locales.StudioLevel5LobbyPitch, locales.StudioLevel5ProductPitch, locales.StudioLevel5DesignPitch, locales.StudioLevel5EngineeringPitch, locales.StudioLevel5LaunchPitch, locales.StudioLevel5DataPitch, locales.StudioLevel5MarketingPitch, locales.StudioLevel5SupportPitch, locales.StudioLevel5OpsPitch, locales.StudioLevel5SecurityPitch, locales.StudioLevel5MeetingPitch, locales.StudioLevel5LoungePitch},
}

func floorRoom(r studioRoom, level int) studioRoom {
	if level > 0 && level < len(levelLabels) {
		for i, base := range rooms {
			if base.id == r.id {
				r.title, r.pitch = levelLabels[level][i+1], departmentPitches[level][i]
				break
			}
		}
		return r
	}
	switch r.id {
	case "lobby":
		r.title = locales.StudioWelcomeDesk
	case "product":
		r.title, r.pitch = locales.StudioShowroom, locales.StudioShowcase
	case "design":
		r.title, r.pitch = locales.StudioGalleryHall, locales.StudioCurate
	case "engineering":
		r.title, r.pitch = locales.StudioDemoLab, locales.StudioPrototype
	case "meeting":
		r.title, r.pitch = locales.StudioBusiness, locales.StudioExecutivePitch
	case "support":
		r.title, r.pitch = locales.StudioRecruitment, locales.StudioRecruitmentPitch
	case "ops":
		r.title, r.pitch = locales.StudioAdministration, locales.StudioAdministrationPitch
	case "data":
		r.title, r.pitch = locales.StudioAccounts, locales.StudioAccountsPitch
	case "lounge":
		r.title = locales.StudioCoffee
	}
	return r
}

func floorStaff(staff []protocol.StudioEmployee, level int) []protocol.StudioEmployee {
	return slices.DeleteFunc(slices.Clone(staff), func(p protocol.StudioEmployee) bool { return p.Level != level })
}

func stationIcon(r studioRoom, kind func() string, level func() int, size core.Points, tint func() core.Color) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return theme.Icon(studio.StationIcon(kind(), r.id, level()), size, tint)
	})
}

func StudioScreen(cx *core.Scope, app *state.AppState, leave func()) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		app.ActiveHostID.Get()
		return core.Untracked(cx, func() core.Node { return studioGame(cx, app, nil, leave) })
	})
}

func studioPhase(cx *core.Scope, it protocol.BotItem) string {
	if it.Status == protocol.BotItemClosed && it.Studio != nil && it.Studio.Phase == "review" {
		return locales.StudioAccepted(cx)
	}
	if it.Studio == nil {
		return ""
	}
	switch it.Studio.Phase {
	case "queued":
		if it.Studio.Priority == 2 {
			return locales.StudioPoolRush(cx)
		}
		return locales.StudioPoolWaiting(cx)
	case "held":
		return locales.StudioPoolHeld(cx)
	case "cancelled":
		return locales.StudioPoolDrop(cx)
	case "queue-error":
		return locales.StudioPoolIssue(cx)
	}
	if it.Status == protocol.BotItemNeedsYou && it.Studio.Phase != "stopped" && it.Studio.Phase != "review" {
		return locales.StudioApprovals(cx)
	}
	if it.Status == protocol.BotItemWaiting || it.Status == protocol.BotItemPlanned {
		return locales.StudioIdle(cx)
	}
	switch it.Studio.Phase {
	case "returned":
		return locales.StudioReturned(cx)
	case "meeting":
		return locales.StudioMeeting(cx)
	case "planning":
		return locales.StudioPlanning(cx)
	case "building":
		return locales.StudioWorking(cx)
	case "checking":
		return locales.StudioChecking(cx)
	case "reviewing":
		return locales.StudioReviewing(cx)
	case "review":
		return locales.StudioReview(cx)
	}
	return locales.StudioStopped(cx)
}

// studioGame is the company's office. With out it builds no scene: it fills out with what the phone's pages of the company read and do.
func studioGame(cx *core.Scope, app *state.AppState, out *PhoneStudio, leave func()) core.Node {
	terminal := out != nil
	var game *state.StudioState
	if terminal {
		game = app.Shell.StudioFor(cx)
	} else {
		cx.SetSubtreeAppearance(core.AppearanceDark)
		cx.SetTheme(theme.CampusTheme(""))
		game = state.NewStudio(cx, app)
	}
	// The host's company names the rooms and sets how many floors, desks and default seats the office offers.
	company := game.Profile.Get
	kind := func() string { return company().Kind }
	floors := func() int { return max(1, min(company().Floors, protocol.StudioFloors)) }
	house := core.NewPersisted(cx, "kaji.studio.floors."+app.ActiveHostID.Get(), officeFloors{}, core.PersistOptions{})
	floorIndex := core.NewSignal(cx, 0)
	exitWalk := core.NewSignal(cx, 0)
	// A company that drops floors moves the view to its top floor.
	cx.Effect(func() {
		if top := floors() - 1; floorIndex.Get() > top {
			cx.Untrack(func() { floorIndex.Set(top) })
		}
	})
	upper := func() bool { return floorIndex.Get() > 0 }
	staffHere := func() []protocol.StudioEmployee {
		return floorStaff(game.Staff.Get(), floorIndex.Get())
	}
	roomName := func(id string, level int) string {
		for _, r := range rooms {
			if r.id == id {
				return studioFloorRoom(kind(), r, level).title(cx)
			}
		}
		return id
	}
	shifts := core.NewPersisted(cx, "kaji.studio.shifts."+app.ActiveHostID.Get(), map[string]string{}, core.PersistOptions{})
	pinFloor := func(ws string) {
		if terminal {
			return
		}
		prefs := house.GetUntracked()
		for j, assigned := range prefs.Products {
			if ws != "" && j != floorIndex.Get() && ws == assigned {
				prefs.Products[j] = ""
			}
		}
		if prefs.Products[floorIndex.Get()] != ws {
			prefs.Products[floorIndex.Get()] = ws
			if err := house.Set(prefs); err != nil {
				app.NotifyError(err.Error())
			}
		}
	}
	colors := ui.ColorsOf(cx)
	room := core.NewSignal(cx, 0)
	menu := core.NewSignal(cx, false)
	firstPerson := core.NewSignal(cx, false)
	controlRoom := core.NewSignal(cx, false)
	controlSelectedID := core.NewSignal(cx, "")
	if terminal {
		// The phone opens an employee as a page, which back closes.
		controlSelectedID = app.Shell.StaffID
	}
	controlFocusRoom := core.NewSignal(cx, "")
	controlFocusSeat := core.NewSignal(cx, -1)
	controlBeams := core.NewSignalFunc(cx, []studio.CommandBeam(nil), func(a, b []studio.CommandBeam) bool { return false })
	emitBeam := func(fromRoom, toRoom string, toSeat int, beamKind string) {
		if toRoom == "" {
			return
		}
		list := slices.Clone(controlBeams.GetUntracked())
		if len(list) >= 24 {
			list = list[len(list)-23:]
		}
		list = append(list, studio.CommandBeam{
			ID:       newBeamID(),
			FromRoom: fromRoom,
			ToRoom:   toRoom,
			ToSeat:   toSeat,
			Kind:     beamKind,
			Duration: 3.0,
		})
		controlBeams.Set(list)
	}
	toggleCamera := func() {
		if !menu.Get() && !controlRoom.Get() {
			firstPerson.Set(!firstPerson.Get())
		}
	}
	const (
		department = iota
		profile
		directory
		board
		inbox
		executive
		people
		personnel
		liftPanel
		libraryPanel
		operationsPanel
		googlePanel
		kilnPanel
		liveBoard
	)
	liftCar := core.NewSignal(cx, 0)
	const (
		boarding = iota
		inCar
		departing
		leaving
	)
	liftPhase := core.NewSignal(cx, boarding)
	panelMode := core.NewSignal(cx, department)
	var rendered uint64
	employee := core.NewSignal(cx, protocol.StudioEmployee{})
	record := func(id string) (protocol.StudioEmployee, bool) {
		for _, p := range game.Staff.Get() {
			if p.ID == id {
				return p, true
			}
		}
		return protocol.StudioEmployee{}, false
	}
	roomTitleFor := func(id string) string {
		for _, r := range rooms {
			if r.id == id {
				return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx)
			}
		}
		return id
	}
	departmentView := func() { panelMode.Set(department) }
	openPanel := func(mode int) {
		if menu.Get() && panelMode.Get() == liftPanel {
			return
		}
		if mode == liftPanel {
			liftPhase.Set(boarding)
		}
		panelMode.Set(mode)
		menu.Set(true)
	}
	selected := core.NewSignal(cx, 0)
	lead := core.NewSignal(cx, "demo")
	project := core.NewSignal(cx, "")
	type draftKey struct {
		workspace, project, room string
		floor                    int
	}
	type assignmentDraft struct {
		brief, criteria, check, designCheck, qualityCheck *core.Signal[string]
		planID                                            string
	}
	plans := core.NewPersisted(cx, "kaji.studio.plans."+app.ActiveHostID.Get(), []studioPlan{}, core.PersistOptions{})
	storePlans := func(list []studioPlan) bool {
		if err := plans.Set(list); err != nil {
			app.NotifyError(err.Error())
			return false
		}
		return true
	}
	drafts := map[draftKey]*assignmentDraft{}
	feedback := map[string]*core.Signal[string]{}
	revising := core.NewSignal(cx, "")
	expanded := core.NewSignal(cx, "")
	// seats is the team size picked for the next commission; zero follows the company's default team size.
	seats := core.NewSignal(cx, 0)
	seatCount := func() int {
		if n := seats.Get(); n > 0 {
			return min(n, company().Hires)
		}
		return company().Seats
	}
	native := core.NewSignal(cx, false)
	kickoff := core.NewSignal(cx, false)
	budgetText := core.NewSignal(cx, "")
	quotaText := core.NewSignal(cx, "")
	raiseText := core.NewSignal(cx, "")
	raiseTurns := core.NewSignal(cx, "")
	manageKey := core.NewSignal(cx, "")
	editGroup := core.NewSignal(cx, "")
	editRole := core.NewSignal(cx, "")
	editTitle := core.NewSignal(cx, "")
	editDeps := core.NewSignal(cx, "")
	editCap := core.NewSignal(cx, "")
	confirmEdit := core.NewSignal(cx, "")
	budget := func(raw string) float64 {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return 0
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return -1
		}
		return v
	}
	// count parses an optional whole number; -1 marks invalid input.
	count := func(raw string, limit int) int {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return 0
		}
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > limit {
			return -1
		}
		return v
	}
	swarmDefaults := [2]int{game.Profile.GetUntracked().SwarmMembers, game.Profile.GetUntracked().SwarmParallel}
	memberText := core.NewSignal(cx, strconv.Itoa(swarmDefaults[0]))
	parallelText := core.NewSignal(cx, strconv.Itoa(swarmDefaults[1]))
	// The swarm fields follow the company's defaults until the player types their own numbers.
	cx.Effect(func() {
		p := company()
		cx.Untrack(func() {
			if memberText.Get() == strconv.Itoa(swarmDefaults[0]) {
				memberText.Set(strconv.Itoa(p.SwarmMembers))
			}
			if parallelText.Get() == strconv.Itoa(swarmDefaults[1]) {
				parallelText.Set(strconv.Itoa(p.SwarmParallel))
			}
			swarmDefaults = [2]int{p.SwarmMembers, p.SwarmParallel}
		})
	})
	members := func() int { n, _ := strconv.Atoi(strings.TrimSpace(memberText.Get())); return n }
	parallel := func() int { n, _ := strconv.Atoi(strings.TrimSpace(parallelText.Get())); return n }
	invalidLimits := func() bool {
		_, err := protocol.StudioQuotas(quotaText.Get(), members())
		return err != nil || !protocol.ValidStudioBudget(budget(budgetText.Get()))
	}
	invalidSwarm := func() bool {
		return native.Get() && (members() < 2 || members() > protocol.MaxSwarmMembers || parallel() < 1 || parallel() > members() || invalidLimits())
	}
	milestone := core.NewSignal(cx, "")
	section := core.NewSignal(cx, "")
	taskOpen := core.NewSignal(cx, "")
	startBrief := func() { section.Set(""); selected.Set(0); milestone.Set("") }
	compose := startBrief
	baseID := core.NewSignal(cx, "")

	currentRoom := func() studioRoom { return studioFloorRoom(kind(), rooms[room.Get()], floorIndex.Get()) }
	items := core.NewMemoFunc(cx, func() []protocol.BotItem {
		return officeAttention(withStudioFixture(game.Items()), app.Sessions.Get(), locales.StudioApprovals(cx))
	}, func(a, b []protocol.BotItem) bool { return false }).Get
	find := func(id string) protocol.BotItem {
		for _, it := range items() {
			if it.ID == id {
				return it
			}
		}
		return protocol.BotItem{}
	}
	// Keep the mounted controls when a different session or milestone refreshes during a press.
	current := core.NewMemoFunc(cx, func() protocol.BotItem { return find(milestone.Get()) }, func(a, b protocol.BotItem) bool {
		return reflect.DeepEqual(a, b)
	}).Get
	wingIndex := core.NewSignal(cx, -1)
	overview := core.NewSignal(cx, false)
	wingRoom := core.NewSignal(cx, 0)
	wingMember := core.NewSignal(cx, -1)
	wings := core.NewMemoFunc(cx, func() []swarmWing { return swarmWings(current().Studio, company().Hires) }, func(a, b []swarmWing) bool { return reflect.DeepEqual(a, b) }).Get
	inWing := func() bool { return wingIndex.Get() >= 0 && wingIndex.Get() < len(wings()) }
	enterWing := func(index int) {
		if index < 0 || index >= len(wings()) {
			return
		}
		overview.Set(len(wings()[index]) > 4)
		wingRoom.Set(wings()[index][0].room)
		wingMember.Set(-1)
		wingIndex.Set(index)
		menu.Set(false)
	}
	leaveWing := func() {
		wingIndex.Set(-1)
		selected.Set(0)
		section.Set("tasks")
		openPanel(department)
	}
	enterControlRoom := func() {
		menu.Set(false)
		firstPerson.Set(false)
		if inWing() {
			wingIndex.Set(-1)
		}
		controlRoom.Set(true)
	}
	exitControlRoom := func() {
		controlRoom.Set(false)
		controlSelectedID.Set("")
		controlFocusRoom.Set("")
		controlFocusSeat.Set(-1)
	}
	toggleControlRoom := func() {
		if controlRoom.GetUntracked() {
			exitControlRoom()
		} else {
			enterControlRoom()
		}
	}
	if !terminal {
		cx.OnKeyWith("c", core.KeyOptions{When: core.KeyNotEditing}, func() {
			if !inWing() {
				toggleControlRoom()
			}
		})
	}
	// A draft stays with the selected product and department even when an inbox item interrupts it.
	draft := func() *assignmentDraft {
		key := draftKey{find(baseID.Get()).WorkspaceID, project.Get(), currentRoom().id, floorIndex.Get()}
		if drafts[key] == nil {
			drafts[key] = &assignmentDraft{qualityCheck: core.NewSignal(cx, ""), designCheck: core.NewSignal(cx, ""), check: core.NewSignal(cx, ""), brief: core.NewSignal(cx, ""), criteria: core.NewSignal(cx, "")}
		}
		return drafts[key]
	}
	brief := func() string { return draft().brief.Get() }
	criteria := func() string { return draft().criteria.Get() }
	check := func() string { return draft().check.Get() }
	qualityCheck := func() string { return draft().qualityCheck.Get() }
	designCheck := func() string { return draft().designCheck.Get() }
	hasDraft := func() bool {
		return brief() != "" || criteria() != "" || check() != "" || designCheck() != "" || qualityCheck() != ""
	}
	// Looking at a room must not rewind the handoff to the next team.
	latest := func(workspace string) protocol.BotItem {
		var last protocol.BotItem
		for _, it := range items() {
			if workspace != "" && it.WorkspaceID == workspace && (last.ID == "" || it.CreatedAt.After(last.CreatedAt)) {
				last = it
			}
		}
		return last
	}
	scoped := func() []protocol.BotItem {
		base := find(baseID.Get())
		if base.WorkspaceID == "" {
			return nil
		}
		return officeItems(items(), base.WorkspaceID)
	}
	floorItems := func() []protocol.BotItem {
		prefs, level := house.Get(), floorIndex.Get()
		return slices.DeleteFunc(scoped(), func(it protocol.BotItem) bool { return prefs.levelFor(it) != level })
	}
	desksForScope := func() map[string]protocol.BotItem { return officeDesks(floorItems()) }
	choseRoom := false
	chooseRoom := func(i int) {
		native.Set(false)
		section.Set("")
		choseRoom = true
		selected.Set(0)
		room.Set(i)
		base := find(baseID.Get())
		last := desksForScope()[rooms[i].id]
		milestone.Set(last.ID)
		if last.ID != "" {
			lead.Set(last.BotID)
			return
		}
		if base.Studio != nil && base.Studio.Provider != "demo" {
			lead.Set(base.BotID)
		} else if base.ID != "" {
			lead.Set("demo")
		}
	}
	show := func(item protocol.BotItem) {
		section.Set("")
		if item.Studio == nil {
			return
		}
		for i, r := range rooms {
			if item.Studio.Room == r.id {
				room.Set(i)
			}
		}
		// A project restored during transit must not unmount the lift before the rider exits.
		if !menu.Get() || panelMode.Get() != liftPanel {
			departmentView()
		}
		floorIndex.Set(min(house.GetUntracked().levelFor(item), floors()-1))
		pinFloor(item.WorkspaceID)
		if item.WorkspaceID == "" {
			baseID.Set(item.ID)
		} else {
			baseID.Set(latest(item.WorkspaceID).ID)
		}
		milestone.Set(item.ID)
		project.Set(item.Studio.ProjectID)
		lead.Set(item.BotID)
		selected.Set(0)
	}
	// ordering is on while the phone's Compose page writes an order. reveal opens the mission's own page there; the office shows it at its desk.
	ordering := core.NewSignal(cx, false)
	reveal := show
	if terminal {
		reveal = func(item protocol.BotItem) {
			if item.Studio == nil {
				return
			}
			show(item)
			ordering.Set(false)
			app.Shell.OpenStudioOrder(item.ID)
		}
		compose = func() { startBrief(); ordering.Set(true) }
	}
	// Follow new commissions from another client on this computer without
	// interrupting a draft or jumping rooms on ordinary progress events.
	var newest string
	cx.Effect(func() {
		list := items()
		list = slices.DeleteFunc(slices.Clone(list), func(it protocol.BotItem) bool { return it.WorkspaceID == "" })
		if len(list) == 0 {
			return
		}
		recent := list[0]
		for _, it := range list[1:] {
			if it.CreatedAt.After(recent.CreatedAt) {
				recent = it
			}
		}
		if recent.ID == newest {
			return
		}
		// Opening a dialogue before the host's first snapshot arrives should
		// still restore the current team, unless the player picked another room.
		restore := newest == "" && !choseRoom
		newest = recent.ID
		cx.Untrack(func() {
			if menu.Get() && panelMode.Get() == liveBoard {
				return
			}
			// An open page of the phone's orders stays put when another client orders something.
			if terminal && (ordering.Get() || app.Shell.StudioOrder.Get() != "") {
				return
			}
			if (restore || terminal || (!menu.Get() && recent.WorkspaceID == find(baseID.Get()).WorkspaceID)) && !hasDraft() && revising.Get() == "" && !game.Busy.Get() {
				if restore && !terminal {
					prefs := house.GetUntracked()
					if saved := latest(prefs.Products[0]); saved.ID != "" {
						recent = saved
					}
				}
				show(recent)
			}
		})
	})
	const swarmLead = studioSwarmLead
	swarmSelected := func() bool { return lead.Get() == swarmLead }
	swarmReady := func() bool {
		return slices.ContainsFunc(app.Providers.Get(), func(p protocol.ProviderSnapshotEntry) bool {
			return p.Provider == "antigravity" && p.Enabled && p.Status == protocol.ProviderStatusReady
		})
	}
	leadName := func() string { return roomLead(company(), currentRoom(), floorIndex.Get()) }
	candidate := func() protocol.Bot {
		if swarmSelected() {
			name := "AGY · " + leadName()
			for _, b := range app.Bots.Bots.Get() {
				if b.Provider == "antigravity" && b.Name == name && b.Purpose == currentRoom().title(cx) {
					return b
				}
			}
			return protocol.Bot{Name: name, Provider: "antigravity", Model: "default"}
		}
		if id := lead.Get(); id != "demo" && id != "new" {
			for _, b := range app.Bots.Bots.Get() {
				if b.ID == id {
					return b
				}
			}
			name := id
			if m := current().Studio; m != nil {
				name = m.Lead
			}
			return protocol.Bot{ID: id, Name: name, Paused: true}
		}
		if lead.Get() == "demo" {
			for _, p := range game.Staff.Get() {
				if p.Level == floorIndex.Get() && p.Room == currentRoom().id && p.Seat == 0 {
					for _, b := range app.Bots.Bots.Get() {
						if b.ID == p.ID && b.Provider == "demo" {
							return b
						}
					}
				}
			}
		}
		b := protocol.Bot{Name: leadName(), Provider: "demo", Model: "kaji-fast"}
		if lead.Get() == "new" {
			cfg := app.Home.Config.Get()
			b.Provider = cfg.Provider
			b.Model = cfg.Model
		}
		return b
	}
	xp := func() int {
		total := 0
		for _, it := range items() {
			if it.Status == protocol.BotItemClosed && it.Studio.Phase == "review" {
				total += 100 + 25*len(it.Studio.Hires)
			}
		}
		return total
	}
	progress := func() studio.Floor { return projectProgress(items(), find(baseID.Get())) }
	departmentDone := func(i int) bool {
		report := progress()
		if report.Company {
			for j, s := range protocol.StudioCycle {
				if company().StageLevel(j) == floorIndex.Get() && s.Room == rooms[i].id {
					return report.Stages[j]
				}
			}
			return false
		}
		return officeMilestones(floorItems(), find(baseID.Get()).WorkspaceID)[i]
	}
	roster := func() []protocol.Bot { return withStudioFixtureBots(app.Bots.SortedBots()) }
	resting := func() []protocol.Bot {
		if upper() {
			return nil
		}
		claimed := map[string]bool{}
		for _, p := range game.Staff.Get() {
			claimed[p.ID] = true
		}
		for _, it := range officeQueue(officeItems(items(), "")) {
			claimed[it.BotID] = true
		}
		for _, it := range desksForScope() {
			claimed[it.BotID] = true
		}
		var idle []protocol.Bot
		for _, b := range roster() {
			if !claimed[b.ID] {
				idle = append(idle, b)
			}
		}
		return idle
	}
	visibleWork := func() []protocol.BotItem {
		list := officeItems(items(), "")
		return slices.DeleteFunc(list, func(it protocol.BotItem) bool {
			return it.WorkspaceID == "" || house.Get().levelFor(it) != floorIndex.Get() || it.Status == protocol.BotItemClosed
		})
	}
	crews := crewMemo(cx, visibleWork, resting, func() string { return "" }, func() string { return company().Lead(0) }, func(r studioRoom) string { return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx) })
	present := core.NewMemoFunc(cx, func() *[12]studio.Crew {
		base := officeAttendance(crews.Get(), shifts.Get())
		if upper() {
			copy := *base
			copy[0].Names = [4]string{}
			copy[0].Phase = ""
			base = &copy
		}
		staff, list := staffHere(), visibleWork()
		floor := *officeStaffFloor(base, staff, items(), list)
		assignWorkloads(&floor, staff, list)
		enrichFloorStatuses(&floor, items(), app.Sessions.Get(), time.Now())
		return &floor
	}, func(a, b *[12]studio.Crew) bool { return *a == *b })
	crewOf := func(i int) studio.Crew { return present.Get()[i] }
	linking := core.NewSignal(cx, false)
	collapsed := core.NewSignal(cx, false)
	executiveTitle := func(level int) string {
		if level > 0 {
			return studioLevelLabels(kind())[level][0](cx)
		}
		return locales.StudioCEO(cx)
	}
	floor := core.NewMemo(cx, func() studio.Floor {
		if inWing() {
			it := current()
			idx := it.Studio.Level
			crews := wingCrews(it, wings()[wingIndex.Get()], func(r studioRoom) string { return studioFloorRoom(kind(), r, idx).title(cx) })
			c := crews[wingRoom.Get()]
			prefs := house.Get()
			return studio.Floor{Kind: kind(), Floors: floors(), Hires: company().Hires, Hints: aimHints(cx), SeatLabels: seatLabels(cx), Wing: wingIndex.Get() + 1, WingOverview: overview.Get(), Office: true, Explore: true, Level: idx, Upper: idx > 0, FirstPerson: firstPerson.Get(), Finish: prefs.Finish[idx], Furniture: prefs.Furniture[idx], Evening: prefs.Evening[idx], HidePlants: prefs.HidePlants[idx], Room: c.Room, Names: c.Names, Active: c.Active, Selected: max(0, c.Active), Crews: crews, Product: it.WorkspaceID, Board: locales.StudioNativeBoard(cx), Executive: executiveTitle(idx)}
		}
		c := crewOf(room.Get())
		focus := selected.Get()
		if menu.Get() && panelMode.Get() == personnel && employee.Get().ID != "" {
			focus = slices.Index(c.Employees[:], employee.Get().ID)
		}
		if menu.Get() && panelMode.Get() == profile {
			key := current().StudioEmployeeID(focus)
			if key != "" {
				focus = slices.Index(c.Employees[:], key)
			}
		}
		report := progress()
		prefs := house.Get()
		idx := floorIndex.Get()
		f := studio.Floor{Walk: exitWalk.Get(), Kind: kind(), Floors: floors(), Hires: company().Hires, Hints: aimHints(cx), SeatLabels: seatLabels(cx), FirstPerson: firstPerson.Get(), Finish: prefs.Finish[idx], Furniture: prefs.Furniture[idx], HidePlants: prefs.HidePlants[idx], Product: find(baseID.Get()).WorkspaceID, Evening: house.Get().Evening[floorIndex.Get()], Level: idx, Upper: idx > 0, Room: c.Room, Selected: max(0, focus), Active: c.Active, Names: c.Names, Menu: menu.Get(), Closeup: menu.Get() && (panelMode.Get() == profile || panelMode.Get() == personnel && employee.Get().ID != "") && focus >= 0, Office: true, Crews: present.Get(), Explore: true, Board: locales.StudioBoard(cx) + "  " + report.Progress(), Executive: executiveTitle(idx), ControlRoom: controlRoom.Get(), FocusRoom: controlFocusRoom.Get(), FocusSeat: controlFocusSeat.Get(), SelectedEmployee: controlSelectedID.Get(), CommandBeams: studio.NewCommandBeams(controlBeams.Get()...)}
		if !controlRoom.Get() && !collapsed.Get() && cx.Env().Window().Width >= 920 && cx.Env().Window().Height >= 610 {
			f.MapTitle = locales.StudioMap(cx)
		}
		if f.Menu {
			switch panelMode.Get() {
			case liveBoard:
				f.Rendered = &rendered
			case department, directory, board, inbox, executive, people:
				f.SceneClick = !game.Busy.Get() && !linking.Get() && revising.Get() == "" && !hasDraft() && taskOpen.Get() == ""
			}
		}
		if f.Menu && panelMode.Get() == liftPanel {
			f.Lift = liftCar.Get()
			f.LiftDepart = liftPhase.Get() == departing
			f.LiftCancel = liftPhase.Get() == leaving
		}
		f.Company, f.Stages, f.Accepted = report.Company, report.Stages, report.Accepted
		if c.Headcount() == 0 && currentRoom().assignable() && current().ID == "" && candidate().ID == "" {
			previewOfficeLead(&f, room.Get(), candidate().Name)
		}
		if f.FirstPerson && c.Job != "" && (c.Room == "engineering" || c.Room == "security" || c.Room == "ops" || c.Room == "data") {
			it := find(c.Job)
			if it.Studio != nil && it.Studio.ActiveID != "" && it.WorkspaceID == f.Product {
				rows := app.TimelineSignal(it.Studio.ActiveID).Get()
				copy := *f.Crews
				applyScreenActivity(&copy[room.Get()].Report, it, rows)
				f.Crews = &copy
			}
		}
		return f
	}).Get
	projectLabel := func(id string) string {
		if id == "" {
			return locales.StudioPractice(cx)
		}
		for _, p := range app.Projects.Get() {
			if p.ID == id {
				return p.Name
			}
		}
		return id
	}
	projectName := func() string { return projectLabel(project.Get()) }
	needsLead := func() bool {
		return project.Get() != "" && (candidate().Provider == "demo" || candidate().Provider == "")
	}
	missingCheck := func() bool { return project.Get() != "" && strings.TrimSpace(check()) == "" }
	cyclePreview := core.NewSignal(cx, false)
	cycleBudget := core.NewSignal(cx, "")
	cycleTurns := core.NewSignal(cx, "")
	signals := core.NewSignal(cx, "")
	autoRelease := core.NewSignal(cx, false)
	autoRounds := core.NewSignal(cx, "")
	repairs := core.NewSignal(cx, "")
	watchHours := core.NewSignal(cx, "")
	turnMinutes := core.NewSignal(cx, "")
	checkMinutes := core.NewSignal(cx, "")
	headModels := core.NewSignal(cx, "")
	recruitHeads := core.NewSignal(cx, false)
	managed := core.NewSignal(cx, false)
	objective := core.NewSignal(cx, "")
	invalidCycle := func() bool {
		if count(cycleTurns.Get(), protocol.MaxStudioTurns) < 0 || len(designCheck()) > 4096 || len(signals.Get()) > 4096 || count(turnMinutes.Get(), protocol.MaxStudioTurnMinutes) < 0 || count(checkMinutes.Get(), protocol.MaxStudioCheckMinutes) < 0 {
			return true
		}
		if _, err := protocol.ParseStudioHeads(headModels.Get()); recruitHeads.Get() && err != nil {
			return true
		}
		if !managed.Get() {
			return false
		}
		rounds, watch := count(autoRounds.Get(), protocol.MaxStudioAutoRounds), count(watchHours.Get(), protocol.MaxStudioWatchHours)
		return len(qualityCheck()) > 4096 || rounds < 0 || rounds > 0 && strings.TrimSpace(objective.Get()) == "" || count(repairs.Get(), protocol.MaxStudioRepairs) < 0 || watch < 0 || watch > 0 && (rounds == 0 || strings.TrimSpace(signals.Get()) == "")
	}
	missingMandate := func() bool {
		if !managed.Get() {
			return false
		}
		if swarmSelected() {
			return true
		}
		if candidate().Provider == "demo" {
			return false
		}
		return budget(cycleBudget.Get()) <= 0 && count(cycleTurns.Get(), protocol.MaxStudioTurns) <= 0 || missingCheck() || !slices.ContainsFunc(app.Projects.Get(), func(p protocol.Project) bool { return p.ID == project.Get() && p.IsGitRepo })
	}
	canCycle := func() bool {
		return !native.Get() && currentRoom().id == "product" && floorIndex.Get() <= 1 && baseID.Get() == ""
	}
	cannotQueue := func() bool {
		if invalidSwarm() || swarmSelected() && !swarmReady() {
			return true
		}
		if missingCheck() && (currentRoom().id == "engineering" || currentRoom().id == "launch") {
			return true
		}
		if linking.Get() {
			return true
		}
		return !game.Ready.Get() || needsLead() || candidate().Paused || strings.TrimSpace(brief()) == ""
	}
	cannotDispatch := func() bool {
		return cannotQueue() || slices.ContainsFunc(scoped(), func(it protocol.BotItem) bool {
			return it.Status == protocol.BotItemInProgress || it.Studio.ActiveID != ""
		})
	}
	dispatch := func(delivery, enqueue, cycle bool) {
		b := candidate()
		if cannotQueue() || !enqueue && cannotDispatch() || cycle && (!canCycle() || missingCheck() || missingMandate() || invalidCycle()) {
			return
		}
		off := false
		starter := protocol.BotCreateRequest{Name: b.Name, Purpose: currentRoom().title(cx), Provider: b.Provider, Model: b.Model, PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff}
		order := protocol.StudioOrder{Level: floorIndex.Get(), NativeSwarm: native.Get(), Upper: upper(), Room: currentRoom().id, ProjectID: project.Get(), BotID: b.ID, Seats: seatCount(), Brief: brief(), ContinueFrom: latest(find(baseID.Get()).WorkspaceID).ID}
		if native.Get() {
			order.Seats, order.Parallelism = members(), parallel()
			order.Kickoff = kickoff.Get()
			order.BudgetUSD, order.Quotas = budget(budgetText.Get()), quotaText.Get()
		} else if swarmSelected() {
			order.Swarm = true
			order.Seats = 1
		} else if delivery {
			order.Seats = 3
			order.Delivery = true
		}
		order.Enqueue, order.Company, order.Priority = enqueue, cycle, 1
		if cycle {
			order.BudgetUSD = budget(cycleBudget.Get())
			order.MaxTurns = count(cycleTurns.Get(), protocol.MaxStudioTurns)
			if order.ProjectID != "" {
				order.Signals = strings.TrimSpace(signals.Get())
				order.DesignCheck = strings.TrimSpace(designCheck())
			}
			order.RecruitHeads = recruitHeads.Get()
			if order.RecruitHeads {
				order.Heads, _ = protocol.ParseStudioHeads(headModels.Get())
			}
			order.TurnMinutes = count(turnMinutes.Get(), protocol.MaxStudioTurnMinutes)
			order.CheckMinutes = count(checkMinutes.Get(), protocol.MaxStudioCheckMinutes)
			order.Managed = managed.Get()
			if order.Managed {
				if order.ProjectID != "" {
					order.QualityCheck = strings.TrimSpace(qualityCheck())
				}
				order.Objective = strings.TrimSpace(objective.Get())
				order.AutoRelease = autoRelease.Get()
				order.AutoRounds = count(autoRounds.Get(), protocol.MaxStudioAutoRounds)
				order.Repairs = count(repairs.Get(), protocol.MaxStudioRepairs)
				order.WatchHours = count(watchHours.Get(), protocol.MaxStudioWatchHours)
			}
		}
		order.AutoResume = enqueue && !order.NativeSwarm && !order.Swarm
		order.Criteria = criteria()
		order.Check = check()
		submitted := draft()
		planID := submitted.planID
		game.Dispatch(order, starter, func(it protocol.BotItem) {
			if planID != "" {
				storePlans(slices.DeleteFunc(slices.Clone(plans.GetUntracked()), func(p studioPlan) bool { return p.ID == planID }))
			}
			if submitted.planID == planID && submitted.brief.Get() == order.Brief && submitted.criteria.Get() == order.Criteria && submitted.check.Get() == order.Check && (!cycle || strings.TrimSpace(submitted.designCheck.Get()) == order.DesignCheck) && (!order.Managed || strings.TrimSpace(submitted.qualityCheck.Get()) == order.QualityCheck) {
				submitted.qualityCheck.Set("")
				submitted.designCheck.Set("")
				submitted.check.Set("")
				submitted.planID = ""
				submitted.brief.Set("")
				submitted.criteria.Set("")
			}
			if submitted == draft() {
				if cycle {
					objective.Set("")
				}
				cyclePreview.Set(false)
				managed.Set(false)
				// A phone that left the form meanwhile stays where it went.
				if !terminal || ordering.Get() {
					reveal(it)
				}
			}
		})
	}
	white := func() core.Color { return core.RGB(0xfff9ee) }
	gold := func() core.Color { return core.RGB(0xffdc89) }
	midnight := func() core.Color { return core.RGB(0x152742) }
	glass := core.RGBA(0x10223f, .86)
	var tabs []core.Node
	// Room navigation in the map.
	for i, r := range rooms {
		tile := core.Style{FlexGrow: 1, FlexBasis: core.Pct(46), MinWidth: core.Pt(0), Direction: core.Row, JustifyContent: core.JustifyStart, AlignItems: core.AlignCenter, Padding: core.Symmetric(10, 12), Gap: 9, CornerRadius: 12, Background: core.RGBA(0x688cb8, .17)}
		caption := theme.Textf(func() string {
			if departmentDone(i) {
				return "✓ " + studioFloorRoom(kind(), r, floorIndex.Get()).title(cx)
			}
			return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx)
		}, 14, ui.Medium, white)
		caption.Style.FlexGrow = 1
		caption.Style.FlexBasis = core.Pt(0)
		caption.Style.MinWidth = core.Pt(0)
		tabs = append(tabs, motion.Button{TestID: "studio-room-" + r.id, Selected: func() bool { return room.Get() == i }, LabelFunc: func() string { return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx) },
			OnPress: func(core.PressEvent) {
				chooseRoom(i)
				openPanel(department)
			}, Style: tile,
			StyleFunc: func() core.Style {
				var style core.Style
				if cx.Env().Window().Height >= 610 {
					style.Padding = core.Symmetric(16, 12)
				} else {
					style.Padding = core.Symmetric(7, 10)
				}
				if room.Get() == i {
					style.Background = core.RGBA(0x6989ad, .61)
				}
				return style
			},
			Children: []core.Node{stationIcon(r, kind, floorIndex.Get, 19, gold), caption,
				core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: crewOf(i).Dot()} }},
				theme.Textf(func() string { return fmt.Sprint(crewOf(i).Headcount()) }, 11, ui.Medium, func() core.Color { return core.RGBA(0xfff9ee, .7) }),
			}})
	}
	row := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}
	small := func(id string, icon func() *core.SVG, title func() string, press func()) core.Node {
		return motion.Action{TestID: id, Icon: icon, TextFunc: title, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: press}
	}
	// A mission's detail is the same on a phone, drawn with the parts of its pages.
	look := officeLook(row, colors.Inset, small)
	if terminal {
		look = phoneLook(cx, app, game)
		small = look.small
	}
	savePlan := func() {
		if strings.TrimSpace(brief()) == "" || game.Busy.Get() {
			return
		}
		d := draft()
		p := studioPlan{NativeSwarm: native.Get(), QualityCheck: qualityCheck(), DesignCheck: designCheck(), Check: check(), ID: d.planID, Workspace: find(baseID.Get()).WorkspaceID, Project: project.Get(), Room: currentRoom().id, Lead: lead.Get(), Brief: brief(), Criteria: criteria(), Floor: floorIndex.Get(), Seats: seatCount()}
		if native.Get() {
			p.Seats, p.Parallelism = members(), parallel()
			p.Kickoff = kickoff.Get()
			p.Budget, p.Quotas = budgetText.Get(), quotaText.Get()
		}
		if p.ID == "" {
			p.ID = fmt.Sprint(time.Now().UnixNano())
		}
		rest := slices.DeleteFunc(slices.Clone(plans.GetUntracked()), func(old studioPlan) bool { return old.ID == p.ID })
		if storePlans(append([]studioPlan{p}, rest...)) {
			d.brief.Set("")
			d.criteria.Set("")
			d.check.Set("")
			d.qualityCheck.Set("")
			d.designCheck.Set("")
			d.planID = ""
			if !terminal {
				openPanel(executive)
			}
		}
	}
	loadPlan := func(p studioPlan) {
		if game.Busy.Get() {
			return
		}
		idx := slices.IndexFunc(rooms[:], func(r studioRoom) bool { return r.id == p.Room })
		base := latest(p.Workspace)
		if idx < 0 || p.Floor < 0 || p.Floor >= floors() || (p.Workspace != "" && (base.Studio == nil || base.Studio.ProjectID != p.Project)) || (p.Project != "" && !slices.ContainsFunc(app.Projects.Get(), func(v protocol.Project) bool { return v.ID == p.Project })) {
			app.NotifyError(locales.StudioPlanUnavailable(cx))
			return
		}
		target := p.Floor
		if !terminal && p.Workspace != "" && (base.Studio == nil || base.Studio.Cycle == "") {
			for j, ws := range house.GetUntracked().Products {
				if ws == p.Workspace {
					target = j
					break
				}
			}
		}
		key := draftKey{p.Workspace, p.Project, p.Room, target}
		if d := drafts[key]; d != nil && (d.brief.Get() != "" || d.criteria.Get() != "" || d.check.Get() != "") {
			app.NotifyError(locales.StudioPlanConflict(cx))
			return
		}
		choseRoom = true
		floorIndex.Set(target)
		pinFloor(p.Workspace)
		project.Set(p.Project)
		baseID.Set(base.ID)
		chooseRoom(idx)
		milestone.Set("")
		lead.Set(p.Lead)
		if swarmSelected() {
			app.RefreshProviders()
		}
		native.Set(p.NativeSwarm && p.Seats >= 2 && !swarmSelected())
		if native.Get() {
			kickoff.Set(p.Kickoff)
			budgetText.Set(p.Budget)
			quotaText.Set(p.Quotas)
			memberText.Set(strconv.Itoa(p.Seats))
			limit := p.Parallelism
			if limit == 0 {
				limit = min(p.Seats, company().SwarmParallel)
			}
			parallelText.Set(strconv.Itoa(limit))
		} else {
			seats.Set(min(company().Hires, p.Seats))
		}
		d := draft()
		d.planID = p.ID
		d.brief.Set(p.Brief)
		d.criteria.Set(p.Criteria)
		d.check.Set(p.Check)
		d.qualityCheck.Set(p.QualityCheck)
		d.designCheck.Set(p.DesignCheck)
		if !terminal {
			openPanel(department)
		}
	}
	deletePlan := func(id string) {
		if storePlans(slices.DeleteFunc(slices.Clone(plans.GetUntracked()), func(p studioPlan) bool { return p.ID == id })) {
			for _, d := range drafts {
				if d.planID == id {
					d.planID = ""
				}
			}
		}
	}
	backlog := core.Show{When: func() bool { return len(plans.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-plans", Style: core.Style{Gap: 8}, Children: []core.Node{
			theme.Textf(func() string { return fmt.Sprintf("%s   %d", locales.StudioPlans(cx), len(plans.Get())) }, 15, ui.Semibold, colors.Text),
			core.Each(plans.Get, func(p studioPlan) string { return p.ID }, func(cx *core.Scope, item func() studioPlan, _ func() int) core.Node {
				confirm := core.NewSignal(cx, false)
				return core.View{Style: core.Style{Padding: core.All(10), CornerRadius: 12, Gap: 6}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
					theme.Textf(func() string { return item().Brief }, 14, ui.Medium, colors.Text),
					theme.Textf(func() string {
						return roomName(item().Room, item().Floor) + "  ·  " + projectLabel(item().Project)
					}, 12, ui.Regular, colors.Muted),
					core.View{Style: row, Children: []core.Node{
						small("studio-load-plan-"+item().ID, lucide.NotebookPen, func() string { return locales.StudioLoadPlan(cx) }, func() { loadPlan(item()) }),
						small("studio-delete-"+item().ID, lucide.Trash, func() string {
							if confirm.Get() {
								return locales.StudioConfirmDelete(cx)
							}
							return locales.ActionDelete(cx)
						}, func() {
							if !confirm.Get() {
								confirm.Set(true)
								return
							}
							deletePlan(item().ID)
						}),
					}},
				}}
			}),
		}}
	}}
	picker := func(id string, icon func() *core.SVG, label func() string, items []core.Node) core.Node {
		open := core.NewSignal(cx, false)
		return motion.Menu{TestID: id, Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, LabelFunc: label,
			Trigger: ui.Button{Icon: icon, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall}, Children: items}
	}
	newLead := func(id string) { choseRoom = true; lead.Set(id); selected.Set(0); milestone.Set("") }
	botPicker := picker("studio-lead", lucide.UsersRound, func() string {
		if swarmSelected() {
			return locales.StudioSwarm(cx)
		}
		return candidate().Name + " · " + candidate().Provider
	}, []core.Node{
		motion.MenuItem{TestID: "studio-swarm", Icon: lucide.Users, TextFunc: func() string { return locales.StudioSwarm(cx) }, OnSelect: func() { native.Set(false); newLead(swarmLead); app.RefreshProviders() }},
		motion.MenuItem{TestID: "studio-demo", Icon: func() *core.SVG { return studio.KindIcon(kind())() }, TextFunc: func() string { return leadName() + " · " + locales.StudioDemo(cx) }, OnSelect: func() { newLead("demo") }},
		motion.MenuItem{TestID: "studio-new-lead", Icon: lucide.Plus, TextFunc: func() string { return locales.StudioHire(cx) + " · " + app.Home.Config.Get().Provider }, OnSelect: func() { newLead("new") }},
		core.Each(app.Bots.SortedBots, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return motion.MenuItem{TestID: "studio-bot-" + b().ID, Icon: lucide.Bot, TextFunc: func() string { return b().Name + " · " + b().Provider }, Disabled: func() bool { return b().Paused }, OnSelect: func() { newLead(b().ID) }}
		}),
	})
	fresh := func(id string) {
		native.Set(false)
		choseRoom = true
		pinFloor("")
		if id == "" {
			lead.Set("demo")
		}
		project.Set(id)
		baseID.Set("")
		milestone.Set("")
		selected.Set(0)
	}
	path := core.NewSignal(cx, "")
	link := func() {
		before, from := project.Get(), currentRoom().id
		game.LinkProject(strings.TrimSpace(path.Get()), func(id string) {
			if linking.Get() && before == project.Get() && from == currentRoom().id {
				fresh(id)
				path.Set("")
				linking.Set(false)
			}
		})
	}
	linkProject := core.Show{When: linking.Get, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
			shellkit.PathField(cx, app, path, "studio-project-path", func() string { return locales.ShellFolderPlaceholder(cx) }),
			core.View{Style: row, Children: []core.Node{
				motion.Action{TestID: "studio-link-project", Size: ui.SizeSmall, Icon: lucide.FolderPlus, TextFunc: func() string { return locales.ShellAddProject(cx) }, Busy: game.Busy.Get, Disabled: func() bool { return strings.TrimSpace(path.Get()) == "" }, OnPress: link},
				small("studio-close-project", lucide.X, func() string { return locales.ActionCancel(cx) }, func() { linking.Set(false) }),
			}},
		}}
	}}
	projectPicker := picker("studio-project", lucide.FolderOpen, projectName, []core.Node{
		motion.MenuItem{TestID: "studio-add-project", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.ShellAddProject(cx) }, OnSelect: func() { linking.Set(true) }},
		motion.MenuItem{TestID: "studio-practice", TextFunc: func() string { return locales.StudioPractice(cx) }, OnSelect: func() { fresh("") }},
		core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID }, func(cx *core.Scope, p func() protocol.Project, _ func() int) core.Node {
			return motion.MenuItem{TestID: "studio-project-" + p().ID, TextFunc: func() string { return p().Name + " · " + p().Path }, OnSelect: func() { fresh(p().ID) }}
		}),
	})
	filter := core.NewSignal(cx, 0)
	todayOnly := core.NewSignal(cx, false)
	historyItems := func() []protocol.BotItem {
		list := officeItems(items(), "")
		if todayOnly.Get() {
			now := time.Now()
			list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return !acceptedToday(it, now) })
		}
		return list
	}
	history := core.View{TestID: "studio-history", Style: core.Style{Gap: 8}, Children: []core.Node{
		theme.Textf(func() string {
			if todayOnly.Get() {
				return locales.StudioTodayDone(cx)
			}
			return locales.StudioHistory(cx)
		}, 15, ui.Medium, colors.Text),
		core.Show{When: func() bool { return len(historyItems()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.StudioEmpty(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(historyItems, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			return motion.Button{TestID: "studio-item-" + item().ID, OnPress: func(core.PressEvent) { choseRoom = true; show(item()) }, LabelFunc: func() string { return item().Title },
				Style: core.Style{Padding: core.All(10), Gap: 4, CornerRadius: 8}, StyleFunc: func() core.Style {
					if milestone.Get() == item().ID {
						return core.Style{Background: ui.Alpha(colors.Accent(), 0.1)}
					}
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 2, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}, StyleFunc: theme.Colored(colors.Text)},
					theme.Textf(func() string {
						it := item()
						return projectLabel(it.Studio.ProjectID) + " · " + roomName(it.Studio.Room, house.Get().levelFor(it)) + " · " + it.Studio.Lead + " · " + studioPhase(cx, it) + "   " + it.UpdatedAt.Local().Format("01/02 15:04")
					}, 12, ui.Regular, colors.Muted)}}
		}),
	}}
	notesFor := func(id string) *core.Signal[string] {
		if feedback[id] == nil {
			feedback[id] = core.NewSignal(cx, "")
		}
		return feedback[id]
	}
	decision := func(it protocol.BotItem, diff core.Node) core.Node {
		if it.Studio.Phase != "review" || it.Status != protocol.BotItemNeedsYou {
			return nil
		}
		return core.Dynamic(func(cx *core.Scope) core.Node {
			if revising.Get() != it.ID {
				blocked := !acceptable(it)
				if terminal {
					return phoneDecision(cx, app, game, it, blocked, func() { revising.Set(it.ID) })
				}
				buttons := []core.Node{
					motion.Action{TestID: "studio-accept", Icon: lucide.CheckCheck, Size: ui.SizeSmall, Disabled: func() bool { return blocked || game.Busy.Get() }, TextFunc: func() string {
						if it.Studio.Strategy != nil && it.Studio.Strategy.Action == "propose" && !it.Studio.OwnerReview {
							return locales.StudioSettleOnly(cx)
						}
						return locales.StudioAccept(cx)
					}, OnPress: func() { game.Accept(it) }},
					small("studio-return", lucide.RotateCcw, func() string { return locales.StudioReturn(cx) }, func() { revising.Set(it.ID) }),
				}
				if diff != nil {
					buttons = append(buttons, diff)
				}
				return look.line(buttons...)
			}
			note := notesFor(it.ID)
			send := func() {
				order := protocol.StudioOrder{ContinueFrom: it.ID, BotID: it.BotID, Feedback: note.Get()}
				game.Dispatch(order, protocol.BotCreateRequest{}, func(next protocol.BotItem) {
					if note.Get() == order.Feedback {
						note.Set("")
					}
					if revising.Get() == it.ID {
						revising.Set("")
					}
					if milestone.Get() == it.ID {
						reveal(next)
					}
				})
			}
			if terminal {
				return phoneRevision(cx, app, game, note, send, func() { revising.Set("") })
			}
			return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
				look.field(motion.Input{TestID: "studio-feedback", Value: note.Get, OnChange: func(v string) { note.Set(v) }, LabelFunc: func() string { return locales.StudioFeedback(cx) }, PlaceholderFunc: func() string { return locales.StudioFeedbackHint(cx) }}),
				look.line(
					motion.Action{TestID: "studio-resubmit", Icon: lucide.Send, Size: ui.SizeSmall, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioResubmit(cx) }, Disabled: func() bool { return strings.TrimSpace(note.Get()) == "" || !game.Ready.Get() }, OnPress: send},
					small("studio-cancel-return", lucide.X, func() string { return locales.ActionCancel(cx) }, func() { revising.Set("") }),
				),
			}}
		})
	}
	desk := core.Dynamic(func(cx *core.Scope) core.Node {
		it := current()
		m := it.Studio
		idx := selected.Get()
		if m == nil {
			return core.View{Style: core.Style{Gap: 5}, Children: []core.Node{
				look.say(func() string { return candidate().Name + " · " + currentRoom().title(cx) }, 15, ui.Medium, colors.Accent),
				look.say(func() string { return currentRoom().pitch(cx) }, 14, ui.Regular, colors.Text),
				core.Show{When: func() bool { return candidate().ID != "" }, Then: func(cx *core.Scope) core.Node {
					return small("studio-bot-chat", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() { app.Bots.SelectBot(candidate().ID) })
				}},
			}}
		}
		if m.QueuedAt != nil && m.StartedAt == nil {
			lines := []core.Node{
				look.say(func() string { return it.Title }, 16, ui.Semibold, colors.Text),
				look.say(func() string { return m.Lead + "   /   " + studioPhase(cx, it) }, 14, ui.Medium, colors.Accent),
			}
			if terminal {
				// The page's head says both.
				lines = nil
			}
			if m.Cycle != "" {
				lines = append(lines, look.say(func() string {
					return fmt.Sprintf("%02d / %d   ·   %s", m.Stage+1, len(protocol.StudioCycle), locales.StudioCyclePlan(cx))
				}, 13, ui.Medium, colors.Text))
			}
			if it.WaitReason != "" {
				lines = append(lines, look.prose(core.Text{Content: it.WaitReason, StyleFunc: theme.Colored(colors.Text)}))
			}
			for _, c := range it.Comments {
				lines = append(lines, look.prose(core.Text{Content: c.AuthorName + "  ·  " + c.Body, StyleFunc: theme.Colored(colors.Text)}))
			}
			if it.Status != protocol.BotItemClosed {
				control := func(a string, label func(*core.Scope) string) core.Node {
					icon := lucide.ArrowRight
					if terminal {
						icon = phoneQueueIcon(a)
					}
					return look.act("studio-"+a, icon, func() string { return label(cx) }, func() { game.Control(it, a, "") })
				}
				pause := control("hold", locales.StudioPoolHold)
				if m.Phase != "queued" {
					pause = control("unhold", locales.StudioPoolRelease)
				}
				priority := control("expedite", locales.StudioPoolRush)
				if m.Priority == 2 {
					priority = control("defer", locales.StudioPoolDefer)
				}
				cancel := func(cx *core.Scope) string {
					if m.Cycle != "" {
						return locales.StudioManagedCancel(cx)
					}
					return locales.StudioPoolDrop(cx)
				}
				if terminal {
					lines = append(lines, look.line(pause, priority, look.danger("studio-cancel-queued", lucide.X, func() string { return cancel(cx) }, func() { game.Control(it, "cancel-queued", "") })))
				} else {
					lines = append(lines, look.line(pause, priority, control("cancel-queued", cancel)))
				}
				if it.Status == protocol.BotItemPlanned {
					text := core.NewSignal(cx, "")
					lines = append(lines, look.field(motion.Input{TestID: "studio-handoff-note", PlaceholderFunc: func() string { return locales.StudioPoolNote(cx) }, Value: text.Get, OnChange: func(v string) { text.Set(v) }, LabelFunc: func() string { return locales.StudioPoolNote(cx) }}),
						look.run(motion.Action{TestID: "studio-send-note", Icon: lucide.Send, TextFunc: func() string { return locales.StudioPoolNote(cx) }, Disabled: func() bool {
							return strings.TrimSpace(text.Get()) == "" || game.Busy.Get()
						}, OnPress: func() {
							game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: strings.TrimSpace(text.Get())})
						}}))
				}
				if m.AutoResume {
					lines = append(lines, look.say(func() string { return locales.StudioPoolAuto(cx) }, 12, ui.Regular, colors.Muted))
				}
			}
			return core.View{Style: core.Style{Gap: 10}, Children: lines}
		}
		if section.Get() == "strategy" && m.Mandate != nil && m.Strategy != nil {
			back := func() { section.Set("") }
			if terminal {
				back = nil // the page's header goes back
			}
			return studioStrategy(cx, game, it, look, budget, back, func(next protocol.BotItem) {
				if milestone.Get() == it.ID {
					reveal(next)
				}
			})
		}
		compact := terminal || (m.NativeSwarm || m.Delivery || m.ProjectID != "") && panelMode.Get() != profile
		if compact && section.Get() != "team" {
			idx = 0
		}
		page := section.Get()
		if !compact {
			page = ""
		}
		actor, sessionID, report := m.Lead, it.SessionID, it.Summary
		if m.NativeSwarm {
			actor = locales.StudioNative(cx) + " · " + actor
		}
		if m.Swarm {
			actor = locales.StudioSwarm(cx)
		}
		if idx > 0 && idx <= len(m.Hires) {
			h := m.Hires[idx-1]
			actor, sessionID, report = nonEmptyStr(h.Name, h.Role), h.SessionID, strings.TrimSpace(h.Task+"\n"+h.Report)
		}
		var team, actions []core.Node
		targetWS := it.WorkspaceID
		if idx > 0 {
			for _, task := range m.Tasks {
				if task.EmployeeID == it.StudioEmployeeID(idx) && task.SessionID != "" {
					targetWS, sessionID, report = task.WorkspaceID, task.SessionID, strings.TrimSpace(task.Title+"\n"+task.Report)
				}
			}
		}
		names := make([]string, len(m.Hires)+1)
		names[0] = m.Lead
		for j, h := range m.Hires {
			if h.SessionID != "" || len(m.Tasks) > 0 {
				names[j+1] = nonEmptyStr(h.Name, h.Role)
			}
		}
		for i, name := range names {
			if name == "" {
				continue
			}
			team = append(team, small(fmt.Sprintf("studio-npc-%d", i), lucide.Bot, func() string { return name }, func() {
				selected.Set(i)
				if !terminal {
					openPanel(profile)
				}
			}))
		}
		actions = append(actions, small("studio-talk", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() {
			if !app.OpenSession(sessionID) {
				app.OpenWorkspacePane(targetWS, state.PaneChat)
				app.SelectSession(sessionID)
			}
		}), small("studio-diff", lucide.GitBranch, func() string { return locales.PaneDiff(cx) }, func() { app.OpenWorkspacePane(targetWS, state.PaneDiff) }))
		if sessionID == "" {
			actions = actions[1:]
		}
		if m.Provider != "demo" {
			actions = append(actions, small("studio-terminal-open", lucide.Terminal, func() string { return locales.PaneTerminal(cx) }, func() { app.OpenWorkspacePane(targetWS, state.PaneTerminal) }),
				small("studio-git", lucide.GitBranch, func() string { return "Git" }, func() { app.OpenWorkspacePane(targetWS, state.PaneGit) }))
			actions = append(actions, small("studio-files", lucide.FolderOpen, func() string { return locales.StudioOpenFiles(cx) }, func() { app.OpenWorkspacePane(targetWS, state.PaneEditor) }))
		}
		if !terminal {
			if p, ok := record(it.StudioEmployeeID(idx)); ok {
				actions = append(actions, small("studio-file", lucide.NotebookPen, func() string { return locales.StudioRecord(cx) }, func() { employee.Set(p); openPanel(personnel) }))
				if it.Status == protocol.BotItemClosed && panelMode.Get() == profile {
					actions = append(actions, small("studio-shift", lucide.Coffee, func() string {
						if p.OffDuty {
							return locales.StudioResumeShift(cx)
						}
						return locales.StudioEndShift(cx)
					}, func() {
						updated := p
						updated.OffDuty = !p.OffDuty
						game.Employ(updated, func(protocol.StudioEmployee) {})
					}))
				}
			} else if it.Status == protocol.BotItemClosed && panelMode.Get() == profile {
				identity := it.StudioEmployeeID(idx)
				if identity != "" {
					actions = append(actions, small("studio-shift", lucide.Coffee, func() string {
						if shifts.Get()[identity] == it.ID {
							return locales.StudioResumeShift(cx)
						}
						return locales.StudioEndShift(cx)
					}, func() {
						next := map[string]string{}
						for id, job := range shifts.GetUntracked() {
							if id != identity {
								next[id] = job
							}
						}
						if shifts.GetUntracked()[identity] != it.ID {
							next[identity] = it.ID
						}
						if err := shifts.Set(next); err != nil {
							app.NotifyError(err.Error())
						}
					}))
				}
			}
		}
		var tools []core.Node
		if compact {
			tools = actions
			actions = nil
		}
		var handoffs []core.Node
		if m.Kickoff || len(m.Resources) > 0 {
			if page == "handoffs" {
				if m.Minutes != "" {
					handoffs = append(handoffs, look.prose(core.Text{Content: m.Minutes, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(colors.Text)}))
				}
				for i, t := range m.Tasks {
					if t.Proposal != "" {
						handoffs = append(handoffs, look.say(func() string { return fmt.Sprintf("#%d  %s  ·  %s", i+1, m.Hires[i].Group, m.Hires[i].Name) }, 13, ui.Semibold, colors.Accent), look.prose(core.Text{Content: t.Proposal, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Text)}))
					}
				}
				if len(m.Resources) > 0 {
					handoffs = append(handoffs, look.say(func() string { return locales.StudioLessons(cx) }, 14, ui.Semibold, colors.Text))
					for _, note := range m.Resources {
						handoffs = append(handoffs, look.prose(core.Text{Content: note, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Muted)}))
					}
				}
			}
		}
		if m.Delivery && page == "handoffs" {
			for i, step := range m.Steps {
				handoffs = append(handoffs, small(fmt.Sprintf("studio-step-%d", i), lucide.MessageCircle, func() string {
					title := step.Room
					for _, r := range rooms {
						if r.id == step.Room {
							title = studioFloorRoom(kind(), r, m.Level).title(cx)
							break
						}
					}
					for _, h := range m.Hires {
						if h.SessionID == step.SessionID {
							title += " · " + h.Name
						}
					}
					if step.Report != "" {
						title = "✓ " + title
					}
					return title
				}, func() {
					if !app.OpenSession(step.SessionID) {
						app.OpenWorkspacePane(it.WorkspaceID, state.PaneChat)
						app.SelectSession(step.SessionID)
					}
				}))
			}
		}
		resume := func() { game.Control(it, "resume", "") }
		retry := func() {
			departmentView()
			compose()
			if brief() == "" {
				draft().brief.Set(it.Title)
				if check() == "" {
					draft().check.Set(m.Check)
				}
				if criteria() == "" {
					draft().criteria.Set(m.Criteria)
				}
			}
		}
		if m.Phase == "stopped" && !terminal {
			actions = append(actions, small("studio-resume", lucide.RefreshCw, func() string { return locales.StudioResumeTask(cx) }, resume), small("studio-retry", lucide.NotebookPen, func() string { return locales.StudioRetry(cx) }, retry))
		}
		var stop core.Node
		if it.Status == protocol.BotItemInProgress || m.ActiveID != "" {
			stop = look.danger("studio-stop", lucide.Square, func() string { return locales.StudioStop(cx) }, func() { game.Control(it, "stop", "") })
			if !terminal {
				actions = append(actions, stop)
			}
		}
		var context, evidence []core.Node
		if goal := m.Mandate; goal != nil {
			context = append(context, look.say(func() string {
				return fmt.Sprintf("%s %d  ·  %s", locales.StudioRound(cx), goal.Round, goal.Objective)
			}, 13, ui.Semibold, colors.Text))
			if m.Strategy != nil {
				context = append(context, small("studio-strategy", lucide.NotebookPen, func() string { return locales.StudioStrategy(cx) + "  ·  " + strategyAction(cx, m.Strategy.Action) }, func() { section.Set("strategy") }))
			}
		}
		if m.ManagerID != "" {
			context = append(context, look.say(func() string {
				title := locales.StudioManaged(cx)
				if m.OwnerReview {
					return locales.StudioOwnerReviews(cx)
				}
				if m.Decision == "approve" {
					title = locales.StudioManagedDecision(cx) + " · " + locales.StudioAccepted(cx)
				}
				if m.Decision == "escalate" {
					title = locales.StudioManagedOwner(cx)
				}
				if m.DecisionReason != "" {
					title += " · " + m.DecisionReason
				}
				return title
			}, 13, ui.Medium, colors.Accent))
			if m.ReworkReason != "" {
				context = append(context, look.say(func() string { return locales.StudioManagedRepair(cx) + " · " + m.ReworkReason }, 12, ui.Regular, colors.Muted))
			}
		}
		if m.NativeSwarm || m.Cycle != "" {
			context = append(context, look.say(func() string {
				label := fmt.Sprintf("$%.4f", m.PriorUSD+m.SpentUSD())
				if m.BudgetUSD > 0 {
					label += fmt.Sprintf(" / $%.2f", m.BudgetUSD)
				}
				label += fmt.Sprintf("    ·    %s %d", locales.StudioTurnsUsed(cx), m.TurnsUsed())
				if m.MaxTurns > 0 {
					label += fmt.Sprintf(" / %d", m.MaxTurns)
				}
				return label
			}, 13, ui.Medium, colors.Text))
			if m.Phase == "stopped" && m.BudgetReached() {
				context = append(context, look.field(motion.Input{TestID: "studio-raise", Value: raiseText.Get, OnChange: raiseText.Set, LabelFunc: func() string { return locales.StudioBudgetUSD(cx) }}), look.field(motion.Input{TestID: "studio-raise-turns", Value: raiseTurns.Get, OnChange: raiseTurns.Set, LabelFunc: func() string { return locales.StudioTurnCeiling(cx) }}), look.act("studio-fund", lucide.RefreshCw, func() string { return locales.StudioRaiseBudget(cx) }, func() {
					game.ControlMission(it, protocol.StudioControl{Action: "resume", BudgetUSD: budget(raiseText.Get()), MaxTurns: max(0, count(raiseTurns.Get(), protocol.MaxStudioTurns))})
				}))
			}
		}
		if m.Fallback != "" && it.Status != protocol.BotItemClosed {
			context = append(context, look.say(func() string { return locales.StudioDeskStaffing(cx) + " · " + m.Fallback }, 12, ui.Regular, colors.Muted))
		}
		if m.Criteria != "" {
			context = append(context, look.say(func() string { return locales.StudioCriteria(cx) + " · " + m.Criteria }, 13, ui.Medium, colors.Text))
		}
		if m.Feedback != "" {
			context = append(context, look.say(func() string { return locales.StudioFeedback(cx) + " · " + m.Feedback }, 13, ui.Medium, colors.Accent))
			actions = append(actions, small("studio-previous", lucide.RotateCcw, func() string { return locales.StudioPrevious(cx) }, func() { reveal(find(m.Previous)) }))
		}
		// On a phone what the check found comes before what can be done with the result.
		var after []core.Node
		keep := func(nodes ...core.Node) {
			if terminal {
				after = append(after, nodes...)
			} else {
				evidence = append(evidence, nodes...)
			}
		}
		if e := m.Evidence; e != nil {
			if m.Phase == "review" && e.Checkpoint != "" && (page == "checks" || !compact) {
				version := func(action, commit string, label func(*core.Scope) string) core.Node {
					key := it.ID + action + commit
					return look.act("studio-"+action, lucide.RotateCcw, func() string {
						if m.Restored[commit] != "" {
							return locales.StudioOpenRestore(cx) + " · " + fmt.Sprintf("%.7s", commit)
						}
						if confirmEdit.Get() == key {
							return locales.StudioRestoreCopy(cx)
						}
						return label(cx) + " · " + fmt.Sprintf("%.7s", commit)
					}, func() {
						if ws := m.Restored[commit]; ws != "" {
							app.OpenWorkspacePane(ws, state.PaneEditor)
							return
						}
						if confirmEdit.Get() != key {
							confirmEdit.Set(key)
							return
						}
						confirmEdit.Set("")
						game.Control(it, action, "")
					})
				}
				keep(version("restore-start", m.StartCheckpoint, locales.StudioRestoreBase), version("restore-result", e.Checkpoint, locales.StudioRestoreResult))
				if it.Status == protocol.BotItemClosed && m.ProjectID != "" && e.Failure == "" && m.QualityApproved() && (m.Check == "" || e.Passed()) {
					keep(look.act("studio-handoff", lucide.GitBranch, func() string {
						if h := m.Handoff; h != nil {
							return locales.StudioHandoffBranch(cx) + " · " + h.Branch
						}
						return locales.StudioHandoff(cx)
					}, func() {
						if h := m.Handoff; h != nil {
							app.OpenWorkspacePane(h.WorkspaceID, state.PaneEditor)
							return
						}
						game.Control(it, "handoff", "")
					}))
					if h := m.Handoff; h != nil {
						// Pushing leaves the machine, so it takes a second press.
						key := it.ID + "open-pr"
						keep(look.act("studio-open-pr", lucide.GitPullRequestDraft, func() string {
							switch {
							case h.ChangeRequest != "":
								return locales.StudioChangeRequestOpen(cx)
							case h.ChangeRequestStatus == "opening":
								return locales.StudioChangeRequestOpening(cx)
							case confirmEdit.Get() == key:
								return locales.StudioChangeRequestConfirm(cx)
							case h.ChangeRequestStatus == "failed":
								return locales.StudioChangeRequestRetry(cx)
							}
							return locales.StudioChangeRequest(cx)
						}, func() {
							switch {
							case h.ChangeRequest != "":
								cx.OpenURL(h.ChangeRequest, nil)
							case h.ChangeRequestStatus == "opening":
							case confirmEdit.Get() != key:
								confirmEdit.Set(key)
							default:
								confirmEdit.Set("")
								game.Control(it, "open-pr", "")
							}
						}))
						if h.ChangeRequestStatus == "failed" && h.ChangeRequestError != "" {
							keep(look.say(func() string { return h.ChangeRequestError }, 12, ui.Regular, colors.Danger))
						}
					}
				}
				if len(e.Paths) > 0 {
					keep(look.prose(core.Text{Content: strings.Join(e.Paths, "\n"), MaxLines: 6, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}), small("studio-files-preview", lucide.NotebookPen, func() string { return locales.StudioOpenFiles(cx) }, func() { app.OpenWorkspacePane(it.WorkspaceID, state.PaneEditor) }))
				}
			}
			context = append(context, look.say(func() string {
				status := locales.StudioUnchecked(cx)
				if !m.QualityApproved() && m.Phase == "review" {
					status = locales.StudioQualityCheck(cx) + " · " + locales.StudioFailedCheck(cx)
				} else if e.Failure != "" {
					status = locales.StudioFailedCheck(cx)
				} else if e.Passed() {
					status = locales.StudioPassedCheck(cx)
				}
				if e.Tree != "" && !terminal {
					if compact {
						return status + fmt.Sprintf("    ·    %d %s    +%d  −%d", e.Diff.Files, locales.StudioChangedFiles(cx), e.Diff.Additions, e.Diff.Deletions)
					}
					status += fmt.Sprintf("   ·   %d %s   +%d −%d   ·   %.8s", e.Diff.Files, locales.StudioChangedFiles(cx), e.Diff.Additions, e.Diff.Deletions, e.Tree)
				}
				if e.ExitCode != nil && !terminal {
					status += fmt.Sprintf("   ·   exit %d   ·   %.1f s", *e.ExitCode, float64(e.DurationMS)/1000)
				}
				return status
			}, 13, ui.Semibold, func() core.Color {
				if e.Failure != "" || !m.QualityApproved() && m.Phase == "review" {
					return look.bad()
				}
				if e.Passed() {
					return look.good()
				}
				return colors.Muted()
			}))
			if terminal && e.Tree != "" {
				context = append(context, look.say(func() string {
					return fmt.Sprintf("%d %s   +%d  −%d", e.Diff.Files, locales.StudioChangedFiles(cx), e.Diff.Additions, e.Diff.Deletions)
				}, 13, ui.Regular, colors.Muted))
			}
			if compact {
				evidence = append(evidence, look.say(func() string {
					line := fmt.Sprintf("%.8s", e.Tree)
					if e.ExitCode != nil {
						line += fmt.Sprintf("   ·   exit %d   ·   %.1f s", *e.ExitCode, float64(e.DurationMS)/1000)
					}
					return line
				}, 13, ui.Medium, colors.Muted))
			}
			if m.Check != "" && it.Status != protocol.BotItemNeedsYou {
				evidence = append(evidence, look.say(func() string { return m.Check }, 12, ui.Regular, colors.Muted))
			}
			for i, q := range m.QualityRounds {
				evidence = append(evidence, look.prose(core.Text{Content: fmt.Sprintf("%s · %d\n%s", locales.StudioQualityCheck(cx), i+1, strings.TrimSpace(q.Playtest+"\n"+q.Failure)), Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)}))
				for _, v := range q.Verdicts {
					role, action := v.Role, v.Action
					switch role {
					case "art director":
						role = locales.StudioArtDirector(cx)
					case "game producer":
						role = locales.StudioGameProducer(cx)
					case "independent QA":
						role = locales.StudioIndependentQA(cx)
					}
					switch action {
					case "approve":
						action = locales.StudioQualityApprove(cx)
					case "revise":
						action = locales.StudioQualityRevise(cx)
					case "escalate":
						action = locales.StudioQualityEscalate(cx)
					}
					detail := fmt.Sprintf("%s · %d/10 · %s\n%s", role, v.Score, action, strings.TrimSpace(v.Observation+" "+v.Fix))
					evidence = append(evidence, look.prose(core.Text{Content: detail, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)}))
				}
			}
			if e.Failure != "" || e.Output != "" {
				detail := strings.TrimSpace(e.Failure + "\n" + e.Output)
				evidence = append(evidence, look.prose(core.Text{Content: detail, MaxLines: 6, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text)}))
			}
			if it.Status == protocol.BotItemNeedsYou && m.Phase == "review" {
				cmd := core.NewSignal(cx, m.Check)
				command := look.field(motion.Input{TestID: "studio-rerun-command", Value: cmd.Get, OnChange: func(v string) { cmd.Set(v) }, LabelFunc: func() string { return locales.StudioCheck(cx) }})
				recheck := look.act("studio-recheck", lucide.RefreshCw, func() string { return locales.StudioRecheck(cx) }, func() { game.Control(it, "recheck", cmd.Get()) })
				if terminal {
					evidence = append(evidence, command, recheck)
				} else {
					evidence = append(evidence, look.line(core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(188)}, Children: []core.Node{command}}, recheck))
				}
			}
		}
		if len(m.Actions) > 0 && m.Phase == "review" {
			evidence = append(evidence, look.say(func() string { return locales.StudioActions(cx) }, 13, ui.Medium, colors.Text))
			for _, a := range m.Actions {
				lines := []core.Node{
					look.prose(core.Text{Content: a.Command, MaxLines: 3, Style: core.Style{FontSize: 12, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)}),
					look.say(func() string {
						status := map[string]func(*core.Scope) string{"proposed": locales.StudioActionProposed, "running": locales.StudioActionRunning, "done": locales.StudioActionDone, "failed": locales.StudioActionFailed, "dismissed": locales.StudioActionDismissed}[a.Status]
						label := a.Reason
						if status != nil {
							label = status(cx) + " · " + label
						}
						if a.Department != "" {
							label = a.Department + " · " + label
						}
						return strings.TrimSuffix(label, " · ")
					}, 12, ui.Regular, colors.Muted),
				}
				if a.Output != "" {
					lines = append(lines, look.prose(core.Text{Content: a.Output, MaxLines: 4, Style: core.Style{FontSize: 11, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Muted)}))
				}
				if a.Status == "proposed" || a.Status == "failed" {
					key := it.ID + "action/" + a.ID
					lines = append(lines, look.line(
						look.act("studio-action-run-"+a.ID, lucide.Play, func() string {
							if confirmEdit.Get() == key {
								return locales.StudioActionConfirm(cx)
							}
							return locales.StudioActionRun(cx)
						}, func() {
							if confirmEdit.Get() != key {
								confirmEdit.Set(key)
								return
							}
							confirmEdit.Set("")
							game.ControlMission(it, protocol.StudioControl{Action: "run-action", ActionID: a.ID})
						}),
						look.act("studio-action-dismiss-"+a.ID, lucide.Ban, func() string { return locales.StudioActionDismiss(cx) }, func() {
							game.ControlMission(it, protocol.StudioControl{Action: "dismiss-action", ActionID: a.ID})
						}),
					))
				}
				evidence = append(evidence, core.View{Style: core.Style{Gap: 4}, Children: lines})
			}
		}
		evidence = append(evidence, after...)
		if !compact {
			context = append(context, evidence...)
		}
		body := nonEmptyStr(it.WaitReason, nonEmptyStr(report, it.Title))
		story := core.Node(core.Dynamic(func(cx *core.Scope) core.Node {
			key := it.ID + "/" + sessionID
			open := expanded.Get() == key
			lines := 0
			long := len([]rune(body)) > 210 || strings.Count(body, "\n") >= 5
			if long && !open {
				lines = 5
			}
			nodes := []core.Node{look.prose(core.Text{Content: body, MaxLines: lines, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Text)})}
			if long {
				nodes = append(nodes, small("studio-expand", lucide.NotebookPen, func() string {
					if open {
						return locales.StudioLess(cx)
					}
					return locales.StudioFullReport(cx)
				}, func() {
					if open {
						expanded.Set("")
					} else {
						expanded.Set(key)
					}
				}))
			}
			return core.View{Style: core.Style{Gap: 6}, Children: look.rows(nodes...)}
		}))
		var shipping core.Node
		if !terminal {
			context = append(context, story)
		} else if body == it.Title {
			// The page's head shows the title.
			story = nil
		}
		if it.Status == protocol.BotItemClosed && m.Phase == "review" && m.BaseTree != "" && (m.Cycle == "" || m.Stage == protocol.StudioReleaseStage) {
			shipping = core.Dynamic(func(cx *core.Scope) core.Node {
				for _, ws := range app.Workspaces.Get() {
					if ws.ID != it.WorkspaceID || ws.Archived {
						continue
					}
					st := ws.CheckoutStatus
					branch := ws.Branch
					if st != nil && st.Branch != "" {
						branch = st.Branch
					}
					// Ship resets open forms when switching workspaces. Open the requested form after that effect, provided the user hasn't moved on.
					open := func(form *core.Signal[bool]) {
						app.OpenWorkspacePane(it.WorkspaceID, state.PaneGit)
						if form == nil {
							return
						}
						app.Scope.Post(func() {
							if app.SelectedWorkspaceID.GetUntracked() == it.WorkspaceID && app.ActiveNav.GetUntracked() == state.NavWorkspace && app.ActivePane.GetUntracked() == state.PaneGit {
								form.Set(true)
							}
						})
					}
					var ship []core.Node
					if st == nil || st.Dirty {
						ship = append(ship, small("studio-commit", lucide.CheckCheck, func() string { return locales.StudioReviewCommit(cx) }, func() { open(app.Ship.CommitOpen) }))
					}
					if st != nil && st.PullRequest != nil {
						pr := st.PullRequest
						passed := 0
						for _, c := range pr.Checks {
							if c.Conclusion == "success" {
								passed++
							}
						}
						branch += fmt.Sprintf("   ·   #%d %s   ·   CI %d/%d", pr.Number, pr.State, passed, len(pr.Checks))
					}
					ship = append(ship, small("studio-ship", lucide.GitBranch, func() string { return locales.StudioShipping(cx) }, func() {
						if st != nil && !st.Dirty && st.PullRequest == nil && st.Forge != nil && st.Upstream != "" {
							open(app.Ship.PRFormOpen)
						} else {
							open(nil)
						}
					}))
					return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{look.say(func() string { return branch }, 13, ui.Semibold, colors.Text), look.line(ship...)}}
				}
				return nil
			})
			if !terminal {
				context = append(context, shipping)
			}
		}
		var diff core.Node
		if compact && !terminal && m.Provider != "demo" {
			diff = small("studio-review-diff", lucide.GitBranch, func() string { return locales.PaneDiff(cx) }, func() { app.OpenWorkspacePane(it.WorkspaceID, state.PaneDiff) })
		}
		verdict := decision(it, diff)
		if terminal {
			switch {
			case verdict != nil:
			case m.Phase == "stopped":
				verdict = phoneStopped(cx, app, game, it, retry, resume)
			case it.Status == protocol.BotItemNeedsYou && m.Phase != "queue-error" && m.ActiveID != "":
				verdict = phoneAsked(cx, app, it)
			}
		} else if verdict != nil {
			context = append(context, verdict)
		} else if diff != nil {
			actions = append(actions, diff)
		}
		manage := func(index int) core.Node {
			key := fmt.Sprintf("%s-%d", it.ID, index)
			return core.Dynamic(func(cx *core.Scope) core.Node {
				if manageKey.Get() != key {
					label := locales.StudioAdjust
					if index == 0 {
						label = locales.StudioReinforce
					}
					return look.rows(small("studio-manage-"+strconv.Itoa(index), lucide.UsersRound, func() string { return label(cx) }, func() {
						editGroup.Set("")
						editRole.Set("")
						editTitle.Set("")
						editDeps.Set("")
						editCap.Set(strconv.Itoa(m.Parallelism))
						confirmEdit.Set("")
						if index > 0 {
							h := m.Hires[index-1]
							editGroup.Set(h.Group)
							editRole.Set(h.Role)
							editTitle.Set(h.Task)
						}
						manageKey.Set(key)
					}))[0]
				}
				field := func(id string, label func(*core.Scope) string, value func() string, set func(string)) core.Node {
					return look.field(motion.Input{TestID: "studio-edit-" + id, Value: value, OnChange: func(v string) { confirmEdit.Set(""); set(v) }, LabelFunc: func() string { return label(cx) }})
				}
				action := func(kind string, label func(*core.Scope) string) core.Node {
					return look.act("studio-edit-"+kind, lucide.NotebookPen, func() string {
						if confirmEdit.Get() == kind {
							return locales.StudioApplyChange(cx) + " · " + label(cx)
						}
						return label(cx)
					}, func() {
						if confirmEdit.Get() != kind {
							confirmEdit.Set(kind)
							return
						}
						req := protocol.StudioControl{Action: kind, Member: index, Group: editGroup.Get(), Role: editRole.Get(), Assignment: editTitle.Get()}
						req.Parallelism, _ = strconv.Atoi(strings.TrimSpace(editCap.Get()))
						if kind == "reinforce" && strings.TrimSpace(editDeps.Get()) != "" {
							for _, raw := range strings.Split(strings.ReplaceAll(editDeps.Get(), "，", ","), ",") {
								dep, _ := strconv.Atoi(strings.TrimSpace(raw))
								req.DependsOn = append(req.DependsOn, dep)
							}
						}
						game.ControlMission(it, req)
						manageKey.Set("")
					})
				}
				fields := []core.Node{field("group", locales.StudioGroupName, editGroup.Get, editGroup.Set), field("role", locales.StudioRole, editRole.Get, editRole.Set), field("title", locales.StudioAssignment, editTitle.Get, editTitle.Set)}
				if index == 0 {
					fields = append(fields, field("deps", locales.StudioPrerequisites, editDeps.Get, editDeps.Set), action("reinforce", locales.StudioReinforce), field("cap", locales.StudioParallel, editCap.Get, editCap.Set), action("capacity", locales.StudioCapacity))
				} else {
					buttons := []core.Node{action("transfer", locales.StudioTransfer)}
					if m.Tasks[index-1].Status != "integrated" {
						buttons = append(buttons, action("replace", locales.StudioReplace), action("rework", locales.StudioRework))
					}
					if m.Tasks[index-1].Status == "queued" && m.Tasks[index-1].WorkspaceID == "" && len(m.Tasks) > 2 {
						buttons = append(buttons, action("release", locales.StudioWithdraw))
					}
					fields = append(fields, look.line(buttons...))
				}
				fields = append(fields, small("studio-edit-close", lucide.X, func() string { return locales.StudioAdjust(cx) }, func() { manageKey.Set("") }))
				return core.View{Style: core.Style{Gap: 6}, Children: look.rows(fields...)}
			})
		}
		editable := m.NativeSwarm && m.Phase == "stopped" && it.Summary == "" && len(m.Tasks) == len(m.Hires)
		var board []core.Node
		boardTitle := locales.StudioTasks
		if m.NativeSwarm {
			boardTitle = locales.StudioNativeBoard
		}
		if page == "tasks" && len(m.Tasks) > 0 {
			done := 0
			for _, task := range m.Tasks {
				if task.Status == "integrated" {
					done++
				}
			}
			if !terminal {
				board = append(board, look.say(func() string { return fmt.Sprintf("%s   %d / %d", boardTitle(cx), done, len(m.Tasks)) }, 14, ui.Semibold, colors.Text))
			}
			if m.NativeSwarm {
				if editable {
					board = append(board, manage(0))
				}
				running, queued := 0, 0
				for _, t := range m.Tasks {
					if t.Status == "running" {
						running++
					} else if t.Status == "queued" || (m.Phase == "reviewing" && t.Status == "ready" && t.PeerReview == "") {
						queued++
					}
				}
				limit := m.Parallelism
				if limit == 0 {
					limit = min(m.Seats, company().SwarmParallel)
				}
				board = append(board, look.say(func() string {
					return fmt.Sprintf("%s  %d / %d    ·    %s  %d", locales.StudioParallel(cx), running, limit, locales.StudioQueuedTask(cx), queued)
				}, 12, ui.Medium, colors.Muted))
			}
			for i, task := range m.Tasks {
				name := ""
				for _, h := range m.Hires {
					if h.EmployeeID == task.EmployeeID && h.EmployeeID != "" {
						name = h.Name
					}
				}
				var deps []string
				for _, id := range task.DependsOn {
					deps = append(deps, fmt.Sprintf("#%d", id))
				}
				badge := func() string {
					status := locales.StudioQueuedTask(cx)
					switch task.Status {
					case "running":
						status = locales.StudioWorking(cx)
					case "ready":
						status = locales.StudioReadyTask(cx)
					case "blocked":
						status = locales.StudioBlockedTask(cx)
					case "integrated":
						status = locales.StudioIntegratedTask(cx)
					}
					if name != "" {
						status += "   ·   " + name
					}
					if len(deps) > 0 {
						status += "   ·   " + locales.StudioDepends(cx) + " " + strings.Join(deps, ", ")
					}
					return status
				}
				id := fmt.Sprintf("studio-task-%d", i+1)
				children := []core.Node{look.prose(core.Text{Content: fmt.Sprintf("#%d   %s", i+1, task.Title), MaxLines: 3, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(colors.Text)}), look.say(badge, 12, ui.Medium, func() core.Color {
					if task.Status == "blocked" {
						return look.bad()
					}
					return colors.Accent()
				})}
				reportText := strings.TrimSpace(task.Branch + "\n" + task.Report)
				if m.NativeSwarm && len(m.Tasks) > 1 && len(m.Hires) == len(m.Tasks) {
					if g := m.Hires[i].Group; g != "" {
						g += fmt.Sprintf(" · %s #%d", locales.StudioTeamLeader(cx), task.Lead)
						children = append(children, look.say(func() string { return g }, 12, ui.Medium, colors.Muted))
					}
					reviewer := task.Reviewer - 1
					if reviewer >= 0 && reviewer < len(m.Tasks) && m.Tasks[reviewer].PeerReview != "" {
						review := m.Tasks[reviewer].PeerReview
						label := locales.StudioPeer(cx) + " · " + m.Hires[reviewer].Name
						children = append(children, look.say(func() string { return label }, 12, ui.Medium, colors.Muted))
						reportText += "\n\n" + label + "\n" + review
					}
				}
				if editable {
					children = append(children, manage(i+1))
				}
				if task.Failure != "" {
					children = append(children, look.prose(core.Text{Content: task.Failure, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Text), MaxLines: 3}))
				}
				keyTask := it.ID + "/" + id
				if task.WorkspaceID != "" {
					label := children
					toggle := func() {
						if taskOpen.Get() == keyTask {
							taskOpen.Set("")
						} else {
							taskOpen.Set(keyTask)
						}
					}
					line := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
						core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 5}, Children: label},
						theme.Icon(lucide.ChevronRight, 16, colors.Muted),
					}}
					if terminal {
						children = []core.Node{phone.OrderBleed(phone.OrderPress(cx, id+"-open", func() string { return task.Title }, core.Style{Padding: core.Symmetric(10, phone.Inset)}, toggle, line))}
					} else {
						children = []core.Node{motion.Button{TestID: id + "-open", LabelFunc: func() string { return task.Title }, Style: core.Style{Gap: 6, Padding: core.Symmetric(6, 4)}, OnPress: func(core.PressEvent) { toggle() }, Children: []core.Node{line}}}
					}
				}
				if task.WorkspaceID != "" && taskOpen.Get() == keyTask {
					controls := []core.Node{small(id+"-diff", lucide.GitBranch, func() string { return locales.PaneDiff(cx) }, func() { app.OpenWorkspacePane(task.WorkspaceID, state.PaneDiff) }), small(id+"-terminal", lucide.Terminal, func() string { return locales.PaneTerminal(cx) }, func() { app.OpenWorkspacePane(task.WorkspaceID, state.PaneTerminal) })}
					if m.NativeSwarm && task.Branch == "" {
						controls = nil
					}
					if task.SessionID != "" {
						controls = append(controls, small(id+"-chat", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() {
							if !app.OpenSession(task.SessionID) {
								app.OpenWorkspacePane(task.WorkspaceID, state.PaneChat)
								app.SelectSession(task.SessionID)
							}
						}))
					}
					if task.Report != "" {
						key := it.ID + "/" + id
						controls = append(controls, small(id+"-report", lucide.NotebookPen, func() string {
							if expanded.Get() == key {
								return locales.StudioLess(cx)
							}
							return locales.StudioFullReport(cx)
						}, func() {
							if expanded.Get() == key {
								expanded.Set("")
							} else {
								expanded.Set(key)
							}
						}))
						children = append(children, core.Show{When: func() bool { return expanded.Get() == key }, Then: func(cx *core.Scope) core.Node {
							return look.prose(core.Text{Content: reportText, Selectable: core.SelectableOn, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Text)})
						}})
					}
					children = append(children, look.line(controls...))
				}
				board = append(board, look.block(id, children))
			}
		}
		var links []core.Node
		if !terminal && m.NativeSwarm && len(wings()) > 0 {
			office := small("studio-swarm-office", lucide.UsersRound, func() string { return fmt.Sprintf("%s · %d", locales.StudioSwarmOffice(cx), len(m.Tasks)) }, func() { enterWing(0) })
			if page == "tasks" {
				board = append([]core.Node{office}, board...)
			} else {
				links = append(links, office)
			}
		}
		if compact {
			if page != "" {
				var detail []core.Node
				switch page {
				case "tasks":
					detail = board
				case "checks":
					detail = evidence
				case "team":
					detail = []core.Node{look.line(team...), look.line(tools...)}
					if terminal {
						detail = []core.Node{phoneTeam(cx, game, it, names, idx, selected.Set, story, tools)}
					}
				case "handoffs":
					detail = handoffs
				}
				if terminal {
					// The page's header names the part and goes back.
					return core.View{Style: core.Style{Gap: 14}, Children: look.rows(detail...)}
				}
				back := small("studio-summary", lucide.ArrowLeft, func() string { return locales.BrowserBack(cx) }, func() { section.Set("") })
				return core.View{Style: core.Style{Gap: 14}, Children: []core.Node{look.line(back), look.say(func() string { return it.Title }, 19, ui.Semibold, colors.Text), core.View{Style: core.Style{Gap: 12}, Children: detail}}}
			}
			link := func(id string, icon func() *core.SVG, label func(*core.Scope) string, value string) {
				if terminal {
					links = append(links, phone.OrderAction{TestID: "studio-view-" + id, Icon: icon, Text: func() string { return label(cx) }, Value: func() string { return value }, Push: true, OnPress: func() { taskOpen.Set(""); section.Set(id) }})
					return
				}
				links = append(links, motion.Button{TestID: "studio-view-" + id, LabelFunc: func() string { return label(cx) }, OnPress: func(core.PressEvent) { taskOpen.Set(""); section.Set(id) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(14, 6), Gap: 12, CornerRadius: 9, Hover: &core.Style{Background: core.RGBA(0xffffff, .06)}}, Children: []core.Node{
					theme.Icon(icon, 17, colors.Muted), look.say(func() string { return label(cx) }, 15, ui.Medium, colors.Text), core.View{Style: core.Style{FlexGrow: 1}}, look.say(func() string { return value }, 13, ui.Medium, colors.Muted), theme.Icon(lucide.ChevronRight, 16, colors.Muted),
				}})
			}
			if len(m.Tasks) > 0 {
				done := 0
				for _, task := range m.Tasks {
					if task.Status == "integrated" {
						done++
					}
				}
				link("tasks", lucide.NotebookPen, boardTitle, fmt.Sprintf("%d / %d", done, len(m.Tasks)))
			}
			if e := m.Evidence; e != nil {
				link("checks", lucide.CheckCheck, locales.StudioCheck, fmt.Sprintf("%.1f s", float64(e.DurationMS)/1000))
			}
			link("team", lucide.Users, locales.StudioDesk, fmt.Sprint(len(team)))
			if m.Kickoff || len(m.Resources) > 0 {
				label := locales.StudioLessons
				if m.Kickoff {
					label = locales.StudioMinutes
				}
				link("handoffs", lucide.MessageCircle, label, "")
			} else if len(m.Steps) > 0 {
				link("handoffs", lucide.MessageCircle, locales.StudioHandoffs, fmt.Sprint(len(m.Steps)))
			}
			team = nil
		}
		if panelMode.Get() != profile && it.Status != protocol.BotItemInProgress {
			next := small("studio-compose", lucide.Plus, func() string { return locales.StudioNewTask(cx) }, compose)
			if !terminal {
				next = look.line(next)
			}
			links = append(links, next)
		}
		if terminal {
			return phoneMission(cx, missionParts{story: story, facts: context, verdict: verdict, shipping: shipping, links: links, tools: append(tools, actions...), stop: stop})
		}
		return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
			look.line(team...),
			look.prose(core.Text{Content: it.Title, MaxLines: 3, Style: core.Style{FontSize: 20, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)}),
			look.say(func() string {
				if it.Status == protocol.BotItemClosed {
					p, known := record(it.StudioEmployeeID(idx))
					if p.OffDuty || !known && shifts.Get()[it.StudioEmployeeID(idx)] == it.ID {
						return actor + " · " + locales.StudioOffDuty(cx)
					}
				}
				if !compact && m.ActiveID != "" && sessionID != m.ActiveID {
					return actor + " · " + locales.StudioIdle(cx)
				}
				return actor + " · " + studioPhase(cx, it)
			}, 14, ui.Medium, colors.Accent),
			core.View{Style: core.Style{Gap: 9, Padding: core.All(12), CornerRadius: 12}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: context},
			look.line(actions...), core.View{Style: core.Style{Gap: 3}, Children: links},
		}}
	})
	// Company operations read the project in hand, and keep what they find as an order for later.
	scanned := func() protocol.Project {
		for _, p := range app.Projects.Get() {
			if p.ID == project.Get() && p.IsGitRepo {
				return p
			}
		}
		return protocol.Project{}
	}
	saveFinding := func(f protocol.StudioFinding) bool {
		list := plans.GetUntracked()
		brief := strings.TrimSpace(f.Title + "\n" + f.Detail)
		if slices.ContainsFunc(list, func(p studioPlan) bool { return p.Brief == brief && p.Project == f.ProjectID }) {
			return true
		}
		p := studioPlan{ID: fmt.Sprint(time.Now().UnixNano()), Room: "product", Project: f.ProjectID, Brief: brief, Seats: game.Profile.GetUntracked().Seats, Lead: "demo"}
		return storePlans(append([]studioPlan{p}, list...))
	}
	// The order form's hints and gates are the same in the office and on a phone.
	orderHint := func() string {
		if needsLead() {
			return locales.StudioSelectLead(cx)
		}
		if swarmSelected() {
			if !swarmReady() {
				return locales.StudioSwarmSetup(cx)
			}
			return locales.StudioSwarmNote(cx)
		}
		info := locales.StudioReal(cx)
		if candidate().Provider == "demo" {
			info = locales.StudioDemo(cx)
		}
		if candidate().ID == "" {
			info = locales.StudioHire(cx) + " · " + info
		}
		if baseID.Get() != "" {
			return info + " · " + locales.StudioContinue(cx)
		}
		if slices.ContainsFunc(app.Projects.Get(), func(p protocol.Project) bool { return p.ID == project.Get() && p.IsGitRepo }) {
			return info + " · " + locales.StudioTree(cx)
		}
		if project.Get() != "" {
			return info + " · " + locales.StudioFolder(cx)
		}
		return info
	}
	swarmHint := func() string {
		if invalidSwarm() {
			if invalidLimits() {
				return locales.StudioInvalidLimits(cx)
			}
			return locales.StudioSwarmRange(cx)
		}
		if budget(budgetText.Get()) > 0 || kickoff.Get() {
			return locales.StudioBudgetHint(cx)
		}
		return fmt.Sprintf("%s · %d", locales.StudioTurns(cx), 2+2*members())
	}
	cycleHint := func() string {
		if !managed.Get() {
			return locales.StudioCycleGate(cx)
		}
		if swarmSelected() {
			return locales.StudioManagedSwarm(cx)
		}
		if missingMandate() {
			return locales.StudioManagedNeeds(cx)
		}
		if len([]rune(strings.TrimSpace(objective.Get()))) > 500 {
			return locales.StudioObjectiveLimit(cx)
		}
		if strings.TrimSpace(objective.Get()) != "" {
			return locales.StudioObjectiveRules(cx)
		}
		return locales.StudioManagedRules(cx)
	}
	cannotSave := func() bool {
		return invalidSwarm() || linking.Get() || game.Busy.Get() || strings.TrimSpace(brief()) == ""
	}
	cannotDeliver := func() bool { return cannotDispatch() || missingCheck() }
	cannotCycle := func() bool {
		return cannotQueue() || missingCheck() || missingMandate() || invalidCycle() || managed.Get() && len([]rune(strings.TrimSpace(objective.Get()))) > 500 || !protocol.ValidStudioBudget(budget(cycleBudget.Get()))
	}
	// The team size menu offers one to the company's specialists per room.
	seatLimits := func() []core.Node {
		var limits []core.Node
		for n := 1; n <= company().Hires; n++ {
			limits = append(limits, motion.MenuItem{TestID: fmt.Sprintf("studio-limit-%d", n), Text: fmt.Sprint(n), OnSelect: func() { seats.Set(n) }})
		}
		return limits
	}
	pipeline := func() bool {
		report := progress()
		if report.Company {
			return !slices.Contains(report.Stages[:], false)
		}
		for _, ok := range report.Accepted {
			if !ok {
				return false
			}
		}
		return true
	}
	lounge := core.View{TestID: "studio-lounge", Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
		theme.Textf(func() string { return currentRoom().pitch(cx) }, 14, ui.Regular, colors.Text),
		core.Show{When: func() bool { return !upper() && len(resting()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.StudioNoStaff(cx) }, 12, ui.Regular, colors.Muted)
		}},
		core.Each(resting, func(b protocol.Bot) string { return b.ID }, func(cx *core.Scope, b func() protocol.Bot, _ func() int) core.Node {
			return core.View{Style: row, Children: []core.Node{
				theme.Icon(lucide.Bot, 15, colors.Accent),
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{theme.Textf(func() string {
					return b().Name + " · " + locales.StudioResting(cx)
				}, 13, ui.Medium, colors.Text)}},
				small("studio-lounge-"+b().ID, lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() { app.Bots.SelectBot(b().ID) }),
			}}
		}),
	}}
	work := core.View{Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Show{When: pipeline, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "studio-trophy", Style: row, Children: []core.Node{theme.Icon(lucide.Trophy, 18, colors.Accent), theme.Textf(func() string { return locales.StudioTrophy(cx) }, 14, ui.Medium, colors.Text)}}
		}},
		desk, core.Show{When: func() bool { return current().Studio == nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				core.View{Style: row, Children: []core.Node{botPicker, projectPicker, core.Show{When: func() bool { return !swarmSelected() && !native.Get() }, Then: func(cx *core.Scope) core.Node {
					return core.Dynamic(func(*core.Scope) core.Node {
						return picker("studio-seats", lucide.Users, func() string { return fmt.Sprintf("%s · %d", locales.StudioSeats(cx), seatCount()) }, seatLimits())
					})
				}},
					core.Show{When: func() bool { return lead.Get() == "new" }, Then: func(cx *core.Scope) core.Node { return homeConfigMenu(cx, app) }},
				}},
				linkProject,
				core.Show{When: func() bool { return !swarmSelected() }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: row, Children: []core.Node{
						small("studio-native", lucide.UsersRound, func() string {
							if native.Get() {
								return "✓ " + locales.StudioNative(cx)
							}
							return locales.StudioNative(cx)
						}, func() {
							native.Set(!native.Get())
						}),
						theme.Textf(func() string {
							if native.Get() && candidate().Provider != "demo" {
								return locales.StudioNativeCost(cx)
							}
							return locales.StudioNativeNote(cx)
						}, 12, ui.Medium, colors.Muted),
					}}
				}},
				core.Show{When: native.Get, Then: func(cx *core.Scope) core.Node {
					field := func(id string, label func(*core.Scope) string, value func() string, set func(string)) core.Node {
						return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Gap: 4}, Children: []core.Node{
							theme.Textf(func() string { return label(cx) }, 12, ui.Medium, colors.Muted),
							motion.Input{TestID: id, Value: value, OnChange: set, LabelFunc: func() string { return label(cx) }},
						}}
					}
					return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
						core.View{Style: row, Children: []core.Node{
							field("studio-member-count", locales.StudioMemberCount, memberText.Get, memberText.Set),
							field("studio-parallel", locales.StudioParallel, parallelText.Get, parallelText.Set),
						}},
						core.View{Style: row, Children: []core.Node{
							field("studio-quotas", locales.StudioQuotas, quotaText.Get, quotaText.Set),
							field("studio-budget", locales.StudioBudgetUSD, budgetText.Get, budgetText.Set),
						}},
						small("studio-kickoff", lucide.MessageCircle, func() string {
							if kickoff.Get() {
								return "✓ " + locales.StudioKickoff(cx)
							}
							return locales.StudioKickoff(cx)
						}, func() { kickoff.Set(!kickoff.Get()) }),
						core.Show{When: kickoff.Get, Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string {
								return fmt.Sprintf("%s · %d + %s", locales.StudioTurns(cx), 2+2*members(), locales.StudioExtraTurns(cx))
							}, 12, ui.Medium, colors.Accent)
						}},
						theme.Textf(swarmHint, 12, ui.Medium, colors.Accent),
					}}
				}},
				theme.Textf(orderHint, 12, ui.Regular, colors.Muted),
				core.Show{When: func() bool { return !native.Get() && !swarmSelected() && currentRoom().id == "product" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.StudioDeliveryNote(cx) }, 12, ui.Regular, colors.Muted)
				}},
				motion.Input{TestID: "studio-brief", Multiline: kilnRoom(kind(), currentRoom().id, floorIndex.Get()), Value: brief, OnChange: func(v string) { draft().brief.Set(v) }, LabelFunc: func() string { return locales.StudioBrief(cx) }, PlaceholderFunc: func() string { return locales.StudioBrief(cx) }},
				motion.Input{TestID: "studio-criteria", Value: criteria, OnChange: func(v string) { draft().criteria.Set(v) }, LabelFunc: func() string { return locales.StudioCriteria(cx) }, PlaceholderFunc: func() string { return locales.StudioCriteria(cx) + " · " + locales.StudioCriteriaHint(cx) }},
				core.Show{When: func() bool { return project.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.Input{TestID: "studio-check", Value: check, OnChange: func(v string) { draft().check.Set(v) }, LabelFunc: func() string { return locales.StudioCheck(cx) }, PlaceholderFunc: func() string { return locales.StudioCheckHint(cx) }}
				}},
				core.View{Style: row, Children: []core.Node{
					motion.Action{TestID: "studio-assign", Icon: lucide.Send, Busy: game.Busy.Get, TextFunc: func() string {
						if swarmSelected() || native.Get() {
							return locales.StudioSwarmRun(cx)
						}
						return locales.StudioAssign(cx)
					}, OnPress: func() { dispatch(false, false, false) }, Disabled: cannotDispatch},
					core.Show{When: func() bool { return !native.Get() && !swarmSelected() && currentRoom().id == "product" }, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "studio-deliver", Icon: lucide.Users, TextFunc: func() string { return locales.StudioFullDelivery(cx) }, OnPress: func() { dispatch(true, false, false) }, Busy: game.Busy.Get, Disabled: cannotDeliver}
					}},
					motion.Action{TestID: "studio-save-plan", Size: ui.SizeSmall, Icon: lucide.NotebookPen, TextFunc: func() string { return locales.StudioSavePlan(cx) }, Disabled: cannotSave, OnPress: savePlan},
					small("studio-reset", lucide.Plus, func() string { return locales.StudioNew(cx) }, func() { fresh(project.Get()) }),
				}},
				core.View{Style: row, Children: []core.Node{
					motion.Action{TestID: "studio-enqueue", Icon: lucide.Plus, Size: ui.SizeSmall, TextFunc: func() string { return locales.StudioAddQueue(cx) }, Disabled: cannotQueue, OnPress: func() { dispatch(false, true, false) }},
					core.Show{When: canCycle, Then: func(cx *core.Scope) core.Node {
						return small("studio-cycle", lucide.GitBranch, func() string { return locales.StudioCycle(cx) }, func() { objective.Set(""); managed.Set(false); cyclePreview.Set(!cyclePreview.Get()) })
					}},
				}},
				core.Show{When: func() bool { return canCycle() && cyclePreview.Get() }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
						theme.Textf(func() string {
							return locales.StudioManagerName(cx) + "  ·  " + candidate().Name + "   /   " + projectLabel(project.Get())
						}, 14, ui.Semibold, colors.Accent),
						core.Dynamic(func(cx *core.Scope) core.Node {
							if !managed.Get() {
								return theme.Textf(func() string { return locales.StudioCyclePlan(cx) }, 13, ui.Medium, colors.Text)
							}
							return motion.Input{TestID: "studio-objective", Value: objective.Get, OnChange: objective.Set, LabelFunc: func() string { return locales.StudioObjective(cx) }, PlaceholderFunc: func() string { return locales.StudioObjectiveHint(cx) }}
						}),
						small("studio-managed", lucide.Crown, func() string {
							if managed.Get() {
								return "✓  " + locales.StudioManaged(cx)
							}
							return locales.StudioManaged(cx)
						}, func() { managed.Set(!managed.Get()) }),
						theme.Textf(cycleHint, 12, ui.Regular, colors.Muted),
						small("studio-recruit-heads", lucide.Users, func() string {
							if recruitHeads.Get() {
								return "✓  " + locales.StudioRecruitHeads(cx)
							}
							return "＋  " + locales.StudioRecruitHeads(cx)
						}, func() { recruitHeads.Set(!recruitHeads.Get()) }),
						core.Show{When: recruitHeads.Get, Then: func(cx *core.Scope) core.Node {
							return motion.Input{TestID: "studio-head-models", Value: headModels.Get, OnChange: headModels.Set, LabelFunc: func() string { return locales.StudioHeadModels(cx) }, PlaceholderFunc: func() string { return locales.StudioHeadModelsHint(cx) }}
						}},
						motion.Input{TestID: "studio-cycle-budget", PlaceholderFunc: func() string {
							if managed.Get() && candidate().Provider != "demo" {
								return locales.StudioManagedBudget(cx)
							}
							return locales.StudioCycleBudget(cx)
						}, Value: cycleBudget.Get, OnChange: cycleBudget.Set, LabelFunc: func() string { return locales.StudioBudgetUSD(cx) }},
						motion.Input{TestID: "studio-cycle-turns", Value: cycleTurns.Get, OnChange: cycleTurns.Set, LabelFunc: func() string { return locales.StudioTurnCeiling(cx) }, PlaceholderFunc: func() string { return locales.StudioTurnCeilingHint(cx) }},
						core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{motion.Input{TestID: "studio-turn-minutes", Value: turnMinutes.Get, OnChange: turnMinutes.Set, LabelFunc: func() string { return locales.StudioTurnMinutes(cx) }, PlaceholderFunc: func() string {
								if !managed.Get() {
									return locales.StudioTurnMinutesNoLimit(cx)
								}
								return locales.StudioTurnMinutesHint(cx, strconv.Itoa(company().TurnMinutes))
							}}}},
							core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{motion.Input{TestID: "studio-check-minutes", Value: checkMinutes.Get, OnChange: checkMinutes.Set, LabelFunc: func() string { return locales.StudioCheckMinutes(cx) }, PlaceholderFunc: func() string { return locales.StudioCheckMinutesHint(cx, strconv.Itoa(company().CheckMinutes)) }}}},
						}},
						core.Show{When: func() bool { return project.Get() != "" }, Then: func(cx *core.Scope) core.Node {
							return motion.Input{TestID: "studio-design-check", Value: designCheck, OnChange: func(v string) { draft().designCheck.Set(v) }, LabelFunc: func() string { return locales.StudioDesignCheck(cx) }, PlaceholderFunc: func() string { return locales.StudioDesignCheckHint(cx) }}
						}},
						core.Show{When: func() bool { return project.Get() != "" }, Then: func(cx *core.Scope) core.Node {
							return motion.Input{TestID: "studio-signals", Value: signals.Get, OnChange: signals.Set, LabelFunc: func() string { return locales.StudioSignals(cx) }, PlaceholderFunc: func() string { return locales.StudioSignalsHint(cx) }}
						}},
						core.Show{When: func() bool { return managed.Get() && project.Get() != "" && candidate().Provider != "demo" }, Then: func(cx *core.Scope) core.Node {
							return motion.Input{TestID: "studio-quality-check", Value: qualityCheck, OnChange: func(v string) { draft().qualityCheck.Set(v) }, LabelFunc: func() string { return locales.StudioQualityCheck(cx) }, PlaceholderFunc: func() string { return locales.StudioQualityCheckHint(cx) }}
						}},
						core.Show{When: managed.Get, Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
								small("studio-auto-release", lucide.ShieldCheck, func() string {
									if autoRelease.Get() {
										return "✓  " + locales.StudioAutoRelease(cx)
									}
									return "＋  " + locales.StudioAutoRelease(cx)
								}, func() { autoRelease.Set(!autoRelease.Get()) }),
								motion.Input{TestID: "studio-auto-rounds", Value: autoRounds.Get, OnChange: autoRounds.Set, LabelFunc: func() string { return locales.StudioAutoRounds(cx) }, PlaceholderFunc: func() string { return locales.StudioAutoRoundsHint(cx) }},
								motion.Input{TestID: "studio-repairs", Value: repairs.Get, OnChange: repairs.Set, LabelFunc: func() string { return locales.StudioRepairs(cx) }, PlaceholderFunc: func() string {
									return locales.StudioRepairsHint(cx, strconv.Itoa(protocol.MaxStudioRepairs), strconv.Itoa(company().Repairs))
								}},
								motion.Input{TestID: "studio-watch-hours", Value: watchHours.Get, OnChange: watchHours.Set, LabelFunc: func() string { return locales.StudioWatchHours(cx) }, PlaceholderFunc: func() string { return locales.StudioWatchHoursHint(cx) }},
							}}
						}},
						motion.Action{TestID: "studio-cycle-confirm", Icon: lucide.CheckCheck, Busy: game.Busy.Get, TextFunc: func() string { return locales.StudioCycleStart(cx) }, Disabled: cannotCycle, OnPress: func() { dispatch(false, true, true) }},
					}}
				}},
			}}
		}},
	}}
	// Reception lists the newest assignment of every department and walks to it.
	var desks []core.Node
	for i, r := range rooms {
		if !r.assignable() {
			continue
		}
		desks = append(desks, core.View{Style: row, Children: []core.Node{
			stationIcon(r, kind, floorIndex.Get, 15, colors.Accent),
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				theme.Textf(func() string { return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx) }, 13, ui.Medium, colors.Text),
				core.Text{ContentFunc: func() string {
					last := desksForScope()[r.id]
					if last.ID == "" {
						return locales.StudioNoWork(cx)
					}
					return last.Title + " · " + studioPhase(cx, last)
				}, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
			}},
			small("studio-go-"+r.id, lucide.ArrowRight, func() string { return locales.StudioGo(cx) }, func() { chooseRoom(i); openPanel(department) }),
		}})
	}
	destination := core.NewSignal(cx, 1)
	switchFloor := func(fromHall bool) {
		if hasDraft() || game.Busy.Get() {
			return
		}
		next := destination.Get()
		ws := house.GetUntracked().Products[next]
		floorIndex.Set(next)
		choseRoom = true
		base := find(baseID.Get())
		if ws == "" && base.Studio != nil && base.Studio.Cycle != "" {
			ws = base.WorkspaceID
		}
		if it := latest(ws); it.Studio != nil && it.Studio.Cycle != "" {
			// Navigating to a floor should never navigate back to the newest handoff.
			baseID.Set(it.ID)
			project.Set(it.Studio.ProjectID)
			chooseRoom(1)
		} else if it.ID != "" && house.GetUntracked().levelFor(it) == next {
			show(it)
		} else {
			fresh("")
			chooseRoom(1)
		}
		if fromHall {
			chooseRoom(0)
		}
	}
	liftAction := func(id string, fromHall bool, target int) motion.Action {
		level := func() int {
			if target >= 0 {
				return target
			}
			if floorIndex.Get() == 0 {
				return 1
			}
			return 0
		}
		return motion.Action{TestID: id, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.ArrowRight, Disabled: func() bool {
			return level() == floorIndex.Get() || (fromHall && liftPhase.Get() != inCar) || hasDraft() || game.Busy.Get()
		}, TextFunc: func() string {
			return studioFloorLabel(cx, kind(), level())
		}, OnPress: func() {
			destination.Set(level())
			if fromHall {
				if liftPhase.Get() == inCar {
					liftPhase.Set(departing)
				}
				return
			}
			switchFloor(false)
			menu.Set(false)
		}}
	}
	destinations := func(hall bool) core.Node {
		var children []core.Node
		for level := range floors() {
			if level == floorIndex.Get() {
				continue
			}
			id := "studio-elevator"
			if hall {
				id = "studio-ride"
			}
			if level != 0 && !(floorIndex.Get() == 0 && level == 1) {
				id += fmt.Sprintf("-%d", level+1)
			}
			children = append(children, liftAction(id, hall, level))
		}
		return core.View{Style: core.Style{Gap: 6}, Children: children}
	}
	lobby := core.View{TestID: "studio-lobby", Style: core.Style{Gap: 10, MinWidth: core.Pt(0)}, Children: append([]core.Node{
		theme.Textf(func() string { return studioFloorRoom(kind(), rooms[0], floorIndex.Get()).pitch(cx) }, 14, ui.Regular, colors.Text),
	}, desks...)}
	kilnView := studioKiln(cx, app, departmentView, func() bool { return candidate().Provider == "demo" }, func() string { return draft().brief.GetUntracked() }, func(v string) {
		startBrief()
		d := draft()
		if !strings.Contains(v, locales.KilnInstruction(cx)) {
			v += "\n" + locales.KilnInstruction(cx)
		}
		d.brief.Set(v)
		if old := d.criteria.GetUntracked(); !strings.Contains(old, locales.KilnCriteria(cx)) {
			d.criteria.Set(strings.TrimSpace(old + "\n" + locales.KilnCriteria(cx)))
		}
		departmentView()
	})
	controls := core.Dynamic(func(*core.Scope) core.Node {
		switch currentRoom().kind {
		case roomLobby:
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				core.Show{When: func() bool { return floors() > 1 }, Then: func(cx *core.Scope) core.Node {
					return small("studio-call-lift", lucide.ArrowRight, func() string {
						return fmt.Sprintf("%dF  ↕  1–%dF", floorIndex.Get()+1, floors())
					}, func() { liftCar.Set(1); openPanel(liftPanel) })
				}}, lobby}}
		case roomLounge:
			return lounge
		}
		if kilnView != nil && kilnRoom(kind(), currentRoom().id, floorIndex.Get()) {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				small("studio-kiln", lucide.Box, func() string { return locales.KilnTitle(cx) }, func() { openPanel(kilnPanel) }), work}}
		}
		return work
	})
	// Orders from the phone's control room go to the project picked there, Home's until then. The desktop's go to the office's own.
	phoneProject := core.NewSignal(cx, "")
	controlProject, controlFloor := project.Get, floorIndex
	if terminal {
		// The orders page moves its floor to each new commission; the floor picked in the control room stays.
		controlFloor = core.NewSignal(cx, 0)
		controlProject = func() string {
			switch id := phoneProject.Get(); id {
			case practiceProject:
				return ""
			case "":
				if p := app.Home.Project(); p != nil {
					return p.ID
				}
				return ""
			default:
				return id
			}
		}
	}
	controlDeps := controlRoomDeps{
		app:         app,
		game:        game,
		kind:        kind,
		floors:      floors,
		floorIndex:  controlFloor,
		house:       house,
		items:       items,
		find:        find,
		bots:        roster,
		roomName:    roomName,
		projectID:   controlProject,
		seatCount:   seatCount,
		selectedID:  controlSelectedID,
		focusRoom:   controlFocusRoom,
		focusSeat:   controlFocusSeat,
		emitBeam:    emitBeam,
		exitControl: exitControlRoom,
		defaultStarter: func(roomID string, lvl int) protocol.BotCreateRequest {
			rm := rooms[1]
			for _, r := range rooms {
				if r.id == roomID {
					rm = r
					break
				}
			}
			name := roomLead(company(), rm, lvl)
			provider, model := "demo", "kaji-fast"
			if cfg := app.Home.Config.GetUntracked(); core.Untracked(cx, controlProject) != "" && cfg.Provider != "" {
				provider, model = cfg.Provider, cfg.Model
			}
			return protocol.BotCreateRequest{
				Name:     name,
				Provider: provider,
				Model:    model,
				Purpose:  roomName(roomID, lvl),
			}
		},
	}
	// Phones operate the selected daemon directly. Never mount a GPU view,
	// movement controls or a local game loop on the remote console.
	if terminal {
		stage := slices.IndexFunc(rooms, studioRoom.assignable)
		// A draft belongs to a project and a department. Picking another one in the form takes what was typed along, unless a draft waits there.
		carry := func(pick func()) {
			from := draft()
			pick()
			to := draft()
			if to == from || hasDraft() {
				return
			}
			for _, move := range [][2]*core.Signal[string]{{from.brief, to.brief}, {from.criteria, to.criteria}, {from.check, to.check}, {from.designCheck, to.designCheck}, {from.qualityCheck, to.qualityCheck}} {
				move[1].Set(move[0].Get())
				move[0].Set("")
			}
			from.planID, to.planID = "", from.planID
		}
		// aim points the form at who does the work and where, in a workspace of its own. What is written comes along, and a draft that waited there takes its place.
		aim := func(projectID, roomID string, level int, id string) {
			from := draft()
			carry(func() {
				fresh(projectID)
				floorIndex.Set(min(level, floors()-1))
				chooseRoom(max(stage, slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == roomID && r.assignable() })))
				startBrief()
				newLead(id)
			})
			if to := draft(); to != from && from.brief.Get() != "" {
				written, waiting := from.brief.Get(), to.brief.Get()
				from.brief.Set(waiting)
				to.brief.Set(written)
			}
		}
		pickRoom := func(i int) {
			swarm := native.Get()
			carry(func() { chooseRoom(i); startBrief() })
			native.Set(swarm && !swarmSelected())
		}
		text := signalText
		written := func(read func() string, of func(*assignmentDraft) *core.Signal[string]) formText {
			return formText{read, func(v string) { of(draft()).Set(v) }}
		}
		page := ordersPage{
			app: app, game: game, items: items, find: find, current: current, show: show, reveal: reveal,
			department:   func(it protocol.BotItem) string { return roomName(it.Studio.Room, house.Get().levelFor(it)) },
			projectLabel: projectLabel, section: section, revising: revising, desk: desk,
			complete: func() bool { return find(app.Shell.StudioOrder.Get()).Status == protocol.BotItemClosed && pipeline() },
			newOrder: func() {
				if fresh(project.Get()); !currentRoom().assignable() {
					chooseRoom(stage)
				}
				compose()
			},
			operations: func(cx *core.Scope, back func()) core.Node {
				return companyOperationsPhone(cx, app, game, roomName, find, reveal, scanned, saveFinding, back)
			},
			form: orderForm{
				app: app, game: game, company: company, floors: floors, floor: floorIndex, room: currentRoom, pickRoom: pickRoom, ordering: ordering, aim: aim,
				pickFloor: func(level int) {
					carry(func() {
						// Work that goes on in a workspace stays on its floor, unless it is a company project, which crosses them.
						if base := find(baseID.Get()); base.Studio == nil || base.Studio.Cycle == "" {
							fresh(project.Get())
						}
						floorIndex.Set(level)
					})
				},
				roomLead:   func(r studioRoom) string { return roomLead(company(), r, floorIndex.Get()) },
				continuing: func() bool { return baseID.Get() != "" }, startOver: func() { carry(func() { fresh(project.Get()) }) },
				project: project,
				lead:    lead, candidate: candidate, leadName: leadName, swarm: swarmSelected, seats: seatCount, setSeats: seats.Set,
				pickLead: func(id string) {
					if newLead(id); swarmSelected() {
						native.Set(false)
						app.RefreshProviders()
					}
				},
				brief: written(brief, func(d *assignmentDraft) *core.Signal[string] { return d.brief }), criteria: written(criteria, func(d *assignmentDraft) *core.Signal[string] { return d.criteria }),
				check: written(check, func(d *assignmentDraft) *core.Signal[string] { return d.check }), designCheck: written(designCheck, func(d *assignmentDraft) *core.Signal[string] { return d.designCheck }),
				qualityCheck: written(qualityCheck, func(d *assignmentDraft) *core.Signal[string] { return d.qualityCheck }),
				blocked: func() string {
					switch {
					case needsLead():
						return locales.StudioSelectLead(cx)
					case swarmSelected() && !swarmReady():
						return locales.StudioSwarmSetup(cx)
					case candidate().Paused:
						return candidate().Name + " · " + locales.BotsPausedBadge(cx)
					}
					return ""
				},
				native: native, kickoff: kickoff, members: text(memberText), parallel: text(parallelText), quotas: text(quotaText), budget: text(budgetText), swarmHint: swarmHint,
				canCycle: canCycle, cycling: cyclePreview, managed: managed, recruit: recruitHeads, release: autoRelease, cycleHint: cycleHint,
				objective: text(objective), cycleBudget: text(cycleBudget), cycleTurns: text(cycleTurns), turnMinutes: text(turnMinutes), checkMinutes: text(checkMinutes),
				heads: text(headModels), signals: text(signals), rounds: text(autoRounds), repairs: text(repairs), watch: text(watchHours),
				dispatch: dispatch, cannotDispatch: cannotDispatch, cannotDeliver: cannotDeliver, cannotQueue: cannotQueue, cannotSave: cannotSave, cannotCycle: cannotCycle,
				save: savePlan, plans: plans.Get, deletePlan: deletePlan, loadPlan: loadPlan,
				planPlace: func(p studioPlan) string { return projectLabel(p.Project) + " · " + roomName(p.Room, p.Floor) },
			},
		}
		// The missions stay out of the way of what lies over them: a revision left with its page is dropped, and a mission that opens becomes the current one.
		cx.Effect(func() {
			if slices.ContainsFunc(app.Shell.PhoneRoutes(), func(r state.PhoneRoute) bool { return r.Page == state.PhoneOrders || r.Page == state.PhoneOrder }) {
				return
			}
			cx.Untrack(func() { revising.Set("") })
		})
		cx.Effect(func() {
			id := app.Shell.StudioOrder.Get()
			// An order being written over the mission's page has the form until it is sent or left.
			if ordering.Get() || id == "" || !game.Ready.Get() {
				return
			}
			it := find(id)
			cx.Untrack(func() {
				switch {
				case it.Studio == nil:
					app.Shell.StudioOrder.Set("")
				case current().ID != id:
					show(it)
				}
			})
		})
		out.orders = page
		out.control = newControlPhone(cx, controlDeps, phoneProject)
		return nil
	}
	open := func(i int) {
		if inWing() {
			switch i {
			case studio.ToggleCamera:
				toggleCamera()
			case studio.LiftA, studio.LiftB, studio.ToggleAtlas, studio.ProjectBoard, studio.LiveBoard, studio.Playtest, studio.CEOOffice:
				leaveWing()
			default:
				for _, pod := range wings()[wingIndex.Get()] {
					if pod.room == wingRoom.Get() && i >= 0 && i < len(pod.people) {
						overview.Set(false)
						wingMember.Set(pod.people[i])
						return
					}
				}
			}
			return
		}
		if controlRoom.GetUntracked() {
			switch i {
			case studio.ToggleControlRoom:
				toggleControlRoom()
			case studio.ProjectBoard, studio.CEOOffice:
				controlSelectedID.Set("")
				controlFocusRoom.Set("")
				controlFocusSeat.Set(-1)
			case studio.Department:
				controlFocusSeat.Set(-1)
				if rm := controlFocusRoom.GetUntracked(); rm != "" {
					if idx := slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == rm }); idx >= 0 {
						c := crewOf(idx)
						if c.Employees[0] != "" {
							controlSelectedID.Set(c.Employees[0])
						} else if c.Keys[0] != "" {
							controlSelectedID.Set(c.Keys[0])
						} else {
							controlSelectedID.Set("")
						}
					}
				}
			default:
				if i >= 0 && i < 4 {
					controlFocusSeat.Set(i)
					rm := controlFocusRoom.GetUntracked()
					if rm == "" {
						rm = currentRoom().id
						controlFocusRoom.Set(rm)
					}
					if idx := slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == rm }); idx >= 0 {
						c := crewOf(idx)
						if c.Employees[i] != "" {
							controlSelectedID.Set(c.Employees[i])
						} else if c.Keys[i] != "" {
							controlSelectedID.Set(c.Keys[i])
						}
					}
				}
			}
			return
		}
		switch i {
		case studio.ToggleControlRoom:
			toggleControlRoom()
		case studio.LeaveOffice:
			if leave != nil {
				leave()
			}
		case studio.ResumeFloor:
			menu.Set(false)
		case studio.ToggleCamera:
			toggleCamera()
		case studio.LiftReady:
			if liftPhase.Get() == boarding {
				liftPhase.Set(inCar)
			}
		case studio.LiftTransfer:
			if liftPhase.Get() == departing {
				switchFloor(true)
			}
		case studio.LiftDone:
			menu.Set(false)
			departmentView()
		case studio.LiftA, studio.LiftB:
			// A one-floor company has no other floor to pick.
			if floors() == 1 {
				return
			}
			liftCar.Set(studio.LiftA - i + 1)
			openPanel(liftPanel)
		case studio.ToggleAtlas:
			openPanel(directory)
		case studio.LiveBoard, studio.Playtest:
			openPanel(liveBoard)
		case studio.MeetingTable:
			if !hasDraft() {
				chooseRoom(slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == "meeting" }))
				startBrief()
				native.Set(true)
				kickoff.Set(true)
			}
			openPanel(department)
		case studio.Library:
			openPanel(libraryPanel)
		case studio.Operations:
			openPanel(operationsPanel)
		case studio.ProjectBoard:
			todayOnly.Set(false)
			openPanel(board)
		case studio.CEOOffice:
			filter.Set(0)
			openPanel(executive)
		case studio.Department:
			openPanel(department)
		default:
			selected.Set(i)
			if currentRoom().kind == roomLounge {
				if i >= 0 && i < 4 && crewOf(room.Get()).Keys[i] != "" {
					app.Bots.SelectBot(crewOf(room.Get()).Keys[i])
					return
				}
			}
			if i >= 0 && i < 4 {
				c := crewOf(room.Get())
				id := c.Employees[i]
				if p, ok := record(id); ok {
					if it := find(c.Job); it.Studio != nil {
						for n := 0; n <= len(it.Studio.Hires); n++ {
							if it.StudioEmployeeID(n) == id {
								milestone.Set(it.ID)
								selected.Set(n)
								openPanel(profile)
								return
							}
						}
					}
					employee.Set(p)
					openPanel(personnel)
					return
				}
			}
			if it := desksForScope()[currentRoom().id]; it.Studio != nil && i >= 0 && i < 4 && crewOf(room.Get()).Names[i] != "" {
				show(it)
				selected.Set(i)
				openPanel(profile)
			} else {
				openPanel(department)
			}
		}
	}
	pending := func() []protocol.BotItem {
		list := officeQueue(officeItems(items(), ""))
		slices.SortStableFunc(list, func(a, b protocol.BotItem) int {
			rank := func(it protocol.BotItem) int {
				switch officePriority(it) {
				case 2:
					return 0
				case 3:
					return 1
				case 4:
					return 2
				}
				return 3
			}
			if rank(a) == 3 && rank(b) == 3 {
				if a.Studio.Priority != b.Studio.Priority {
					return b.Studio.Priority - a.Studio.Priority
				}
				return a.CreatedAt.Compare(b.CreatedAt)
			}
			return rank(a) - rank(b)
		})
		return list
	}
	total := func() officeSummary {
		data := summarizeOffice(items(), roster(), time.Now())
		known := map[string]bool{}
		for _, p := range officeRoster(items(), roster()) {
			known[p.key] = true
		}
		for _, p := range game.Staff.Get() {
			if !known[p.ID] {
				data.staff++
			}
		}
		return data
	}
	visible := func() []protocol.BotItem {
		list := pending()
		if n := filter.Get(); n != 0 {
			list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return officePriority(it) != n })
		}
		return list
	}
	queue := core.View{TestID: "studio-inbox", Style: core.Style{Gap: 8}, Children: []core.Node{
		core.View{Style: row, Children: []core.Node{
			theme.Textf(func() string {
				title := locales.StudioAllWork(cx)
				switch filter.Get() {
				case 2:
					title = locales.StudioIssues(cx)
				case 3:
					title = locales.StudioApprovals(cx)
				case 4:
					title = locales.StudioInFlight(cx)
				}
				return fmt.Sprintf("%s   %d", title, len(visible()))
			}, 14, ui.Semibold, colors.Text),
			core.Show{When: func() bool { return filter.Get() != 0 }, Then: func(cx *core.Scope) core.Node {
				return small("studio-unfilter", lucide.X, func() string { return locales.StudioAllWork(cx) }, func() { filter.Set(0) })
			}},
		}},
		core.Show{When: func() bool { return len(visible()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string { return locales.StudioClear(cx) }, 14, ui.Medium, colors.Text)
		}},
		core.Each(visible, func(it protocol.BotItem) string { return it.ID }, func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
			return motion.Button{TestID: "studio-pending-" + item().ID, OnPress: func(core.PressEvent) {
				choseRoom = true
				show(item())
				if m := item().Studio; m.ActiveID != "" {
					for i, h := range m.Hires {
						if h.SessionID == m.ActiveID || slices.ContainsFunc(m.Tasks, func(t protocol.StudioTask) bool { return t.SessionID == m.ActiveID && t.EmployeeID == h.EmployeeID }) {
							selected.Set(i + 1)
						}
					}
				}
			}, LabelFunc: func() string { return item().Title }, Style: core.Style{Padding: core.All(12), Gap: 6, CornerRadius: 12}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
				theme.Textf(func() string {
					it := item()
					phase := studioPhase(cx, it)
					if it.Studio.Phase == "review" {
						phase = locales.StudioAwaiting(cx)
					}
					dept := roomName(it.Studio.Room, house.Get().levelFor(it))
					if it.Studio.Cycle != "" {
						if it.Studio.Stage == len(protocol.StudioCycle)-1 {
							dept = locales.StudioFinance(cx)
						}
						phase = fmt.Sprintf("%02d/%d  %s", it.Studio.Stage+1, len(protocol.StudioCycle), phase)
						dept = fmt.Sprintf("%dF · %s", it.Studio.Level+1, dept)
					}
					return phase + "   ·   " + dept + "   /   " + it.Studio.Lead
				}, 13, ui.Semibold, func() core.Color {
					if item().Studio.Phase == "stopped" {
						return core.RGB(0xff918a)
					}
					if officePriority(item()) == 3 {
						return gold()
					}
					return colors.Accent()
				}),
				core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 2, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(colors.Text)},
				theme.Textf(func() string {
					it := item()
					m := it.Studio
					label := projectLabel(m.ProjectID)
					if m.Provider == "demo" {
						label = locales.StudioPracticeTag(cx) + " · " + label
					}
					if m.ActiveID != "" {
						stage, name := m.Room, m.Lead
						for _, h := range m.Hires {
							if h.SessionID == m.ActiveID {
								name = nonEmptyStr(h.Name, h.Role)
							}
						}
						if n := len(m.Steps); n > 0 && m.Steps[n-1].Report == "" {
							stage = m.Steps[n-1].Room
						}
						label += "   ·   " + locales.StudioActiveStage(cx) + " " + roomName(stage, m.Level) + " / " + name
					}
					return label + "    " + it.UpdatedAt.Local().Format("01/02 15:04")
				}, 12, ui.Regular, colors.Muted),
				core.Show{When: func() bool { return item().WaitReason != "" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return item().WaitReason }, 12, ui.Regular, colors.Muted)
				}},
			}}
		}),
	}}
	stacked := func(nodes ...core.Node) core.Node { return core.View{Style: core.Style{Gap: 14}, Children: nodes} }
	mapView := core.View{TestID: "studio-directory", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10}, Children: tabs}
	decorate := func(edit func(*officeFloors, int)) {
		prefs := house.GetUntracked()
		edit(&prefs, floorIndex.Get())
		if err := house.Set(prefs); err != nil {
			app.NotifyError(err.Error())
		}
	}
	suite := core.View{Style: row, Children: []core.Node{
		small("studio-finish", lucide.Palette, func() string {
			return locales.StudioMaterials(cx) + " · " + []string{locales.StudioOak(cx), locales.StudioStone(cx), locales.StudioSea(cx)}[house.Get().Finish[floorIndex.Get()]%3]
		}, func() { decorate(func(f *officeFloors, i int) { f.Finish[i] = (f.Finish[i] + 1) % 3 }) }),
		small("studio-furniture", lucide.FolderOpen, func() string {
			return locales.StudioFurniture(cx) + " · " + []string{locales.StudioCafe(cx), locales.StudioLibrary(cx), locales.StudioGallery(cx)}[house.Get().Furniture[floorIndex.Get()]%3]
		}, func() { decorate(func(f *officeFloors, i int) { f.Furniture[i] = (f.Furniture[i] + 1) % 3 }) }),
		small("studio-plants", lucide.Palette, func() string {
			if house.Get().HidePlants[floorIndex.Get()] {
				return "+ " + locales.StudioPlanters(cx)
			}
			return "✓ " + locales.StudioPlanters(cx)
		}, func() { decorate(func(f *officeFloors, i int) { f.HidePlants[i] = !f.HidePlants[i] }) }),
		small("studio-decor", lucide.Palette, func() string {
			mode := locales.StudioDay(cx)
			if house.Get().Evening[floorIndex.Get()] {
				mode = locales.StudioNight(cx)
			}
			return locales.StudioStyle(cx) + " · " + mode
		}, func() {
			prefs := house.GetUntracked()
			prefs.Evening[floorIndex.Get()] = !prefs.Evening[floorIndex.Get()]
			if err := house.Set(prefs); err != nil {
				app.NotifyError(err.Error())
			}
		}),
		core.Dynamic(func(cx *core.Scope) core.Node { return destinations(false) }),
	}}
	openFile := func(p protocol.StudioEmployee) {
		employee.Set(p)
		for i, r := range rooms {
			if r.id == p.Room {
				chooseRoom(i)
				break
			}
		}
		openPanel(personnel)
	}
	staffFile := func(cx *core.Scope) core.Node {
		saved := employee.Get()
		name := core.NewSignal(cx, saved.Name)
		skill := core.NewSignal(cx, saved.Skill)
		provider := core.NewSignal(cx, saved.Provider)
		model := core.NewSignal(cx, saved.Model)
		home := core.NewSignal(cx, saved.Room)
		seat := core.NewSignal(cx, saved.Seat)
		manager := saved.ID != "" && saved.Seat == 0
		look := core.NewSignal(cx, saved.Look)
		var departments []core.Node
		for _, r := range rooms {
			if !r.assignable() {
				continue
			}
			departments = append(departments, motion.MenuItem{TestID: "studio-home-" + r.id, Icon: studio.StationIcon(kind(), r.id, floorIndex.Get()), TextFunc: func() string { return studioFloorRoom(kind(), r, floorIndex.Get()).title(cx) }, OnSelect: func() { home.Set(r.id); seat.Set(0) }})
		}
		var fields []core.Node
		if manager {
			fields = append(fields, theme.Textf(func() string { return saved.Name + " · " + locales.StudioManager(cx) }, 16, ui.Semibold, gold))
		} else {
			fields = append(fields, motion.Input{TestID: "studio-name", Value: name.Get, OnChange: name.Set, LabelFunc: func() string { return locales.StudioPersonName(cx) }, PlaceholderFunc: func() string { return locales.StudioPersonName(cx) }})
		}
		fields = append(fields, motion.Input{TestID: "studio-skill", Value: skill.Get, OnChange: skill.Set, LabelFunc: func() string { return locales.StudioSkill(cx) }, PlaceholderFunc: func() string { return locales.StudioSkill(cx) }})
		if !manager {
			fields = append(fields, motion.Input{TestID: "studio-worker-provider", Value: provider.Get, OnChange: provider.Set, LabelFunc: func() string { return locales.StudioWorkerProvider(cx) }}, motion.Input{TestID: "studio-worker-model", Value: model.Get, OnChange: model.Set, LabelFunc: func() string { return locales.StudioWorkerModel(cx) }})
		}
		var positions []core.Node
		positions = append(positions, picker("studio-home", lucide.FolderOpen, func() string { return roomTitleFor(home.Get()) }, departments))
		if !manager {
			var seats []core.Node
			for i := 0; i <= company().Hires; i++ {
				seats = append(seats, motion.MenuItem{TestID: fmt.Sprintf("studio-seat-%d", i), TextFunc: func() string {
					if i == 0 {
						return locales.StudioFreeSeat(cx)
					}
					return fmt.Sprintf("%s %d", locales.StudioHomeSeat(cx), i)
				}, OnSelect: func() { seat.Set(i) }})
			}
			positions = append(positions, picker("studio-seat", lucide.Users, func() string {
				if seat.Get() == 0 {
					return locales.StudioFreeSeat(cx)
				}
				return fmt.Sprintf("%s %d", locales.StudioHomeSeat(cx), seat.Get())
			}, seats))
		}
		looks := []string{"Mira", "Ken", "Luna", "Scout", "Pilot", "Maker"}
		fields = append(fields, core.View{Style: row, Children: positions}, core.View{Style: row, Children: []core.Node{
			small("studio-look", lucide.Bot, func() string { return locales.StudioLook(cx) + " · " + looks[look.Get()%6] }, func() { look.Set((look.Get() + 1) % 6) }),
		}})
		save := func(off bool) {
			p := saved
			p.Provider, p.Model = provider.Get(), model.Get()
			p.Name, p.Skill, p.Room, p.Seat, p.Look, p.OffDuty = name.Get(), skill.Get(), home.Get(), seat.Get(), look.Get(), off
			game.Employ(p, func(updated protocol.StudioEmployee) {
				if panelMode.Get() == personnel && employee.Get().ID == saved.ID {
					openFile(updated)
					openPanel(people)
				}
			})
		}
		actions := []core.Node{motion.Action{TestID: "studio-save-employee", Icon: lucide.CheckCheck, Busy: game.Busy.Get, Disabled: func() bool { return strings.TrimSpace(name.Get()) == "" || strings.TrimSpace(skill.Get()) == "" }, TextFunc: func() string {
			if saved.ID == "" {
				return locales.StudioRecruit(cx)
			}
			return locales.StudioSaveStaff(cx)
		}, OnPress: func() { save(saved.OffDuty) }}}
		if saved.ID != "" {
			actions = append(actions, small("studio-shift", lucide.Coffee, func() string {
				if saved.OffDuty {
					return locales.StudioResumeShift(cx)
				}
				return locales.StudioEndShift(cx)
			}, func() { save(!saved.OffDuty) }))
		}
		actions = append(actions, small("studio-all-staff", lucide.Users, func() string { return locales.StudioBackRoster(cx) }, func() { openPanel(people) }))
		fields = append(fields, core.View{Style: row, Children: actions})
		if saved.ID != "" {
			fields = append(fields, theme.Textf(func() string { return locales.StudioJoin(cx) + " · " + saved.HiredAt.Local().Format("2006-01-02") }, 12, ui.Regular, colors.Muted))
			fields = append(fields, core.Dynamic(func(cx *core.Scope) core.Node {
				var entries []core.Node
				for _, it := range officeItems(items(), "") {
					for n := 0; n <= len(it.Studio.Hires); n++ {
						if it.StudioEmployeeID(n) == saved.ID {
							entries = append(entries, small("studio-assignment-"+it.ID, lucide.NotebookPen, func() string { return it.Title + " · " + studioPhase(cx, it) }, func() { show(it); selected.Set(n); openPanel(profile) }))
							break
						}
					}
				}
				return stacked(entries...)
			}))
		}
		return stacked(fields...)
	}
	peopleView := core.Dynamic(func(cx *core.Scope) core.Node {
		var links []core.Node
		links = append(links, small("studio-recruit", lucide.Plus, func() string { return locales.StudioRecruit(cx) }, func() {
			id := currentRoom().id
			if !currentRoom().assignable() {
				id = "product"
			}
			openFile(protocol.StudioEmployee{Level: floorIndex.Get(), Upper: upper(), Room: id, Look: protocol.DefaultStudioHireLook(id, staffHere())})
		}))
		for _, p := range staffHere() {
			links = append(links, small("studio-person-"+p.ID, lucide.Bot, func() string {
				status := p.Skill
				if p.OffDuty {
					status = locales.StudioOffDuty(cx)
				} else {
					for _, it := range officeQueue(officeItems(items(), "")) {
						match := false
						for n := 0; n <= len(it.Studio.Hires); n++ {
							if it.StudioEmployeeID(n) == p.ID {
								match = true
								break
							}
						}
						if match {
							status = studioPhase(cx, it)
							break
						}
					}
				}
				return p.Name + " · " + roomName(p.Room, p.Level) + " · " + status
			}, func() { openFile(p) }))
		}
		for _, person := range officeRoster(items(), roster()) {
			if _, ok := record(person.key); ok {
				continue
			}
			it := person.item
			if it.Studio == nil {
				links = append(links, small("studio-person-"+person.key, lucide.Bot, func() string { return person.name + " · " + locales.StudioResting(cx) }, func() { app.Bots.SelectBot(person.key) }))
				continue
			}
			links = append(links, small("studio-person-"+person.key, lucide.Bot, func() string {
				status := studioPhase(cx, it)
				if it.Status == protocol.BotItemClosed {
					status = locales.StudioIdle(cx)
					if shifts.Get()[person.key] == it.ID {
						status = locales.StudioOffDuty(cx)
					}
				}
				for _, r := range rooms {
					if r.id == it.Studio.Room {
						return person.name + " · " + studioFloorRoom(kind(), r, floorIndex.Get()).title(cx) + " · " + status
					}
				}
				return person.name + " · " + status
			}, func() { choseRoom = true; show(it); selected.Set(person.seat); openPanel(profile) }))
		}
		if len(links) == 0 {
			return theme.Textf(func() string { return locales.StudioNoStaff(cx) }, 14, ui.Medium, colors.Muted)
		}
		return core.View{TestID: "studio-roster", Style: core.Style{Gap: 10}, Children: links}
	})
	metric := func(id string, label func(*core.Scope) string, value func(officeSummary) int, tint func() core.Color, priority int) core.Node {
		title := func() string { return label(cx) }
		return motion.Button{TestID: "studio-" + id, LabelFunc: func() string { return fmt.Sprintf("%s %d", title(), value(total())) }, OnPress: func(core.PressEvent) {
			if priority == 0 {
				todayOnly.Set(true)
				openPanel(board)
				return
			}
			filter.Set(priority)
			openPanel(inbox)
		}, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(70), Gap: 5, Padding: core.Symmetric(12, 9), CornerRadius: 12}, StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(tint(), .1)}
		}, Children: []core.Node{
			theme.Textf(func() string { return fmt.Sprint(value(total())) }, 24, ui.Semibold, tint),
			theme.Textf(title, 12, ui.Medium, white),
		}}
	}
	dashboard := stacked(
		core.View{Style: row, Children: []core.Node{
			theme.Textf(func() string { return locales.StudioOperations(cx) }, 16, ui.Semibold, white),
			core.View{Style: core.Style{FlexGrow: 1}},
			small("studio-exec-control-room", lucide.Radio, func() string { return locales.StudioControlRoom(cx) }, enterControlRoom),
			small("studio-people", lucide.Users, func() string { return locales.StudioTeam(cx) + " · " + fmt.Sprint(total().staff) }, func() { openPanel(people) }),
			motion.Action{TestID: "studio-new-work", Size: ui.SizeSmall, Icon: lucide.Plus, TextFunc: func() string { return locales.StudioNewTask(cx) }, OnPress: func() {
				chooseRoom(1)
				milestone.Set("")
				departmentView()
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
			metric("decisions", locales.StudioApprovals, func(v officeSummary) int { return v.decisions }, gold, 3),
			metric("issues", locales.StudioIssues, func(v officeSummary) int { return v.blocked }, func() core.Color { return core.RGB(0xffa69a) }, 2),
			metric("running", locales.StudioInFlight, func(v officeSummary) int { return v.running }, func() core.Color { return core.RGB(0x91ccff) }, 4),
			metric("today", locales.StudioTodayDone, func(v officeSummary) int { return v.today }, func() core.Color { return core.RGB(0x80e3bc) }, 0),
		}},
		theme.Textf(func() string {
			v := total()
			cost := "—"
			if v.cost > 0 {
				cost = fmt.Sprintf("%.4f", v.cost)
			}
			return locales.StudioDaily(cx) + "  " + cost
		}, 13, ui.Medium, colors.Muted),
		core.Show{When: func() bool {
			return slices.ContainsFunc(items(), func(it protocol.BotItem) bool { return it.Studio != nil && it.Studio.ManagerID != "" })
		}, Then: func(cx *core.Scope) core.Node {
			return operatingReports(cx, game, roomName, func(id string) { show(find(id)) })
		}},
		companyOperations(cx, game, roomName, find, show, scanned, saveFinding),
		queue, backlog,
		theme.Textf(func() string {
			return projectName() + " · " + locales.StudioProgress(cx) + "  " + progress().Progress()
		}, 15, ui.Semibold, colors.Text),
		theme.Textf(func() string { return fmt.Sprintf("CEO   Lv.%d   ·   %d XP", 1+xp()/300, xp()) }, 13, ui.Medium, gold),
		suite, dockIconPicker(cx, app))
	employeeHistory := core.Dynamic(func(cx *core.Scope) core.Node {
		it := current()
		key := it.StudioEmployeeID(selected.Get())
		var nodes []core.Node
		for _, old := range officeItems(items(), "") {
			if old.ID == it.ID || key == "" {
				continue
			}
			for seat := 0; seat <= len(old.Studio.Hires); seat++ {
				if old.StudioEmployeeID(seat) != key {
					continue
				}
				nodes = append(nodes, small("studio-past-"+old.ID, lucide.NotebookPen, func() string { return old.Title }, func() { show(old); selected.Set(seat); openPanel(profile) }))
				break
			}
		}
		return stacked(nodes...)
	})
	libraryQuery := core.NewSignal(cx, "")
	library := func() core.Node {
		return stacked(motion.Input{TestID: "studio-library-query", Value: libraryQuery.Get, OnChange: libraryQuery.Set, LabelFunc: func() string { return locales.StudioProjectLibrary(cx) }}, core.Dynamic(func(cx *core.Scope) core.Node {
			query := strings.ToLower(strings.TrimSpace(libraryQuery.Get()))
			var entries []core.Node
			for _, old := range officeItems(items(), "") {
				if old.Status != protocol.BotItemClosed || old.Studio.Phase != "review" || old.Studio.ProjectID != project.Get() {
					continue
				}
				text := old.Title + "\n" + old.Summary + "\n" + old.Studio.Minutes
				for _, h := range old.Studio.Hires {
					text += "\n" + h.Name + " " + h.Role + " " + h.Group + " " + h.Report
				}
				if query != "" && !strings.Contains(strings.ToLower(text), query) {
					continue
				}
				entries = append(entries, small("studio-record-"+old.ID, lucide.NotebookPen, func() string { return fmt.Sprintf("#%d · %s", old.Number, old.Title) }, func() { show(old) }), core.Text{Content: old.Summary, MaxLines: 4, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Muted)})
			}
			if len(entries) == 0 {
				return theme.Textf(func() string { return locales.StudioEmpty(cx) }, 13, ui.Regular, colors.Muted)
			}
			return stacked(entries...)
		}))
	}
	operations := func() core.Node {
		var entries []core.Node
		it := find(baseID.Get())
		if it.Studio != nil && it.Studio.Provider != "demo" && it.Studio.Check != "" {
			for _, ws := range app.Workspaces.Get() {
				if ws.ID != it.WorkspaceID || ws.Archived {
					continue
				}
				entries = append(entries, theme.Textf(func() string { return projectLabel(it.Studio.ProjectID) + " · " + ws.Title }, 14, ui.Semibold, colors.Text), core.Text{Content: it.Studio.Check, MaxLines: 4, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}, small("studio-continuous", lucide.CalendarClock, func() string { return locales.StudioContinuous(cx) }, func() {
					app.StudioScheduleHost = app.ActiveHostID.GetUntracked()
					app.StudioScheduleDraft = &protocol.Schedule{Name: projectLabel(it.Studio.ProjectID) + " · " + locales.StudioContinuous(cx), WorkspaceID: ws.ID, Cwd: ws.Cwd, Provider: it.Studio.Provider, Model: it.Studio.Model, EveryMs: time.Hour.Milliseconds(), MaxRuns: 24, PreRun: &protocol.ScheduleHook{Command: it.Studio.Check}, Prompt: "The project verification command passed. Review the working tree for regressions and report concrete evidence only. Do not change files, commit, publish or deploy."}
					app.OpenAutomations(state.AutomationsSchedules)
				}))
				for _, sc := range app.Schedules.Get() {
					if sc.WorkspaceID == ws.ID && !sc.Completed {
						entries = append(entries, theme.Textf(func() string { return sc.Name + " · " + scheduleCadenceLabel(cx, sc) + " · " + sc.LastStatus }, 13, ui.Medium, colors.Muted))
					}
				}
			}
		}
		entries = append(entries, small("studio-schedules", lucide.CalendarClock, func() string { return locales.NavSchedules(cx) }, func() { app.OpenAutomations(state.AutomationsSchedules) }), small("studio-workflows", lucide.Workflow, func() string { return locales.StudioReleaseFlow(cx) }, func() { app.OpenAutomations(state.AutomationsWorkflows) }), small("studio-ops-live", lucide.ChartLine, func() string { return locales.StudioLiveBoard(cx) }, func() { openPanel(liveBoard) }))
		return stacked(entries...)
	}
	contents := core.Dynamic(func(cx *core.Scope) core.Node {
		switch panelMode.Get() {
		case libraryPanel:
			return library()
		case kilnPanel:
			if kilnView != nil {
				return kilnView()
			}
			return controls
		case googlePanel:
			return googleWorkspace(cx, app, func() { openPanel(board) })
		case operationsPanel:
			return operations()
		case directory:
			return mapView
		case board:
			if todayOnly.Get() {
				return stacked(small("studio-all-history", lucide.NotebookPen, func() string { return locales.StudioHistory(cx) }, func() { todayOnly.Set(false) }), history)
			}
			return stacked(theme.Textf(func() string { return projectName() + " · " + progress().Progress() }, 15, ui.Semibold, gold),
				core.View{Style: row, Children: append([]core.Node{small("studio-library", lucide.NotebookPen, func() string { return locales.StudioProjectLibrary(cx) }, func() { openPanel(libraryPanel) }), small("studio-ops", lucide.CalendarClock, func() string { return locales.NavAutomations(cx) }, func() { openPanel(operationsPanel) }), small("studio-meeting", lucide.MessageCircle, func() string { return locales.StudioMeeting(cx) }, func() { open(studio.MeetingTable) })}, googleEntry(func() { openPanel(googlePanel) })...)}, lobby, history)
		case inbox:
			return queue
		case personnel:
			return staffFile(cx)
		case people:
			return peopleView
		case executive:
			return dashboard
		case profile:
			return stacked(desk, small("studio-back-dept", lucide.ArrowRight, func() string { return locales.StudioDepartment(cx) }, func() { selected.Set(0); departmentView() }), employeeHistory)
		}
		if currentRoom().assignable() {
			return stacked(controls, core.Dynamic(func(cx *core.Scope) core.Node {
				if current().Studio != nil {
					return nil
				}
				var links []core.Node
				for _, old := range floorItems() {
					if old.Studio.Room != currentRoom().id || old.ID == milestone.Get() {
						continue
					}
					if len(links) == 0 {
						links = append(links, theme.Textf(func() string { return locales.StudioRoomHistory(cx) }, 13, ui.Semibold, colors.Muted))
					}
					links = append(links, small("studio-room-item-"+old.ID, lucide.NotebookPen, func() string { return old.Title + " · " + studioPhase(cx, old) }, func() { show(old) }))
				}
				return stacked(links...)
			}))
		}
		return controls
	})
	panelTitle := func() string {
		switch panelMode.Get() {
		case libraryPanel:
			return locales.StudioProjectLibrary(cx)
		case kilnPanel:
			return locales.KilnTitle(cx)
		case googlePanel:
			return "Google Workspace"
		case operationsPanel:
			return locales.NavAutomations(cx)
		case directory:
			return studioFloorLabel(cx, kind(), floorIndex.Get()) + "   /   " + locales.StudioMap(cx)
		case board:
			return locales.StudioBoard(cx)
		case inbox:
			return locales.StudioInbox(cx)
		case personnel:
			if employee.Get().ID == "" {
				return locales.StudioRecruit(cx)
			}
			return locales.StudioRecord(cx)
		case people:
			return locales.StudioStaff(cx)
		case executive:
			return locales.StudioCEO(cx)
		case profile:
			return currentRoom().title(cx) + " · " + locales.StudioProfile(cx)
		}
		return currentRoom().title(cx)
	}

	below := func() core.Points { return max(15, cx.Env().TitleBar().Top+4) + 56 }
	liftPicker := core.Show{When: func() bool { return menu.Get() && panelMode.Get() == liftPanel }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-lift-picker", Style: core.Style{Position: core.Absolute, Bottom: core.Pt(40), Left: core.Pt(16), Right: core.Pt(16), AlignItems: core.AlignCenter}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.All(14), Gap: 14, CornerRadius: 18, Background: glass}, Children: []core.Node{
				theme.Textf(func() string { return fmt.Sprintf("%c · %dF", 'A'+liftCar.Get()-1, floorIndex.Get()+1) }, 16, ui.Semibold, gold),
				core.Dynamic(func(cx *core.Scope) core.Node { return destinations(true) }),
				motion.IconButton{TestID: "studio-lift-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() {
					if liftPhase.Get() < departing {
						liftPhase.Set(leaving)
					}
				}},
			}}}}
	}}
	panel := core.Show{When: func() bool { return menu.Get() && panelMode.Get() != liftPanel && panelMode.Get() != liveBoard }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "studio-dialog", StyleFunc: func() core.Style {
			style := core.Style{Top: core.Pt(below())}
			if panelMode.Get() == directory {
				style.MaxHeight = core.Pt(478)
			}
			if cx.Env().Window().Width < 740 {
				style.Width = core.Pt(max(180, cx.Env().Window().Width-108))
			}
			return style
		}, Style: core.Style{Position: core.Absolute, Right: core.Pt(20), Bottom: core.Pt(25), Width: core.Pct(54), MaxWidth: core.Pt(486), Padding: core.All(19), CornerRadius: 21, Gap: 12, Overflow: core.Hidden, Background: core.RGBA(0x101e35, .92), Borders: core.Edges{Top: 2}, BorderColors: core.EdgeColors{Top: gold()}}, Children: []core.Node{
			core.View{Style: row, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					icon := lucide.Sparkles
					switch panelMode.Get() {
					case directory:
						icon = lucide.Map
					case board, libraryPanel:
						icon = lucide.FolderKanban
					case people, personnel:
						icon = lucide.Users
					case executive:
						icon = lucide.Crown
					case inbox:
						icon = lucide.ConciergeBell
					case kilnPanel:
						icon = lucide.Box
					case department, profile:
						icon = studio.StationIcon(kind(), currentRoom().id, floorIndex.Get())
					}
					return theme.Icon(icon, 19, gold)
				}),
				theme.Textf(panelTitle, 17, ui.Semibold, gold),
				core.View{Style: core.Style{FlexGrow: 1}},
				motion.IconButton{TestID: "studio-refresh", Icon: lucide.RefreshCw, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: game.Refresh},
				motion.IconButton{TestID: "studio-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { menu.Set(false) }},
			}},
			core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Gap: 20}, Children: []core.Node{contents}}}},
		}}
	}}
	type visit struct {
		level, index int
		clock        string
	}
	visits := core.NewSignal(cx, [2]visit{})
	cx.Effect(func() {
		level, index := floorIndex.Get(), room.Get()
		previous := visits.GetUntracked()
		if previous[0].clock != "" && previous[0].level == level && previous[0].index == index {
			return
		}
		visits.Set([2]visit{{level, index, time.Now().Format("15:04")}, previous[0]})
	})
	showKeys := core.NewSignal(cx, false)
	summary := core.NewMemo(cx, total).Get
	surface := core.RGBA(0x0b1a31, .94)
	muted := func() core.Color { return core.RGB(0xb5c9e1) }
	teal := func() core.Color { return core.RGB(0x77e6cc) }
	boardButton := func() { todayOnly.Set(false); openPanel(board) }
	assignTask := func() {
		target := room.Get()
		if !currentRoom().assignable() {
			target = 1
		}
		chooseRoom(target)
		milestone.Set("")
		openPanel(department)
	}
	hud := core.Show{When: func() bool { return !inWing() && !controlRoom.Get() }, Then: func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			win := cx.Env().Window()
			smallWindow := win.Width < 920 || win.Height < 610
			browsing := menu.Get()
			slim := collapsed.Get() || smallWindow || browsing
			top := max(15, cx.Env().TitleBar().Top+4)
			oneLine := func(label func() string) core.Text {
				text := theme.Textf(label, 13, ui.Medium, white)
				text.MaxLines = 1
				text.Style.FlexGrow = 1
				text.Style.FlexBasis = core.Pt(0)
				text.Style.MinWidth = core.Pt(0)
				return text
			}
			action := func(id string, icon func() *core.SVG, label func() string, press func(), primary, iconOnly bool) core.Node {
				tint := gold
				ink := white
				style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 7, Height: core.Pt(40), Padding: core.Symmetric(0, 11), CornerRadius: 11}
				if primary {
					style.Background = gold()
					tint = midnight
					ink = midnight
				}
				nodes := []core.Node{theme.Icon(icon, 18, tint)}
				if !iconOnly {
					key := ""
					display := label
					switch id {
					case "studio-camera":
						key = "V"
						display = func() string { return strings.TrimSuffix(label(), " · V") }
					case "studio-interact":
						key = "F"
					case "studio-control-room":
						key = "C"
					}
					nodes = append(nodes, theme.Textf(display, 14, ui.Semibold, ink))
					if key != "" && !smallWindow {
						nodes = append(nodes, core.View{Style: core.Style{Padding: core.Symmetric(3, 6), CornerRadius: 5, Background: core.RGB(0x314761)}, Children: []core.Node{theme.Text(key, 11, ui.Semibold, white)}})
					}
				}
				return motion.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: style, Children: nodes}
			}
			floorTitle := func() string { return studioFloorLabel(cx, kind(), floorIndex.Get()) }
			home := action("studio-company", lucide.Crown, floorTitle, func() { filter.Set(0); openPanel(executive) }, false, smallWindow)
			projectButton := motion.Button{TestID: "studio-board", LabelFunc: projectName, OnPress: func(core.PressEvent) { boardButton() }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(8, 11), CornerRadius: 10, Background: core.RGB(0x1b324f)}, Children: []core.Node{theme.Icon(lucide.FolderKanban, 16, teal), oneLine(projectName), theme.Icon(lucide.ChevronRight, 14, muted)}}
			hostIcon := core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.Monitor, 16, teal)}}
			hostFace := motion.MenuFace{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, MinWidth: core.Pt(0), Padding: core.Symmetric(8, 11), CornerRadius: 10, Background: core.RGB(0x1b324f)}, Children: []core.Node{
				hostIcon,
				core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 1}, Children: []core.Node{
					core.Text{ContentFunc: app.ActiveHostName, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: white()}},
					core.Show{When: func() bool { return app.ConnStatus.Get() != "connected" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return shellkit.HostStatus(cx, app) }, 12, ui.Medium, muted)
					}},
				}},
				shellkit.HostDot(cx, app), theme.Icon(lucide.ChevronsUpDown, 14, muted),
			}}
			if slim {
				hostFace = motion.MenuFace{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, Width: core.Pt(40), Height: core.Pt(40)}, Children: []core.Node{hostIcon, shellkit.HostDot(cx, app)}}
			}
			hostButton := shellkit.HostSwitcher(cx, app, "studio-host", ui.Button{}, hostFace)
			header := []core.Node{home}
			var exitAction core.Node
			if leave != nil && floorIndex.Get() == 0 && !browsing {
				exit := action("studio-exit", lucide.LogOut, func() string { return locales.CampusPlaza(cx) }, func() {
					exitWalk.Update(func(n int) int { return n + 1 })
				}, false, slim)
				if slim {
					header = append(header, exit)
				} else {
					exitAction = exit
				}
			}
			if !smallWindow && !browsing {
				if collapsed.Get() {
					header = append(header, action("studio-hud-expand", lucide.PanelLeftOpen, func() string { return locales.VisualExpand(cx) }, func() { collapsed.Set(false) }, false, true))
				} else {
					header = append(header, action("studio-collapse", lucide.PanelLeftClose, func() string { return locales.StudioLess(cx) }, func() { collapsed.Set(true) }, false, true))
				}
			}
			team := action("studio-hud-team", lucide.Users, func() string { return fmt.Sprintf("%s  %d", locales.StudioTeam(cx), summary().staff) }, func() { openPanel(people) }, false, smallWindow || browsing)
			live := action("studio-live", lucide.ChartLine, func() string { return locales.StudioLiveBoard(cx) }, func() { openPanel(liveBoard) }, false, smallWindow || browsing)
			ctrlBtn := action("studio-control-room", lucide.Radio, func() string { return locales.StudioControlRoom(cx) }, enterControlRoom, false, smallWindow || browsing)
			if slim {
				// An open panel fills the row with its own tabs.
				if !browsing {
					header = append(header, hostButton)
				}
				header = append(header, action("studio-board", lucide.FolderKanban, projectName, boardButton, false, true), action("studio-alerts", lucide.ConciergeBell, func() string { return locales.StudioInbox(cx) }, func() { filter.Set(0); openPanel(inbox) }, false, true), action("studio-map", lucide.Map, func() string { return locales.StudioMap(cx) }, func() { openPanel(directory) }, false, true))
				if browsing {
					header = append(header, team, live, ctrlBtn)
				}
			}
			head := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, JustifyContent: core.JustifySpaceBetween}, Children: header}}
			if !slim {
				head = append(head, hostButton, projectButton)
				if exitAction != nil {
					head = append(head, exitAction)
				}
			}
			headerStyle := core.Style{Position: core.Absolute, Left: core.Pt(16), Top: core.Pt(top), Background: surface, CornerRadius: 16, Padding: core.All(7), Gap: 3, Width: core.Pt(232)}
			if slim {
				headerStyle.Width = core.Pt(412)
				if !browsing {
					headerStyle.Width = core.Pt(464)
				}
				if smallWindow {
					headerStyle.Width = core.Pt(180)
					if browsing && win.Width >= 740 {
						headerStyle.Width = core.Pt(262)
					}
				}
			}
			layers := []core.Node{core.View{Style: headerStyle, Children: head}}
			if !slim {
				stat := func(id string, label func(*core.Scope) string, count func(officeSummary) int, tint func() core.Color, priority int) core.Node {
					value := func() string { return fmt.Sprint(count(summary())) }
					return motion.Button{TestID: id, LabelFunc: func() string { return label(cx) + " " + value() }, OnPress: func(core.PressEvent) { filter.Set(priority); openPanel(inbox) }, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(7, 0), CornerRadius: 9}, Children: []core.Node{theme.Textf(value, 18, ui.Semibold, tint), theme.Textf(func() string { return label(cx) }, 12, ui.Medium, muted)}}
				}
				entries := func(history bool) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						var list []protocol.BotItem
						if history {
							list = officeItems(items(), "")
							slices.SortStableFunc(list, func(a, b protocol.BotItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
						} else {
							list = pending()
						}
						var lines []core.Node
						limit := 2
						if !history && win.Height < 720 {
							limit = 1
						}
						for _, it := range list[:min(limit, len(list))] {
							row := motion.Button{LabelFunc: func() string { return it.Title }, OnPress: func(core.PressEvent) { show(it); openPanel(department) }, Style: core.Style{Gap: 5, Padding: core.Symmetric(6, 2)}}
							phase := studioPhase(cx, it)
							if history {
								row.Style.Direction = core.Row
								row.Style.AlignItems = core.AlignCenter
								row.Children = []core.Node{theme.Text(it.UpdatedAt.Local().Format("15:04"), 12, ui.Medium, teal), oneLine(func() string { return it.Title }), theme.Text(phase, 12, ui.Medium, muted)}
							} else {
								detail := phase
								if lead := it.Studio.Lead; lead != "" {
									detail += " · " + lead
								}
								status := oneLine(func() string { return detail })
								meta := []core.Node{status}
								if count := len(it.Studio.Tasks); count > 0 {
									done := 0
									for _, task := range it.Studio.Tasks {
										if task.Status == "integrated" {
											done++
										}
									}
									meta = append(meta, theme.Text(fmt.Sprintf("%d / %d", done, count), 12, ui.Semibold, teal))
								}
								row.Children = []core.Node{
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{oneLine(func() string { return it.Title }), theme.Icon(lucide.ChevronRight, 14, muted)}},
									core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: meta},
								}
							}
							lines = append(lines, row)
						}
						if len(lines) == 0 {
							if history {
								for _, v := range visits.Get() {
									if v.clock == "" {
										continue
									}
									lines = append(lines, core.View{Style: core.Style{Direction: core.Row, Gap: 9, AlignItems: core.AlignCenter}, Children: []core.Node{
										theme.Text(v.clock, 12, ui.Medium, teal), oneLine(func() string {
											return fmt.Sprintf("%dF   ›   %s", v.level+1, studioFloorRoom(kind(), rooms[v.index], v.level).title(cx))
										}),
									}})
								}
							} else {
								lines = append(lines, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7}, Children: []core.Node{theme.Icon(lucide.Check, 15, teal), theme.Textf(func() string { return locales.StudioClear(cx) }, 13, ui.Regular, muted)}})
							}
						}
						return core.View{Style: core.Style{Gap: 3}, Children: lines}
					})
				}
				layers = append(layers,
					core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(max(top+studio.MinimapHeight+14, win.Height*.36)), Right: core.Pt(16), Width: core.Pt(studio.MinimapWidth), Padding: core.All(12), Background: surface, CornerRadius: 16, Gap: 10}, Children: []core.Node{
						motion.Button{TestID: "studio-task-list", LabelFunc: func() string { return locales.WorkspaceTasks(cx) }, OnPress: func(core.PressEvent) { filter.Set(0); openPanel(inbox) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(26)}, Children: []core.Node{theme.Icon(lucide.ListChecks, 18, gold), theme.Textf(func() string { return locales.WorkspaceTasks(cx) }, 14, ui.Semibold, white), core.View{Style: core.Style{FlexGrow: 1}}, theme.Icon(lucide.ChevronRight, 15, muted)}},
						core.View{Style: core.Style{Direction: core.Row, Background: core.RGB(0x192e4b), CornerRadius: 10}, Children: []core.Node{
							stat("studio-hud-running", locales.StudioRunning, func(s officeSummary) int { return s.running }, teal, 4),
							stat("studio-alerts", locales.StudioApprovals, func(s officeSummary) int { return s.decisions }, gold, 3),
							stat("studio-hud-issues", locales.StudioIssues, func(s officeSummary) int { return s.blocked }, func() core.Color { return core.RGB(0xffa494) }, 2),
						}}, entries(false),
					}},
					core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(16), Bottom: core.Pt(84), Width: core.Pt(278), Padding: core.All(14), Gap: 8, CornerRadius: 16, Background: surface}, Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9}, Children: []core.Node{theme.Icon(lucide.Activity, 17, teal), theme.Textf(func() string { return locales.StudioActivity(cx) }, 14, ui.Semibold, white)}},
						entries(true),
					}})
			}
			if !browsing {
				camera := func() string {
					if firstPerson.Get() {
						return locales.StudioOverhead(cx)
					}
					return locales.StudioFirstPerson(cx)
				}
				interact := func() string { return currentRoom().title(cx) }
				layers = append(layers, core.View{Style: core.Style{Position: core.Absolute, Bottom: core.Pt(16), Left: core.Pt(0), Right: core.Pt(0), AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					core.Show{When: func() bool { return showKeys.Get() }, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "studio-key-guide", Style: core.Style{Background: glass, Padding: core.Symmetric(5, 12), CornerRadius: 12}, Children: []core.Node{theme.Textf(func() string { return locales.StudioHint(cx) }, 12, ui.Medium, white)}}
					}},
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.All(7), Background: surface, CornerRadius: 17, Gap: 4}, Children: []core.Node{
						team, ctrlBtn, live, action("studio-hud-assign", lucide.Plus, func() string { return locales.StudioNewTask(cx) }, assignTask, true, false),
						action("studio-interact", lucide.MessageCircle, interact, func() { openPanel(department) }, false, false),
						action("studio-camera", lucide.Eye, camera, toggleCamera, false, smallWindow),
						action("studio-hud-keys", lucide.Keyboard, func() string { return locales.StudioHint(cx) }, func() { showKeys.Set(!showKeys.Get()) }, false, true),
					}},
				}})
			}
			return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsBoxNone}, Children: layers}
		})
	}}
	wingHeader := core.Show{When: inWing, Then: func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			if !inWing() {
				return core.View{}
			}
			it := current()
			m := it.Studio
			all := wings()
			index := wingIndex.Get()
			bar := core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8, AlignItems: core.AlignCenter, Background: glass, Padding: core.All(10), CornerRadius: 16}
			top := []core.Node{
				small("studio-wing-back", lucide.ArrowLeft, func() string { return locales.StudioNativeBoard(cx) }, leaveWing),
				theme.Textf(func() string { return fmt.Sprintf("2F · %s   %d", locales.StudioSwarmOffice(cx), len(m.Tasks)) }, 15, ui.Semibold, gold),
			}
			for j, pods := range all {
				count, running := 0, 0
				for _, pod := range pods {
					count += len(pod.people)
					running += pod.running
				}
				label := fmt.Sprintf("%c · %s %d / %d", 'A'+j, locales.StudioRunning(cx), running, count)
				if j == index {
					label = "✓ " + label
				}
				top = append(top, small(fmt.Sprintf("studio-wing-%d", j), lucide.Users, func() string { return label }, func() { enterWing(j) }))
			}
			top = append(top, small("studio-overview", lucide.Map, func() string { return locales.StudioMap(cx) }, func() {
				if firstPerson.Get() {
					toggleCamera()
				}
				overview.Set(!overview.Get())
				wingMember.Set(-1)
			}))
			top = append(top, small("studio-wing-camera", lucide.Eye, func() string {
				if firstPerson.Get() {
					return locales.StudioOverhead(cx)
				}
				return locales.StudioFirstPerson(cx)
			}, toggleCamera))
			return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(14), Right: core.Pt(14), AlignItems: core.AlignStart}, StyleFunc: func() core.Style { return core.Style{Top: core.Pt(max(15, cx.Env().TitleBar().Top+4))} }, Children: []core.Node{core.View{Style: bar, Children: top}}}
		})
	}}
	wingHUD := core.Show{When: inWing, Then: func(cx *core.Scope) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			if !inWing() {
				return core.View{}
			}
			it := current()
			m := it.Studio
			all := wings()
			index := wingIndex.Get()
			bar := core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8, AlignItems: core.AlignCenter, Background: glass, Padding: core.All(10), CornerRadius: 16}
			var pods, seats []core.Node
			for j, pod := range all[index] {
				if j == 0 || all[index][j-1].group != pod.group {
					pods = append(pods, theme.Textf(func() string { return fmt.Sprintf("%s · %d", pod.group, pod.total) }, 13, ui.Medium, gold))
				}
				label := fmt.Sprintf("%c%d", 'A'+index, j+1)
				if !overview.Get() && pod.room == wingRoom.Get() {
					label = "✓ " + label
				}
				pods = append(pods, small(fmt.Sprintf("studio-pod-%d", j), lucide.Users, func() string { return label }, func() { overview.Set(false); wingMember.Set(-1); wingRoom.Set(pod.room) }))
				if pod.room != wingRoom.Get() {
					continue
				}
				for _, n := range pod.people {
					task := m.Tasks[n]
					status := locales.StudioQueuedTask(cx)
					tint := white
					switch task.Status {
					case "running":
						status = locales.StudioWorking(cx)
						tint = func() core.Color { return core.RGB(0x70edc3) }
					case "blocked":
						status = locales.StudioBlockedTask(cx)
						tint = func() core.Color { return core.RGB(0xff918a) }
					case "ready":
						status = locales.StudioReadyTask(cx)
					case "integrated":
						status = locales.StudioIntegratedTask(cx)
						tint = gold
					}
					seats = append(seats, motion.Button{TestID: fmt.Sprintf("studio-wing-seat-%d", n+1), OnPress: func(core.PressEvent) {
						if wingMember.Get() == n {
							wingMember.Set(-1)
						} else {
							wingMember.Set(n)
						}
					}, Style: core.Style{Padding: core.Symmetric(8, 4), CornerRadius: 10, Background: core.RGBA(0xffffff, .07)}, Children: []core.Node{
						theme.Textf(func() string { return fmt.Sprintf("%02d  ·  %s", n+1, status) }, 13, ui.Medium, tint),
					}})
				}
			}
			bottom := []core.Node{}
			if n := wingMember.Get(); n >= 0 && n < len(m.Tasks) {
				task, h := m.Tasks[n], m.Hires[n]
				details := []core.Node{
					theme.Textf(func() string { return fmt.Sprintf("%02d · %s / %s", n+1, h.Group, h.Role) }, 14, ui.Semibold, gold),
					core.Text{Content: task.Title, MaxLines: 3, Style: core.Style{FontSize: 14}, StyleFunc: theme.Colored(white)},
				}
				if task.SessionID != "" {
					details = append(details, small("studio-wing-chat", lucide.MessageCircle, func() string { return locales.StudioTalk(cx) }, func() {
						if !app.OpenSession(task.SessionID) {
							app.OpenWorkspacePane(task.WorkspaceID, state.PaneChat)
							app.SelectSession(task.SessionID)
						}
					}))
				}
				style := bar
				style.MaxWidth = core.Pt(540)
				style.Direction = core.Column
				bottom = append(bottom, core.View{TestID: "studio-wing-detail", Style: style, Children: details})
			}
			if !overview.Get() && len(seats) > 0 {
				bottom = append(bottom, core.View{Style: bar, Children: seats})
			}
			bottom = append(bottom, core.View{Style: bar, Children: pods})
			return core.View{TestID: "studio-wing-overlay", Style: core.Style{Position: core.Absolute, Left: core.Pt(14), Right: core.Pt(14), Bottom: core.Pt(18), AlignItems: core.AlignCenter, Gap: 8}, Children: bottom}
		})
	}}
	controlOverlay := core.Show{When: controlRoom.Get, Then: func(cx *core.Scope) core.Node { return studioControlRoomOverlay(cx, controlDeps) }}
	return core.View{TestID: "studio-surface", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Overflow: core.Hidden, Background: colors.Background()}, Children: []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
			// The live board covers the whole office, so the office leaves the accessibility tree with it.
			core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, AccessibilityElementsHidden: func() bool { return menu.Get() && panelMode.Get() == liveBoard }, Children: []core.Node{studio.View(cx, floor, open, func(id string) {
				if controlRoom.GetUntracked() {
					controlFocusRoom.Set(id)
					return
				}
				if i := slices.IndexFunc(rooms, func(r studioRoom) bool { return r.id == id }); i >= 0 {
					if inWing() {
						wingRoom.Set(i)
						overview.Set(false)
						wingMember.Set(-1)
						return
					}
					chooseRoom(i)
				}
			},
				wingHeader, wingHUD, hud, controlOverlay, panel, liftPicker)}},
			core.Show{When: func() bool { return menu.Get() && panelMode.Get() == liveBoard }, Then: func(cx *core.Scope) core.Node {
				return studioLiveBoard(cx, &rendered, func(now time.Time) wallStats {
					s := wallSnapshot(items(), house.Get(), company(), total(), now)
					s.level = floorIndex.Get()
					s.room = currentRoom().title(cx)
					s.project = projectName()
					s.projects = app.Projects.Get()
					s.staffList = game.Staff.Get()
					s.desks = wallOccupancy(s.staffList, company())
					for i, v := range visits.Get() {
						if v.clock != "" {
							s.activity[i] = fmt.Sprintf("%s    %dF   /   %s", v.clock, v.level+1, studioFloorRoom(kind(), rooms[v.index], v.level).title(cx))
						}
					}
					return s
				}, app.ConnStatus.Get, game.Ready.Get, roomName, projectLabel, assignTask, enterControlRoom, func() { menu.Set(false) }, func(id string, mode int) {
					if it := find(id); it.Studio != nil {
						show(it)
						if mode > 0 && len(it.Studio.Tasks) > 0 {
							section.Set("tasks")
						}
					}
				})
			}},
		}},
	}}
}

// crewMemo keeps the office crews of every room. Crews compare by value, so an item update that changes nobody's seat or status leaves the floor untouched.
// reception names the general manager who greets visitors in the lobby.
func crewMemo(cx *core.Scope, items func() []protocol.BotItem, resting func() []protocol.Bot, project, reception func() string, title func(studioRoom) string) *core.Memo[*[12]studio.Crew] {
	return core.NewMemoFunc(cx, func() *[12]studio.Crew { return studioCrews(items(), resting(), project(), reception(), title) }, func(a, b *[12]studio.Crew) bool { return *a == *b })
}

// A workspace is one product. An empty selection is the host-wide view.
func officeItems(items []protocol.BotItem, workspace string) []protocol.BotItem {
	out := make([]protocol.BotItem, 0, len(items))
	for _, it := range items {
		if it.Studio != nil && (workspace == "" || it.WorkspaceID == workspace) {
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b protocol.BotItem) int {
		if n := b.CreatedAt.Compare(a.CreatedAt); n != 0 {
			return n
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func officePriority(it protocol.BotItem) int {
	return officePriorityPtr(&it)
}

func officePriorityPtr(it *protocol.BotItem) int {
	if it.Studio == nil {
		return -1
	}
	if it.Status == protocol.BotItemClosed {
		return 0
	}
	if it.Studio.Phase == "stopped" || it.Studio.Phase == "queue-error" {
		return 2
	}
	if it.Status == protocol.BotItemInProgress {
		return 4
	}

	if it.Status == protocol.BotItemNeedsYou || it.Studio.Phase == "review" {
		return 3
	}
	return 1
}

// A retry replaces the failed attempt on the floor, while history keeps both.
func officeQueue(list []protocol.BotItem) []protocol.BotItem {
	replaced := map[string]bool{}
	for _, it := range list {
		if it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			replaced[it.Studio.Previous] = true
		}
	}
	out := make([]protocol.BotItem, 0, len(list))
	for _, it := range list {
		if officePriority(it) > 0 && !(replaced[it.ID] && it.Studio.Phase == "stopped") {
			out = append(out, it)
		}
	}
	return out
}

func officeDesks(list []protocol.BotItem) map[string]protocol.BotItem {
	desks := map[string]protocol.BotItem{}
	for _, it := range officeQueue(list) {
		room := it.Studio.Room
		if officePriority(it) > officePriority(desks[room]) {
			desks[room] = it
		}
	}
	for _, it := range list {
		if _, ok := desks[it.Studio.Room]; !ok && it.Status == protocol.BotItemClosed {
			desks[it.Studio.Room] = it
		}
	}
	return desks
}

func studioCrews(items []protocol.BotItem, resting []protocol.Bot, project, reception string, title func(studioRoom) string) *[12]studio.Crew {
	var crews [12]studio.Crew
	list := officeItems(items, "")
	if project != "" {
		list = slices.DeleteFunc(list, func(it protocol.BotItem) bool { return it.Studio.ProjectID != project })
	}
	newest := officeDesks(list)
	owner := map[string]string{}
	// A transfer changes a person's desk, never their history or the owner of an old report.
	for _, it := range list {
		room := it.Studio.Room
		if newest[room].ID != it.ID {
			continue
		}
		for n := 0; n <= min(len(it.Studio.Hires), 3); n++ {
			if n > 0 && it.Studio.Hires[n-1].SessionID == "" {
				continue
			}
			id := it.StudioEmployeeID(n)
			if id != "" && officePriority(it) > officePriority(newest[owner[id]]) {
				owner[id] = room
			}
		}
	}
	for i, r := range rooms {
		c := studio.Crew{Room: r.id, Title: title(r), Active: -1}
		switch r.kind {
		case roomLobby:
			c.Names[0], c.Phase = reception, "reception"
		case roomLounge:
			c.Phase = "rest"
			j := 0
			for _, b := range resting {
				if owner[b.ID] != "" {
					continue
				}
				c.Names[j], c.Keys[j], c.Employees[j] = b.Name, b.ID, b.ID
				j++
				if j == len(c.Keys) {
					break
				}
			}
		default:
			it := newest[r.id]
			seatCrew(&c, it)
			for n, id := range c.Employees {
				if id != "" && owner[id] != r.id {
					c.Names[n], c.Keys[n], c.Employees[n], c.Looks[n] = "", "", "", 0
					if c.Active == n {
						c.Active = -1
					}
				}
			}
		}
		crews[i] = c
	}
	// One lead presents at the executive desk. Other decisions keep their door markers and remain in the inbox.
	for i := len(list) - 1; i >= 0; i-- {
		it := list[i]
		if it.Status != protocol.BotItemNeedsYou || it.Studio.Phase != "review" {
			continue
		}
		if n := slices.IndexFunc(crews[:], func(c studio.Crew) bool { return c.Job == it.ID && c.Names[0] != "" }); n >= 0 {
			crews[n].Reporting = true
			break
		}
	}
	return &crews
}

// A preview has no employee ID and does not count as a hire. Keep its look in the floor snapshot without mutating the published roster.
func previewOfficeLead(f *studio.Floor, index int, name string) {
	rooms := *f.Crews
	rooms[index].Looks[0] = protocol.DefaultStudioLeadLook(f.Room, name) + 1
	f.Names[0], f.Crews = name, &rooms
}

// Accepted teams stay at their desks. Failures remain actionable even when no session started.
// Only reuse events already delivered for this assignment. Never attach another terminal or request a session history for a display.
func applyScreenActivity(report *studio.ScreenReport, it protocol.BotItem, rows []protocol.TimelineRow) {
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		d := row.Item.Detail
		if row.SessionID != it.Studio.ActiveID || row.Retired || row.Timestamp.Before(it.CreatedAt) || d == nil {
			continue
		}
		var title, body string
		switch d.Type {
		case protocol.ToolDetailEdit:
			title, body = "EDIT", d.NewString
		case protocol.ToolDetailWrite:
			title, body = "WRITE", d.Content
		case protocol.ToolDetailShell:
			title, body = "TERMINAL", d.Output
		}
		if strings.TrimSpace(body) != "" {
			report.Source, report.Output = title, studio.TerminalExcerpt(body)
			return
		}
	}
}

func assignmentReport(it protocol.BotItem) studio.ScreenReport {
	m := it.Studio
	report := studio.ScreenReport{Number: it.Number, Tasks: len(m.Tasks)}
	for _, task := range m.Tasks {
		switch task.Status {
		case "integrated":
			report.Integrated++
		case "blocked":
			report.Blocked++
		case "running":
			report.Running++
		}
	}
	if e := m.Evidence; e != nil {
		report.Revision = e.Tree[:min(8, len(e.Tree))]
		report.Files, report.Added, report.Removed = e.Diff.Files, e.Diff.Additions, e.Diff.Deletions
		report.Check = "UNCHECKED"
		if e.ExitCode != nil {
			report.Check = fmt.Sprintf("EXIT %d", *e.ExitCode)
		}
		if e.Passed() {
			report.Check = "PASS"
		} else if e.Failure != "" {
			report.Check = "FAILED"
		}
		report.Source = "CHECK OUTPUT"
		report.Output = studio.TerminalExcerpt(strings.TrimSpace(e.Failure + "\n" + e.Output))
	}
	return report
}

func seatCrew(c *studio.Crew, it protocol.BotItem) {
	m := it.Studio
	if m == nil {
		return
	}
	c.Job = it.ID
	c.Report = assignmentReport(it)
	c.Names[0], c.Keys[0] = m.Lead, it.BotID
	c.Looks[0] = protocol.DefaultStudioLeadLook(m.Room, m.Lead) + 1
	c.Employees[0] = it.BotID
	if m.ActiveID != "" && m.ActiveID == it.SessionID {
		c.Active = 0
	}
	for i, h := range m.Hires[:min(3, len(m.Hires))] {
		if m.NativeSwarm && i < len(m.Tasks) {
			h.SessionID = m.Tasks[i].SessionID
			if m.Tasks[i].Status == "running" {
				c.Active = i + 1
			}
		}
		if h.SessionID == "" {
			continue
		}
		c.Names[i+1], c.Keys[i+1] = h.Role, h.SessionID
		c.Employees[i+1] = it.StudioEmployeeID(i + 1)
		if m.ActiveID == h.SessionID {
			c.Active = i + 1
		}
	}
	switch it.Status {
	case protocol.BotItemClosed:
		c.Phase, c.Active = "idle", -1
		return
	case protocol.BotItemInProgress, protocol.BotItemNeedsYou:
		c.Phase = m.Phase
	}
	if m.Phase == "stopped" {
		c.Phase, c.Active = "stopped", -1
	}
	c.NeedsYou = it.Status == protocol.BotItemNeedsYou || m.Phase == "review" || m.Phase == "stopped"
}

type officeSummary struct {
	running, decisions, blocked, staff, today int
	cost                                      float64
}

func acceptedToday(it protocol.BotItem, now time.Time) bool {
	at := it.UpdatedAt.In(now.Location())
	return it.Studio != nil && it.Studio.Phase == "review" && it.Status == protocol.BotItemClosed && at.Year() == now.Year() && at.YearDay() == now.YearDay()
}

func summarizeOffice(items []protocol.BotItem, bots []protocol.Bot, now time.Time) officeSummary {
	var s officeSummary
	list := officeItems(items, "")
	s.staff = len(officeRoster(list, bots))
	for _, it := range list {
		if acceptedToday(it, now) {
			s.today++
		}
		for _, charge := range it.Studio.Charges {
			at := charge.At.In(now.Location())
			if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
				s.cost += charge.USD
			}
		}
	}

	for _, it := range officeQueue(list) {
		switch officePriority(it) {
		case 4:
			s.running++
		case 3:
			s.decisions++
		case 2:
			s.blocked++
		}
	}
	return s
}

func projectProgress(items []protocol.BotItem, base protocol.BotItem) studio.Floor {
	var f studio.Floor
	if base.Studio != nil && base.Studio.Cycle != "" {
		f.Company = true
		for _, it := range items {
			m := it.Studio
			if m != nil && m.Cycle == base.Studio.Cycle && m.Stage >= 0 && m.Stage < len(f.Stages) && it.Status == protocol.BotItemClosed && m.Phase == "review" {
				f.Stages[m.Stage] = true
			}
		}
		return f
	}
	done := officeMilestones(items, base.WorkspaceID)
	j := 0
	for i, r := range rooms {
		if r.kind == roomStage {
			f.Accepted[j] = done[i]
			j++
		}
	}
	return f
}

func acceptedStages(done []bool) int {
	n := 0
	for i, r := range rooms {
		if r.kind == roomStage && done[i] {
			n++
		}
	}
	return n
}

// Permission and question prompts belong to the active session. The underlying job remains in progress on the host.
func officeAttention(items []protocol.BotItem, sessions []protocol.SessionSnapshot, reason string) []protocol.BotItem {
	waiting := map[string]bool{}
	for _, a := range sessions {
		if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
			waiting[a.ID] = true
		}
	}
	if len(waiting) == 0 {
		return items
	}
	out := slices.Clone(items)
	for i, it := range out {
		if it.Studio == nil || it.Status != protocol.BotItemInProgress {
			continue
		}
		for _, task := range it.Studio.Tasks {
			if task.Status == "running" && waiting[task.SessionID] {
				m := *it.Studio
				m.ActiveID = task.SessionID
				out[i].Studio = &m
				break
			}
		}
		if waiting[out[i].Studio.ActiveID] {
			out[i].Status = protocol.BotItemNeedsYou
			if it.WaitReason == "" {
				out[i].WaitReason = reason
			}
		}
	}
	return out
}

type studioPlan struct {
	Kickoff                                                                               bool
	Parallelism                                                                           int
	Budget, Quotas                                                                        string
	NativeSwarm                                                                           bool
	ID, Workspace, Project, Room, Lead, Brief, Criteria, Check, DesignCheck, QualityCheck string
	Floor, Seats                                                                          int
}

type officeFloors struct {
	Products          [protocol.StudioFloors]string
	Evening           [protocol.StudioFloors]bool
	Furniture, Finish [protocol.StudioFloors]int
	HidePlants        [protocol.StudioFloors]bool
}

// A pre-upgrade assignment has no storey field. Its saved workspace binding remains authoritative during lift transfers.
func (prefs officeFloors) levelFor(item protocol.BotItem) int {
	return prefs.levelForPtr(&item)
}

func (prefs officeFloors) levelForPtr(item *protocol.BotItem) int {
	if (item.Studio.Level > 0 || item.Studio.Cycle != "" && item.Studio.Level == 0) && item.Studio.Level < protocol.StudioFloors {
		return item.Studio.Level
	}
	for i, id := range prefs.Products {
		if id != "" && id == item.WorkspaceID {
			return i
		}
	}
	if item.Studio.Upper {
		return 1
	}
	return 0
}

type officeEmployee struct {
	key, name string
	seat      int
	item      protocol.BotItem
}

// Each entry opens its latest live conversation, including people between assignments who no longer have a visible desk.
func officeRoster(items []protocol.BotItem, bots []protocol.Bot) []officeEmployee {
	staff := map[string]officeEmployee{}
	for _, b := range bots {
		staff[b.ID] = officeEmployee{key: b.ID, name: b.Name}
	}
	list := officeItems(items, "")
	// A replaced failure is history. Rank it alongside closed work so the latest assignment wins.
	priority := make(map[string]int, len(list))
	for _, it := range officeQueue(list) {
		priority[it.ID] = officePriority(it)
	}
	for _, it := range list {
		for n := 0; n <= len(it.Studio.Hires); n++ {
			name := it.Studio.Lead
			if n > 0 {
				h := it.Studio.Hires[n-1]
				if it.Studio.NativeSwarm && (it.Status == protocol.BotItemClosed || it.Studio.Phase == "returned") && strings.HasPrefix(h.EmployeeID, it.ID+"-member-") {
					continue
				}
				if h.SessionID == "" && len(it.Studio.Tasks) == 0 {
					continue
				}
				name = nonEmptyStr(h.Name, h.Role)
			}
			key := it.StudioEmployeeID(n)
			if key == "" {
				continue
			}
			if prev := staff[key]; prev.item.Studio != nil && priority[prev.item.ID] >= priority[it.ID] {
				continue
			}
			staff[key] = officeEmployee{key, name, n, it}
		}
	}
	out := make([]officeEmployee, 0, len(staff))
	for _, person := range staff {
		out = append(out, person)
	}
	slices.SortFunc(out, func(a, b officeEmployee) int {
		if a.name == b.name {
			return strings.Compare(a.key, b.key)
		}
		return strings.Compare(a.name, b.name)
	})
	return out
}

func officeAttendance(crews *[12]studio.Crew, off map[string]string) *[12]studio.Crew {
	if len(off) == 0 {
		return crews
	}
	out := *crews
	for i := range out {
		c := &out[i]
		if c.Phase != "idle" || c.Job == "" {
			continue
		}
		for n, id := range c.Employees {
			if off[id] == c.Job {
				c.Names[n], c.Keys[n], c.Employees[n], c.Looks[n] = "", "", "", 0
			}
		}
	}
	return &out
}

// officeStaffFloor places permanent staff even before their first job. A delivery reserves the meeting table, then returns each participant to their department.
func officeStaffFloor(base *[12]studio.Crew, staff []protocol.StudioEmployee, all, scoped []protocol.BotItem) *[12]studio.Crew {
	if len(staff) == 0 {
		return base
	}
	out := *base
	byRoom := map[string]*studio.Crew{}
	records := map[string]protocol.StudioEmployee{}
	for _, p := range staff {
		records[p.ID] = p
	}
	onFloor := map[string]bool{}
	for _, it := range scoped {
		onFloor[it.ID] = true
	}
	busyElsewhere := map[string]bool{}
	for _, it := range all {
		if it.Status == protocol.BotItemClosed || onFloor[it.ID] || it.Studio == nil {
			continue
		}
		if it.Status != protocol.BotItemInProgress && it.Studio.ActiveID == "" {
			continue
		}
		for seat := 0; seat <= len(it.Studio.Hires); seat++ {
			busyElsewhere[it.StudioEmployeeID(seat)] = true
		}
	}
	var job protocol.BotItem
	for _, it := range officeQueue(scoped) {
		if it.Studio.Delivery && it.Status != protocol.BotItemClosed && len(it.Studio.Steps) > 0 {
			job = it
			break
		}
	}
	present := map[string]bool{}
	for i := range out {
		c := &out[i]
		byRoom[c.Room] = c
		for seat, id := range c.Employees {
			p, ok := records[id]
			if !ok {
				continue
			}
			home := c.Phase == "idle" || c.Phase == "rest"
			if home || p.OffDuty || busyElsewhere[id] || (c.Job == job.ID && job.ID != "" && seat > 0) {
				c.Names[seat], c.Employees[seat], c.Keys[seat], c.Looks[seat] = "", "", "", 0
				if c.Active == seat {
					c.Active = -1
				}
				continue
			}
			c.Names[seat], c.Looks[seat] = p.Name, p.Look+1
			present[id] = true
		}
	}
	if m := job.Studio; m != nil && m.Steps[len(m.Steps)-1].Room == "meeting" && m.ActiveID != "" {
		if meeting := byRoom["meeting"]; meeting != nil {
			product := byRoom[m.Room]
			if product != nil && product.Job == job.ID {
				*meeting = studio.Crew{Room: meeting.Room, Title: meeting.Title, Active: -1}
				seatCrew(meeting, job)
				*product = studio.Crew{Room: product.Room, Title: product.Title, Active: -1}
				for n, id := range meeting.Employees {
					if p, ok := records[id]; ok {
						meeting.Names[n], meeting.Looks[n] = p.Name, p.Look+1
					}
					present[id] = true
				}
			}
		}
	}
	for _, p := range staff {
		c := byRoom[p.Room]
		if c == nil || p.OffDuty || present[p.ID] || busyElsewhere[p.ID] || p.Seat < 0 || p.Seat >= len(c.Names) || c.Names[p.Seat] != "" {
			continue
		}
		n := p.Seat
		c.Names[n], c.Employees[n], c.Looks[n] = p.Name, p.ID, p.Look+1
		if c.Phase == "" {
			c.Phase = "idle"
		}
		if job.Studio != nil {
			oldJob := c.Job
			for _, task := range job.Studio.Tasks {
				if task.EmployeeID == p.ID && task.Status == "running" && task.SessionID != "" {
					c.Keys[n], c.Active, c.Phase, c.Job = task.SessionID, n, job.Studio.Phase, job.ID
				}
			}
			for _, h := range job.Studio.Hires {
				if p.ID == h.EmployeeID && h.SessionID != "" && c.Keys[n] == "" {
					c.Keys[n] = h.SessionID
					if h.SessionID == job.Studio.ActiveID {
						c.Active, c.Phase, c.Job = n, job.Studio.Phase, job.ID
					}
				}
			}
			if c.Job != oldJob {
				c.Report = assignmentReport(job)
			}
		}
	}
	return &out
}

// Count each queued task once, even when its lead and executor appear at different desks.
func assignWorkloads(floor *[12]studio.Crew, staff []protocol.StudioEmployee, scoped []protocol.BotItem) {
	byRoom := map[string]*studio.Crew{}
	for i := range floor {
		floor[i].Workload = studio.Workload{}
		byRoom[floor[i].Room] = &floor[i]
	}
	home := map[string]string{}
	for _, p := range staff {
		if p.ID != "" {
			home[p.ID] = p.Room
		}
	}
	for _, it := range officeQueue(scoped) {
		for _, task := range it.Studio.Tasks {
			c := byRoom[home[task.EmployeeID]]
			if c == nil || c.Room == "" {
				c = byRoom[it.Studio.Room]
			}
			if c == nil {
				continue
			}
			c.Workload.Tasks++
			switch task.Status {
			case "integrated":
				c.Workload.Integrated++
			case "running":
				c.Workload.Running++
			case "blocked":
				c.Workload.Blocked++
			}
		}
	}
}

func officeMilestones(items []protocol.BotItem, ws string) []bool {
	accepted := make([]bool, len(rooms))
	for _, it := range items {
		if ws == "" || it.WorkspaceID != ws || it.Status != protocol.BotItemClosed || it.Studio == nil || it.Studio.Phase != "review" {
			continue
		}
		for i, r := range rooms {
			if r.id == it.Studio.Room {
				accepted[i] = true
			}
			if it.Studio.Delivery && r.kind == roomStage {
				for _, step := range it.Studio.Steps {
					if step.Room == r.id && step.Report != "" {
						accepted[i] = true
					}
				}
			}
		}
	}
	return accepted
}
