package company

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioSwarmLead stands for AGY's own swarm where a lead is picked.
const StudioSwarmLead = "agy-swarm"

type roomKind int

const (
	RoomStage  roomKind = iota // one milestone of the product pipeline
	roomDesk                   // a department that takes assignments outside the pipeline
	RoomLobby                  // reception: an overview of every department
	RoomLounge                 // resting staff; takes no assignments
)

type StudioRoom struct {
	ID, Name     string
	Title, Pitch func(*core.Scope) string
	icon         func() *core.SVG
	Kind         roomKind
}

func (r StudioRoom) Assignable() bool { return r.Kind == RoomStage || r.Kind == roomDesk }

var Rooms = []StudioRoom{
	{"lobby", "Mira", locales.StudioLobby, locales.StudioWelcome, lucide.ConciergeBell, RoomLobby},
	{"product", "Mira", locales.StudioProduct, locales.StudioPitch, lucide.NotebookPen, RoomStage},
	{"design", "Luna", locales.StudioDesign, locales.StudioSketch, lucide.Palette, RoomStage},
	{"engineering", "Ken", locales.StudioEngineering, locales.StudioBuild, lucide.Hammer, RoomStage},
	{"launch", "Luna", locales.StudioLaunch, locales.StudioShip, lucide.Rocket, RoomStage},
	{"data", "Ken", locales.StudioData, locales.StudioMeasure, lucide.ChartLine, roomDesk},
	{"marketing", "Luna", locales.StudioMarketing, locales.StudioPromote, lucide.Megaphone, roomDesk},
	{"support", "Mira", locales.StudioSupport, locales.StudioHelp, lucide.Headset, roomDesk},
	{"ops", "Ken", locales.StudioOps, locales.StudioRun, lucide.Server, roomDesk},
	{"security", "Luna", locales.StudioSecurity, locales.StudioGuard, lucide.ShieldCheck, roomDesk},
	{"meeting", "Mira", locales.StudioMeeting, locales.StudioAgenda, lucide.Presentation, roomDesk},
	{"lounge", "Ken", locales.StudioLounge, locales.StudioRest, lucide.Coffee, RoomLounge},
}

// Room IDs remain stable across project history. Floor-specific names and responsibilities follow the same IDs as the scene.
var LevelLabels = [protocol.StudioFloors][13]func(*core.Scope) string{
	{locales.StudioGround},
	{locales.StudioLevel2Title, locales.StudioLevel2Lobby, locales.StudioLevel2Product, locales.StudioLevel2Design, locales.StudioLevel2Engineering, locales.StudioLevel2Launch, locales.StudioLevel2Data, locales.StudioLevel2Marketing, locales.StudioLevel2Support, locales.StudioLevel2Ops, locales.StudioLevel2Security, locales.StudioLevel2Meeting, locales.StudioLevel2Lounge},
	{locales.StudioLevel3Title, locales.StudioLevel3Lobby, locales.StudioLevel3Product, locales.StudioLevel3Design, locales.StudioLevel3Engineering, locales.StudioLevel3Launch, locales.StudioLevel3Data, locales.StudioLevel3Marketing, locales.StudioLevel3Support, locales.StudioLevel3Ops, locales.StudioLevel3Security, locales.StudioLevel3Meeting, locales.StudioLevel3Lounge},
	{locales.StudioLevel4Title, locales.StudioLevel4Lobby, locales.StudioLevel4Product, locales.StudioLevel4Design, locales.StudioLevel4Engineering, locales.StudioLevel4Launch, locales.StudioLevel4Data, locales.StudioLevel4Marketing, locales.StudioLevel4Support, locales.StudioLevel4Ops, locales.StudioLevel4Security, locales.StudioLevel4Meeting, locales.StudioLevel4Lounge},
	{locales.StudioLevel5Title, locales.StudioLevel5Lobby, locales.StudioLevel5Product, locales.StudioLevel5Design, locales.StudioLevel5Engineering, locales.StudioLevel5Launch, locales.StudioLevel5Data, locales.StudioLevel5Marketing, locales.StudioLevel5Support, locales.StudioLevel5Ops, locales.StudioLevel5Security, locales.StudioLevel5Meeting, locales.StudioLevel5Lounge},
}

var DepartmentPitches = [protocol.StudioFloors][12]func(*core.Scope) string{
	{},
	{locales.StudioLevel2LobbyPitch, locales.StudioLevel2ProductPitch, locales.StudioLevel2DesignPitch, locales.StudioLevel2EngineeringPitch, locales.StudioLevel2LaunchPitch, locales.StudioLevel2DataPitch, locales.StudioLevel2MarketingPitch, locales.StudioLevel2SupportPitch, locales.StudioLevel2OpsPitch, locales.StudioLevel2SecurityPitch, locales.StudioLevel2MeetingPitch, locales.StudioLevel2LoungePitch},
	{locales.StudioLevel3LobbyPitch, locales.StudioLevel3ProductPitch, locales.StudioLevel3DesignPitch, locales.StudioLevel3EngineeringPitch, locales.StudioLevel3LaunchPitch, locales.StudioLevel3DataPitch, locales.StudioLevel3MarketingPitch, locales.StudioLevel3SupportPitch, locales.StudioLevel3OpsPitch, locales.StudioLevel3SecurityPitch, locales.StudioLevel3MeetingPitch, locales.StudioLevel3LoungePitch},
	{locales.StudioLevel4LobbyPitch, locales.StudioLevel4ProductPitch, locales.StudioLevel4DesignPitch, locales.StudioLevel4EngineeringPitch, locales.StudioLevel4LaunchPitch, locales.StudioLevel4DataPitch, locales.StudioLevel4MarketingPitch, locales.StudioLevel4SupportPitch, locales.StudioLevel4OpsPitch, locales.StudioLevel4SecurityPitch, locales.StudioLevel4MeetingPitch, locales.StudioLevel4LoungePitch},
	{locales.StudioLevel5LobbyPitch, locales.StudioLevel5ProductPitch, locales.StudioLevel5DesignPitch, locales.StudioLevel5EngineeringPitch, locales.StudioLevel5LaunchPitch, locales.StudioLevel5DataPitch, locales.StudioLevel5MarketingPitch, locales.StudioLevel5SupportPitch, locales.StudioLevel5OpsPitch, locales.StudioLevel5SecurityPitch, locales.StudioLevel5MeetingPitch, locales.StudioLevel5LoungePitch},
}

func FloorRoom(r StudioRoom, level int) StudioRoom {
	if level > 0 && level < len(LevelLabels) {
		for i, base := range Rooms {
			if base.ID == r.ID {
				r.Title, r.Pitch = LevelLabels[level][i+1], DepartmentPitches[level][i]
				break
			}
		}
		return r
	}
	switch r.ID {
	case "lobby":
		r.Title = locales.StudioWelcomeDesk
	case "product":
		r.Title, r.Pitch = locales.StudioShowroom, locales.StudioShowcase
	case "design":
		r.Title, r.Pitch = locales.StudioGalleryHall, locales.StudioCurate
	case "engineering":
		r.Title, r.Pitch = locales.StudioDemoLab, locales.StudioPrototype
	case "meeting":
		r.Title, r.Pitch = locales.StudioBusiness, locales.StudioExecutivePitch
	case "support":
		r.Title, r.Pitch = locales.StudioRecruitment, locales.StudioRecruitmentPitch
	case "ops":
		r.Title, r.Pitch = locales.StudioAdministration, locales.StudioAdministrationPitch
	case "data":
		r.Title, r.Pitch = locales.StudioAccounts, locales.StudioAccountsPitch
	case "lounge":
		r.Title = locales.StudioCoffee
	}
	return r
}

func StudioPhase(cx *core.Scope, it protocol.BotItem) string {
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

// A workspace is one product. An empty selection is the host-wide view.
func OfficeItems(items []protocol.BotItem, workspace string) []protocol.BotItem {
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

func OfficePriority(it protocol.BotItem) int {
	return OfficePriorityPtr(&it)
}

func OfficePriorityPtr(it *protocol.BotItem) int {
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
func OfficeQueue(list []protocol.BotItem) []protocol.BotItem {
	replaced := map[string]bool{}
	for _, it := range list {
		if it.Studio.Previous != "" && it.Studio.QueuedAt == nil {
			replaced[it.Studio.Previous] = true
		}
	}
	out := make([]protocol.BotItem, 0, len(list))
	for _, it := range list {
		if OfficePriority(it) > 0 && !(replaced[it.ID] && it.Studio.Phase == "stopped") {
			out = append(out, it)
		}
	}
	return out
}

type StudioPlan struct {
	Kickoff                                                                               bool
	Parallelism                                                                           int
	Budget, Quotas                                                                        string
	NativeSwarm                                                                           bool
	ID, Workspace, Project, Room, Lead, Brief, Criteria, Check, DesignCheck, QualityCheck string
	Floor, Seats                                                                          int
}

type OfficeFloors struct {
	Products          [protocol.StudioFloors]string
	Evening           [protocol.StudioFloors]bool
	Furniture, Finish [protocol.StudioFloors]int
	HidePlants        [protocol.StudioFloors]bool
}

// A pre-upgrade assignment has no storey field. Its saved workspace binding remains authoritative during lift transfers.
func (prefs OfficeFloors) LevelFor(item protocol.BotItem) int {
	return prefs.LevelForPtr(&item)
}

func (prefs OfficeFloors) LevelForPtr(item *protocol.BotItem) int {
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
