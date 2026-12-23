package studio

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

func officeWorld(room string) *world {
	w := &world{keys: input.NewActions(), office: true}
	w.keys.BindAxis("orbit", "q", "e")
	for _, key := range []string{"a", "d", "w", "s", "q", "e"} {
		w.keys.Bind(key, input.Key(key))
	}
	w.keys.BindAxis("x", "a", "d")
	w.keys.BindAxis("z", "w", "s")
	w.keys.Bind("zoomin", input.Key("="))
	w.keys.Bind("zoomout", input.Key("-"))
	w.enter(room)
	return w
}

func TestFirstPerson(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	w.orbit = .75
	w.planner().zoom = 26.25
	f := Floor{Office: true, Room: "lobby", FirstPerson: true}
	tick := func() { w.step(1.0/60, f, func(int) {}) }
	tick()
	w.pose(f)
	w.sceneMode(f)
	nodes := w.built.Objects
	if nodes["ceo"].Visible || nodes["shade0"].Visible || !nodes["office_ceiling"].Visible {
		t.Fatal("incorrect eye-level visibility")
	}
	for _, wall := range w.officeNodes().walls {
		if wall.node.Local.Scale.Y != 1 || !wall.node.Visible {
			t.Fatal("cutaway active at eye level")
		}
	}
	if d := w.camera(1.5).Pos.Sub(w.player.Add(vec{Y: standHead})).Len(); d > .001 {
		t.Fatal("eye offset", d)
	}
	w.turn(-math.Pi / 2)
	start := w.player
	w.keys.Press("d")
	tick()
	w.keys.Release("d")
	stop := w.player
	tick()
	if stop.Z <= start.Z || w.player != stop {
		t.Fatalf("strafe or braking failed: %v %v %v", start, stop, w.player)
	}
	w.drag(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{Y: -1000}})
	if w.planner().lookPitch >= 0 || w.planner().pitch != officePitch {
		t.Fatal("pitch leaked into overview")
	}
	w.scroll(wheelNotch)
	w.orbit = math.Pi
	w.planner().lookPitch = 0
	w.tap(450, 300, 900, 600, f)
	if w.pending != LiftA && w.pending != LiftB {
		t.Fatal("horizontal ray did not call a car")
	}
	f.FirstPerson = false
	tick()
	w.pose(f)
	w.sceneMode(f)
	if w.orbit != .75 || w.targetDistance() != 26.25 || !nodes["ceo"].Visible || nodes["office_ceiling"].Visible {
		t.Fatal("overview not restored")
	}
}

func TestFirstPersonHalfGait(t *testing.T) {
	for _, hz := range []int{30, 60, 120} {
		w := officeWorld("lobby")
		f := Floor{Office: true, Room: "lobby", FirstPerson: true}
		tick := func() { w.step(1/float32(hz), f, func(int) {}) }
		tick()
		w.player = vec{X: 0, Z: 5.1}
		w.target = w.player
		w.orbit = -math.Pi / 2
		w.keys.Press("w")
		w.keys.Bind("sprint", input.Key("shift"))
		var peak [2]vec
		for i := range hz {
			if i == hz/2 {
				w.keys.Press("sprint")
			}
			tick()
			if i == 0 && w.player.X >= 2/float32(hz) {
				t.Fatal("no acceleration")
			}
			offset := w.camera(1.5).Pos.Sub(w.player.Add(vec{Y: standHead}))
			// Looking along +X, Z is lateral and X is fore/aft.
			if absf(offset.X) > .00601 || absf(offset.Z) > .01701 || offset.Y > 0 || offset.Y < -.02251 {
				t.Fatalf("excessive gait at %d Hz, frame %d: %v", hz, i, offset)
			}
			p := &peak[0]
			if i >= hz/2 {
				p = &peak[1]
			}
			p.X = max(p.X, absf(offset.X))
			p.Y = max(p.Y, -offset.Y)
			p.Z = max(p.Z, absf(offset.Z))
		}
		for mode, p := range peak {
			if p.X < .0045 || p.Y < .019 || p.Z < .0135 {
				t.Fatalf("missing gait at %d Hz, mode %d: %v", hz, mode, p)
			}
		}
		if w.player.X < 2.5 || w.gait <= math.Pi {
			t.Fatal("movement or gait inactive", w.player, w.gait)
		}
		w.keys.Release("sprint")
		w.keys.Release("w")
		stop := w.player
		for range hz / 4 {
			tick()
		}
		if w.player != stop || w.camera(1.5).Pos != stop.Add(vec{Y: standHead}) {
			t.Fatal("idle drift", w.player)
		}
		w.keys.Press("q")
		for range hz / 4 {
			tick()
		}
		if w.camera(1.5).Pos != stop.Add(vec{Y: standHead}) {
			t.Fatal("turning in place caused footsteps")
		}
		w.keys.Release("q")
		w.orbit = -math.Pi / 2
		w.player = vec{X: layout.Bounds.Max[0]}
		w.target = w.player
		w.keys.Press("w")
		for range hz / 2 {
			tick()
		}
		if w.walking || w.camera(1.5).Pos != w.player.Add(vec{Y: standHead}) {
			t.Fatal("walking against the wall")
		}
	}
}

func TestOfficePinch(t *testing.T) {
	w := officeWorld("lobby")
	p := w.planner()
	check := func(phase core.GesturePhase, scale, want float32) {
		t.Helper()
		w.pinch(core.GestureEvent{Phase: phase, Value: scale})
		if math.Abs(float64(p.zoom-want)) > .001 {
			t.Fatalf("phase %v scale %v: zoom %v, want %v", phase, scale, p.zoom, want)
		}
	}
	check(core.GestureBegan, 1.125, 16)
	check(core.GestureChanged, 1.5, 12)
	check(core.GestureChanged, 1.5, 12)
	check(core.GestureEnded, 1.8, 10)
	check(core.GestureBegan, 1, 10)
	check(core.GestureChanged, .5, 20)
	check(core.GestureCancelled, .25, 20)
	check(core.GestureChanged, .3, 20)
	check(core.GestureBegan, 1, 20)
	check(core.GestureChanged, .1, zoomFar)
	check(core.GestureChanged, .2, zoomFar/2)
	check(core.GestureChanged, 2, 9)
	check(core.GestureEnded, 0, 9)
	for _, f := range []Floor{{Office: true, FirstPerson: true}, {Office: true, Menu: true}, {Office: true, Lift: 1}, {}} {
		w.office, p.floor, p.menu = f.Office, f, f.Menu
		check(core.GestureBegan, 1, 9)
		check(core.GestureChanged, .5, 9)
		check(core.GestureEnded, .5, 9)
	}
}

func TestOfficeContinuousFraming(t *testing.T) {
	w := officeWorld("lobby")
	w.orbit = math.Pi / 2
	w.player = vec{X: 18, Z: 12}
	for _, aspect := range []float32{.9, 1.6, 2} {
		var last vec
		for i := 900; i <= zoomFar*100; i++ {
			w.planner().zoom = float32(i) / 100
			w.snapCamera()
			eye := w.camera(aspect).Pos
			if i > 900 && eye.Sub(last).Len() > .12 {
				t.Fatalf("camera jumped at %.2f m, aspect %.1f", w.planner().zoom, aspect)
			}
			last = eye
		}
	}
}

func TestOfficeZoomAndTilt(t *testing.T) {
	w := officeWorld("lobby")
	f := Floor{Room: "lobby", Office: true}
	if w.zoomDistance() != 18 {
		t.Fatal("default zoom changed")
	}
	w.keys.Press("zoomout")
	w.step(1.0/60, f, func(int) {})
	tap := w.zoomDistance()
	for range 12 {
		w.step(1.0/60, f, func(int) {})
	}
	w.keys.Release("zoomout")
	heldDistance := w.zoomDistance()
	if tap <= 18 || tap >= 20 || heldDistance <= tap || heldDistance >= zoomFar {
		t.Fatalf("tap %.3f, held %.3f", tap, heldDistance)
	}
	w.scroll(wheelNotch / 8)
	fine := w.zoomDistance()
	if fine >= heldDistance || fine < heldDistance*.98 {
		t.Fatalf("fractional wheel input: %.3f -> %.3f", heldDistance, fine)
	}
	w.scroll(-wheelNotch / 8)
	if math.Abs(float64(w.zoomDistance()-heldDistance)) > .001 {
		t.Fatal("opposite scroll deltas did not cancel")
	}
	for range 120 {
		w.step(1.0/60, f, func(int) {})
	}
	if d := w.planner().dist; math.Abs(float64(d-heldDistance)) > .05 {
		t.Fatalf("camera settled at %.2f, want %.2f", d, heldDistance)
	}
	f.Menu = true
	w.step(1.0/60, f, func(int) {})
	if w.zoomDistance() != 11 {
		t.Fatal("an open panel zooms to 11 m")
	}
	w.scroll(2 * wheelNotch)
	f.Menu = false
	w.step(1.0/60, f, func(int) {})
	if math.Abs(float64(w.zoomDistance()-heldDistance)) > .001 {
		t.Fatal("closing the panel did not restore the chosen distance")
	}
	w.scroll(100 * wheelNotch)
	if w.zoomDistance() != 9 {
		t.Fatal("near zoom limit")
	}
	w.scroll(-100 * wheelNotch)
	if w.zoomDistance() != zoomFar {
		t.Fatal("far zoom limit")
	}
	w.planner().zoom = 18
	// Q and E turn the view freely, all the way round, and it stays where it was left.
	w.keys.Press("e")
	frames := int(math.Ceil(2*math.Pi/officeSpin*60)) + 30
	for range frames {
		w.step(1.0/60, f, func(int) {})
	}
	w.keys.Release("e")
	if want := wrap(float32(frames) / 60 * officeSpin); math.Abs(float64(wrap(w.orbit-want))) > .01 {
		t.Fatalf("E must turn past a full circle to %.3f, at %.3f", want, w.orbit)
	}
	held := w.orbit
	for range 300 {
		w.step(1.0/60, f, func(int) {})
	}
	if w.orbit != held {
		t.Fatalf("the view must stay turned, moved from %.3f to %.3f", held, w.orbit)
	}
	// The open panel holds the turn.
	f.Menu = true
	w.keys.Press("q")
	w.step(1.0/60, f, func(int) {})
	w.keys.Release("q")
	if w.orbit != held {
		t.Fatal("Q must not turn the view while the panel is open")
	}
	f.Menu = false
	// Campus districts ignore the wheel.
	c := &world{keys: input.NewActions()}
	c.enter("plaza")
	c.scroll(10 * wheelNotch)
	if c.zoomDistance() != 18 {
		t.Fatal("the campus camera ignores zoom")
	}
}

func TestLiftView(t *testing.T) {
	w := officeWorld("lobby")
	w.orbit = .8
	pitch := w.planner().pitch
	w.officeView(.016, Floor{Office: true, Menu: true, Lift: 1})
	for _, x := range layout.Lifts {
		if _, _, ok := w.camera(1.5).WorldToScreen(vec{X: x, Y: 2.4, Z: layout.Terrace.Min[1]}, 900, 600); !ok || cos(w.orbit) > -.95 {
			t.Fatal("car display outside view")
		}
	}
	w.officeView(.016, Floor{Office: true})
	if w.orbit != .8 || w.planner().pitch != pitch {
		t.Fatal("picker lost camera angle")
	}
}

func TestLiftRide(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		for i, x := range layout.Lifts {
			w := officeWorld("lobby")
			w.built = buildStudio(t)
			scene := w.officeNodes()
			f := Floor{Room: "lobby", Office: true, Menu: true, Lift: i + 1}
			ready, done, transfers := false, false, 0
			for range 600 {
				w.step(1.0/60, f, func(event int) {
					switch event {
					case LiftReady:
						if ready || w.player.Z <= layout.Terrace.Min[1] || absf(w.player.X-x) > .01 || cos(w.yaw) > -.99 {
							t.Fatal("not facing out inside the car", w.player)
						}
						ready = true
						f.LiftDepart = !cancel
						f.LiftCancel = cancel
					case LiftTransfer:
						if !ready || scene.liftOpen[i] != 0 {
							t.Fatal("transfer before doors closed")
						}
						transfers++
						f.Upper = true
					case LiftDone:
						done = true
					}
				})
				w.sceneMode(f)
				if absf(w.player.Z-layout.Terrace.Min[1]) < .29 && scene.liftOpen[i] < .99 {
					t.Fatal("crossed a closing door")
				}
				if done {
					break
				}
			}
			if !ready || !done || transfers > 1 || f.Upper == cancel || blocked(w.player) || w.player.Z >= layout.Bounds.Max[1] || w.target != w.player {
				t.Fatalf("car %d cancel %v: ready %v done %v transfers %d position %v", i, cancel, ready, done, transfers, w.player)
			}
		}
	}
}

func TestLiftApproach(t *testing.T) {
	for i, x := range layout.Lifts {
		w := officeWorld("lobby")
		w.orbit = math.Pi
		w.snapCamera()
		f := Floor{Office: true, Room: "lobby"}
		point, _, ok := w.camera(1.5).WorldToScreen(vec{X: x, Y: 1.2, Z: layout.Terrace.Min[1]}, 900, 600)
		if !ok {
			t.Fatal("lift outside view")
		}
		w.tap(point.X, point.Y, 900, 600, f)
		check := func() {
			event := -1
			for range 600 {
				w.step(1.0/60, f, func(n int) { event = n })
				if blocked(w.player) {
					t.Fatal("crossed wall", w.player)
				}
				if event != -1 {
					break
				}
			}
			if event != LiftA-i || absf(w.player.X-x) > .05 {
				t.Fatalf("car %d: event %d at %v, target %v", i, event, w.player, w.target)
			}
		}
		check()
		w.keys.Bind("talk", input.Key("f"))
		w.keys.Press("talk")
		check()
	}
}

// TestOneFloorLift: a one-floor company has nowhere for the lift to go, so tapping its doors and pressing the talk key beside it call no car.
func TestOneFloorLift(t *testing.T) {
	for _, x := range layout.Lifts {
		w := officeWorld("lobby")
		w.orbit = math.Pi
		w.snapCamera()
		f := Floor{Office: true, Room: "lobby", Floors: 1}
		point, _, ok := w.camera(1.5).WorldToScreen(vec{X: x, Y: 1.2, Z: layout.Terrace.Min[1]}, 900, 600)
		if !ok {
			t.Fatal("lift outside view")
		}
		w.tap(point.X, point.Y, 900, 600, f)
		if w.pending == LiftA || w.pending == LiftB {
			t.Fatal("tapping the doors called a car")
		}
		w.player = vec{X: x, Z: layout.Bounds.Max[1] - .4}
		w.target = w.player
		w.keys.Bind("talk", input.Key("f"))
		w.keys.Press("talk")
		event := -1
		for range 120 {
			w.step(1.0/60, f, func(n int) { event = n })
		}
		if event == LiftA || event == LiftB || w.pending == LiftA || w.pending == LiftB {
			t.Fatalf("the talk key beside the lift called a car: %d", event)
		}
	}
}

func TestTerraceClick(t *testing.T) {
	w := officeWorld("lounge")
	w.orbit = math.Pi
	w.snapCamera()
	f := Floor{Office: true, Room: "lounge"}
	point, _, ok := w.camera(1.5).WorldToScreen(terraceCenter(layout.Terrace.Min[1]).Add(vec{Y: 1.4}), 900, 600)
	if !ok {
		t.Fatal("door outside view")
	}
	w.tap(point.X, point.Y, 900, 600, f)
	if !onTerrace(w.target) {
		t.Fatalf("door tap selected %v", w.target)
	}
	walk := func() {
		for range 600 {
			if !w.officeWalk(1.0 / 60) {
				break
			}
			if blocked(w.player) {
				t.Fatalf("walk crossed a wall at %v", w.player)
			}
		}
		if w.target.Sub(w.player).Len() > .02 {
			t.Fatal("walk stopped short", w.player)
		}
	}
	walk()
	if !onTerrace(w.player) {
		t.Fatal("door click stopped inside", w.player)
	}
	w.clickFloor(terraceCenter(layout.Terrace.Min[1] + 2).Add(vec{X: 2}))
	walk()
	lounge, _ := layoutRoom("lounge")
	w.clickFloor(lounge.at(lounge.Inside))
	walk()
	if roomAt(w.player) != "lounge" {
		t.Fatal("did not return through lounge", w.player)
	}
}

func TestTerraceAccess(t *testing.T) {
	lounge, _ := layoutRoom("lounge")
	entrance := lounge.at(lounge.Doorway)
	outside := terraceCenter(layout.Terrace.Min[1] + 1.1)
	if !onTerrace(outside) || blocked(outside) || !legClear(entrance, outside) {
		t.Fatal("front door does not lead onto the terrace")
	}
	side := outside.Add(vec{X: 2})
	if blocked(side) || !blocked(vec{X: side.X, Z: layout.Bounds.Max[1] + .2}) {
		t.Fatal("side window must stay closed")
	}
	if got := slide(side, vec{Z: entrance.Z - outside.Z}); got.Z <= layout.Bounds.Max[1] {
		t.Fatal("walked through the window", got)
	}
	for _, d := range []vec{{X: 12}, {X: -12}, {Z: 12}} {
		p := slide(outside, d)
		if blocked(p) || p.Sub(outside).Len() > 4 || !blocked(p.Add(d.Scale(.01))) {
			t.Fatalf("rail failed at %v", p)
		}
	}
	w := officeWorld("lounge")
	w.player = entrance
	w.keys.Press("s")
	for range 120 {
		w.step(1.0/60, Floor{Office: true, Room: "lounge"}, func(int) {})
	}
	w.keys.Release("s")
	if w.player.Z <= outside.Z || blocked(w.player) {
		t.Fatal("keyboard did not reach the rail", w.player)
	}
	w.player = side
	w.visit("engineering")
	for i := 0; i < 1200 && w.travel; i++ {
		w.officeWalk(1.0 / 60)
		if blocked(w.player) {
			t.Fatal("route crossed glass or furniture", w.player)
		}
		if w.player.Sub(w.target).Len() < .01 {
			break
		}
	}
	if roomAt(w.player) != "engineering" {
		t.Fatal("could not return to office", w.player)
	}
}

func TestOfficeCollision(t *testing.T) {
	r, _ := layoutRoom("product")
	// Pushing diagonally into the back wall slides along it.
	from := r.at([2]float32{0, -2})
	to := slide(from, vec{X: .3, Z: -.5})
	if l := r.local(to); math.Abs(float64(l.X-.3)) > 1e-4 || math.Abs(float64(l.Z-(-2.425+playerRadius))) > .002 || blocked(to) {
		t.Fatalf("the CEO must slide east along the wall, ended at %v", r.local(to))
	}
	// The floor's edge holds the player in.
	edge := vec{X: layout.Bounds.Max[0] - .1, Z: 0}
	if got := slide(edge, vec{X: 1}); got.X > layout.Bounds.Max[0] {
		t.Fatalf("the floor's edge must hold, at %v", got)
	}
	// Desks keep the CEO away from the people sitting at them.
	for i, s := range r.Seats {
		if !blocked(r.at(s.Pos)) {
			t.Errorf("seat %d can be walked into", i)
		}
	}
}

func TestOfficeApproach(t *testing.T) {
	for _, id := range officeRooms {
		r, _ := layoutRoom(id)
		for i := range r.Seats {
			if waitingSofa(id, i) {
				continue
			}
			w := officeWorld(id)
			talked := -1
			f := Floor{Room: id, Office: true, Names: [4]string{"a", "b", "c", "d"}}
			w.approach(i)
			at := w.player
			for _, pt := range w.planner().route {
				if wall, ok := crossesObstacle(at, pt); ok {
					t.Fatalf("%s seat %d: leg %v to %v crosses %v", id, i, at, pt, wall)
				}
				at = pt
			}
			for n := 0; n < 600 && talked < 0; n++ {
				w.step(1.0/60, f, func(k int) { talked = k })
			}
			if talked != i || w.player.Sub(r.at(r.Seats[i].Approach)).Len() > .01 || w.yaw != r.Seats[i].ApproachYaw {
				t.Fatalf("%s seat %d: talked to %d from %v facing %.2f", id, i, talked, r.local(w.player), w.yaw)
			}
		}
	}
	// F only reaches people in the current room.
	w := officeWorld("support")
	w.keys.Bind("talk", input.Key("f"))
	f := Floor{Room: "support", Office: true, Names: [4]string{"Lead"}}
	sup, _ := layoutRoom("support")
	w.player = sup.at(sup.Doorway).Add(vec{X: 1.5})
	w.target = w.player
	w.keys.Press("talk")
	w.step(1.0/60, f, func(int) {})
	w.keys.Release("talk")
	if w.pending >= 0 {
		t.Fatal("F must not reach into a room from the corridor")
	}
	w.player = sup.at(sup.Inside)
	w.target = w.player
	w.step(1.0/60, f, func(int) {})
	w.keys.Press("talk")
	w.step(1.0/60, f, func(int) {})
	if w.pending != 0 {
		t.Fatalf("F inside the room picks the lead, got %d", w.pending)
	}
}

func TestOfficeCloseup(t *testing.T) {
	w := officeWorld("engineering")
	r, _ := layoutRoom("engineering")
	crews := [12]Crew{}
	for i, id := range officeRooms {
		crews[i].Room = id
	}
	f := Floor{Room: "engineering", Office: true, Crews: &crews, Names: [4]string{"Ken", "Frontend", "Backend"}}
	w.planner().floor = f
	w.focus, w.closeup = 2, 1
	cam := w.camera(16.0 / 9)
	// Seat 2 faces north across the bench, so the eye comes round in front of them.
	seat := r.at(r.Seats[2].Pos)
	if want := seat.Add(frame{yaw: r.Seats[2].Yaw}.turn(vec{X: .34, Y: seatedHead + .77, Z: 1.76})); cam.Pos.Sub(want).Len() > 1e-4 {
		t.Fatalf("seated closeup eye at %v, want %v", cam.Pos, want)
	}
	// The sightline from the eye to the chin passes over the monitor (top 1.14 m, 0.45 m in front of the seat), so the desk never hides the face.
	chin := float32(seatedHead - .16)
	ahead := cam.Pos.Sub(seat)
	fwd := frame{yaw: r.Seats[2].Yaw}.turn(vec{Z: 1})
	if over := chin + (cam.Pos.Y-chin)*.45/(ahead.X*fwd.X+ahead.Z*fwd.Z); over < 1.14 {
		t.Fatalf("the monitor hides the chin: sightline at %.2f m over the monitor", over)
	}
	// The lead presenting at the board is framed standing.
	crews[2].Phase = "planning"
	w.focus = 0
	cam = w.camera(16.0 / 9)
	if flat := cam.Pos.Sub(r.at([2]float32{r.Present[0], r.Present[1]})); cam.Pos.Y < standHead+.1 || math.Hypot(float64(flat.X), float64(flat.Z)) > 1.8 {
		t.Fatalf("standing closeup eye at %v", cam.Pos)
	}
	// Only a desk team presents at the board: a planning meeting keeps its lead seated, as the poses and the chart do.
	m, _ := layoutRoom("meeting")
	w.room = "meeting"
	crews[slices.Index(officeRooms, "meeting")].Phase = "planning"
	w.planner().floor = Floor{Room: "meeting", Office: true, Crews: &crews, Names: [4]string{"Orin", "Product"}}
	if at, _, head := w.cast(0, w.planner().floor); head != seatedHead || at.Sub(m.at(m.Seats[0].Pos)).Len() > 1e-4 {
		t.Fatalf("the meeting lead is framed at %v, head %.2f, not in their chair", at, head)
	}
}

// TestRoomRoute walks from each room's door to every free corner of the room: the route ends at the goal, no leg passes through furniture or a wall, and it is not much longer than the straight line.
func TestRoomRoute(t *testing.T) {
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		from := r.at(r.Inside)
		for x := -r.Half[0] + .4; x < r.Half[0]; x += .5 {
			for z := -r.Half[1] + .4; z < r.Half[1]; z += .5 {
				goal := r.world(vec{X: x, Z: z})
				if blocked(goal) {
					continue
				}
				route := roomRoute(r, from, goal)
				if route == nil {
					// A pocket no walk reaches; officeWalk slides toward it and stops at the furniture.
					continue
				}
				if route[len(route)-1].Sub(goal).Len() > 1e-4 {
					t.Fatalf("%s: route to %v ends at %v", r.ID, goal, route)
				}
				at, length := from, float32(0)
				for _, p := range route {
					for _, b := range officeObstacles {
						if crossesRect([2]float32{at.X, at.Z}, [2]float32{p.X, p.Z}, b, 0) {
							t.Fatalf("%s: leg %v to %v crosses %v", r.ID, at, p, b)
						}
					}
					length += p.Sub(at).Len()
					at = p
				}
				if straight := goal.Sub(from).Len(); length > straight*2.2+1.5 {
					t.Errorf("%s: %.2f m to reach %v, %.2f m away", r.ID, length, goal, straight)
				}
			}
		}
	}
}

// TestOfficeTurnedView taps and walks with the view turned: a tap walks to the floor point under it, and W walks away from the camera.
func TestOfficeTurnedView(t *testing.T) {
	for _, orbit := range []float32{math.Pi / 2, math.Pi, -2.2} {
		w := officeWorld("lobby")
		f := Floor{Room: "lobby", Office: true}
		w.orbit = orbit
		w.snapCamera()
		goal := w.player.Add(vec{X: 1.5, Z: -.8})
		cam := w.camera(1.5)
		pt, _, ok := cam.WorldToScreen(goal, 900, 600)
		if !ok {
			t.Fatalf("orbit %.2f: the goal is off screen", orbit)
		}
		w.tap(pt.X, pt.Y, 900, 600, f)
		if d := w.target.Sub(goal); math.Hypot(float64(d.X), float64(d.Z)) > .02 {
			t.Fatalf("orbit %.2f: a tap at the goal walks to %v, want %v", orbit, w.target, goal)
		}
		w.target = w.player
		from := w.player
		w.keys.Press("w")
		w.step(1.0/60, f, func(int) {})
		w.keys.Release("w")
		away := vec{X: -sin(orbit), Z: -cos(orbit)}
		if d := w.target.Sub(from); math.Abs(float64(d.X-away.X)) > 1e-4 || math.Abs(float64(d.Z-away.Z)) > 1e-4 {
			t.Fatalf("orbit %.2f: W heads %v, want %v", orbit, d, away)
		}
		// Away from perimeter constraints the camera looks ahead along the view.
		w.player = vec{}
		if a := w.planner().aim(w).Sub(w.player); math.Abs(float64(a.X-1.2*away.X)) > 1e-4 || math.Abs(float64(a.Z-1.2*away.Z)) > 1e-4 {
			t.Fatalf("orbit %.2f: the camera aims %v off the player", orbit, a)
		}
	}
}

func TestOfficeOutwardFocus(t *testing.T) {
	w := officeWorld("lobby")
	p := w.planner()
	for _, distance := range []float32{9, 11, 18, 22.5} {
		p.zoom = distance
		for _, turn := range []float32{0, math.Pi / 2, math.Pi, -math.Pi / 2, math.Pi / 4} {
			w.orbit = turn
			back := vec{X: sin(turn), Z: cos(turn)}
			w.player = vec{X: -layout.Bounds.Max[0] * back.X, Z: -layout.Bounds.Max[1] * back.Z}
			if turn == math.Pi/4 {
				w.player = vec{X: layout.Bounds.Min[0], Z: layout.Bounds.Min[1]}
			}
			delta := p.aim(w).Sub(w.player)
			offset := delta.X*back.X + delta.Z*back.Z
			if offset < .12*distance || offset > .22*distance {
				t.Errorf("zoom %.2f turn %.2f: focus %.2f m from wall", distance, turn, offset)
			}
		}
	}
}

// TestOfficeInFrame checks the bottom edge of the screen stays on the floor at every turn of the view.
func TestOfficeInFrame(t *testing.T) {
	b := layout.Bounds
	for _, orbit := range []float32{0, math.Pi / 2, math.Pi, -math.Pi / 2, .7} {
		for _, at := range []vec{{X: b.Max[0], Z: b.Max[1]}, {X: b.Min[0], Z: b.Min[1]}, {}} {
			back := vec{X: sin(orbit), Z: cos(orbit)}
			for _, dist := range []float32{9, 11, 18, 22.5} {
				ahead := dist * viewNear(officePitch)
				focus := inFrame(at, back, dist, officePitch)
				near := focus.Add(back.Scale(ahead))
				for _, p := range []vec{focus, near} {
					if p.X < b.Min[0]-1e-3 || p.X > b.Max[0]+1e-3 || p.Z < b.Min[1]-1e-3 || p.Z > b.Max[1]+1e-3 {
						t.Fatalf("orbit %.2f at %v, %.0f m: %v is off the floor", orbit, at, dist, p)
					}
				}
			}
		}
	}
}

func TestOfficeLookUp(t *testing.T) {
	for _, zoom := range []float32{zoomNear, zoomDefault, zoomFar} {
		w := officeWorld("lobby")
		p := w.planner()
		p.zoom = zoom
		w.snapCamera()
		w.drag(core.PanEvent{Phase: core.GestureBegan})
		w.drag(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{Y: -1000}})
		for _, aspect := range []float32{.8, 1.6, 2} {
			cam := w.officeCamera(aspect)
			if cam.Forward().Y < .3 || cam.Pos.Y < .35 {
				t.Fatalf("zoom %.0f: upward drag gave direction %v at %v", zoom, cam.Forward(), cam.Pos)
			}
		}
		p.pitch = 0
		if y := w.officeCamera(1.6).Forward().Y; math.Abs(float64(y)) > .001 {
			t.Fatalf("level view points vertically by %f", y)
		}
		p.pitch = officePitch
		if p.zoom != zoom || math.Abs(float64(w.officeCamera(1.6).Pos.Sub(p.focus).Len()-w.framingDistance(zoom, 1.6))) > .001 {
			t.Fatal("returning to overhead lost the selected zoom")
		}
	}
}

// TestOfficeDrag checks a drag turns the view all the way round and tilts it within its limits, and a trackpad rotation turns it.
func TestOfficeDrag(t *testing.T) {
	w := officeWorld("lobby")
	p := w.planner()
	pan := func(x, y core.Points) {
		w.drag(core.PanEvent{Phase: core.GestureBegan})
		w.drag(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{X: x, Y: y}})
		w.drag(core.PanEvent{Phase: core.GestureEnded, Translation: core.Point{X: x, Y: y}})
	}
	pan(-dragTurn/4, 0)
	if d := math.Abs(float64(wrap(w.orbit - math.Pi/2))); d > 1e-3 {
		t.Fatalf("a quarter drag to the left turns the view to %.3f, want %.3f", w.orbit, math.Pi/2)
	}
	pan(-dragTurn, 0)
	if d := math.Abs(float64(wrap(w.orbit - math.Pi/2))); d > 1e-3 {
		t.Fatalf("a whole drag round turns the view to %.3f, want it back at %.3f", w.orbit, math.Pi/2)
	}
	pan(0, 1e4)
	if p.pitch != pitchMax {
		t.Fatalf("a long drag down tilts the view to %.2f, want %.2f", p.pitch, pitchMax)
	}
	pan(0, -1e4)
	if p.pitch != pitchMin {
		t.Fatalf("a long drag up tilts the view to %.2f, want %.2f", p.pitch, pitchMin)
	}
	from := w.orbit
	w.rotate(core.GestureEvent{Phase: core.GestureBegan})
	w.rotate(core.GestureEvent{Phase: core.GestureChanged, Value: .5})
	if d := math.Abs(float64(wrap(w.orbit - from - .5))); d > 1e-4 {
		t.Fatalf("a rotation of 0.5 turns the view by %.3f", wrap(w.orbit-from))
	}
	// The overhead framing calculation only applies above the transition to the low follow camera.
	for _, pitch := range []float32{overheadMin, officePitch, pitchMax} {
		if n := viewNear(pitch); n < 0 || n > cos(pitch) {
			t.Fatalf("pitch %.2f: the bottom edge meets the floor %.2f of the distance ahead", pitch, n)
		}
	}
}

func TestRoofInspection(t *testing.T) {
	for _, up := range []bool{false, true} {
		w := officeWorld("lobby")
		w.upper = up
		w.built = buildStudio(t)
		if err := fitStorey(w.built, storey(up), ""); err != nil {
			t.Fatal(err)
		}
		w.keys.Bind("roof", input.Key("r"))
		f := Floor{Office: true, Room: "lobby", Upper: up}
		tick := func() {
			w.step(1.0/60, f, func(int) {})
			w.sceneMode(f)
			w.poseOffice(f, w.camera(1.6))
		}
		tick()
		floor := w.built.Objects["office_floor"]
		for _, name := range []string{"detail_eaveRing", "detail_eaveLift"} {
			n := floor.FindByName(name)
			if n == nil || !n.EffectiveVisible() || n.WorldBounds().Max.Y <= ceilingY {
				t.Fatalf("missing roof edge %s", name)
			}
		}
		initial := w.camera(1.6).Pos
		slab := w.built.Objects["office_ceiling"]
		w.keys.Press("roof")
		tick()
		if !w.roofView || !slab.Visible || w.camera(1.6).Pos.Y < 20 {
			t.Fatal("missing full roof")
		}
		w.keys.Release("roof")
		tick()
		w.keys.Press("roof")
		tick()
		if w.roofView || slab.Visible || w.camera(1.6).Pos.Sub(initial).Len() > .01 {
			t.Fatal("camera not restored")
		}
		w.keys.Release("roof")
		tick()
		w.roofView = true
		w.tap(5, 5, 1280, 800, f)
		if w.roofView || w.travel {
			t.Fatal("roof click reached office")
		}
	}
}

func TestOfficeFollowSightline(t *testing.T) {
	for _, upper := range []bool{false, true} {
		w := officeWorld("lobby")
		w.upper = upper
		p := w.planner()
		p.pitch, p.dist, p.zoom = .13, zoomFar, zoomFar
		w.orbit = math.Pi
		r, _ := w.storey().room("lobby")
		w.player = r.frame().origin.Add(vec{Z: 1.6})
		eye := w.officeCamera(1.6).Pos
		if eye.Z < r.Center[1]-2.4 || eye.Y >= ceilingY || p.zoom != zoomFar {
			t.Fatalf("camera crossed lobby wall on upper=%v: %v", upper, eye)
		}
		w.orbit = 0
		if w.officeCamera(1.6).Pos.Z < w.player.Z+2 {
			t.Fatal("camera failed to extend into open aisle")
		}
	}
}

func TestJumpArc(t *testing.T) {
	for _, hz := range []int{30, 60, 120} {
		w := officeWorld("lobby")
		f := Floor{Room: "lobby", Office: true, FirstPerson: true, Jump: 1}
		var peak float32
		for i := 0; i < hz; i++ {
			if i == hz/4 {
				f.Jump++
			}
			w.step(1/float32(hz), f, func(int) {})
			peak = max(peak, w.height)
			if dy := absf(w.officeCamera(1.6).Pos.Y - standHead); dy > .10 {
				t.Fatalf("%d Hz: head displacement %.3f", hz, dy)
			}
			if i >= hz*6/10 && w.height != 0 {
				t.Fatal("jump retriggered in flight")
			}
		}
		if peak < .25 || peak > .30 {
			t.Fatalf("%d Hz: peak %.3f", hz, peak)
		}
	}
}

func TestJumpPose(t *testing.T) {
	w := officeWorld("lobby")
	base := upright(0, 0, .022, 1)
	sample := func(dt float32) stance {
		w.advanceJump(dt, true)
		return w.jumpPose(base)
	}
	load := sample(.065)
	apex := sample(.275)
	contact := sample(.24)
	land := sample(.07)
	if load.pos.Y >= base.pos.Y || apex.pos.Y < .26 || land.pos.Y >= contact.pos.Y || land.joints[jBootL][0] <= contact.joints[jBootL][0] {
		t.Fatal("missing preload, tuck or landing compression")
	}
	if sample(.15) != base {
		t.Fatal("jump did not return to the original stance")
	}
}
