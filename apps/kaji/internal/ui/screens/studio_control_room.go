package screens

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type controlStatus string

const (
	ctrlWorking     controlStatus = "working"
	ctrlThinking    controlStatus = "thinking"
	ctrlAttention   controlStatus = "attention"
	ctrlError       controlStatus = "error"
	ctrlCelebrating controlStatus = "celebrating"
	ctrlIdle        controlStatus = "idle"
)

const celebrationWindow = 3 * time.Minute

// controlEmployee unifies Studio permanent staff, active Studio missions, resting bots, and standalone running agents.
type controlEmployee struct {
	ID            string
	EmployeeID    string
	BotID         string
	AgentID       string
	MissionID     string
	Name          string
	Role          string
	Level         int
	Room          string
	Seat          int
	Status        controlStatus
	TaskLabel     string
	WaitReason    string
	Standalone    bool
	OffDuty       bool
	HasMission    bool
	MissionPhase  string
	MissionStatus protocol.BotItemStatus
	MissionCheck  string
	Permissions   []protocol.AgentPermissionRequest
	Questions     []protocol.AgentQuestionRequest
	StaffRecord   *protocol.StudioEmployee
}

type controlSummary struct {
	Total        int
	Working      int
	Attention    int
	Error        int
	Idle         int
	ByFloor      [protocol.StudioFloors]int
	AlertByFloor [protocol.StudioFloors]int
}

func controlStatusColor(st controlStatus) core.Color {
	switch st {
	case ctrlWorking:
		return core.RGB(0x46f0c8)
	case ctrlThinking:
		return core.RGB(0xb995ff)
	case ctrlAttention:
		return core.RGB(0xffb648)
	case ctrlError:
		return core.RGB(0xff6b60)
	case ctrlCelebrating:
		return core.RGB(0xffe066)
	default:
		return core.RGB(0x8a94aa)
	}
}

func controlStatusLabel(cx *core.Scope, st controlStatus) string {
	switch st {
	case ctrlWorking:
		return locales.StudioWorking(cx)
	case ctrlThinking:
		return locales.StudioControlThinking(cx)
	case ctrlAttention:
		return locales.StudioControlAttention(cx)
	case ctrlError:
		return locales.StudioControlError(cx)
	case ctrlCelebrating:
		return locales.StudioControlCelebrating(cx)
	default:
		return locales.StudioIdle(cx)
	}
}

func controlStatusSeat(st controlStatus) string {
	switch st {
	case ctrlWorking:
		return studio.SeatWorking
	case ctrlThinking:
		return studio.SeatThinking
	case ctrlAttention:
		return studio.SeatAttention
	case ctrlError:
		return studio.SeatError
	case ctrlCelebrating:
		return studio.SeatCelebrating
	default:
		return studio.SeatIdle
	}
}

func controlStatusRank(st controlStatus) int {
	switch st {
	case ctrlError:
		return 0
	case ctrlAttention:
		return 1
	case ctrlWorking:
		return 2
	case ctrlThinking:
		return 3
	case ctrlCelebrating:
		return 4
	default:
		return 5
	}
}

func classifyAgentStatus(ag *protocol.AgentSnapshot) (controlStatus, string) {
	if ag == nil {
		return ctrlIdle, ""
	}
	if len(ag.PendingPermissions) > 0 {
		p := ag.PendingPermissions[0]
		detail := nonEmptyStr(p.Title, p.Command, p.ToolName)
		return ctrlAttention, detail
	}
	if len(ag.PendingQuestions) > 0 {
		q := ag.PendingQuestions[0]
		detail := q.Title
		if detail == "" && len(q.Questions) > 0 {
			detail = q.Questions[0].Question
		}
		return ctrlAttention, detail
	}
	if ag.Status == protocol.AgentStatusError || ag.LastError != "" {
		return ctrlError, ag.LastError
	}
	if ag.AttentionRequired {
		return ctrlAttention, ag.AttentionReason
	}
	switch ag.Status {
	case protocol.AgentStatusRunning:
		return ctrlWorking, ""
	case protocol.AgentStatusInitializing:
		return ctrlThinking, ""
	default:
		return ctrlIdle, ""
	}
}

func classifyMissionSeatStatus(it *protocol.BotItem, seat int, empID string, ag *protocol.AgentSnapshot, now time.Time) (controlStatus, string) {
	if ag != nil {
		st, reason := classifyAgentStatus(ag)
		if st == ctrlAttention || st == ctrlError || st == ctrlWorking || st == ctrlThinking {
			return st, reason
		}
	}
	if it == nil || it.Studio == nil {
		return ctrlIdle, ""
	}
	m := it.Studio
	if it.Status == protocol.BotItemClosed {
		if m.Phase == "review" && !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
			return ctrlCelebrating, ""
		}
		return ctrlIdle, ""
	}
	// Check task-level status for this employee first.
	for _, task := range m.Tasks {
		if (empID != "" && task.EmployeeID == empID) || (ag != nil && task.AgentID == ag.ID) {
			switch task.Status {
			case "blocked":
				return ctrlError, nonEmptyStr(task.Title, it.WaitReason)
			case "running":
				return ctrlWorking, ""
			case "integrated":
				if !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
					return ctrlCelebrating, ""
				}
			}
		}
	}
	if m.Phase == "stopped" || m.Phase == "queue-error" {
		return ctrlError, it.WaitReason
	}
	if it.Status == protocol.BotItemNeedsYou || m.Phase == "review" {
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return ctrlAttention, it.WaitReason
		}
	}
	switch m.Phase {
	case "planning", "reviewing", "checking":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return ctrlThinking, ""
		}
	case "building", "meeting":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return ctrlWorking, ""
		}
	}
	return ctrlIdle, ""
}

// enrichFloorStatuses populates Crew.SeatStatuses and Crew.Working for every occupied seat across all 12 rooms.
func enrichFloorStatuses(floor *[12]studio.Crew, items []protocol.BotItem, agents []protocol.AgentSnapshot, now time.Time) {
	if floor == nil {
		return
	}
	agentByID := make(map[string]*protocol.AgentSnapshot, len(agents))
	for i := range agents {
		agentByID[agents[i].ID] = &agents[i]
	}
	itemByID := make(map[string]*protocol.BotItem, len(items))
	for i := range items {
		itemByID[items[i].ID] = &items[i]
	}
	for i := range floor {
		c := &floor[i]
		for n := range 4 {
			if c.Names[n] == "" {
				c.SeatStatuses[n] = ""
				c.Working[n] = false
				continue
			}
			var it *protocol.BotItem
			if c.Job != "" {
				it = itemByID[c.Job]
			}
			var ag *protocol.AgentSnapshot
			if key := c.Keys[n]; key != "" {
				ag = agentByID[key]
			}
			if ag == nil && it != nil && n == 0 && it.AgentID != "" {
				ag = agentByID[it.AgentID]
			}
			if ag == nil && it != nil && it.Studio != nil && c.Employees[n] != "" {
				for _, task := range it.Studio.Tasks {
					if task.EmployeeID == c.Employees[n] && task.AgentID != "" {
						if found := agentByID[task.AgentID]; found != nil {
							ag = found
							break
						}
					}
				}
			}
			st, _ := classifyMissionSeatStatus(it, n, c.Employees[n], ag, now)
			if st == ctrlIdle {
				switch {
				case c.Phase == "stopped":
					st = ctrlError
				case c.NeedsYou && n == 0:
					st = ctrlAttention
				case (c.Phase == "planning" || c.Phase == "reviewing" || c.Phase == "checking") && (c.Active == n || n == 0):
					st = ctrlThinking
				case c.Working[n] || (c.Phase == "building" && c.Active == n):
					st = ctrlWorking
				}
			}
			c.SeatStatuses[n] = controlStatusSeat(st)
			c.Working[n] = st == ctrlWorking
		}
	}
}

// buildControlRoster unifies Studio permanent staff, active Studio missions, resting bots, and standalone agents across all floors.
func buildControlRoster(
	staff []protocol.StudioEmployee,
	items []protocol.BotItem,
	bots []protocol.Bot,
	agents []protocol.AgentSnapshot,
	prefs officeFloors,
	activeFloors int,
	now time.Time,
) []controlEmployee {
	if activeFloors < 1 {
		activeFloors = 1
	}
	if activeFloors > protocol.StudioFloors {
		activeFloors = protocol.StudioFloors
	}

	agentByID := make(map[string]protocol.AgentSnapshot, len(agents))
	for _, a := range agents {
		agentByID[a.ID] = a
	}
	botByID := make(map[string]protocol.Bot, len(bots))
	for _, b := range bots {
		botByID[b.ID] = b
	}

	// Map each employee ID to their highest-priority Studio mission.
	type missionLink struct {
		item protocol.BotItem
		seat int
		prio int
	}
	studioList := officeItems(items, "")
	activePrio := make(map[string]int, len(studioList))
	for _, it := range officeQueue(studioList) {
		activePrio[it.ID] = officePriority(it)
	}
	bestMission := map[string]missionLink{}
	for _, it := range studioList {
		if it.Studio == nil {
			continue
		}
		prio := activePrio[it.ID]
		for seat := 0; seat <= len(it.Studio.Hires); seat++ {
			if seat > 0 && it.Studio.Hires[seat-1].AgentID == "" && len(it.Studio.Tasks) == 0 {
				continue
			}
			empID := it.StudioEmployeeID(seat)
			if empID == "" {
				continue
			}
			prev, exists := bestMission[empID]
			if !exists || prio > prev.prio || (prio == prev.prio && it.UpdatedAt.After(prev.item.UpdatedAt)) {
				bestMission[empID] = missionLink{item: it, seat: seat, prio: prio}
			}
		}
	}

	claimedEmp := map[string]bool{}
	claimedBot := map[string]bool{}
	claimedAgent := map[string]bool{}

	resolveAgent := func(empID, botID string, link *missionLink) *protocol.AgentSnapshot {
		if link != nil && link.item.Studio != nil {
			m := link.item.Studio
			// Prefer live task agent for this employee.
			for _, task := range m.Tasks {
				if task.EmployeeID == empID && task.AgentID != "" {
					if ag, ok := agentByID[task.AgentID]; ok {
						return &ag
					}
				}
			}
			if link.seat == 0 && link.item.AgentID != "" {
				if ag, ok := agentByID[link.item.AgentID]; ok {
					return &ag
				}
			}
			if link.seat > 0 && link.seat <= len(m.Hires) && m.Hires[link.seat-1].AgentID != "" {
				if ag, ok := agentByID[m.Hires[link.seat-1].AgentID]; ok {
					return &ag
				}
			}
			if m.ActiveID != "" && (link.seat == 0 || m.ActiveID == link.item.AgentID) {
				if ag, ok := agentByID[m.ActiveID]; ok {
					return &ag
				}
			}
		}
		if botID != "" {
			if b, ok := botByID[botID]; ok && b.HomeAgentID != "" {
				if ag, ok := agentByID[b.HomeAgentID]; ok {
					return &ag
				}
			}
		}
		return nil
	}

	var out []controlEmployee

	// 1. Permanent Studio staff across all active floors.
	for i := range staff {
		p := staff[i]
		if p.ID == "" || p.Level >= activeFloors {
			continue
		}
		rec := p
		claimedEmp[p.ID] = true
		botID := ""
		if _, isBot := botByID[p.ID]; isBot {
			botID = p.ID
			claimedBot[p.ID] = true
		}
		var linkPtr *missionLink
		if link, ok := bestMission[p.ID]; ok {
			linkPtr = &link
		}
		ag := resolveAgent(p.ID, botID, linkPtr)
		if ag != nil {
			claimedAgent[ag.ID] = true
		}
		var itPtr *protocol.BotItem
		seat := p.Seat
		room := p.Room
		level := max(0, min(p.Level, activeFloors-1))
		taskLabel := ""
		missionID := ""
		missionPhase := ""
		var missionStatus protocol.BotItemStatus
		missionCheck := ""
		if linkPtr != nil && linkPtr.item.Studio != nil {
			itPtr = &linkPtr.item
			missionID = linkPtr.item.ID
			missionPhase = linkPtr.item.Studio.Phase
			missionStatus = linkPtr.item.Status
			missionCheck = linkPtr.item.Studio.Check
			taskLabel = linkPtr.item.Title
			if linkPtr.item.Status != protocol.BotItemClosed {
				if linkPtr.item.Studio.Room != "" {
					room = linkPtr.item.Studio.Room
				}
				level = max(0, min(prefs.levelFor(linkPtr.item), activeFloors-1))
			}
		}
		st, waitReason := classifyMissionSeatStatus(itPtr, seat, p.ID, ag, now)
		if p.OffDuty && st == ctrlIdle {
			taskLabel = ""
		}
		if taskLabel == "" && ag != nil {
			taskLabel = ag.Title
		}
		entry := controlEmployee{
			ID:            p.ID,
			EmployeeID:    p.ID,
			BotID:         botID,
			MissionID:     missionID,
			Name:          nonEmptyStr(p.Name, p.ID),
			Role:          nonEmptyStr(p.Skill, p.Provider),
			Level:         level,
			Room:          nonEmptyStr(room, "product"),
			Seat:          seat,
			Status:        st,
			TaskLabel:     taskLabel,
			WaitReason:    waitReason,
			OffDuty:       p.OffDuty,
			HasMission:    itPtr != nil,
			MissionPhase:  missionPhase,
			MissionStatus: missionStatus,
			MissionCheck:  missionCheck,
			StaffRecord:   &rec,
		}
		if ag != nil {
			entry.AgentID = ag.ID
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 2. Mission participants not yet in permanent staff (temporary hires or unrecorded leads).
	for empID, link := range bestMission {
		if claimedEmp[empID] || link.item.Studio == nil {
			continue
		}
		it := link.item
		m := it.Studio
		// Skip closed-mission temporary hires unless recently celebrating.
		if it.Status == protocol.BotItemClosed && (now.Sub(it.UpdatedAt) > celebrationWindow || m.Phase != "review") {
			continue
		}
		level := max(0, min(prefs.levelFor(it), activeFloors-1))
		name := m.Lead
		role := m.Room
		botID := ""
		if link.seat == 0 {
			botID = it.BotID
			if botID != "" {
				claimedBot[botID] = true
			}
		} else if link.seat <= len(m.Hires) {
			h := m.Hires[link.seat-1]
			name = nonEmptyStr(h.Name, h.Role)
			role = nonEmptyStr(h.Role, h.Group)
		}
		ag := resolveAgent(empID, botID, &link)
		if ag != nil {
			claimedAgent[ag.ID] = true
		}
		st, waitReason := classifyMissionSeatStatus(&it, link.seat, empID, ag, now)
		claimedEmp[empID] = true
		entry := controlEmployee{
			ID:            empID,
			EmployeeID:    empID,
			BotID:         botID,
			MissionID:     it.ID,
			Name:          nonEmptyStr(name, empID),
			Role:          role,
			Level:         level,
			Room:          nonEmptyStr(m.Room, "product"),
			Seat:          min(link.seat, 3),
			Status:        st,
			TaskLabel:     it.Title,
			WaitReason:    waitReason,
			HasMission:    true,
			MissionPhase:  m.Phase,
			MissionStatus: it.Status,
			MissionCheck:  m.Check,
		}
		if ag != nil {
			entry.AgentID = ag.ID
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 3. Resting bots not yet claimed by staff or missions.
	for _, b := range bots {
		if b.ID == "" || claimedBot[b.ID] || claimedEmp[b.ID] {
			continue
		}
		claimedBot[b.ID] = true
		var ag *protocol.AgentSnapshot
		if b.HomeAgentID != "" {
			if found, ok := agentByID[b.HomeAgentID]; ok {
				ag = &found
				claimedAgent[found.ID] = true
			}
		}
		st, waitReason := classifyAgentStatus(ag)
		entry := controlEmployee{
			ID:         b.ID,
			BotID:      b.ID,
			Name:       nonEmptyStr(b.Name, b.ID),
			Role:       nonEmptyStr(b.Purpose, b.Provider),
			Level:      0,
			Room:       "lounge",
			Seat:       -1,
			Status:     st,
			WaitReason: waitReason,
		}
		if ag != nil {
			entry.AgentID = ag.ID
			entry.TaskLabel = ag.Title
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 4. Standalone live agents from app.Agents not claimed by Studio staff/missions/bots.
	for _, a := range agents {
		if a.ID == "" || claimedAgent[a.ID] || a.Archived || a.SideChatOf != "" {
			continue
		}
		ag := a
		st, waitReason := classifyAgentStatus(&ag)
		if a.Status == protocol.AgentStatusClosed && st == ctrlIdle {
			continue
		}
		// Keep active, errored, attention-needing, or recently active idle standalone agents visible.
		if st == ctrlIdle && !a.UpdatedAt.IsZero() && now.Sub(a.UpdatedAt) > 24*time.Hour {
			continue
		}
		role := a.Provider
		if a.Model != "" {
			role = a.Provider + " · " + a.Model
		}
		out = append(out, controlEmployee{
			ID:          "agent:" + a.ID,
			AgentID:     a.ID,
			Name:        nonEmptyStr(a.Title, a.Provider, a.ID),
			Role:        role,
			Level:       0,
			Room:        "engineering",
			Seat:        -1,
			Status:      st,
			TaskLabel:   nonEmptyStr(a.LastUserText, a.Cwd),
			WaitReason:  waitReason,
			Standalone:  true,
			Permissions: a.PendingPermissions,
			Questions:   a.PendingQuestions,
		})
	}

	slices.SortStableFunc(out, func(a, b controlEmployee) int {
		if ra, rb := controlStatusRank(a.Status), controlStatusRank(b.Status); ra != rb {
			return ra - rb
		}
		if a.Level != b.Level {
			return a.Level - b.Level
		}
		if a.Room != b.Room {
			return strings.Compare(a.Room, b.Room)
		}
		if a.Seat != b.Seat {
			return a.Seat - b.Seat
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

func summarizeControlRoster(list []controlEmployee) controlSummary {
	var s controlSummary
	s.Total = len(list)
	for _, e := range list {
		if e.Level >= 0 && e.Level < len(s.ByFloor) {
			s.ByFloor[e.Level]++
		}
		switch e.Status {
		case ctrlWorking, ctrlThinking:
			s.Working++
		case ctrlAttention:
			s.Attention++
			if e.Level >= 0 && e.Level < len(s.AlertByFloor) {
				s.AlertByFloor[e.Level]++
			}
		case ctrlError:
			s.Error++
			if e.Level >= 0 && e.Level < len(s.AlertByFloor) {
				s.AlertByFloor[e.Level]++
			}
		default:
			s.Idle++
		}
	}
	return s
}

func filterControlRoster(list []controlEmployee, floorFilter int, statusFilter string) []controlEmployee {
	out := make([]controlEmployee, 0, len(list))
	for _, e := range list {
		if floorFilter >= 0 && e.Level != floorFilter {
			continue
		}
		switch statusFilter {
		case "working":
			if e.Status != ctrlWorking && e.Status != ctrlThinking {
				continue
			}
		case "attention":
			if e.Status != ctrlAttention && e.Status != ctrlError {
				continue
			}
		case "idle":
			if e.Status != ctrlIdle && e.Status != ctrlCelebrating {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

type controlCommandRoute string

const (
	routeSteer       controlCommandRoute = "steer"
	routeAgent       controlCommandRoute = "agent"
	routeMissionNote controlCommandRoute = "mission_note"
	routeDispatch    controlCommandRoute = "dispatch"
)

type controlCommandPlan struct {
	Route     controlCommandRoute
	AgentID   string
	MissionID string
	BotID     string
	Room      string
	Level     int
	Text      string
	BeamKind  string
}

// planControlCommand chooses the right dispatch mechanism for an inline command directed at an employee.
func planControlCommand(emp controlEmployee, text string) controlCommandPlan {
	text = strings.TrimSpace(text)
	room := emp.Room
	if room == "" || room == "lobby" || room == "lounge" {
		room = "product"
	}
	if emp.AgentID != "" {
		if emp.Status == ctrlWorking || emp.Status == ctrlThinking {
			return controlCommandPlan{Route: routeSteer, AgentID: emp.AgentID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
		}
		return controlCommandPlan{Route: routeAgent, AgentID: emp.AgentID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	if emp.HasMission && emp.MissionID != "" && emp.MissionStatus != protocol.BotItemClosed {
		return controlCommandPlan{Route: routeMissionNote, MissionID: emp.MissionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	return controlCommandPlan{Route: routeDispatch, BotID: emp.BotID, Room: room, Level: emp.Level, Text: text, BeamKind: "dispatch"}
}

// reassignEmployeePayload prepares the StudioEmployee mutation and 3D transfer beam for moving an employee to another room or floor.
func reassignEmployeePayload(emp controlEmployee, targetLevel int, targetRoom string, beamID uint64) (protocol.StudioEmployee, studio.CommandBeam, bool) {
	if emp.StaffRecord == nil || targetRoom == "" {
		return protocol.StudioEmployee{}, studio.CommandBeam{}, false
	}
	updated := *emp.StaffRecord
	if updated.Level == targetLevel && updated.Room == targetRoom {
		return protocol.StudioEmployee{}, studio.CommandBeam{}, false
	}
	fromRoom := updated.Room
	updated.Level = targetLevel
	updated.Upper = targetLevel > 0
	updated.Room = targetRoom
	updated.Seat = 0
	beam := studio.CommandBeam{
		ID:       beamID,
		FromRoom: fromRoom,
		ToRoom:   targetRoom,
		ToSeat:   -1,
		Kind:     "reassign",
		Duration: 3.0,
	}
	return updated, beam, true
}

// pickAutoDispatchRoom picks the least-busy assignable room on the given floor.
func pickAutoDispatchRoom(list []controlEmployee, level int) string {
	busy := map[string]int{}
	staffed := map[string]int{}
	for _, e := range list {
		if e.Level != level {
			continue
		}
		staffed[e.Room]++
		if e.Status == ctrlWorking || e.Status == ctrlThinking || e.Status == ctrlAttention {
			busy[e.Room]++
		}
	}
	bestRoom := "product"
	bestScore := 1 << 30
	for _, r := range rooms {
		if !r.assignable() {
			continue
		}
		score := busy[r.id]*10 - min(staffed[r.id], 3)
		if score < bestScore {
			bestScore = score
			bestRoom = r.id
		}
	}
	return bestRoom
}

// controlRoomDeps collects the reactive handles needed by the Central Control Room HUD.
type controlRoomDeps struct {
	app            *state.AppState
	game           *state.StudioState
	kind           func() string
	floors         func() int
	floorIndex     *core.Signal[int]
	house          *core.Persisted[officeFloors]
	items          func() []protocol.BotItem
	find           func(string) protocol.BotItem
	bots           func() []protocol.Bot
	roomName       func(string, int) string
	projectID      func() string
	seatCount      func() int
	selectedID     *core.Signal[string]
	focusRoom      *core.Signal[string]
	focusSeat      *core.Signal[int]
	emitBeam       func(fromRoom, toRoom string, toSeat int, kind string)
	exitControl    func()
	defaultStarter func(room string, level int) protocol.BotCreateRequest
}

var nextBeamSeq atomic.Uint64

func newBeamID() uint64 {
	return nextBeamSeq.Add(1)
}

func studioControlRoomOverlay(cx *core.Scope, deps controlRoomDeps) core.Node {
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, deps.exitControl)
	statusFilter := core.NewSignal(cx, "all")
	allFloors := core.NewSignal(cx, true)
	commandText := core.NewSignal(cx, "")
	replyText := core.NewSignal(cx, "")
	bottomTab := core.NewSignal(cx, "dispatch") // "dispatch" | "broadcast"
	dispatchRoom := core.NewSignal(cx, "auto")
	dispatchText := core.NewSignal(cx, "")
	broadcastText := core.NewSignal(cx, "")
	moveLevel := core.NewSignal(cx, -1)
	moveRoom := core.NewSignal(cx, "")

	gold := func() core.Color { return core.RGB(0xffda88) }
	teal := func() core.Color { return core.RGB(0x77e6cc) }
	white := func() core.Color { return core.RGB(0xffffff) }
	muted := func() core.Color { return core.RGB(0x9fb6d2) }
	glass := core.RGBA(0x09162a, .91)
	cardBg := core.RGBA(0x132642, .88)

	roster := core.NewMemoFunc(cx, func() []controlEmployee {
		return buildControlRoster(
			deps.game.Staff.Get(),
			deps.items(),
			deps.bots(),
			deps.app.Agents.Get(),
			deps.house.Get(),
			deps.floors(),
			time.Now(),
		)
	}, func(a, b []controlEmployee) bool { return false }).Get

	selectEmployee := func(e controlEmployee) {
		if e.Level >= 0 && e.Level < deps.floors() && e.Level != deps.floorIndex.GetUntracked() {
			deps.floorIndex.Set(e.Level)
		}
		deps.selectedID.Set(e.ID)
		deps.focusRoom.Set(e.Room)
		deps.focusSeat.Set(e.Seat)
		moveLevel.Set(e.Level)
		moveRoom.Set(e.Room)
		replyText.Set("")
	}

	clearSelection := func() {
		deps.selectedID.Set("")
		deps.focusRoom.Set("")
		deps.focusSeat.Set(-1)
	}

	dispatchOrder := func(roomID string, level int, botID, brief string, beamKind string) {
		brief = strings.TrimSpace(brief)
		if brief == "" {
			return
		}
		order := protocol.StudioOrder{
			BotID:     botID,
			ProjectID: deps.projectID(),
			Room:      roomID,
			Level:     level,
			Upper:     level > 0,
			Brief:     brief,
			Seats:     deps.seatCount(),
		}
		starter := deps.defaultStarter(roomID, level)
		deps.emitBeam("@ceo", roomID, -1, beamKind)
		deps.game.Dispatch(order, starter, func(protocol.BotItem) {
			deps.app.NotifyInfo(locales.StudioControlSent(cx))
		})
	}

	sendInlineCommand := func(emp controlEmployee) {
		text := strings.TrimSpace(commandText.GetUntracked())
		if text == "" {
			return
		}
		plan := planControlCommand(emp, text)
		commandText.Set("")
		deps.emitBeam("@ceo", plan.Room, emp.Seat, plan.BeamKind)
		switch plan.Route {
		case routeSteer:
			deps.game.CommandAgent(plan.AgentID, plan.Text, true, func(ok bool) {
				if ok {
					deps.app.NotifyInfo(locales.StudioControlSent(cx))
				}
			})
		case routeAgent:
			deps.game.CommandAgent(plan.AgentID, plan.Text, false, func(ok bool) {
				if ok {
					deps.app.NotifyInfo(locales.StudioControlSent(cx))
				}
			})
		case routeMissionNote:
			if it := deps.find(plan.MissionID); it.ID != "" {
				deps.game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: plan.Text})
				deps.app.NotifyInfo(locales.StudioControlSent(cx))
			}
		default:
			dispatchOrder(plan.Room, plan.Level, plan.BotID, plan.Text, "dispatch")
		}
	}

	sendGlobalDispatch := func() {
		brief := strings.TrimSpace(dispatchText.GetUntracked())
		if brief == "" {
			return
		}
		level := deps.floorIndex.GetUntracked()
		target := dispatchRoom.GetUntracked()
		if target == "" || target == "auto" {
			target = pickAutoDispatchRoom(roster(), level)
		}
		dispatchText.Set("")
		dispatchOrder(target, level, "", brief, "dispatch")
	}

	sendBroadcast := func(summonMeeting bool) {
		text := strings.TrimSpace(broadcastText.GetUntracked())
		if text == "" && !summonMeeting {
			return
		}
		if text == "" && summonMeeting {
			text = locales.StudioControlSummon(cx)
		}
		broadcastText.Set("")
		level := deps.floorIndex.GetUntracked()
		if summonMeeting {
			// Emit converging beams from active rooms into the meeting room.
			seenRooms := map[string]bool{}
			for _, e := range roster() {
				if e.Level == level && e.Room != "" && e.Room != "meeting" && !seenRooms[e.Room] {
					seenRooms[e.Room] = true
					deps.emitBeam(e.Room, "meeting", -1, "broadcast")
				}
			}
			deps.emitBeam("@ceo", "meeting", -1, "broadcast")
			dispatchOrder("meeting", level, "", text, "broadcast")
			return
		}
		sent := 0
		seenMission := map[string]bool{}
		seenAgent := map[string]bool{}
		for _, e := range roster() {
			if e.Status == ctrlIdle && !e.HasMission {
				continue
			}
			if e.AgentID != "" && !seenAgent[e.AgentID] {
				seenAgent[e.AgentID] = true
				deps.game.CommandAgent(e.AgentID, text, e.Status == ctrlWorking || e.Status == ctrlThinking, nil)
				if e.Level == level {
					deps.emitBeam("@ceo", e.Room, e.Seat, "broadcast")
				}
				sent++
			} else if e.HasMission && e.MissionID != "" && e.MissionStatus != protocol.BotItemClosed && !seenMission[e.MissionID] {
				seenMission[e.MissionID] = true
				if it := deps.find(e.MissionID); it.ID != "" {
					deps.game.ControlMission(it, protocol.StudioControl{Action: "note", Assignment: text})
					if e.Level == level {
						deps.emitBeam("@ceo", e.Room, -1, "broadcast")
					}
					sent++
				}
			}
		}
		for _, g := range deps.app.Bots.Groups.GetUntracked() {
			if g.ID != "" {
				deps.game.BroadcastGroup(g.ID, text, nil)
				sent++
			}
		}
		if sent == 0 {
			// No active room yet — dispatch to the meeting room as an all-hands kickoff.
			deps.emitBeam("@ceo", "meeting", -1, "broadcast")
			dispatchOrder("meeting", level, "", text, "broadcast")
			return
		}
		deps.app.NotifyInfo(locales.StudioControlBroadcastSent(cx))
	}

	return core.Dynamic(func(cx *core.Scope) core.Node {
		win := cx.Env().Window()
		compact := win.Width < 1040
		top := max(14, cx.Env().TitleBar().Top+4)
		list := roster()
		sum := summarizeControlRoster(list)
		curFloor := deps.floorIndex.Get()
		numFloors := deps.floors()

		// Find currently selected employee (if any).
		var selectedEmp *controlEmployee
		selID := deps.selectedID.Get()
		focusRm := deps.focusRoom.Get()
		focusSt := deps.focusSeat.Get()
		for i := range list {
			if selID != "" && list[i].ID == selID {
				selectedEmp = &list[i]
				break
			}
		}
		if selectedEmp == nil && focusRm != "" {
			for i := range list {
				if list[i].Level == curFloor && list[i].Room == focusRm && (focusSt < 0 || list[i].Seat == focusSt) {
					selectedEmp = &list[i]
					break
				}
			}
		}

		// --- 1. Top Tactical Telemetry Bar ---
		pill := func(id string, dot core.Color, label string, active bool, onPress func()) core.Node {
			bg := core.RGBA(0x182c4a, .85)
			border := core.RGBA(0xffffff, .10)
			if active {
				bg = ui.Alpha(dot, .22)
				border = ui.Alpha(dot, .75)
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { onPress() },
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Height:       core.Pt(28),
					Padding:      core.Symmetric(0, 10),
					CornerRadius: 14,
					Background:   bg,
					BorderWidth:  1,
					BorderColor:  border,
				},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, Background: dot}},
					ui.Text(label, 12, ui.Semibold, white),
				},
			}
		}

		topChildren := []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Padding: core.Symmetric(0, 6)}, Children: []core.Node{
				ui.Icon(lucide.Radio, 16, teal),
				ui.Textf(func() string { return locales.StudioControlRoom(cx) }, 14, ui.Semibold, gold),
			}},
			pill("studio-ctrl-stat-working", controlStatusColor(ctrlWorking), fmt.Sprintf("%s %d", locales.StudioWorking(cx), sum.Working), statusFilter.Get() == "working", func() {
				if statusFilter.Get() == "working" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("working")
				}
			}),
			pill("studio-ctrl-stat-attention", controlStatusColor(ctrlAttention), fmt.Sprintf("%s %d", locales.StudioControlAttention(cx), sum.Attention), statusFilter.Get() == "attention", func() {
				if statusFilter.Get() == "attention" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("attention")
				}
			}),
		}
		if sum.Error > 0 || !compact {
			topChildren = append(topChildren, pill("studio-ctrl-stat-error", controlStatusColor(ctrlError), fmt.Sprintf("%s %d", locales.StudioControlError(cx), sum.Error), statusFilter.Get() == "attention", func() {
				statusFilter.Set("attention")
			}))
		}
		if !compact {
			topChildren = append(topChildren, pill("studio-ctrl-stat-idle", controlStatusColor(ctrlIdle), fmt.Sprintf("%s %d", locales.StudioIdle(cx), sum.Idle), statusFilter.Get() == "idle", func() {
				if statusFilter.Get() == "idle" {
					statusFilter.Set("all")
				} else {
					statusFilter.Set("idle")
				}
			}))
		}

		// Instant 1F-5F floor switcher pills.
		floorPills := make([]core.Node, 0, numFloors)
		for lvl := range numFloors {
			l := lvl
			active := l == curFloor
			bg := core.RGBA(0x162945, .85)
			fg := muted
			if active {
				bg = gold()
				fg = func() core.Color { return core.RGB(0x0b1a31) }
			}
			kids := []core.Node{ui.Text(fmt.Sprintf("%dF", l+1), 12, ui.Semibold, fg)}
			if sum.AlertByFloor[l] > 0 {
				kids = append(kids, core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: core.RGB(0xff6b60)}})
			}
			floorPills = append(floorPills, motion.Button{
				TestID:    fmt.Sprintf("studio-ctrl-floor-%d", l+1),
				LabelFunc: func() string { return fmt.Sprintf("%dF", l+1) },
				OnPress: func(core.PressEvent) {
					deps.floorIndex.Set(l)
					clearSelection()
				},
				Style: core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Height:       core.Pt(26),
					Padding:      core.Symmetric(0, 9),
					CornerRadius: 13,
					Background:   bg,
				},
				Children: kids,
			})
		}
		topChildren = append(topChildren,
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(0, 4)}, Children: floorPills},
			motion.Button{
				TestID:    "studio-ctrl-overview",
				LabelFunc: func() string { return locales.StudioControlOverview(cx) },
				OnPress:   func(core.PressEvent) { clearSelection() },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 12, Background: core.RGBA(0x182c4a, .85)},
				Children:  []core.Node{ui.Icon(lucide.Maximize2, 13, teal), ui.Textf(func() string { return locales.StudioControlOverview(cx) }, 12, ui.Medium, white)},
			},
			motion.IconButton{TestID: "studio-ctrl-exit", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: deps.exitControl},
		)

		topBar := core.View{
			TestID: "studio-ctrl-topbar",
			Style:  core.Style{Position: core.Absolute, Top: core.Pt(top), Left: core.Pt(14), Right: core.Pt(14), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:    core.Row,
						Wrap:         core.Wrap,
						AlignItems:   core.AlignCenter,
						Gap:          6,
						Padding:      core.Symmetric(7, 10),
						CornerRadius: 18,
						Background:   glass,
						BorderWidth:  1,
						BorderColor:  core.RGBA(0x77e6cc, .24),
					},
					Children: topChildren,
				},
			},
		}

		// --- 2. Left Tactical Employee Roster Rail ---
		floorScope := -1
		if !allFloors.Get() {
			floorScope = curFloor
		}
		filtered := filterControlRoster(list, floorScope, statusFilter.Get())

		filterTab := func(id, value, label string) core.Node {
			active := statusFilter.Get() == value
			bg := core.RGBA(0xffffff, .05)
			fg := muted
			if active {
				bg = core.RGBA(0x77e6cc, .20)
				fg = teal
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { statusFilter.Set(value) },
				Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: bg},
				Children:  []core.Node{ui.Text(label, 11.5, ui.Semibold, fg)},
			}
		}

		rosterRows := make([]core.Node, 0, len(filtered))
		for _, emp := range filtered {
			e := emp
			isSel := selectedEmp != nil && selectedEmp.ID == e.ID
			dot := controlStatusColor(e.Status)
			rowBg := cardBg
			rowBorder := core.RGBA(0xffffff, .08)
			if isSel {
				rowBg = core.RGBA(0x18385c, .96)
				rowBorder = core.RGB(0x5ef2d6)
			} else if e.Status == ctrlError {
				rowBorder = core.RGBA(0xff6b60, .48)
			} else if e.Status == ctrlAttention {
				rowBorder = core.RGBA(0xffb648, .48)
			}
			loc := fmt.Sprintf("%dF · %s", e.Level+1, deps.roomName(e.Room, e.Level))
			if e.Standalone {
				loc = locales.StudioControlStandalone(cx)
			}
			sub := e.WaitReason
			if sub == "" {
				sub = e.TaskLabel
			}
			if sub == "" {
				sub = e.Role
			}
			rowKids := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Background: dot}},
					core.Text{Content: e.Name, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(white)},
					core.View{Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 6, Background: ui.Alpha(dot, .16)}, Children: []core.Node{
						ui.Text(controlStatusLabel(cx, e.Status), 10.5, ui.Semibold, func() core.Color { return dot }),
					}},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					ui.Text(loc, 11, ui.Medium, gold),
					core.Text{Content: sub, MaxLines: 1, Style: core.Style{FontSize: 11, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(muted)},
				}},
			}
			rosterRows = append(rosterRows, motion.Button{
				TestID:    "studio-ctrl-emp-" + e.ID,
				LabelFunc: func() string { return e.Name },
				OnPress:   func(core.PressEvent) { selectEmployee(e) },
				Style: core.Style{
					Gap:          4,
					Padding:      core.Symmetric(8, 10),
					CornerRadius: 12,
					Background:   rowBg,
					BorderWidth:  1,
					BorderColor:  rowBorder,
				},
				Children: rowKids,
			})
		}
		if len(rosterRows) == 0 {
			rosterRows = append(rosterRows, core.View{Style: core.Style{Padding: core.All(14), AlignItems: core.AlignCenter}, Children: []core.Node{
				ui.Textf(func() string { return locales.StudioControlNoStaff(cx) }, 12, ui.Medium, muted),
			}})
		}

		railW := core.Points(272)
		if compact {
			railW = 236
		}
		leftRail := core.View{
			TestID: "studio-ctrl-roster",
			Style: core.Style{
				Position:     core.Absolute,
				Left:         core.Pt(14),
				Top:          core.Pt(top + 56),
				Bottom:       core.Pt(86),
				Width:        core.Pt(railW),
				Padding:      core.All(10),
				Gap:          8,
				CornerRadius: 16,
				Background:   glass,
				BorderWidth:  1,
				BorderColor:  core.RGBA(0xffffff, .12),
				Overflow:     core.Hidden,
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
					filterTab("studio-ctrl-filter-all", "all", locales.StudioControlAll(cx)),
					filterTab("studio-ctrl-filter-working", "working", locales.StudioWorking(cx)),
					filterTab("studio-ctrl-filter-attention", "attention", locales.StudioControlAttention(cx)),
					filterTab("studio-ctrl-filter-idle", "idle", locales.StudioIdle(cx)),
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					ui.Text(fmt.Sprintf("%d / %d", len(filtered), sum.Total), 11.5, ui.Semibold, muted),
					motion.Button{
						TestID: "studio-ctrl-floor-scope",
						LabelFunc: func() string {
							if allFloors.Get() {
								return locales.StudioControlAllFloors(cx)
							}
							return locales.StudioControlThisFloor(cx)
						},
						OnPress: func(core.PressEvent) { allFloors.Set(!allFloors.Get()) },
						Style:   core.Style{Padding: core.Symmetric(3, 8), CornerRadius: 8, Background: core.RGBA(0xffffff, .08)},
						Children: []core.Node{ui.Textf(func() string {
							if allFloors.Get() {
								return locales.StudioControlAllFloors(cx)
							}
							return locales.StudioControlThisFloor(cx)
						}, 11, ui.Semibold, teal)},
					},
				}},
				core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 6}, Children: rosterRows},
				}},
			},
		}

		// --- 3. Right Inline Employee Command Card ---
		var rightCard core.Node
		if selectedEmp != nil {
			emp := *selectedEmp
			dot := controlStatusColor(emp.Status)
			cardKids := []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 5, Background: dot}},
					core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
						core.Text{Content: emp.Name, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(white)},
						ui.Text(fmt.Sprintf("%dF · %s  ·  %s", emp.Level+1, deps.roomName(emp.Room, emp.Level), controlStatusLabel(cx, emp.Status)), 11.5, ui.Medium, func() core.Color { return dot }),
					}},
					motion.IconButton{TestID: "studio-ctrl-card-close", Icon: lucide.X, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: clearSelection},
				}},
			}
			if emp.TaskLabel != "" {
				cardKids = append(cardKids, core.View{Style: core.Style{Padding: core.Symmetric(7, 9), CornerRadius: 10, Background: core.RGBA(0xffffff, .05)}, Children: []core.Node{
					core.Text{Content: emp.TaskLabel, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(muted)},
				}})
			}

			// Inline Permission Approval Bar (1-click unblock without leaving 3D!)
			if len(emp.Permissions) > 0 {
				perm := emp.Permissions[0]
				permTitle := nonEmptyStr(perm.Title, perm.ToolName)
				permDetail := nonEmptyStr(perm.Command, perm.FilePath, perm.Description)
				permKids := []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
						ui.Icon(lucide.ShieldCheck, 15, func() core.Color { return core.RGB(0xffb648) }),
						core.Text{Content: permTitle, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(white)},
					}},
				}
				if permDetail != "" {
					permKids = append(permKids, core.Text{Content: permDetail, MaxLines: 2, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(muted)})
				}
				permKids = append(permKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
					motion.Button{
						TestID:    "studio-ctrl-perm-allow",
						LabelFunc: func() string { return locales.PermissionAllowOnce(cx) },
						OnPress: func(core.PressEvent) {
							deps.app.ResolvePermission(emp.AgentID, perm.ID, protocol.PermissionAllowOnce)
							deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
						},
						Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
						Children: []core.Node{ui.Icon(lucide.Check, 13, white), ui.Textf(func() string { return locales.PermissionAllowOnce(cx) }, 11.5, ui.Semibold, white)},
					},
					motion.Button{
						TestID:    "studio-ctrl-perm-always",
						LabelFunc: func() string { return locales.PermissionAllowAlways(cx) },
						OnPress: func(core.PressEvent) {
							deps.app.ResolvePermission(emp.AgentID, perm.ID, protocol.PermissionAllowAlways)
							deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
						},
						Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0x46f0c8, .18)},
						Children: []core.Node{ui.Textf(func() string { return locales.PermissionAllowAlways(cx) }, 11.5, ui.Semibold, teal)},
					},
					motion.Button{
						TestID:    "studio-ctrl-perm-deny",
						LabelFunc: func() string { return locales.PermissionDeny(cx) },
						OnPress: func(core.PressEvent) {
							deps.app.DenyPermission(emp.AgentID, perm.ID, "")
						},
						Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0xff6b60, .20)},
						Children: []core.Node{ui.Icon(lucide.Ban, 13, func() core.Color { return core.RGB(0xff8e85) }), ui.Textf(func() string { return locales.PermissionDeny(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0xff8e85) })},
					},
				}})
				cardKids = append(cardKids, core.View{
					TestID: "studio-ctrl-perm-card",
					Style: core.Style{
						Gap:          6,
						Padding:      core.All(10),
						CornerRadius: 12,
						Background:   core.RGBA(0xffb648, .10),
						BorderWidth:  1,
						BorderColor:  core.RGBA(0xffb648, .42),
					},
					Children: permKids,
				})
			}

			// Inline Question / Plan Approval Bar
			if len(emp.Questions) > 0 {
				q := emp.Questions[0]
				qHeader := nonEmptyStr(q.Title, locales.StudioApprovals(cx))
				qBody := q.PlanText
				qKey := qHeader
				var opts []protocol.AgentQuestionOption
				if len(q.Questions) > 0 {
					qBody = q.Questions[0].Question
					qKey = nonEmptyStr(q.Questions[0].Header, q.Questions[0].Question)
					opts = q.Questions[0].Options
				}
				qKids := []core.Node{
					core.Text{Content: qHeader, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(gold)},
				}
				if qBody != "" {
					qKids = append(qKids, core.Text{Content: qBody, MaxLines: 3, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(white)})
				}
				if q.Kind == "plan" {
					qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
						motion.Button{
							TestID:    "studio-ctrl-plan-approve",
							LabelFunc: func() string { return locales.StudioControlApprovePlan(cx) },
							OnPress: func(core.PressEvent) {
								deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{AgentID: emp.AgentID, QuestionID: q.ID, Approved: true})
								deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
							},
							Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
							Children: []core.Node{ui.Icon(lucide.CheckCheck, 14, white), ui.Textf(func() string { return locales.StudioControlApprovePlan(cx) }, 12, ui.Semibold, white)},
						},
					}})
				} else if len(opts) > 0 {
					var optNodes []core.Node
					for oi, o := range opts[:min(4, len(opts))] {
						opt := o
						optNodes = append(optNodes, motion.Button{
							TestID:    fmt.Sprintf("studio-ctrl-qopt-%d", oi),
							LabelFunc: func() string { return opt.Label },
							OnPress: func(core.PressEvent) {
								deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{
									AgentID:    emp.AgentID,
									QuestionID: q.ID,
									Approved:   true,
									Answers:    map[string]string{qKey: opt.Label},
								})
								deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
							},
							Style:    core.Style{Padding: core.Symmetric(5, 10), CornerRadius: 9, Background: core.RGBA(0x77e6cc, .18)},
							Children: []core.Node{ui.Text(opt.Label, 11.5, ui.Semibold, teal)},
						})
					}
					qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5}, Children: optNodes})
				} else {
					submitReply := func() {
						ans := strings.TrimSpace(replyText.GetUntracked())
						if ans == "" {
							return
						}
						replyText.Set("")
						deps.app.AnswerQuestion(protocol.QuestionAnswerRequest{
							AgentID:    emp.AgentID,
							QuestionID: q.ID,
							Approved:   true,
							Answers:    map[string]string{qKey: ans},
							Feedback:   ans,
						})
						deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
					}
					qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
						motion.Input{TestID: "studio-ctrl-reply-input", Value: replyText.Get, OnChange: replyText.Set, OnSubmit: func(string) { submitReply() }, PlaceholderFunc: func() string { return locales.StudioControlReplyPlaceholder(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}},
						motion.Button{TestID: "studio-ctrl-reply-send", LabelFunc: func() string { return locales.StudioControlReply(cx) }, OnPress: func(core.PressEvent) { submitReply() }, Style: core.Style{Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 9, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: gold()}, Children: []core.Node{ui.Textf(func() string { return locales.StudioControlReply(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}},
					}})
				}
				cardKids = append(cardKids, core.View{
					TestID: "studio-ctrl-question-card",
					Style: core.Style{
						Gap:          6,
						Padding:      core.All(10),
						CornerRadius: 12,
						Background:   core.RGBA(0xb995ff, .12),
						BorderWidth:  1,
						BorderColor:  core.RGBA(0xb995ff, .42),
					},
					Children: qKids,
				})
			}

			// Direct Command / Steer Input
			cardKids = append(cardKids, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				motion.Input{
					TestID:          "studio-ctrl-cmd-input",
					Value:           commandText.Get,
					OnChange:        commandText.Set,
					OnSubmit:        func(string) { sendInlineCommand(emp) },
					PlaceholderFunc: func() string { return locales.StudioControlCommandPlaceholder(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				},
				motion.Button{
					TestID:    "studio-ctrl-cmd-send",
					LabelFunc: func() string { return locales.AgentSend(cx) },
					OnPress:   func(core.PressEvent) { sendInlineCommand(emp) },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: teal()},
					Children:  []core.Node{ui.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) })},
				},
			}})

			// Quick Action Controls
			quickBtn := func(id string, icon func() *core.SVG, label string, tint core.Color, onPress func()) core.Node {
				return motion.Button{
					TestID:    id,
					LabelFunc: func() string { return label },
					OnPress:   func(core.PressEvent) { onPress() },
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: ui.Alpha(tint, .16)},
					Children:  []core.Node{ui.Icon(icon, 13, func() core.Color { return tint }), ui.Text(label, 11.5, ui.Semibold, func() core.Color { return tint })},
				}
			}
			var quickActions []core.Node
			if emp.HasMission && emp.MissionPhase == "review" && emp.MissionStatus == protocol.BotItemNeedsYou {
				quickActions = append(quickActions, quickBtn("studio-ctrl-accept", lucide.CheckCheck, locales.StudioControlApprovePlan(cx), core.RGB(0x4ee89d), func() {
					if it := deps.find(emp.MissionID); it.ID != "" {
						deps.game.Accept(it)
						deps.emitBeam("@ceo", emp.Room, emp.Seat, "approve")
					}
				}))
			}
			if emp.Status == ctrlWorking || emp.Status == ctrlThinking {
				quickActions = append(quickActions, quickBtn("studio-ctrl-stop", lucide.Square, locales.AgentStop(cx), core.RGB(0xff8e85), func() {
					if emp.AgentID != "" {
						deps.app.Bots.StopAgent(emp.AgentID)
					} else if emp.HasMission {
						if it := deps.find(emp.MissionID); it.ID != "" {
							deps.game.Control(it, "stop", "")
						}
					}
				}))
			}
			if emp.HasMission && (emp.MissionPhase == "stopped" || emp.MissionPhase == "queue-error" || emp.Status == ctrlError) {
				quickActions = append(quickActions, quickBtn("studio-ctrl-resume", lucide.Play, locales.BotsResume(cx), core.RGB(0x77e6cc), func() {
					if it := deps.find(emp.MissionID); it.ID != "" {
						deps.game.Control(it, "resume", "")
						deps.emitBeam("@ceo", emp.Room, emp.Seat, "command")
					}
				}))
			}
			if emp.HasMission && emp.MissionCheck != "" {
				quickActions = append(quickActions, quickBtn("studio-ctrl-recheck", lucide.RefreshCw, locales.StudioControlRecheck(cx), core.RGB(0xffda88), func() {
					if it := deps.find(emp.MissionID); it.ID != "" {
						deps.game.Control(it, "recheck", emp.MissionCheck)
						deps.emitBeam("@ceo", emp.Room, emp.Seat, "command")
					}
				}))
			}
			if emp.AgentID != "" {
				quickActions = append(quickActions, quickBtn("studio-ctrl-open-chat", lucide.MessageCircle, locales.StudioControlOpenChat(cx), core.RGB(0x9fb6d2), func() {
					deps.app.OpenAgent(emp.AgentID)
				}))
			}
			if len(quickActions) > 0 {
				cardKids = append(cardKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: quickActions})
			}

			// Reassign Room / Floor Picker (triggers live 3D walk transfer + reassign beam!)
			if emp.StaffRecord != nil {
				targetLvl := moveLevel.Get()
				if targetLvl < 0 || targetLvl >= numFloors {
					targetLvl = emp.Level
				}
				targetRm := moveRoom.Get()
				if targetRm == "" {
					targetRm = emp.Room
				}
				roomMenuOpen := core.NewSignal(cx, false)
				var roomMenuItems []core.Node
				for _, r := range rooms {
					if !r.assignable() {
						continue
					}
					rm := r
					roomMenuItems = append(roomMenuItems, motion.MenuItem{
						TestID:   "studio-ctrl-move-room-" + rm.id,
						Icon:     studio.StationIcon(deps.kind(), rm.id, targetLvl),
						TextFunc: func() string { return deps.roomName(rm.id, targetLvl) },
						OnSelect: func() { moveRoom.Set(rm.id) },
					})
				}
				var lvlBtns []core.Node
				for l := range numFloors {
					lv := l
					active := lv == targetLvl
					bg := core.RGBA(0xffffff, .07)
					fg := muted
					if active {
						bg = core.RGBA(0xb995ff, .28)
						fg = func() core.Color { return core.RGB(0xd9c2ff) }
					}
					lvlBtns = append(lvlBtns, motion.Button{
						TestID:    fmt.Sprintf("studio-ctrl-move-floor-%d", lv+1),
						LabelFunc: func() string { return fmt.Sprintf("%dF", lv+1) },
						OnPress:   func(core.PressEvent) { moveLevel.Set(lv) },
						Style:     core.Style{Height: core.Pt(24), Padding: core.Symmetric(0, 7), CornerRadius: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: bg},
						Children:  []core.Node{ui.Text(fmt.Sprintf("%dF", lv+1), 11, ui.Semibold, fg)},
					})
				}
				canMove := targetLvl != emp.Level || targetRm != emp.Room
				cardKids = append(cardKids, core.View{
					TestID: "studio-ctrl-reassign",
					Style:  core.Style{Gap: 6, Padding: core.Symmetric(8, 10), CornerRadius: 12, Background: core.RGBA(0xffffff, .04), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: core.RGBA(0xffffff, .08)}},
					Children: []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: append([]core.Node{
							ui.Icon(lucide.ArrowRightLeft, 13, func() core.Color { return core.RGB(0xb995ff) }),
						}, lvlBtns...)},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
							motion.Menu{
								TestID:       "studio-ctrl-move-picker",
								Open:         roomMenuOpen.Get,
								OnOpenChange: func(v bool, _ base.Reason) { roomMenuOpen.Set(v) },
								LabelFunc:    func() string { return deps.roomName(targetRm, targetLvl) },
								Trigger:      ui.Button{Icon: studio.StationIcon(deps.kind(), targetRm, targetLvl), TextFunc: func() string { return deps.roomName(targetRm, targetLvl) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
								Children:     roomMenuItems,
							},
							motion.Button{
								TestID:    "studio-ctrl-move-apply",
								LabelFunc: func() string { return locales.StudioControlReassign(cx) },
								Disabled:  func() bool { return !canMove || deps.game.Busy.Get() },
								OnPress: func(core.PressEvent) {
									updated, beam, ok := reassignEmployeePayload(emp, targetLvl, targetRm, newBeamID())
									if !ok {
										return
									}
									deps.emitBeam(beam.FromRoom, beam.ToRoom, beam.ToSeat, beam.Kind)
									deps.game.Employ(updated, func(saved protocol.StudioEmployee) {
										if saved.Level != deps.floorIndex.GetUntracked() {
											deps.floorIndex.Set(saved.Level)
										}
										deps.focusRoom.Set(saved.Room)
										deps.focusSeat.Set(saved.Seat)
										deps.app.NotifyInfo(locales.StudioControlMoved(cx))
									})
								},
								Style: core.Style{
									Height:         core.Pt(30),
									Padding:        core.Symmetric(0, 12),
									CornerRadius:   9,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Background:     core.RGB(0x7c5ce6),
								},
								Children: []core.Node{ui.Textf(func() string { return locales.StudioControlReassign(cx) }, 11.5, ui.Semibold, white)},
							},
						}},
					},
				})
			}

			cardW := core.Points(316)
			if compact {
				cardW = 280
			}
			rightCard = core.View{
				TestID: "studio-ctrl-command-card",
				Style: core.Style{
					Position:     core.Absolute,
					Right:        core.Pt(14),
					Top:          core.Pt(top + 56),
					MaxHeight:    core.Pt(max(240, win.Height-170)),
					Width:        core.Pt(cardW),
					Padding:      core.All(12),
					Gap:          10,
					CornerRadius: 16,
					Background:   glass,
					BorderWidth:  1,
					BorderColor:  core.RGBA(0x5ef2d6, .32),
					Overflow:     core.Hidden,
				},
				Children: []core.Node{
					core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
						core.View{Style: core.Style{Gap: 10}, Children: cardKids},
					}},
				},
			}
		}

		// --- 4. Bottom Global Dispatch & Broadcast Deck ---
		tabBtn := func(id, value string, icon func() *core.SVG, label string) core.Node {
			active := bottomTab.Get() == value
			bg := core.RGBA(0xffffff, .05)
			fg := muted
			if active {
				bg = core.RGBA(0xffda88, .18)
				fg = gold
			}
			return motion.Button{
				TestID:    id,
				LabelFunc: func() string { return label },
				OnPress:   func(core.PressEvent) { bottomTab.Set(value) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 10, Background: bg},
				Children:  []core.Node{ui.Icon(icon, 14, fg), ui.Text(label, 12, ui.Semibold, fg)},
			}
		}

		var deckBody []core.Node
		if bottomTab.Get() == "broadcast" {
			deckBody = []core.Node{
				motion.Input{
					TestID:          "studio-ctrl-broadcast-input",
					Value:           broadcastText.Get,
					OnChange:        broadcastText.Set,
					OnSubmit:        func(string) { sendBroadcast(false) },
					PlaceholderFunc: func() string { return locales.StudioControlBroadcastPlaceholder(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
				},
				motion.Button{
					TestID:    "studio-ctrl-broadcast-send",
					LabelFunc: func() string { return locales.StudioControlBroadcast(cx) },
					OnPress:   func(core.PressEvent) { sendBroadcast(false) },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 12), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: gold()},
					Children:  []core.Node{ui.Icon(lucide.Megaphone, 14, func() core.Color { return core.RGB(0x0b1a31) }), ui.Textf(func() string { return locales.StudioControlBroadcast(cx) }, 12, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })},
				},
				motion.Button{
					TestID:    "studio-ctrl-summon",
					LabelFunc: func() string { return locales.StudioControlSummon(cx) },
					OnPress:   func(core.PressEvent) { sendBroadcast(true) },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: core.RGBA(0x77e6cc, .18)},
					Children:  []core.Node{ui.Icon(lucide.Presentation, 14, teal), ui.Textf(func() string { return locales.StudioControlSummon(cx) }, 12, ui.Semibold, teal)},
				},
			}
		} else {
			dRoomOpen := core.NewSignal(cx, false)
			dTarget := dispatchRoom.Get()
			dTargetLabel := func() string {
				if dTarget == "" || dTarget == "auto" {
					return locales.StudioControlAutoRoom(cx)
				}
				return deps.roomName(dTarget, curFloor)
			}
			dItems := []core.Node{
				motion.MenuItem{TestID: "studio-ctrl-dispatch-auto", Icon: lucide.Sparkles, TextFunc: func() string { return locales.StudioControlAutoRoom(cx) }, OnSelect: func() { dispatchRoom.Set("auto") }},
			}
			for _, r := range rooms {
				if !r.assignable() {
					continue
				}
				rm := r
				dItems = append(dItems, motion.MenuItem{
					TestID:   "studio-ctrl-dispatch-" + rm.id,
					Icon:     studio.StationIcon(deps.kind(), rm.id, curFloor),
					TextFunc: func() string { return deps.roomName(rm.id, curFloor) },
					OnSelect: func() { dispatchRoom.Set(rm.id) },
				})
			}
			deckBody = []core.Node{
				motion.Menu{
					TestID:       "studio-ctrl-dispatch-target",
					Open:         dRoomOpen.Get,
					OnOpenChange: func(v bool, _ base.Reason) { dRoomOpen.Set(v) },
					LabelFunc:    dTargetLabel,
					Trigger:      ui.Button{Icon: lucide.Compass, TextFunc: dTargetLabel, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
					Children:     dItems,
				},
				motion.Input{
					TestID:          "studio-ctrl-dispatch-input",
					Value:           dispatchText.Get,
					OnChange:        dispatchText.Set,
					OnSubmit:        func(string) { sendGlobalDispatch() },
					PlaceholderFunc: func() string { return locales.StudioControlDispatchPlaceholder(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
				},
				motion.Button{
					TestID:    "studio-ctrl-dispatch-send",
					LabelFunc: func() string { return locales.StudioControlDispatch(cx) },
					OnPress:   func(core.PressEvent) { sendGlobalDispatch() },
					Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 12), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: gold()},
					Children:  []core.Node{ui.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) }), ui.Textf(func() string { return locales.StudioControlDispatch(cx) }, 12, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })},
				},
			}
		}

		bottomBar := core.View{
			TestID: "studio-ctrl-bottom",
			Style:  core.Style{Position: core.Absolute, Bottom: core.Pt(14), Left: core.Pt(14), Right: core.Pt(14), AlignItems: core.AlignCenter, PointerEvents: core.PointerEventsBoxNone},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          8,
						Width:        core.Pt(min(740, max(360, win.Width-40))),
						Padding:      core.Symmetric(8, 10),
						CornerRadius: 16,
						Background:   glass,
						BorderWidth:  1,
						BorderColor:  core.RGBA(0xffffff, .14),
					},
					Children: append([]core.Node{
						tabBtn("studio-ctrl-tab-dispatch", "dispatch", lucide.Send, locales.StudioControlDispatch(cx)),
						tabBtn("studio-ctrl-tab-broadcast", "broadcast", lucide.Megaphone, locales.StudioControlBroadcast(cx)),
					}, deckBody...),
				},
			},
		}

		layers := []core.Node{topBar, leftRail, bottomBar}
		if rightCard != nil {
			layers = append(layers, rightCard)
		}
		return core.View{
			TestID:   "studio-control-room-overlay",
			Style:    core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), PointerEvents: core.PointerEventsBoxNone},
			Children: layers,
		}
	})
}
