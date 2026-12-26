package screens

import (
	"fmt"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/studio"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	// A company type relabels the fixed rooms: every room on 2F to 5F, and the three showcase rooms on 1F. Room IDs, the cycle and the scene stay the same, and an unknown type reads as a game studio. The tables follow levelLabels and departmentPitches: index 0 of a level row is the floor title and the rest follow the rooms order.
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

// studioFloorLabel names a floor of a company type, such as "2F · Product planning".
func studioFloorLabel(cx *core.Scope, kind string, index int) string {
	return fmt.Sprintf("%dF · %s", index+1, companydata.StudioLevelLabels(kind)[index][0](cx))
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
	label := func(st companydata.ControlStatus) string { return controlStatusLabel(cx, st) }
	return studio.SeatLabels{
		Idle: label(companydata.CtrlIdle), Working: label(companydata.CtrlWorking), Thinking: label(companydata.CtrlThinking),
		Attention: label(companydata.CtrlAttention), Error: label(companydata.CtrlError), Celebrating: label(companydata.CtrlCelebrating),
	}
}
