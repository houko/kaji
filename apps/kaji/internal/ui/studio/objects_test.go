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
