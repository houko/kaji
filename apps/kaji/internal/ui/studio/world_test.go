package studio

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
)

func TestSkyportCast(t *testing.T) {
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), embeddedOfficeAssets())
	if err != nil {
		t.Fatal(err)
	}
	shadeCast(scene, campusCast)
	textures, shaded, skinned, capes := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	faces := map[string]int{}
	for _, d := range scene.Drawables {
		if d.Skin != nil {
			skinned[d.Object] = true
		}
		for _, p := range d.Parts {
			m := p.Material
			if d.Skin != nil && m.BaseColorTexture != nil {
				// rig.py exports a skinned character's face unlit, like the rigid characters' painted faces. The rest of its texture, the double-sided cape included, is cel shaded and outlined unless it is staff.
				switch {
				case m.Unlit:
					faces[d.Object]++
				case m.Shading != scenemodel.MaterialToon || m.HasOutline() == strings.HasPrefix(d.Object, "staff_"):
					t.Errorf("%s: skinned body texture: shading %v, outline %v", d.Object, m.Shading, m.HasOutline())
				case m.DoubleSided:
					capes[d.Object] = true
				}
				textures[d.Object] = true
			}
			if m.BaseColorTexture != nil && m.Unlit {
				textures[d.Object] = true
				if d.Object == "garden" && (m.AlphaMode != render3d.AlphaMask || !m.DoubleSided) {
					t.Error("canopy must have a cutout silhouette on both sides")
				}
			}
			if m.Shading == scenemodel.MaterialToon && m.HasOutline() {
				shaded[d.Object] = true
			}
		}
	}
	if !textures["garden"] {
		t.Fatal("missing cherry blossom texture")
	}
	if !textures["horizon"] {
		t.Fatal("missing sky panorama")
	}
	// Every character is a rig.py character: one textured mesh skinned to the same joint names the rigid cast.py characters used. cast.py would quietly rebuild a rigid one if its GLB went missing.
	for _, id := range []string{"ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3"} {
		if !skinned[id] {
			t.Errorf("%s: missing skin", id)
		}
		if faces[id] != 1 || !capes[id] {
			t.Errorf("%s: %d unlit face parts, double-sided cape %v; rig.py exports one of each", id, faces[id], capes[id])
		}
	}
	for _, id := range []string{"ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3"} {
		if !shaded[id] || !textures[id] {
			t.Errorf("%s: missing cel material or texture", id)
		}
		root := scene.Objects[id]
		for _, joint := range []string{"head", "mantle", "armL", "armR", "cuffL", "cuffR", "legL", "legR", "bootL", "bootR", "sashL", "sashR"} {
			if root.FindByName(joint) == nil {
				t.Errorf("%s: missing %s", id, joint)
			}
		}
	}
	w := world{built: scene}
	w.enter("plaza")
	pet := scene.Objects["spirit"]
	if pet.FindByName("wingL") == nil || pet.FindByName("wingR") == nil {
		t.Fatal("missing articulated wings")
	}
	w.pose(Floor{Room: "plaza", Spirit: true, Names: [4]string{"Mira", "Ken", "Luna"}})
	if !pet.Visible {
		t.Fatal("the companion must follow the player")
	}
	if !scene.Objects["mira"].Visible || !scene.Objects["ken"].Visible || !scene.Objects["luna"].Visible || scene.Objects["hire1"].Visible || scene.Objects["hire2"].Visible {
		t.Fatal("plaza labels must match the three guides")
	}
	w.focus, w.closeup = 1, 1
	w.pose(Floor{Room: "plaza", Spirit: true, Closeup: true, Names: [4]string{"Mira", "Ken", "Luna"}})
	if pet.Visible {
		t.Fatal("the companion obscures the dialogue")
	}
	if !scene.Objects["ken"].Visible || scene.Objects["mira"].Visible || scene.Objects["ceo"].Visible || scene.Objects["shade1"].Visible {
		t.Fatal("the dialogue must isolate the speaker and their shadow")
	}
	w.closeup = 0
	w.pose(Floor{Room: "archive", Names: [4]string{"Ken", "one", "two", "three"}})
	if scene.Objects["mira"].Visible || !scene.Objects["ken"].Visible || scene.Objects["luna"].Visible || !scene.Objects["hire1"].Visible || !scene.Objects["hire2"].Visible || !scene.Objects["hire3"].Visible {
		t.Fatal("changing districts left the wrong cast on stage")
	}
}

func TestOfficeLayout(t *testing.T) {
	// Campus districts keep the original terrace coordinates.
	w := world{keys: input.NewActions()}
	w.enter("archive")
	if w.player != (vec{X: -.6, Z: 3}) || w.spot(0) != positions[0] || w.orbit != 0 {
		t.Fatalf("campus stage moved: %v %v %v", w.player, w.spot(0), w.orbit)
	}
	for _, id := range officeRooms {
		r, _ := layoutRoom(id)
		in := func(p [2]float32) bool {
			return p[0] > -r.Half[0] && p[0] < r.Half[0] && p[1] > -r.Half[1] && p[1] < r.Half[1]
		}
		for i, s := range r.Seats {
			if !in(s.Pos) || !in(s.Approach) {
				t.Errorf("%s: seat %d or its approach lies outside the room", id, i)
			}
			if blocked(r.at(s.Approach)) && !waitingSofa(id, i) {
				t.Errorf("%s: the CEO cannot stand at seat %d's approach %v", id, i, s.Approach)
			}
		}
		if blocked(r.at(r.Inside)) || blocked(r.at(r.Doorway)) {
			t.Errorf("%s: the inside or doorway point is blocked", id)
		}
		if roomAt(r.at(r.Inside)) != id || roomAt(r.at(r.Doorway)) != "" {
			t.Errorf("%s: inside belongs to %q, doorway to %q", id, roomAt(r.at(r.Inside)), roomAt(r.at(r.Doorway)))
		}
	}
	// Reception is where the CEO starts, by the entrance in the middle of the south side, facing north.
	w = world{keys: input.NewActions(), office: true}
	w.enter("lobby")
	if w.player.Sub(vec{X: -1.4, Z: 11.8}).Len() > 1e-4 || w.yaw != math.Pi {
		t.Fatalf("the CEO must start inside reception facing north: %v %v", w.player, w.yaw)
	}
	// Every door is reachable from reception along the corridors.
	lobby := layout.Graph.Doors["lobby"]
	for id, door := range layout.Graph.Doors {
		if path := corridorPath(lobby, door); len(path) == 0 || path[0] != lobby || path[len(path)-1] != door {
			t.Errorf("no corridor from reception to %s: %v", id, path)
		}
	}
	// A trip from any room to any room ends inside the target, and no leg cuts through a wall or furniture.
	for _, a := range officeRooms {
		for _, b := range officeRooms {
			w = world{keys: input.NewActions(), office: true}
			w.enter(a)
			w.visit(b)
			r, _ := layoutRoom(b)
			route := w.planner().route
			if len(route) == 0 || route[len(route)-1].Sub(r.at(r.Inside)).Len() > 1e-4 || !w.travel {
				t.Fatalf("%s to %s: route %v", a, b, route)
			}
			at := w.player
			for _, pt := range route {
				if wall, ok := crossesObstacle(at, pt); ok {
					t.Fatalf("%s to %s: leg %v to %v crosses %v", a, b, at, pt, wall)
				}
				at = pt
			}
		}
	}
	// Following a tab, the CEO walks to security at speed 8 without passing for another room on the way.
	var arrived []string
	f := Floor{Room: "security", Office: true}
	w = *officeWorld("launch")
	w.arrive = func(room string) { arrived = append(arrived, room); f.Room = room }
	sec, _ := layoutRoom("security")
	frames := 0
	for ; frames < 1200 && (frames == 0 || w.travel); frames++ {
		w.step(1.0/60, f, func(int) {})
	}
	if w.travel || w.player.Sub(sec.at(sec.Inside)).Len() > .01 || len(arrived) != 0 || w.room != "security" {
		t.Fatalf("the trip to security did not finish inside it: %v %v %v", w.player, arrived, w.room)
	}
	launch, _ := layoutRoom("launch")
	if crow := launch.at(launch.Inside).Sub(sec.at(sec.Inside)).Len(); float32(frames) < 60*crow/8 {
		t.Fatalf("the trip took %d frames, faster than covering the %.1f m between the rooms at speed 8", frames, crow)
	}
	// A movement key cancels a trip.
	f.Room = "lounge"
	w.step(1.0/60, f, func(int) {})
	w.keys.Press("a")
	w.step(1.0/60, f, func(int) {})
	w.keys.Release("a")
	if w.travel || w.planner().route != nil {
		t.Fatal("a movement key must cancel the trip")
	}
	// A closed room's glass wall stops the CEO.
	fs := Floor{Room: "security", Office: true}
	ws := *officeWorld("security")
	sec, _ = layoutRoom("security")
	ws.player = sec.at([2]float32{-sec.Half[0] + .4, .6})
	ws.target = ws.player
	for i := 0; i < 240; i++ {
		ws.keys.Press("a")
		ws.step(1.0/60, fs, func(int) {})
	}
	if l := sec.local(ws.player); l.X < -sec.Half[0]+.12 || l.X > -sec.Half[0]+.4 {
		t.Fatalf("the glass wall must stop the CEO, who is at %v", l)
	}
	// An open zone has no side wall: walking west leaves it for the corridor.
	f = Floor{Room: "data", Office: true}
	w = *officeWorld("data")
	w.arrive = func(room string) { arrived = append(arrived, room); f.Room = room }
	data, _ := layoutRoom("data")
	w.player = data.at([2]float32{-2.5, .6})
	w.target = w.player
	for i := 0; i < 60; i++ {
		w.keys.Press("a")
		w.step(1.0/60, f, func(int) {})
	}
	w.keys.Release("a")
	if l := data.local(w.player); l.X > -3.2 {
		t.Fatalf("an open zone must let the CEO walk out sideways, who is at %v", l)
	}
	// A trip on foot from the northwest to the southeast corner keeps its old room until entry.
	arrived = nil
	w.player = data.at(data.Inside)
	w.target = data.at(data.Doorway)
	for i := 0; i < 240 && (i == 0 || w.walking); i++ {
		w.step(1.0/60, f, func(int) {})
	}
	if w.room != "data" || roomAt(w.player) != "" {
		t.Fatalf("the corridor must keep the last room: %s at %v", w.room, w.player)
	}
	mkt, _ := layoutRoom("marketing")
	w.routeTo(mkt, mkt.at(mkt.Inside))
	distance := float32(0)
	at := w.player
	for _, pt := range w.planner().route {
		distance += pt.Sub(at).Len()
		at = pt
	}
	framesForRoute := int(distance*60/3.65) + len(w.planner().route) + 3
	for i := 0; i < framesForRoute && (i == 0 || w.walking); i++ {
		w.step(1.0/60, f, func(int) {})
	}
	if w.room != "marketing" || len(arrived) != 1 || arrived[0] != "marketing" {
		t.Fatalf("walking into marketing did not select it: %s %v", w.room, arrived)
	}
	// The camera stays above the building at 55° across the zoom range and every turn of the view.
	for _, distance := range []float32{9, 11, 18, 29.5, 41, 53, zoomFar} {
		for tilt := float32(-math.Pi); tilt <= math.Pi; tilt += .1 {
			w.planner().zoom, w.orbit = distance, tilt
			w.snapCamera()
			cam := w.camera(16.0 / 9)
			focus := w.planner().focus
			d := cam.Pos.Sub(focus)
			pitch := math.Atan2(float64(d.Y), math.Hypot(float64(d.X), float64(d.Z)))
			if cam.Pos.Y < 8 || math.Abs(pitch-officePitch) > 1e-4 || math.Abs(float64(d.Len()-w.zoomDistance())) > 1e-3 {
				t.Fatalf("zoom %.2f tilt %.2f: eye %v pitch %.4f", distance, tilt, cam.Pos, pitch)
			}
		}
	}
}

// crossesObstacle reports the first wall or furniture rectangle the segment from a to b passes through.
func crossesObstacle(a, b vec) (rect, bool) {
	for _, r := range officeObstacles {
		lo, hi := float32(0), float32(1)
		ok := true
		for axis, d := range [2][2]float32{{a.X, b.X - a.X}, {a.Z, b.Z - a.Z}} {
			if d[1] == 0 {
				if d[0] <= r.Min[axis] || d[0] >= r.Max[axis] {
					ok = false
				}
				continue
			}
			t0, t1 := (r.Min[axis]-d[0])/d[1], (r.Max[axis]-d[0])/d[1]
			if t0 > t1 {
				t0, t1 = t1, t0
			}
			lo, hi = max(lo, t0), min(hi, t1)
		}
		if ok && lo < hi {
			return r, true
		}
	}
	return rect{}, false
}

// waitingSofa is one of reception's waiting sofa seats. These seats are not assigned to employees.
func waitingSofa(room string, seat int) bool { return room == "lobby" && seat > 0 }

// TestSignTap walks into a room whose sign is tapped: the CEO follows the corridors, the room becomes current only on entering it, through arrive, and a tap beside the sign walks on the floor instead.
func TestSignTap(t *testing.T) {
	crews := fullCrews()
	f := Floor{Office: true, Room: "data", Crews: &crews}
	var arrived []string
	w := officeWorld("data")
	w.arrive = func(room string) { arrived = append(arrived, room); f.Room = room }
	w.signs = []signHit{{room: "security", x0: 100, y0: 200, x1: 260, y1: 230}}
	w.tap(180, 215, 1280, 720, f)
	sec, _ := layoutRoom("security")
	if w.target.Sub(sec.at(sec.Inside)).Len() > 1e-4 || len(w.planner().route) == 0 {
		t.Fatalf("a sign tap must route to the security room's inside point, target %v route %v", w.target, w.planner().route)
	}
	if w.room != "security" || !w.travel || len(arrived) != 1 {
		t.Fatalf("the room must be selected immediately while walking, room %s travel %v", w.room, w.travel)
	}
	for i := 0; i < 900 && (i == 0 || w.walking); i++ {
		w.step(1.0/60, f, func(int) {})
	}
	if w.room != "security" || len(arrived) != 1 || arrived[0] != "security" {
		t.Fatalf("walking in through the sign did not select security: %s %v", w.room, arrived)
	}
	if w.player.Sub(sec.at(sec.Inside)).Len() > .05 {
		t.Fatalf("the CEO stopped at %v, short of the security room", w.player)
	}
	// Off the sign, the tap falls through to the floor and no corridor route is planned.
	w.signs = []signHit{{room: "lobby", x0: 100, y0: 200, x1: 260, y1: 230}}
	w.tap(640, 500, 1280, 720, f)
	if len(w.planner().route) != 0 {
		t.Fatalf("a floor tap planned a corridor route %v", w.planner().route)
	}
}

func TestPromenade(t *testing.T) {
	for _, start := range promenade {
		for _, dir := range []int{-1, 1} {
			f := Floor{Room: start, Explore: true, Active: -1}
			arrivals := 0
			w := world{keys: input.NewActions(), arrive: func(room string) { f.Room = room; arrivals++ }}
			w.enter(start)
			finish := CampusNeighbor(start, dir)
			f.Walk = dir
			for i := 0; i < 260; i++ {
				before := w.player.X + float32(campusIndex(w.room))*campusPitch
				w.step(1.0/30, f, func(int) { t.Fatal("unexpected interaction") })
				after := w.player.X + float32(campusIndex(w.room))*campusPitch
				if absf(after-before) > .29 {
					t.Fatalf("teleport at %s: %.2f to %.2f", start, before, after)
				}
			}
			if finish == "" {
				if arrivals != 0 || w.player != w.doorway() {
					t.Fatal("left the end of the campus")
				}
				continue
			}
			if w.room != finish || f.Room != finish || arrivals != 1 || w.player.Sub(w.doorway()).Len() > .02 || w.travel {
				t.Fatalf("walk from %s to %s ended at %s %v (%d arrivals)", start, finish, w.room, w.player, arrivals)
			}
			if w.spot(0) != positions[0] {
				t.Fatal("displaced guide")
			}
			w.player = starPosition(f.Room)
			f.Star = true
			picked := false
			w.step(.01, f, func(action int) { picked = action == PickStar })
			if !picked {
				t.Fatalf("missing star in %s", finish)
			}
		}
	}
}

func TestPromenadeFreeMovement(t *testing.T) {
	f := Floor{Room: "plaza", Explore: true}
	w := world{keys: input.NewActions(), arrive: func(room string) { f.Room = room }}
	w.enter(f.Room)
	w.target = vec{X: 28, Z: 13}
	for range 330 {
		w.step(.033, f, func(int) {})
	}
	if f.Room != "guild" || w.player.Z != campusBack || absf(w.player.X-(28-campusPitch)) > .02 {
		t.Fatalf("clipped at the old boundary: %s %v", w.room, w.player)
	}
	f.Walk = 1
	w.step(.02, f, func(int) {})
	f.Menu = true
	before := w.player
	w.step(.1, f, func(int) {})
	if w.player != before || w.travel {
		t.Fatal("opening the atlas skipped a crossing")
	}
	f.Menu = false
	f.Room = "archive"
	w.step(.02, f, func(int) {})
	if w.room != f.Room || w.player != w.doorway() {
		t.Fatal("atlas arrival drifted")
	}
}

func TestPromenadeAssembly(t *testing.T) {
	scene, err := prepareStage(false, staffCapacity{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if scene.Environment.Ambient.Intensity < .3 || scene.Environment.IBLIntensity < 1 {
		t.Fatal("missing daylight on the campus side of the crossing")
	}
	for _, d := range scene.Drawables {
		if d.Object == "horizon" || d.Object == "bay" || d.Object == "garden" {
			t.Fatalf("island mesh %s still present", d.Object)
		}
	}
	street := scene.Objects["waterfront"]
	if street == nil || street.FindByName("venue_0") == nil || street.FindByName("wheel") == nil {
		t.Fatal("missing street at the gate")
	}
	for _, name := range []string{"viaduct", "train"} {
		if n := street.FindByName(name); n != nil && n.Visible {
			t.Errorf("%s visible above Star Gate", name)
		}
	}
	for model, perSquare := range map[string]int{"terrace": 1, "garden_seat": 4, "zelkova": 4} {
		var shared []scenemodel.Part
		count := map[string]int{}
		for _, draw := range scene.Drawables {
			if draw.Node.Name != model || campusIndex(draw.Object) < 0 {
				continue
			}
			if len(draw.Parts) == 0 {
				t.Fatalf("empty %s in %s", model, draw.Object)
			}
			if shared == nil {
				shared = draw.Parts
			}
			if len(draw.Parts) != len(shared) {
				t.Fatalf("%s has different surfaces in %s", model, draw.Object)
			}
			for i, part := range draw.Parts {
				if part.MeshID != shared[i].MeshID || part.MaterialID != shared[i].MaterialID {
					t.Fatalf("%s in %s duplicates surface %d", model, draw.Object, i)
				}
			}
			count[draw.Object]++
		}
		for _, id := range promenade {
			if count[id] != perSquare {
				t.Errorf("%s has %d instances of %s, want %d", id, count[id], model, perSquare)
			}
		}
	}
	w := world{built: scene}
	for i, id := range promenade {
		w.enter(id)
		w.pose(Floor{Room: id, Explore: true})
		if scene.Objects["bay"].Visible || !street.Visible || street.Local.Pos != (vec{X: float32(campusIndex("plaza")-i) * campusPitch, Z: -streetDepth}) {
			t.Fatalf("street drift at %s: %v", id, street.Local.Pos)
		}
		for j := max(0, i-1); j <= min(i+1, len(promenade)-1); j++ {
			root := scene.Objects[promenade[j]]
			if !root.Visible || root.Local.Pos.X != float32(j-i)*campusPitch || root.FindByName("detail_walk_"+promenade[j]) == nil {
				t.Fatalf("%s has a gap toward %s", id, promenade[j])
			}
		}
	}
}

func TestCampusStreetCrossings(t *testing.T) {
	for _, tc := range []struct{ gate, event int }{{1, EnterStreet}, {-1, EnterOffice}} {
		f := Floor{Room: "plaza", Explore: true, Gate: tc.gate}
		w := world{keys: input.NewActions()}
		w.enter(f.Room)
		w.player.X = -8
		var events []int
		w.toStreet = func(city.Crossing) { events = append(events, EnterStreet) }
		for range 180 {
			w.step(1.0/60, f, func(event int) { events = append(events, event) })
			if w.player.Z < campusFront && absf(w.player.X) > 2.4 || w.player.Z > campusBack && absf(w.player.X) > 1.6 {
				t.Fatal("walked through a planter", w.player)
			}
		}
		if len(events) != 1 || events[0] != tc.event {
			t.Fatalf("requested %d got %v at %v", tc.gate, events, w.player)
		}
	}
}

func TestHeadquartersExit(t *testing.T) {
	w := officeWorld("lobby")
	f := Floor{Room: "lobby", Office: true, Explore: true, Walk: 1}
	exited := false
	w.arrive = func(id string) { f.Room = id }
	for range 600 {
		w.step(1.0/60, f, func(event int) { exited = event == LeaveOffice })
		if exited {
			break
		}
	}
	if !exited || !onTerrace(w.player) {
		t.Fatalf("missed exit at %v, want %v", w.player, officeExit())
	}
}

func TestScenePace(t *testing.T) {
	const dt = float32(1) / liveRate
	f := Floor{Office: true, Room: "lobby"}
	w := &world{office: true, keys: input.NewActions(), pending: -1}
	w.enter("lobby")
	w.target = w.player
	run := func(n int) (rate int) {
		for range n {
			w.step(dt, f, func(int) {})
			rate = w.pace(dt, f)
		}
		return rate
	}
	if got := run(600); got != restRate {
		t.Fatalf("an office at rest runs at %d, want %d", got, restRate)
	}
	w.turn(.02)
	if got := run(1); got != liveRate {
		t.Fatalf("a turning camera runs at %d, want %d", got, liveRate)
	}
	if got := run(600); got != restRate {
		t.Fatalf("the camera stopped and the office runs at %d, want %d", got, restRate)
	}
	w.advanceJump(dt, true)
	if got := run(3); got != liveRate {
		t.Fatalf("a jump runs at %d, want %d", got, liveRate)
	}
	run(600)
	f.Lift = 1
	if got := w.pace(dt, f); got != liveRate {
		t.Fatalf("a lift ride runs at %d, want %d", got, liveRate)
	}
}

// TestPortraitComesToRest counts what the portrait beside a page draws on a display that keeps running at 120 Hz, as it does while anything in the window moves.
func TestPortraitComesToRest(t *testing.T) {
	const dt = float32(1) / restRate
	f := Floor{Room: "plaza", Portrait: true}
	w := &world{keys: input.NewActions(), pending: -1}
	w.enter(f.Room)
	w.target = w.player
	painted := false
	drawn := func(seconds int) (n int) {
		for i := range seconds * 120 {
			if i%(120/restRate) == 0 && !(painted && w.quiet >= portraitLive) {
				w.step(dt, f, func(int) {})
				w.pace(dt, f)
				w.settle(dt, f)
				w.steps++
			}
			if w.due(painted) {
				n++
			}
			painted = true
		}
		return n
	}
	if got, most := drawn(10), 5*restRate; got == 0 || got > most {
		t.Errorf("the portrait drew %d frames in its first 10 seconds, want at most %d", got, most)
	}
	if got := drawn(60); got != 0 {
		t.Errorf("a portrait at rest drew %d frames in a minute", got)
	}
	// Its people changed.
	w.quiet = 0
	if got, most := drawn(10), 3*restRate; got == 0 || got > most {
		t.Errorf("the portrait drew %d frames after a change, want at most %d", got, most)
	}
	// The drawable was made anew.
	painted = false
	if got := drawn(10); got != 1 {
		t.Errorf("a new drawable got %d frames, want 1", got)
	}
}
