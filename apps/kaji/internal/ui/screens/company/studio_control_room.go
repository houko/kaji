package company

import (
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type ControlStatus string

const (
	CtrlWorking     ControlStatus = "working"
	CtrlThinking    ControlStatus = "thinking"
	CtrlAttention   ControlStatus = "attention"
	CtrlError       ControlStatus = "error"
	CtrlCelebrating ControlStatus = "celebrating"
	CtrlIdle        ControlStatus = "idle"
)

const celebrationWindow = 3 * time.Minute

// ControlEmployee unifies Studio permanent staff, active Studio missions, resting bots, and standalone running sessions.
type ControlEmployee struct {
	ID            string
	EmployeeID    string
	BotID         string
	SessionID     string
	MissionID     string
	Name          string
	Role          string
	Level         int
	Room          string
	Seat          int
	Status        ControlStatus
	TaskLabel     string
	WaitReason    string
	Standalone    bool
	OffDuty       bool
	HasMission    bool
	MissionPhase  string
	MissionStatus protocol.BotItemStatus
	MissionCheck  string
	Permissions   []protocol.SessionPermissionRequest
	Questions     []protocol.SessionQuestionRequest
	StaffRecord   *protocol.StudioEmployee
	// SpokenFor marks one whose order waits on the row of a teammate (speakForOrders).
	SpokenFor bool
}

func controlStatusRank(st ControlStatus) int {
	switch st {
	case CtrlError:
		return 0
	case CtrlAttention:
		return 1
	case CtrlWorking:
		return 2
	case CtrlThinking:
		return 3
	case CtrlCelebrating:
		return 4
	default:
		return 5
	}
}

func classifySessionStatus(ag *protocol.SessionSnapshot) (ControlStatus, string) {
	if ag == nil {
		return CtrlIdle, ""
	}
	if len(ag.PendingPermissions) > 0 {
		p := ag.PendingPermissions[0]
		detail := NonEmptyStr(p.Title, p.Command, p.ToolName)
		return CtrlAttention, detail
	}
	if len(ag.PendingQuestions) > 0 {
		q := ag.PendingQuestions[0]
		detail := q.Title
		if detail == "" && len(q.Questions) > 0 {
			detail = q.Questions[0].Question
		}
		return CtrlAttention, detail
	}
	if ag.Status == protocol.SessionStatusError || ag.LastError != "" {
		return CtrlError, ag.LastError
	}
	if ag.AttentionRequired {
		return CtrlAttention, ag.AttentionReason
	}
	switch ag.Status {
	case protocol.SessionStatusRunning:
		return CtrlWorking, ""
	case protocol.SessionStatusInitializing:
		return CtrlThinking, ""
	default:
		return CtrlIdle, ""
	}
}

func ClassifyMissionSeatStatus(it *protocol.BotItem, seat int, empID string, ag *protocol.SessionSnapshot, now time.Time) (ControlStatus, string) {
	if ag != nil {
		st, reason := classifySessionStatus(ag)
		if st == CtrlAttention || st == CtrlError || st == CtrlWorking || st == CtrlThinking {
			return st, reason
		}
	}
	if it == nil || it.Studio == nil {
		return CtrlIdle, ""
	}
	m := it.Studio
	if it.Status == protocol.BotItemClosed {
		if m.Phase == "review" && !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
			return CtrlCelebrating, ""
		}
		return CtrlIdle, ""
	}
	// Check task-level status for this employee first.
	for _, task := range m.Tasks {
		if (empID != "" && task.EmployeeID == empID) || (ag != nil && task.SessionID == ag.ID) {
			switch task.Status {
			case "blocked":
				return CtrlError, NonEmptyStr(task.Title, it.WaitReason)
			case "running":
				return CtrlWorking, ""
			case "integrated":
				if !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
					return CtrlCelebrating, ""
				}
			}
		}
	}
	if m.Phase == "stopped" || m.Phase == "queue-error" {
		return CtrlError, it.WaitReason
	}
	if it.Status == protocol.BotItemNeedsYou || m.Phase == "review" {
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlAttention, it.WaitReason
		}
	}
	switch m.Phase {
	case "planning", "reviewing", "checking":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlThinking, ""
		}
	case "building", "meeting":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlWorking, ""
		}
	}
	return CtrlIdle, ""
}

// BuildControlRoster unifies Studio permanent staff, active Studio missions, resting bots, and standalone sessions across all floors.
func BuildControlRoster(
	staff []protocol.StudioEmployee,
	items []protocol.BotItem,
	bots []protocol.Bot,
	sessions []protocol.SessionSnapshot,
	prefs OfficeFloors,
	activeFloors int,
	now time.Time,
) []ControlEmployee {
	if activeFloors < 1 {
		activeFloors = 1
	}
	if activeFloors > protocol.StudioFloors {
		activeFloors = protocol.StudioFloors
	}

	sessionByID := make(map[string]protocol.SessionSnapshot, len(sessions))
	for _, a := range sessions {
		sessionByID[a.ID] = a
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
	studioList := OfficeItems(items, "")
	activePrio := make(map[string]int, len(studioList))
	for _, it := range OfficeQueue(studioList) {
		activePrio[it.ID] = OfficePriority(it)
	}
	bestMission := map[string]missionLink{}
	for _, it := range studioList {
		if it.Studio == nil {
			continue
		}
		prio := activePrio[it.ID]
		for seat := 0; seat <= len(it.Studio.Hires); seat++ {
			if seat > 0 && it.Studio.Hires[seat-1].SessionID == "" && len(it.Studio.Tasks) == 0 {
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
	claimedSession := map[string]bool{}

	resolveSession := func(empID, botID string, link *missionLink) *protocol.SessionSnapshot {
		if link != nil && link.item.Studio != nil {
			m := link.item.Studio
			// Prefer live task session for this employee.
			for _, task := range m.Tasks {
				if task.EmployeeID == empID && task.SessionID != "" {
					if ag, ok := sessionByID[task.SessionID]; ok {
						return &ag
					}
				}
			}
			if link.seat == 0 && link.item.SessionID != "" {
				if ag, ok := sessionByID[link.item.SessionID]; ok {
					return &ag
				}
			}
			if link.seat > 0 && link.seat <= len(m.Hires) && m.Hires[link.seat-1].SessionID != "" {
				if ag, ok := sessionByID[m.Hires[link.seat-1].SessionID]; ok {
					return &ag
				}
			}
			if m.ActiveID != "" && (link.seat == 0 || m.ActiveID == link.item.SessionID) {
				if ag, ok := sessionByID[m.ActiveID]; ok {
					return &ag
				}
			}
		}
		if botID != "" {
			if b, ok := botByID[botID]; ok && b.HomeSessionID != "" {
				if ag, ok := sessionByID[b.HomeSessionID]; ok {
					return &ag
				}
			}
		}
		return nil
	}

	var out []ControlEmployee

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
		ag := resolveSession(p.ID, botID, linkPtr)
		if ag != nil {
			claimedSession[ag.ID] = true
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
				level = max(0, min(prefs.LevelFor(linkPtr.item), activeFloors-1))
			}
		}
		st, waitReason := ClassifyMissionSeatStatus(itPtr, seat, p.ID, ag, now)
		if p.OffDuty && st == CtrlIdle {
			taskLabel = ""
		}
		if taskLabel == "" && ag != nil {
			taskLabel = ag.Title
		}
		entry := ControlEmployee{
			ID:            p.ID,
			EmployeeID:    p.ID,
			BotID:         botID,
			MissionID:     missionID,
			Name:          NonEmptyStr(p.Name, p.ID),
			Role:          NonEmptyStr(p.Skill, p.Provider),
			Level:         level,
			Room:          NonEmptyStr(room, "product"),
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
			entry.SessionID = ag.ID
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
		level := max(0, min(prefs.LevelFor(it), activeFloors-1))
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
			name = NonEmptyStr(h.Name, h.Role)
			role = NonEmptyStr(h.Role, h.Group)
		}
		ag := resolveSession(empID, botID, &link)
		if ag != nil {
			claimedSession[ag.ID] = true
		}
		st, waitReason := ClassifyMissionSeatStatus(&it, link.seat, empID, ag, now)
		claimedEmp[empID] = true
		entry := ControlEmployee{
			ID:            empID,
			EmployeeID:    empID,
			BotID:         botID,
			MissionID:     it.ID,
			Name:          NonEmptyStr(name, empID),
			Role:          role,
			Level:         level,
			Room:          NonEmptyStr(m.Room, "product"),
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
			entry.SessionID = ag.ID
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
		var ag *protocol.SessionSnapshot
		if b.HomeSessionID != "" {
			if found, ok := sessionByID[b.HomeSessionID]; ok {
				ag = &found
				claimedSession[found.ID] = true
			}
		}
		st, waitReason := classifySessionStatus(ag)
		entry := ControlEmployee{
			ID:         b.ID,
			BotID:      b.ID,
			Name:       NonEmptyStr(b.Name, b.ID),
			Role:       NonEmptyStr(b.Purpose, b.Provider),
			Level:      0,
			Room:       "lounge",
			Seat:       -1,
			Status:     st,
			WaitReason: waitReason,
		}
		if ag != nil {
			entry.SessionID = ag.ID
			entry.TaskLabel = ag.Title
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 4. Standalone live sessions from app.Sessions not claimed by Studio staff/missions/bots.
	for _, a := range sessions {
		if a.ID == "" || claimedSession[a.ID] || a.Archived || a.SideChatOf != "" {
			continue
		}
		ag := a
		st, waitReason := classifySessionStatus(&ag)
		if a.Status == protocol.SessionStatusClosed && st == CtrlIdle {
			continue
		}
		// Keep active, errored, attention-needing, or recently active idle standalone sessions visible.
		if st == CtrlIdle && !a.UpdatedAt.IsZero() && now.Sub(a.UpdatedAt) > 24*time.Hour {
			continue
		}
		role := a.Provider
		if a.Model != "" {
			role = a.Provider + " · " + a.Model
		}
		out = append(out, ControlEmployee{
			ID:          "session:" + a.ID,
			SessionID:   a.ID,
			Name:        NonEmptyStr(a.Title, a.Provider, a.ID),
			Role:        role,
			Level:       0,
			Room:        "engineering",
			Seat:        -1,
			Status:      st,
			TaskLabel:   NonEmptyStr(a.LastUserText, a.Cwd),
			WaitReason:  waitReason,
			Standalone:  true,
			Permissions: a.PendingPermissions,
			Questions:   a.PendingQuestions,
		})
	}

	slices.SortStableFunc(out, func(a, b ControlEmployee) int {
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

type controlCommandRoute string

const (
	RouteSteer       controlCommandRoute = "steer"
	RouteSession     controlCommandRoute = "session"
	RouteMissionNote controlCommandRoute = "mission_note"
	RouteDispatch    controlCommandRoute = "dispatch"
)

type controlCommandPlan struct {
	Route     controlCommandRoute
	SessionID string
	MissionID string
	BotID     string
	Room      string
	Level     int
	Text      string
	BeamKind  string
}

// PlanControlCommand chooses the right dispatch mechanism for an inline command directed at an employee.
func PlanControlCommand(emp ControlEmployee, text string) controlCommandPlan {
	text = strings.TrimSpace(text)
	room := emp.Room
	if room == "" || room == "lobby" || room == "lounge" {
		room = "product"
	}
	if emp.SessionID != "" {
		if emp.Status == CtrlWorking || emp.Status == CtrlThinking {
			return controlCommandPlan{Route: RouteSteer, SessionID: emp.SessionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
		}
		return controlCommandPlan{Route: RouteSession, SessionID: emp.SessionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	if emp.HasMission && emp.MissionID != "" && emp.MissionStatus != protocol.BotItemClosed {
		return controlCommandPlan{Route: RouteMissionNote, MissionID: emp.MissionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	return controlCommandPlan{Route: RouteDispatch, BotID: emp.BotID, Room: room, Level: emp.Level, Text: text, BeamKind: "dispatch"}
}

// ReassignEmployeePayload prepares the StudioEmployee mutation and 3D transfer beam for moving an employee to another room or floor.
func ReassignEmployeePayload(emp ControlEmployee, targetLevel int, targetRoom string, beamID uint64) (protocol.StudioEmployee, studio.CommandBeam, bool) {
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

// PickAutoDispatchRoom picks the least-busy assignable room on the given floor. The host refuses project work in engineering and launch without a check command, which this deck does not ask for, so a project order goes to another room.
func PickAutoDispatchRoom(list []ControlEmployee, level int, project bool) string {
	busy := map[string]int{}
	staffed := map[string]int{}
	for _, e := range list {
		if e.Level != level {
			continue
		}
		staffed[e.Room]++
		if e.Status == CtrlWorking || e.Status == CtrlThinking || e.Status == CtrlAttention {
			busy[e.Room]++
		}
	}
	bestRoom := "product"
	bestScore := 1 << 30
	for _, r := range Rooms {
		if !r.Assignable() || project && (r.ID == "engineering" || r.ID == "launch") {
			continue
		}
		score := busy[r.ID]*10 - min(staffed[r.ID], 3)
		if score < bestScore {
			bestScore = score
			bestRoom = r.ID
		}
	}
	return bestRoom
}

// ControlRoomDeps collects the reactive handles needed by the Central Control Room HUD.
type ControlRoomDeps struct {
	App            *state.AppState
	Game           *state.StudioState
	Kind           func() string
	Floors         func() int
	FloorIndex     *core.Signal[int]
	House          *core.Persisted[OfficeFloors]
	Items          func() []protocol.BotItem
	Find           func(string) protocol.BotItem
	Bots           func() []protocol.Bot
	RoomName       func(string, int) string
	ProjectID      func() string
	SeatCount      func() int
	SelectedID     *core.Signal[string]
	FocusRoom      *core.Signal[string]
	FocusSeat      *core.Signal[int]
	EmitBeam       func(fromRoom, toRoom string, toSeat int, kind string)
	ExitControl    func()
	DefaultStarter func(room string, level int) protocol.BotCreateRequest
}

var nextBeamSeq atomic.Uint64

func NewBeamID() uint64 {
	return nextBeamSeq.Add(1)
}
