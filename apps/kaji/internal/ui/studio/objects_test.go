package studio

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/math3d"
)

func TestOfficeUse(t *testing.T) {
	w := officeWorld("engineering")
	w.built = buildStudio(t)
	if err := addOfficeDetail(w.built); err != nil {
		t.Fatal(err)
	}
	f := Floor{Office: true, Room: w.room, FirstPerson: true}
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
	r, _ := layoutRoom(w.room)
	seat := r.Seats[2]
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
	f.Names[2] = "Mira"
	if !w.useChair(w.room, point, f) || w.seatUse != nil || w.pending != 2 {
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
	if event != ProjectBoard {
		t.Fatalf("wall screen action %d", event)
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
		if absf(p.UVTransform.Offset[1]-float32(n)/6) > .0001 {
			t.Fatalf("%s: %v", tex.Name, p.UVTransform)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("missing department panels: %v", seen)
	}
}
