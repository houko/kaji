package screens

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// studioKindTexts says every label a company type shows: its name and blurb, each floor title, and each room's title and pitch on every floor.
func studioKindTexts(cx *core.Scope, kind string) map[string]string {
	texts := map[string]string{
		"title": studioKindTitle(kind)(cx),
		"blurb": studioKindBlurb(kind)(cx),
	}
	for level := range protocol.StudioFloors {
		texts[fmt.Sprintf("%dF", level+1)] = studioFloorLabel(cx, kind, level)
		for _, r := range companydata.Rooms {
			room := companydata.StudioFloorRoom(kind, r, level)
			if room.Title == nil || room.Pitch == nil {
				texts[fmt.Sprintf("%dF/%s", level+1, r.ID)] = ""
				continue
			}
			texts[fmt.Sprintf("%dF/%s/title", level+1, r.ID)] = room.Title(cx)
			texts[fmt.Sprintf("%dF/%s/pitch", level+1, r.ID)] = room.Pitch(cx)
		}
	}
	return texts
}

func TestStudioKindLabels(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	english := map[string]map[string]string{}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		cx.SetLocale(lang)
		if got := i18n.Language(cx); got != lang {
			t.Fatalf("locale %s shows %s", lang, got)
		}
		for _, kind := range protocol.StudioKinds {
			texts := studioKindTexts(cx, kind)
			for key, text := range texts {
				if text == "" {
					t.Errorf("%s %s %s is empty", lang, kind, key)
				}
				// A translation missing from the catalog falls back to English, so every label must differ from its English text.
				if lang != "en" && kind != protocol.StudioKindGame && text == english[kind][key] {
					t.Errorf("%s %s %s is untranslated: %q", lang, kind, key, text)
				}
			}
			if lang == "en" {
				english[kind] = texts
			}
		}
	}
}

func TestStudioKindFallsBackToGame(t *testing.T) {
	for _, kind := range []string{protocol.StudioKindGame, "", "unknown"} {
		if companydata.StudioLevelLabels(kind) != &companydata.LevelLabels || companydata.StudioDepartmentPitches(kind) != &companydata.DepartmentPitches {
			t.Fatalf("kind %q does not read as a game studio", kind)
		}
	}
	cx := core.NewRoot(core.RootOptions{})
	for level := range protocol.StudioFloors {
		for _, r := range companydata.Rooms {
			got, want := companydata.StudioFloorRoom(protocol.StudioKindGame, r, level), companydata.FloorRoom(r, level)
			if got.Title(cx) != want.Title(cx) || got.Pitch(cx) != want.Pitch(cx) {
				t.Fatalf("game %s on %dF differs from floorRoom", r.ID, level+1)
			}
		}
	}
}

// The English room names of a non-game company type are the disciplines its sessions are told they lead, so the scene and the prompts name a room alike.
func TestStudioKindRoomsMatchDisciplines(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	cx.SetLocale("en")
	for _, kind := range protocol.StudioKinds[1:] {
		for level := 1; level < protocol.StudioFloors; level++ {
			for _, r := range companydata.Rooms {
				got := strings.ReplaceAll(companydata.StudioFloorRoom(kind, r, level).Title(cx), "’", "'")
				if want := protocol.StudioDiscipline(kind, r.ID, level); got != want {
					t.Errorf("%s %s on %dF shows %q, prompts say %q", kind, r.ID, level+1, got, want)
				}
			}
		}
	}
}

func TestStudioKindsRelabelEveryRoom(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	cx.SetLocale("en")
	game := studioKindTexts(cx, protocol.StudioKindGame)
	for _, kind := range protocol.StudioKinds[1:] {
		texts := studioKindTexts(cx, kind)
		for _, id := range []string{"product", "design", "engineering"} {
			key := "1F/" + id + "/title"
			if texts[key] == game[key] {
				t.Errorf("%s keeps the game 1F %s name %q", kind, id, texts[key])
			}
		}
		same := 0
		for level := 1; level < protocol.StudioFloors; level++ {
			for _, r := range companydata.Rooms {
				key := fmt.Sprintf("%dF/%s/pitch", level+1, r.ID)
				if texts[key] == game[key] {
					same++
				}
			}
		}
		// Work every company shares, such as sprint planning or test automation, may keep the game wording, but a company type must rewrite most of its rooms.
		if same > (protocol.StudioFloors-1)*len(companydata.Rooms)/2 {
			t.Errorf("%s reuses %d game pitches", kind, same)
		}
	}
}

func TestKilnRoomFollowsCompanyKind(t *testing.T) {
	modelled := func(kind string) []string {
		var out []string
		for level := range protocol.StudioFloors {
			for _, r := range companydata.Rooms {
				if kilnRoom(kind, r.ID, level) {
					out = append(out, fmt.Sprintf("%dF %s", level+1, r.ID))
				}
			}
		}
		return out
	}
	game := "[1F design 2F design 4F design 4F engineering]"
	for kind, want := range map[string]string{
		protocol.StudioKindGame:     game,
		protocol.StudioKindContent:  game,
		"":                          game,
		protocol.StudioKindAgency:   "[4F engineering]",
		protocol.StudioKindSoftware: "[]",
	} {
		if got := fmt.Sprint(modelled(kind)); got != want {
			t.Errorf("%q offers the kiln in %s, want %s", kind, got, want)
		}
	}
}
