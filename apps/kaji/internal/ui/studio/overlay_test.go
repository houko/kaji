package studio

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScreenAnchor(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(vec{Y: 14, Z: 10}, .62, 1.5, .3, 120)
	cam.LookAt(vec{}, vec{Y: 1})
	if pt, _, ok := screenAnchor(cam, vec{}, 900, 600); !ok || pt.X < 440 || pt.X > 460 {
		t.Errorf("the focus point must be drawn near the centre, got %v %v", pt, ok)
	}
	for name, p := range map[string]vec{"behind the camera": {Y: 14, Z: 30}, "off to the side": {X: 80}, "beyond the far plane": {Z: -400}} {
		if _, _, ok := screenAnchor(cam, p, 900, 600); ok {
			t.Errorf("a sign %s must not be drawn", name)
		}
	}
}

func TestCrewStatus(t *testing.T) {
	c := Crew{Names: [4]string{"Mira", "", "Ops", ""}, Phase: "building"}
	if c.Headcount() != 2 {
		t.Errorf("headcount = %d", c.Headcount())
	}
	if c.Dot() != core.RGB(0x46e3ff) {
		t.Error("building is cyan")
	}
	if c.Phase = "reviewing"; c.Dot() != core.RGB(0xb995ff) {
		t.Error("reviewing is violet")
	}
	if c.NeedsYou = true; c.Dot() != core.RGB(0xffb648) {
		t.Error("needing the CEO outranks the phase")
	}
	if (Crew{Phase: "rest"}).Dot() != core.RGB(0x8a94aa) {
		t.Error("idle rooms are grey")
	}
}

func TestRoomPeople(t *testing.T) {
	r, _ := layoutRoom("engineering")
	names := [4]string{"Ken", "", "QA", ""}
	people := roomPeople(r, Crew{Phase: "building"}, names)
	if len(people) != 2 || people[0].standing || people[1].seat != 2 || people[1].pos != r.at(r.Seats[2].Pos) {
		t.Fatalf("seated team = %+v", people)
	}
	if p := roomPeople(r, Crew{Phase: "planning"}, names)[0]; !p.standing || p.pos.X != r.Center[0]+r.Present[0] || p.pos.Z != r.Center[1]+r.Present[1] {
		t.Errorf("a planning lead presents at the board: %+v", p)
	}
	if p := roomPeople(r, Crew{Phase: "review", NeedsYou: true}, names)[0]; !p.standing || p.pos.Z != r.Center[1]+r.Call[1] || p.pos.Y != 0 {
		t.Errorf("a lead who needs the CEO calls from the door: %+v", p)
	}
	m, _ := layoutRoom("meeting")
	if p := roomPeople(m, Crew{Phase: "planning"}, names)[0]; p.standing {
		t.Error("the meeting room stays seated round the table")
	}
}

func TestNearbyRoom(t *testing.T) {
	product, _ := layoutRoom("product")
	door := product.at(product.Doorway)
	if got := nearbyRoom(Floor{Room: "lobby"}, door, 9); got != "product" {
		t.Errorf("outside the product door the nearby room is %q", got)
	}
	if got := nearbyRoom(Floor{Room: "product"}, product.at([2]float32{}), 9); got == "product" || got == "" {
		t.Errorf("the current room is never the nearby one, got %q", got)
	}
	if got := nearbyRoom(Floor{Room: "lobby"}, vec{X: 60}, 9); got != "" {
		t.Errorf("nothing is in reach far outside, got %q", got)
	}
}

func TestChartFaces(t *testing.T) {
	a := chartFaces(Crew{Room: "product"}, [4]string{"Lead", "A", "B", "C"})
	b := chartFaces(Crew{Room: "lounge", Phase: "rest"}, [4]string{"", "Lead", "", ""})
	if a[0] != b[1] {
		t.Errorf("one bot has one face in every room: %q and %q", a[0], b[1])
	}
	seen := map[string]bool{}
	for _, face := range a {
		if face == "" || seen[face] {
			t.Errorf("faces repeat or are missing: %v", a)
		}
		seen[face] = true
	}
	if b[0] != "" || b[2] != "" || b[3] != "" {
		t.Errorf("empty seats have no face: %v", b)
	}
	if got := chartFaces(Crew{Phase: "reception"}, [4]string{"Mira"}); got[0] != "mira" {
		t.Errorf("the receptionist is %q", got[0])
	}
}

func TestOfficeOverlayCoversEveryRoom(t *testing.T) {
	for _, r := range layout.Rooms {
		if roomIcons[r.ID] == nil {
			t.Errorf("%s has no sign icon", r.ID)
		}
	}
	w := &world{}
	cam := scene3d.NewPerspectiveCamera(vec{Y: 14, Z: 10}, .62, 1.5, .3, 120)
	if w.officeLabels(nil, cam, 900, 600, Floor{Office: true}) || w.officeChart(nil, cam, 900, 600, Floor{Crews: &[12]Crew{}}) {
		t.Error("the office overlay needs both office mode and crews; campus districts keep their own")
	}
}

// TestSpreadTags lifts the further of two overlapping name tags clear of the nearer one, leaving room for the nearer one's diamond, and leaves tags that do not overlap alone.
func TestSpreadTags(t *testing.T) {
	tags := []tag{
		{name: "Vale", x: 100, y: 300, w: 60},
		{name: "Audit", x: 130, y: 302, w: 70, marked: true},
		{name: "Far", x: 400, y: 300, w: 60},
	}
	spreadTags(tags)
	if tags[1].y != 302 {
		t.Fatalf("the nearer tag moved to %.0f", tags[1].y)
	}
	if want := float32(302 - tagH - 4 - 30); tags[0].y > want {
		t.Fatalf("the further tag sits at %.0f, overlapping the nearer tag and its diamond (want <= %.0f)", tags[0].y, want)
	}
	if tags[2].y != 300 {
		t.Fatalf("a tag clear of the others moved to %.0f", tags[2].y)
	}
	// A chain of three seated neighbours ends with every pair clear.
	chain := []tag{{x: 0, y: 300, w: 60}, {x: 20, y: 298, w: 60}, {x: 40, y: 296, w: 60}}
	spreadTags(chain)
	for i := range chain {
		for j := i + 1; j < len(chain); j++ {
			if absf(chain[i].y-chain[j].y) < tagH {
				t.Fatalf("tags %d and %d still overlap: %v", i, j, chain)
			}
		}
	}
}

func sameIcon(a, b func() *core.SVG) bool { return reflect.DeepEqual(a(), b()) }

func TestStationIconsCoverEveryKind(t *testing.T) {
	for _, kind := range protocol.StudioKinds {
		table, ok := stationIcons[kind]
		if !ok {
			t.Fatalf("%s has no station icons", kind)
		}
		rooms := protocol.StudioKindSpecs[kind].Disciplines
		if len(table) != len(rooms) {
			t.Errorf("%s has icons for %d rooms, want %d", kind, len(table), len(rooms))
		}
		for room := range rooms {
			for level := range protocol.StudioFloors {
				icon := StationIcon(kind, room, level)
				if icon == nil || icon() == nil {
					t.Fatalf("%s %s has no icon on %dF", kind, room, level+1)
				}
				if kind != protocol.StudioKindGame && sameIcon(icon, lucide.Gamepad2) {
					t.Errorf("%s %s shows a gamepad on %dF", kind, room, level+1)
				}
			}
		}
		for level := 1; level < protocol.StudioFloors; level++ {
			if !sameIcon(StationIcon(kind, "@ceo", level), table["lobby"][level]) {
				t.Errorf("%s executive desk on %dF must share the lobby icon", kind, level+1)
			}
		}
	}
}

func TestStationIconsKeepTheGameStudio(t *testing.T) {
	for _, kind := range []string{"", "unknown", protocol.StudioKindGame} {
		if !sameIcon(StationIcon(kind, "product", 0), lucide.Gamepad2) || !sameIcon(StationIcon(kind, "lounge", 1), lucide.Gamepad2) || !sameIcon(StationIcon(kind, "@ceo", 3), lucide.Image) {
			t.Errorf("%q must read as a game studio", kind)
		}
		if !sameIcon(KindIcon(kind), lucide.Gamepad2) {
			t.Errorf("%q Studio icon must be the gamepad", kind)
		}
	}
	for _, kind := range []string{protocol.StudioKindSoftware, protocol.StudioKindAgency, protocol.StudioKindContent} {
		if !sameIcon(KindIcon(kind), lucide.Building) {
			t.Errorf("%s Studio icon must be the office building", kind)
		}
	}
	if !sameIcon(StationIcon(protocol.StudioKindSoftware, "@board", 2), lucide.NotebookPen) {
		t.Error("hubs without a station row keep their room icon")
	}
}
