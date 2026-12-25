package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	MsgStudioProfileReq   = "bot.studio.profile.request"
	MsgStudioProfileResp  = "bot.studio.profile.response"
	MsgStudioProfileEvent = "bot.studio.profile.changed"
)

// Company types. A type relabels the fixed rooms and rewrites prompts; room IDs and the cycle stay the same.
const (
	StudioKindGame     = "game"
	StudioKindSoftware = "software"
	StudioKindAgency   = "agency"
	StudioKindContent  = "content"
)

// StudioKinds lists the company types in the order they are offered.
var StudioKinds = [...]string{StudioKindGame, StudioKindSoftware, StudioKindAgency, StudioKindContent}

// StudioLanguages lists the work languages a company can require of its sessions. Empty follows the owner's language.
var StudioLanguages = [...]string{"", "en", "zh-Hans", "ja"}

const (
	// MaxStudioHires is the number of specialist desks in each room beside the lead's seat.
	MaxStudioHires = 3
	// MaxStudioLeadName matches the employee name limit.
	MaxStudioLeadName = 40
)

// DefaultStudioLeads names the head of each cycle stage before the owner renames them.
var DefaultStudioLeads = [len(StudioCycle)]string{"Mira", "Aya", "Luna", "Ken", "Rei", "Sora", "Akira", "Nao"}

// StudioProfile is the host-wide company setup. The daemon owns it. Revision zero means the owner has not set the company up yet, and the daemon reports DefaultStudioProfile in that state.
type StudioProfile struct {
	Revision int64  `json:"revision"`
	Kind     string `json:"kind"`
	// Floors is the number of active floors, counted from 1F. Cycle stages on a missing floor move to the top active floor.
	Floors int `json:"floors"`
	// Hires is the number of specialist desks per room, 1 to MaxStudioHires.
	Hires int `json:"hires"`
	// Language is the language sessions write in. Empty follows the owner's language.
	Language string `json:"language,omitempty"`
	// Defaults for new commissions.
	Seats         int `json:"seats"`
	TurnMinutes   int `json:"turnMinutes"`
	CheckMinutes  int `json:"checkMinutes"`
	Repairs       int `json:"repairs"`
	SwarmMembers  int `json:"swarmMembers"`
	SwarmParallel int `json:"swarmParallel"`
	// PracticeHour is the local hour at which the practice office opens each day.
	PracticeHour int `json:"practiceHour"`
	// Leads names the head of each StudioCycle stage when heads are recruited.
	Leads []string `json:"leads"`
}

// DefaultStudioProfile reproduces the company that existed before profiles.
func DefaultStudioProfile() StudioProfile {
	return StudioProfile{
		Kind:          StudioKindGame,
		Floors:        StudioFloors,
		Hires:         MaxStudioHires,
		Seats:         2,
		TurnMinutes:   30,
		CheckMinutes:  20,
		Repairs:       1,
		SwarmMembers:  DefaultSwarmMembers,
		SwarmParallel: DefaultSwarmParallel,
		PracticeHour:  9,
		Leads:         slices.Clone(DefaultStudioLeads[:]),
	}
}

// Validate checks the profile on its own. The daemon separately checks it against the staff and work already placed.
func (p StudioProfile) Validate() error {
	if _, ok := StudioKindSpecs[p.Kind]; !ok {
		return fmt.Errorf("unknown company type %q", p.Kind)
	}
	if !slices.Contains(StudioLanguages[:], p.Language) {
		return fmt.Errorf("unsupported work language %q", p.Language)
	}
	switch {
	case p.Floors < 1 || p.Floors > StudioFloors:
		return fmt.Errorf("floors must be 1–%d", StudioFloors)
	case p.Hires < 1 || p.Hires > MaxStudioHires:
		return fmt.Errorf("specialists per room must be 1–%d", MaxStudioHires)
	case p.Seats < 1 || p.Seats > p.Hires:
		return fmt.Errorf("default team size must be 1–%d", p.Hires)
	case p.TurnMinutes < 1 || p.TurnMinutes > MaxStudioTurnMinutes:
		return fmt.Errorf("turn timeout must be 1–%d minutes", MaxStudioTurnMinutes)
	case p.CheckMinutes < 1 || p.CheckMinutes > MaxStudioCheckMinutes:
		return fmt.Errorf("check timeout must be 1–%d minutes", MaxStudioCheckMinutes)
	case p.Repairs < 1 || p.Repairs > MaxStudioRepairs:
		return fmt.Errorf("repair rounds must be 1–%d", MaxStudioRepairs)
	case p.SwarmMembers < 2 || p.SwarmMembers > MaxSwarmMembers:
		return fmt.Errorf("swarm members must be 2–%d", MaxSwarmMembers)
	case p.SwarmParallel < 1 || p.SwarmParallel > p.SwarmMembers:
		return fmt.Errorf("swarm parallelism must be 1–%d", p.SwarmMembers)
	case p.PracticeHour < 0 || p.PracticeHour > 23:
		return errors.New("practice hour must be 0–23")
	case len(p.Leads) != len(StudioCycle):
		return fmt.Errorf("name all %d stage heads", len(StudioCycle))
	}
	for i, name := range p.Leads {
		if strings.TrimSpace(name) != name || name == "" || utf8.RuneCountInString(name) > MaxStudioLeadName {
			return fmt.Errorf("stage %d head needs a trimmed name of 1–%d characters", i+1, MaxStudioLeadName)
		}
	}
	return nil
}

// StageLevel returns the floor that hosts a cycle stage in this company.
func (p StudioProfile) StageLevel(stage int) int {
	return min(StudioCycle[stage].Level, max(p.Floors, 1)-1)
}

// Lead returns the configured head name for a cycle stage.
func (p StudioProfile) Lead(stage int) string {
	if stage < len(p.Leads) && p.Leads[stage] != "" {
		return p.Leads[stage]
	}
	return DefaultStudioLeads[stage]
}

// Headcount is the number of desks the company can staff: one lead and the configured specialists in every assignable room on every active floor.
func (p StudioProfile) Headcount() int {
	return p.Floors * StudioAssignableRooms * (1 + p.Hires)
}

// StudioAssignableRooms counts the rooms that take commissions on each floor. The lobby and lounge have no desks.
const StudioAssignableRooms = 10

// StudioKindSpec is the wording of one company type.
type StudioKindSpec struct {
	// Noun completes "You lead <discipline> in a <noun>".
	Noun string
	// Disciplines names each room on floors 2F to 5F, indexed by level-1.
	Disciplines map[string][StudioFloors - 1]string
}

// StudioDiscipline returns the prompt name of a room on an upper floor, or "" on 1F.
func StudioDiscipline(kind, room string, level int) string {
	spec, ok := StudioKindSpecs[kind]
	if !ok {
		spec = StudioKindSpecs[StudioKindGame]
	}
	names, ok := spec.Disciplines[room]
	if !ok || level < 1 || level > len(names) {
		return ""
	}
	return names[level-1]
}

// StudioKindNoun returns the business noun used in prompts.
func StudioKindNoun(kind string) string {
	if spec, ok := StudioKindSpecs[kind]; ok {
		return spec.Noun
	}
	return StudioKindSpecs[StudioKindGame].Noun
}

// StudioLanguageName returns the English name of a work language, or "" when sessions follow the owner.
func StudioLanguageName(code string) string {
	switch code {
	case "en":
		return "English"
	case "zh-Hans":
		return "Simplified Chinese"
	case "ja":
		return "Japanese"
	}
	return ""
}

var StudioKindSpecs = map[string]StudioKindSpec{
	StudioKindGame: {Noun: "game studio", Disciplines: map[string][StudioFloors - 1]string{
		"lobby":       {"Project hub", "Engineering hub", "Gallery", "Launch control"},
		"product":     {"Game design", "Engine", "Storyboards", "Acceptance QA"},
		"design":      {"Prototype design", "Technical art", "Character art", "Store design"},
		"engineering": {"Technical direction", "Game client", "Environment models", "Test automation"},
		"launch":      {"Version planning", "Game servers", "Visual effects", "Release"},
		"data":        {"User research", "Profiling lab", "Render lab", "Analytics"},
		"marketing":   {"Narrative design", "Tools", "Motion capture", "Marketing"},
		"support":     {"Production support", "Platform support", "UI design", "Player support and device lab"},
		"ops":         {"Scheduling", "Build operations", "Asset library", "Live operations"},
		"security":    {"Quality planning", "Networking", "Sound effects", "Compliance"},
		"meeting":     {"Review room", "Integration room", "Recording studio", "Launch review"},
		"lounge":      {"Prototype lounge", "Multiplayer lab", "Screening room", "Player lab"},
	}},
	StudioKindSoftware: {Noun: "software company", Disciplines: map[string][StudioFloors - 1]string{
		"lobby":       {"Product hub", "Engineering hub", "Design gallery", "Release control"},
		"product":     {"Product management", "Platform architecture", "Product design", "Acceptance testing"},
		"design":      {"Prototyping", "Design systems", "Interface design", "App store listing"},
		"engineering": {"Technical direction", "Frontend", "Illustration and icons", "Test automation"},
		"launch":      {"Roadmap planning", "Backend services", "Motion design", "Release management"},
		"data":        {"User research", "Performance lab", "Design research", "Product analytics"},
		"marketing":   {"Requirements writing", "Developer tools", "Video production", "Product marketing"},
		"support":     {"Program support", "Platform support", "UX writing", "Customer support and device lab"},
		"ops":         {"Sprint planning", "Build and CI", "Asset library", "Site reliability"},
		"security":    {"Quality planning", "Security engineering", "Sound and haptics", "Compliance"},
		"meeting":     {"Review room", "Integration room", "Recording studio", "Release review"},
		"lounge":      {"Ideas lounge", "Pairing lab", "Demo room", "Beta lab"},
	}},
	StudioKindAgency: {Noun: "design agency", Disciplines: map[string][StudioFloors - 1]string{
		"lobby":       {"Client hub", "Build hub", "Studio gallery", "Delivery desk"},
		"product":     {"Client strategy", "Web development", "Brand identity", "Proofing"},
		"design":      {"Concept design", "Design technology", "Illustration", "Portfolio and case studies"},
		"engineering": {"Creative direction", "Front-end build", "3D and packaging", "Automated QA"},
		"launch":      {"Account planning", "CMS and integrations", "Motion graphics", "Delivery"},
		"data":        {"Audience research", "Performance lab", "Production lab", "Campaign analytics"},
		"marketing":   {"Brand narrative", "Production tools", "Photography", "Agency marketing"},
		"support":     {"Project support", "Platform support", "Layout and typography", "Client support and device lab"},
		"ops":         {"Resourcing", "Build operations", "Asset library", "Account operations"},
		"security":    {"Quality planning", "Hosting and accessibility", "Sound design", "Brand compliance"},
		"meeting":     {"Pitch room", "Integration room", "Recording studio", "Client review"},
		"lounge":      {"Workshop lounge", "Prototype lab", "Screening room", "Feedback lab"},
	}},
	StudioKindContent: {Noun: "content studio", Disciplines: map[string][StudioFloors - 1]string{
		"lobby":       {"Editorial hub", "Production hub", "Gallery", "Publishing desk"},
		"product":     {"Editorial planning", "Production pipeline", "Storyboards", "Fact checking"},
		"design":      {"Format design", "Graphics templates", "Illustration", "Channel design"},
		"engineering": {"Showrunning", "Editing", "Set and scene design", "Automated checks"},
		"launch":      {"Release calendar", "Streaming and hosting", "Visual effects", "Publishing"},
		"data":        {"Audience research", "Encoding lab", "Color grading", "Audience analytics"},
		"marketing":   {"Scriptwriting", "Production tools", "Filming", "Promotion"},
		"support":     {"Production support", "Platform support", "Titles and captions", "Community and device lab"},
		"ops":         {"Scheduling", "Render operations", "Media library", "Channel operations"},
		"security":    {"Quality planning", "Rights management", "Sound design", "Standards and compliance"},
		"meeting":     {"Writers' room", "Edit review room", "Recording studio", "Premiere review"},
		"lounge":      {"Ideas lounge", "Live lab", "Screening room", "Viewer lab"},
	}},
}
