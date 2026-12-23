package studio

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOfficeUse(t *testing.T) {
	w := officeWorld("engineering")
	w.built = buildStudio(t)
	if err := fitStorey(w.built, &research, ""); err != nil {
		t.Fatal(err)
	}
	f := Floor{Office: true, Room: w.room, FirstPerson: true, Upper: true}
	w.keys.Bind("talk", input.Key("f"))
	w.step(.016, f, func(int) {})
	w.pose(f)
	w.sceneMode(f)
	last := 0
	w.inspect = func(i int) { last = i }
	monitor := w.built.Objects["prop_engineering_6"].FindByName("screen")
	center := monitor.WorldBounds().Center()
	eye := w.player.Add(vec{Y: standHead})
	ray := math3d.Ray{Origin: eye, Dir: center.Sub(eye).Norm()}
	if !w.useObject(ray, f) || last != Department {
		t.Fatalf("desk action %v, %v -> %v", last, eye, center)
	}
	// Shoot through the middle upholstery button from just in front of the seat back.
	checked := 0
	for id, prop := range w.built.Objects {
		if !strings.HasPrefix(id, "prop_engineering_") || !prop.EffectiveVisible() || prop.FindByName("chair") == nil {
			continue
		}
		trim := prop.FindByName("fittings")
		if trim == nil {
			t.Fatalf("%s missing chair buttons", id)
		}
		front := trim.WorldMatrix().TransformDir(vec{Z: 1}).Norm()
		button := trim.WorldBounds().Center()
		kind, _, _, _ := w.pickObject(math3d.Ray{Origin: button.Add(front.Scale(.12)), Dir: front.Scale(-1)}, f)
		if kind != "chair" {
			t.Fatalf("%s upholstery button picked %q instead of the chair", id, kind)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no visible chairs to check")
	}
	r, _ := w.storey().room(w.room)
	seat := r.Seats[0]
	point := r.at(seat.Pos)
	if !w.useObject(math3d.Ray{Origin: point.Add(vec{Y: 2}), Dir: vec{Y: -1}}, f) || w.seatUse == nil {
		t.Fatal("chair not picked")
	}
	for i := 0; i < 400 && !w.sitting(); i++ {
		w.step(.016, f, w.inspect)
	}
	if !w.sitting() {
		t.Fatalf("failed to sit at %v, got %v", point, w.player)
	}
	w.pose(f)
	if w.camera(1.6).Pos.Sub(point.Add(vec{Y: seatedHead})).Len() > .01 {
		t.Fatalf("wrong seated eye position: %v, seat %v, target %v", w.camera(1.6).Pos, w.seatUse, point)
	}
	w.keys.Press("talk")
	w.step(.016, f, w.inspect)
	if w.seatUse != nil {
		t.Fatal("F did not stand up")
	}
	f.Names[0] = "Mira"
	if !w.useChair(w.room, point, f) || w.seatUse != nil || w.pending != 0 {
		t.Fatal("occupied chair did not select its employee")
	}
}

func TestCeilingTracksEye(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	f := Floor{Office: true, Room: w.room}
	w.step(.016, f, func(int) {})
	for _, zoom := range []float32{zoomNear, zoomDefault, zoomFar} {
		for k := -40; k <= 120; k++ {
			p := w.planner()
			p.dist = zoom
			p.pitch = float32(k) * .01
			cam := w.camera(1.6)
			w.sceneMode(f)
			w.poseOffice(f, cam)
			if w.built.Objects["office_ceiling"].Visible != (cam.Pos.Y < ceilingY) {
				t.Fatalf("pitch %v eye %v", p.pitch, cam.Pos)
			}
		}
	}
}

func TestOfficeArtworkAndBoard(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	if err := addOfficeDetail(w.built); err != nil {
		t.Fatal(err)
	}
	f := Floor{Room: w.room, Office: true, FirstPerson: true}
	event := 0
	w.inspect = func(i int) { event = i }
	prepare := func() {
		w.step(.016, f, w.inspect)
		w.pose(f)
		w.sceneMode(f)
	}
	prepare()
	w.tap(215, 290, 1280, 800, f)
	if w.objectView == nil {
		t.Fatal("art click fell through to floor")
	}
	w.tap(640, 80, 1280, 800, f)
	if w.objectView != nil {
		t.Fatal("inspection stayed open")
	}
	w.enter("engineering")
	f.Room = w.room
	prepare()
	w.tap(114, 315, 1280, 800, f)
	if event != Playtest {
		t.Fatalf("interactive demo screen action %d", event)
	}
	event = 0
	f.Menu = true
	w.tap(114, 315, 1280, 800, f)
	if event != 0 {
		t.Fatal("picked through menu")
	}
}

func TestStudioPanelClickThrough(t *testing.T) {
	w := officeWorld("engineering")
	w.built = buildStudio(t)
	f := Floor{Room: w.room, Office: true, FirstPerson: true, Menu: true, SceneClick: true}
	var events []int
	w.inspect = func(i int) { events = append(events, i) }
	w.step(.016, f, w.inspect)
	w.pose(f)
	w.sceneMode(f)
	w.tap(114, 315, 1280, 800, f)
	if len(events) != 2 || events[0] != ResumeFloor || events[1] != ProjectBoard {
		t.Fatalf("click did not reach wall: %v", events)
	}
	for _, locked := range []Floor{{Office: true, Menu: true}, {Office: true, Menu: true, SceneClick: true, Lift: 1}, {Office: true, Menu: true, SceneClick: true, Closeup: true}} {
		w.tap(114, 315, 1280, 800, locked)
		if len(events) != 2 {
			t.Fatal("clicked through a protected dialog")
		}
	}
}
func TestInteriorOrbit(t *testing.T) {
	w := officeWorld("engineering")
	p := w.planner()
	for _, aspect := range []float32{.7, 1.6, 2} {
		for _, zoom := range []float32{zoomNear, zoomDefault, zoomFar} {
			p.zoom = zoom
			for j := 0; j < 12; j++ {
				w.orbit = float32(j) * .52
				w.snapCamera()
				for k := -40; k <= 45; k++ {
					p.pitch = float32(k) * .01
					cam := w.camera(aspect)
					if cam.ScreenRay(.5, 0, 1, 1).Dir.Y > 0 && cam.Pos.Y > ceilingY-.25 {
						t.Fatalf("visible sky at aspect %.1f zoom %.1f pitch %.2f height %.2f", aspect, zoom, p.pitch, cam.Pos.Y)
					}
				}
			}
		}
	}
}

func TestLiveDepartmentDisplays(t *testing.T) {
	w := officeWorld("engineering")
	w.built = buildStudio(t)
	if err := addOfficeDetail(w.built); err != nil {
		t.Fatal(err)
	}
	f := Floor{Office: true, Room: w.room, Crews: &[12]Crew{{Room: w.room}}}
	w.sceneMode(f)
	panels := w.officeNodes().displays[w.room]
	if len(panels) < 3 {
		t.Fatalf("found %d live displays", len(panels))
	}
	for _, p := range panels {
		if p.UVTransform.Offset[1] != 0 {
			t.Fatal("idle row is not the first")
		}
	}
	f.Crews = &[12]Crew{{Room: w.room, Phase: "building"}}
	f.Names = [4]string{"Mira"}
	f.Accepted = [4]bool{true, true, true}
	w.sceneMode(f)
	seen := map[string]bool{}
	for _, p := range panels {
		tex := p.BaseColorTexture
		n, ok := map[string]int{"studio-wall0": 2, "studio-wall1": 1, "studio-wall2": 3}[tex.Name]
		if !ok {
			continue
		}
		seen[tex.Name] = true
		if absf(p.UVTransform.Offset[1]-float32(n)/float32(atlasRows(strings.TrimPrefix(tex.Name, "studio-")))) > .0001 {
			t.Fatalf("%s: %v", tex.Name, p.UVTransform)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("missing department panels: %v", seen)
	}
}

func TestOfficeStationActions(t *testing.T) {
	for _, up := range []bool{false, true} {
		w := officeWorld("lobby")
		w.built = buildStudio(t)
		if err := fitStorey(w.built, storey(up), ""); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			id     string
			up     bool
			target vec
			event  int
			kind   string
		}{
			{"lobby", true, vec{Y: 1.7, Z: -2.09}, ProjectBoard, ""},
			{"lobby", true, vec{X: 1.7, Y: 1.7, Z: -2.09}, LiveBoard, ""},
			{"lounge", true, vec{Y: 1.5, Z: -1.986}, Playtest, ""},
			{"meeting", true, vec{Y: 1.58, Z: -1.98}, Department, ""},
			{"support", true, vec{X: .205, Y: 1.136, Z: -.22}, Department, ""},
			{"data", true, vec{X: .61, Y: 1.30, Z: -.32}, Department, ""},
			{"design", false, vec{Y: 1.38, Z: -.21}, 0, ""},
			{"engineering", false, vec{Y: 1.48, Z: -.23}, Playtest, ""},
			// Other company types open the live board where a game studio playtests, and take a plain closer look at the design wall.
			{"lounge", true, vec{Y: 1.5, Z: -1.986}, LiveBoard, protocol.StudioKindSoftware},
			{"engineering", false, vec{Y: 1.48, Z: -.23}, LiveBoard, protocol.StudioKindAgency},
			{"design", false, vec{Y: 1.38, Z: -.21}, 0, protocol.StudioKindContent},
		} {
			if tc.up != up {
				continue
			}
			w.upper = up
			w.enter(tc.id)
			f := Floor{Kind: tc.kind, Office: true, Room: tc.id, Upper: up, FirstPerson: true}
			w.leaveObject()
			event := 0
			w.inspect = func(n int) { event = n }
			w.step(.016, f, w.inspect)
			w.pose(f)
			w.sceneMode(f)
			r, _ := w.officeRoom()
			if pos := w.built.Objects["room_"+tc.id].Local.Pos; pos.Sub(r.frame().origin).Len() > .01 {
				t.Errorf("%s misplaced %v", tc.id, pos)
			}
			eye := r.world(vec{Y: 1.6, Z: 1.55})
			ray := math3d.Ray{Origin: eye, Dir: r.world(tc.target).Sub(eye).Norm()}
			if !w.useObject(ray, f) || event != tc.event || tc.event == 0 && w.objectView == nil {
				kind, id, _, at := w.pickObject(ray, f)
				t.Errorf("%s %s picked %q %q at %v, got event %d", tc.kind, tc.id, id, kind, at, event)
			}
		}
	}
}

func TestStationUseFollowsCompanyKind(t *testing.T) {
	type station struct {
		room  string
		level int
		play  bool
	}
	stations := []station{{"lounge", 1, false}, {"lounge", 3, false}, {"engineering", 0, true}, {"engineering", 0, false}, {"design", 0, false}, {"design", 3, false}, {"lobby", 1, false}, {"meeting", 1, false}}
	game := []string{"playtest", "board", "playtest", "board", "exhibit", "exhibit", "board", "monitor"}
	other := []string{"live", "board", "live", "board", "showcase", "showcase", "board", "monitor"}
	for _, kind := range append(protocol.StudioKinds[:], "", "unknown") {
		want := other
		if kind == protocol.StudioKindGame || kind == "" || kind == "unknown" {
			want = game
		}
		for i, s := range stations {
			if got := stationUse(kind, s.room, s.level, s.play); got != want[i] {
				t.Errorf("%q %s on %dF opens %q, want %q", kind, s.room, s.level+1, got, want[i])
			}
		}
	}
}

func TestFloorDeskDestinations(t *testing.T) {
	for level, want := range []int{CEOOffice, ProjectBoard, Operations, Library, LiveBoard} {
		if floorDesk(level) != want {
			t.Fatalf("wrong central desk action on %dF", level+1)
		}
	}
}

func TestAimHintsNameEachAction(t *testing.T) {
	h := AimHints{Back: "back", StandUp: "up", LiveBoard: "live", Sculpture: "sculpture", Artwork: "art", Board: "board", Seat: "seat", Department: "dept", Company: "company", Closer: "closer"}
	for _, c := range []struct{ kind, room, want string }{
		{"", "design", ""}, {"live", "data", "live"}, {"playtest", "lounge", "live"}, {"figure", "design", "sculpture"},
		{"exhibit", "design", "art"}, {"showcase", "design", "closer"}, {"round_table", "meeting", "board"}, {"sofa_long", "lounge", "seat"},
		{"monitor_wide", "engineering", "dept"}, {"screen", "floor", "company"}, {"plant", "lobby", "closer"}, {"plinth", "lobby", "closer"},
	} {
		if got := h.action(c.kind, c.room); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.kind, c.room, got, c.want)
		}
	}
}
