package screens

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A company type relabels the fixed rooms: every room on 2F to 5F, and the three showcase rooms on 1F. Room IDs, the cycle and the scene stay the same, and an unknown type reads as a game studio. The tables follow levelLabels and departmentPitches: index 0 of a level row is the floor title and the rest follow the rooms order.

var studioSoftwareLevels = [protocol.StudioFloors][13]func(*core.Scope) string{
	{locales.StudioGround},
	{locales.StudioSoftwareLevel2Title, locales.StudioSoftwareLevel2Lobby, locales.StudioSoftwareLevel2Product, locales.StudioSoftwareLevel2Design, locales.StudioSoftwareLevel2Engineering, locales.StudioSoftwareLevel2Launch, locales.StudioSoftwareLevel2Data, locales.StudioSoftwareLevel2Marketing, locales.StudioSoftwareLevel2Support, locales.StudioSoftwareLevel2Ops, locales.StudioSoftwareLevel2Security, locales.StudioSoftwareLevel2Meeting, locales.StudioSoftwareLevel2Lounge},
	{locales.StudioSoftwareLevel3Title, locales.StudioSoftwareLevel3Lobby, locales.StudioSoftwareLevel3Product, locales.StudioSoftwareLevel3Design, locales.StudioSoftwareLevel3Engineering, locales.StudioSoftwareLevel3Launch, locales.StudioSoftwareLevel3Data, locales.StudioSoftwareLevel3Marketing, locales.StudioSoftwareLevel3Support, locales.StudioSoftwareLevel3Ops, locales.StudioSoftwareLevel3Security, locales.StudioSoftwareLevel3Meeting, locales.StudioSoftwareLevel3Lounge},
	{locales.StudioSoftwareLevel4Title, locales.StudioSoftwareLevel4Lobby, locales.StudioSoftwareLevel4Product, locales.StudioSoftwareLevel4Design, locales.StudioSoftwareLevel4Engineering, locales.StudioSoftwareLevel4Launch, locales.StudioSoftwareLevel4Data, locales.StudioSoftwareLevel4Marketing, locales.StudioSoftwareLevel4Support, locales.StudioSoftwareLevel4Ops, locales.StudioSoftwareLevel4Security, locales.StudioSoftwareLevel4Meeting, locales.StudioSoftwareLevel4Lounge},
	{locales.StudioSoftwareLevel5Title, locales.StudioSoftwareLevel5Lobby, locales.StudioSoftwareLevel5Product, locales.StudioSoftwareLevel5Design, locales.StudioSoftwareLevel5Engineering, locales.StudioSoftwareLevel5Launch, locales.StudioSoftwareLevel5Data, locales.StudioSoftwareLevel5Marketing, locales.StudioSoftwareLevel5Support, locales.StudioSoftwareLevel5Ops, locales.StudioSoftwareLevel5Security, locales.StudioSoftwareLevel5Meeting, locales.StudioSoftwareLevel5Lounge},
}

var studioSoftwarePitches = [protocol.StudioFloors][12]func(*core.Scope) string{
	{},
	{locales.StudioSoftwareLevel2LobbyPitch, locales.StudioSoftwareLevel2ProductPitch, locales.StudioSoftwareLevel2DesignPitch, locales.StudioSoftwareLevel2EngineeringPitch, locales.StudioSoftwareLevel2LaunchPitch, locales.StudioSoftwareLevel2DataPitch, locales.StudioSoftwareLevel2MarketingPitch, locales.StudioSoftwareLevel2SupportPitch, locales.StudioSoftwareLevel2OpsPitch, locales.StudioSoftwareLevel2SecurityPitch, locales.StudioSoftwareLevel2MeetingPitch, locales.StudioSoftwareLevel2LoungePitch},
	{locales.StudioSoftwareLevel3LobbyPitch, locales.StudioSoftwareLevel3ProductPitch, locales.StudioSoftwareLevel3DesignPitch, locales.StudioSoftwareLevel3EngineeringPitch, locales.StudioSoftwareLevel3LaunchPitch, locales.StudioSoftwareLevel3DataPitch, locales.StudioSoftwareLevel3MarketingPitch, locales.StudioSoftwareLevel3SupportPitch, locales.StudioSoftwareLevel3OpsPitch, locales.StudioSoftwareLevel3SecurityPitch, locales.StudioSoftwareLevel3MeetingPitch, locales.StudioSoftwareLevel3LoungePitch},
	{locales.StudioSoftwareLevel4LobbyPitch, locales.StudioSoftwareLevel4ProductPitch, locales.StudioSoftwareLevel4DesignPitch, locales.StudioSoftwareLevel4EngineeringPitch, locales.StudioSoftwareLevel4LaunchPitch, locales.StudioSoftwareLevel4DataPitch, locales.StudioSoftwareLevel4MarketingPitch, locales.StudioSoftwareLevel4SupportPitch, locales.StudioSoftwareLevel4OpsPitch, locales.StudioSoftwareLevel4SecurityPitch, locales.StudioSoftwareLevel4MeetingPitch, locales.StudioSoftwareLevel4LoungePitch},
	{locales.StudioSoftwareLevel5LobbyPitch, locales.StudioSoftwareLevel5ProductPitch, locales.StudioSoftwareLevel5DesignPitch, locales.StudioSoftwareLevel5EngineeringPitch, locales.StudioSoftwareLevel5LaunchPitch, locales.StudioSoftwareLevel5DataPitch, locales.StudioSoftwareLevel5MarketingPitch, locales.StudioSoftwareLevel5SupportPitch, locales.StudioSoftwareLevel5OpsPitch, locales.StudioSoftwareLevel5SecurityPitch, locales.StudioSoftwareLevel5MeetingPitch, locales.StudioSoftwareLevel5LoungePitch},
}

var studioAgencyLevels = [protocol.StudioFloors][13]func(*core.Scope) string{
	{locales.StudioGround},
	{locales.StudioAgencyLevel2Title, locales.StudioAgencyLevel2Lobby, locales.StudioAgencyLevel2Product, locales.StudioAgencyLevel2Design, locales.StudioAgencyLevel2Engineering, locales.StudioAgencyLevel2Launch, locales.StudioAgencyLevel2Data, locales.StudioAgencyLevel2Marketing, locales.StudioAgencyLevel2Support, locales.StudioAgencyLevel2Ops, locales.StudioAgencyLevel2Security, locales.StudioAgencyLevel2Meeting, locales.StudioAgencyLevel2Lounge},
	{locales.StudioAgencyLevel3Title, locales.StudioAgencyLevel3Lobby, locales.StudioAgencyLevel3Product, locales.StudioAgencyLevel3Design, locales.StudioAgencyLevel3Engineering, locales.StudioAgencyLevel3Launch, locales.StudioAgencyLevel3Data, locales.StudioAgencyLevel3Marketing, locales.StudioAgencyLevel3Support, locales.StudioAgencyLevel3Ops, locales.StudioAgencyLevel3Security, locales.StudioAgencyLevel3Meeting, locales.StudioAgencyLevel3Lounge},
	{locales.StudioAgencyLevel4Title, locales.StudioAgencyLevel4Lobby, locales.StudioAgencyLevel4Product, locales.StudioAgencyLevel4Design, locales.StudioAgencyLevel4Engineering, locales.StudioAgencyLevel4Launch, locales.StudioAgencyLevel4Data, locales.StudioAgencyLevel4Marketing, locales.StudioAgencyLevel4Support, locales.StudioAgencyLevel4Ops, locales.StudioAgencyLevel4Security, locales.StudioAgencyLevel4Meeting, locales.StudioAgencyLevel4Lounge},
	{locales.StudioAgencyLevel5Title, locales.StudioAgencyLevel5Lobby, locales.StudioAgencyLevel5Product, locales.StudioAgencyLevel5Design, locales.StudioAgencyLevel5Engineering, locales.StudioAgencyLevel5Launch, locales.StudioAgencyLevel5Data, locales.StudioAgencyLevel5Marketing, locales.StudioAgencyLevel5Support, locales.StudioAgencyLevel5Ops, locales.StudioAgencyLevel5Security, locales.StudioAgencyLevel5Meeting, locales.StudioAgencyLevel5Lounge},
}

var studioAgencyPitches = [protocol.StudioFloors][12]func(*core.Scope) string{
	{},
	{locales.StudioAgencyLevel2LobbyPitch, locales.StudioAgencyLevel2ProductPitch, locales.StudioAgencyLevel2DesignPitch, locales.StudioAgencyLevel2EngineeringPitch, locales.StudioAgencyLevel2LaunchPitch, locales.StudioAgencyLevel2DataPitch, locales.StudioAgencyLevel2MarketingPitch, locales.StudioAgencyLevel2SupportPitch, locales.StudioAgencyLevel2OpsPitch, locales.StudioAgencyLevel2SecurityPitch, locales.StudioAgencyLevel2MeetingPitch, locales.StudioAgencyLevel2LoungePitch},
	{locales.StudioAgencyLevel3LobbyPitch, locales.StudioAgencyLevel3ProductPitch, locales.StudioAgencyLevel3DesignPitch, locales.StudioAgencyLevel3EngineeringPitch, locales.StudioAgencyLevel3LaunchPitch, locales.StudioAgencyLevel3DataPitch, locales.StudioAgencyLevel3MarketingPitch, locales.StudioAgencyLevel3SupportPitch, locales.StudioAgencyLevel3OpsPitch, locales.StudioAgencyLevel3SecurityPitch, locales.StudioAgencyLevel3MeetingPitch, locales.StudioAgencyLevel3LoungePitch},
	{locales.StudioAgencyLevel4LobbyPitch, locales.StudioAgencyLevel4ProductPitch, locales.StudioAgencyLevel4DesignPitch, locales.StudioAgencyLevel4EngineeringPitch, locales.StudioAgencyLevel4LaunchPitch, locales.StudioAgencyLevel4DataPitch, locales.StudioAgencyLevel4MarketingPitch, locales.StudioAgencyLevel4SupportPitch, locales.StudioAgencyLevel4OpsPitch, locales.StudioAgencyLevel4SecurityPitch, locales.StudioAgencyLevel4MeetingPitch, locales.StudioAgencyLevel4LoungePitch},
	{locales.StudioAgencyLevel5LobbyPitch, locales.StudioAgencyLevel5ProductPitch, locales.StudioAgencyLevel5DesignPitch, locales.StudioAgencyLevel5EngineeringPitch, locales.StudioAgencyLevel5LaunchPitch, locales.StudioAgencyLevel5DataPitch, locales.StudioAgencyLevel5MarketingPitch, locales.StudioAgencyLevel5SupportPitch, locales.StudioAgencyLevel5OpsPitch, locales.StudioAgencyLevel5SecurityPitch, locales.StudioAgencyLevel5MeetingPitch, locales.StudioAgencyLevel5LoungePitch},
}

var studioContentLevels = [protocol.StudioFloors][13]func(*core.Scope) string{
	{locales.StudioGround},
	{locales.StudioContentLevel2Title, locales.StudioContentLevel2Lobby, locales.StudioContentLevel2Product, locales.StudioContentLevel2Design, locales.StudioContentLevel2Engineering, locales.StudioContentLevel2Launch, locales.StudioContentLevel2Data, locales.StudioContentLevel2Marketing, locales.StudioContentLevel2Support, locales.StudioContentLevel2Ops, locales.StudioContentLevel2Security, locales.StudioContentLevel2Meeting, locales.StudioContentLevel2Lounge},
	{locales.StudioContentLevel3Title, locales.StudioContentLevel3Lobby, locales.StudioContentLevel3Product, locales.StudioContentLevel3Design, locales.StudioContentLevel3Engineering, locales.StudioContentLevel3Launch, locales.StudioContentLevel3Data, locales.StudioContentLevel3Marketing, locales.StudioContentLevel3Support, locales.StudioContentLevel3Ops, locales.StudioContentLevel3Security, locales.StudioContentLevel3Meeting, locales.StudioContentLevel3Lounge},
	{locales.StudioContentLevel4Title, locales.StudioContentLevel4Lobby, locales.StudioContentLevel4Product, locales.StudioContentLevel4Design, locales.StudioContentLevel4Engineering, locales.StudioContentLevel4Launch, locales.StudioContentLevel4Data, locales.StudioContentLevel4Marketing, locales.StudioContentLevel4Support, locales.StudioContentLevel4Ops, locales.StudioContentLevel4Security, locales.StudioContentLevel4Meeting, locales.StudioContentLevel4Lounge},
	{locales.StudioContentLevel5Title, locales.StudioContentLevel5Lobby, locales.StudioContentLevel5Product, locales.StudioContentLevel5Design, locales.StudioContentLevel5Engineering, locales.StudioContentLevel5Launch, locales.StudioContentLevel5Data, locales.StudioContentLevel5Marketing, locales.StudioContentLevel5Support, locales.StudioContentLevel5Ops, locales.StudioContentLevel5Security, locales.StudioContentLevel5Meeting, locales.StudioContentLevel5Lounge},
}

var studioContentPitches = [protocol.StudioFloors][12]func(*core.Scope) string{
	{},
	{locales.StudioContentLevel2LobbyPitch, locales.StudioContentLevel2ProductPitch, locales.StudioContentLevel2DesignPitch, locales.StudioContentLevel2EngineeringPitch, locales.StudioContentLevel2LaunchPitch, locales.StudioContentLevel2DataPitch, locales.StudioContentLevel2MarketingPitch, locales.StudioContentLevel2SupportPitch, locales.StudioContentLevel2OpsPitch, locales.StudioContentLevel2SecurityPitch, locales.StudioContentLevel2MeetingPitch, locales.StudioContentLevel2LoungePitch},
	{locales.StudioContentLevel3LobbyPitch, locales.StudioContentLevel3ProductPitch, locales.StudioContentLevel3DesignPitch, locales.StudioContentLevel3EngineeringPitch, locales.StudioContentLevel3LaunchPitch, locales.StudioContentLevel3DataPitch, locales.StudioContentLevel3MarketingPitch, locales.StudioContentLevel3SupportPitch, locales.StudioContentLevel3OpsPitch, locales.StudioContentLevel3SecurityPitch, locales.StudioContentLevel3MeetingPitch, locales.StudioContentLevel3LoungePitch},
	{locales.StudioContentLevel4LobbyPitch, locales.StudioContentLevel4ProductPitch, locales.StudioContentLevel4DesignPitch, locales.StudioContentLevel4EngineeringPitch, locales.StudioContentLevel4LaunchPitch, locales.StudioContentLevel4DataPitch, locales.StudioContentLevel4MarketingPitch, locales.StudioContentLevel4SupportPitch, locales.StudioContentLevel4OpsPitch, locales.StudioContentLevel4SecurityPitch, locales.StudioContentLevel4MeetingPitch, locales.StudioContentLevel4LoungePitch},
	{locales.StudioContentLevel5LobbyPitch, locales.StudioContentLevel5ProductPitch, locales.StudioContentLevel5DesignPitch, locales.StudioContentLevel5EngineeringPitch, locales.StudioContentLevel5LaunchPitch, locales.StudioContentLevel5DataPitch, locales.StudioContentLevel5MarketingPitch, locales.StudioContentLevel5SupportPitch, locales.StudioContentLevel5OpsPitch, locales.StudioContentLevel5SecurityPitch, locales.StudioContentLevel5MeetingPitch, locales.StudioContentLevel5LoungePitch},
}

// studioGroundRooms renames the 1F showcase rooms of each non-game company type to a title and pitch. The other 1F rooms are shared by every type.
var studioGroundRooms = map[string]map[string][2]func(*core.Scope) string{
	protocol.StudioKindSoftware: {
		"product":     {locales.StudioSoftwareGroundProduct, locales.StudioSoftwareGroundProductPitch},
		"design":      {locales.StudioSoftwareGroundDesign, locales.StudioSoftwareGroundDesignPitch},
		"engineering": {locales.StudioSoftwareGroundEngineering, locales.StudioSoftwareGroundEngineeringPitch},
	},
	protocol.StudioKindAgency: {
		"product":     {locales.StudioAgencyGroundProduct, locales.StudioAgencyGroundProductPitch},
		"design":      {locales.StudioAgencyGroundDesign, locales.StudioAgencyGroundDesignPitch},
		"engineering": {locales.StudioAgencyGroundEngineering, locales.StudioAgencyGroundEngineeringPitch},
	},
	protocol.StudioKindContent: {
		"product":     {locales.StudioContentGroundProduct, locales.StudioContentGroundProductPitch},
		"design":      {locales.StudioContentGroundDesign, locales.StudioContentGroundDesignPitch},
		"engineering": {locales.StudioContentGroundEngineering, locales.StudioContentGroundEngineeringPitch},
	},
}

// studioLevelLabels returns the floor titles and room names of a company type.
func studioLevelLabels(kind string) *[protocol.StudioFloors][13]func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return &studioSoftwareLevels
	case protocol.StudioKindAgency:
		return &studioAgencyLevels
	case protocol.StudioKindContent:
		return &studioContentLevels
	}
	return &levelLabels
}

// studioDepartmentPitches returns the room pitches of a company type on 2F to 5F. Row 0 is empty because 1F pitches come from studioFloorRoom.
func studioDepartmentPitches(kind string) *[protocol.StudioFloors][12]func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return &studioSoftwarePitches
	case protocol.StudioKindAgency:
		return &studioAgencyPitches
	case protocol.StudioKindContent:
		return &studioContentPitches
	}
	return &departmentPitches
}

// studioFloorLabel names a floor of a company type, such as "2F · Product planning".
func studioFloorLabel(cx *core.Scope, kind string, index int) string {
	return fmt.Sprintf("%dF · %s", index+1, studioLevelLabels(kind)[index][0](cx))
}

// studioFloorRoom is floorRoom for a company type: the room's title and pitch on the given level.
func studioFloorRoom(kind string, r studioRoom, level int) studioRoom {
	labels, pitches := studioLevelLabels(kind), studioDepartmentPitches(kind)
	if level > 0 && level < len(labels) {
		for i, base := range rooms {
			if base.id == r.id {
				r.title, r.pitch = labels[level][i+1], pitches[level][i]
				break
			}
		}
		return r
	}
	r = floorRoom(r, level)
	if names, ok := studioGroundRooms[kind][r.id]; ok {
		r.title, r.pitch = names[0], names[1]
	}
	return r
}

// studioKindTitle names a company type for Settings and onboarding.
func studioKindTitle(kind string) func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return locales.StudioKindSoftwareTitle
	case protocol.StudioKindAgency:
		return locales.StudioKindAgencyTitle
	case protocol.StudioKindContent:
		return locales.StudioKindContentTitle
	}
	return locales.StudioKindGameTitle
}

// studioKindBlurb describes in one line what a company type makes.
func studioKindBlurb(kind string) func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return locales.StudioKindSoftwareBlurb
	case protocol.StudioKindAgency:
		return locales.StudioKindAgencyBlurb
	case protocol.StudioKindContent:
		return locales.StudioKindContentBlurb
	}
	return locales.StudioKindGameBlurb
}

// aimHints labels the office's first-person crosshair and object view in the app's language.
func aimHints(cx *core.Scope) studio.AimHints {
	return studio.AimHints{
		Back: locales.StudioAimBack(cx), StandUp: locales.StudioAimStandUp(cx), LiveBoard: locales.StudioAimLiveBoard(cx),
		Sculpture: locales.StudioAimSculpture(cx), Artwork: locales.StudioAimArtwork(cx), Board: locales.StudioAimBoard(cx),
		Seat: locales.StudioAimSeat(cx), Department: locales.StudioAimDepartment(cx), Company: locales.StudioAimCompany(cx), Closer: locales.StudioAimCloser(cx),
	}
}

func seatLabels(cx *core.Scope) studio.SeatLabels {
	label := func(st controlStatus) string { return controlStatusLabel(cx, st) }
	return studio.SeatLabels{
		Idle: label(ctrlIdle), Working: label(ctrlWorking), Thinking: label(ctrlThinking),
		Attention: label(ctrlAttention), Error: label(ctrlError), Celebrating: label(ctrlCelebrating),
	}
}
