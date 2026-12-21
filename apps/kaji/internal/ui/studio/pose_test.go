package studio

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func buildStudio(t *testing.T) *scenemodel.Built        { t.Helper(); return buildCast(t, false) }
func buildUniformStudio(t *testing.T) *scenemodel.Built { t.Helper(); return buildCast(t, true) }
func buildCast(t *testing.T, uniforms bool) *scenemodel.Built {
	t.Helper()
	data, err := assets.ReadFile("office.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if uniforms {
		applyUniforms(doc)
	}
	scene, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatal(err)
	}
	return scene
}

// fullCrews seats four people in every office room.
func fullCrews() [12]Crew {
	var crews [12]Crew
	for i, id := range officeRooms {
		c := Crew{Room: id, Active: -1}
		for n := range 4 {
			c.Names[n] = fmt.Sprintf("%s-%d", id, n)
			c.Keys[n] = fmt.Sprintf("key-%s-%d", id, n)
		}
		if id == "lobby" {
			c = Crew{Room: id, Names: [4]string{"Reception"}, Active: -1, Phase: "reception"}
		}
		crews[i] = c
	}
	return crews
}

func TestCrewModels(t *testing.T) {
	for i := range 300 {
		bot := fmt.Sprint("bot-", i)
		lead := Crew{Room: "product", Names: [4]string{bot, "a", "b", "c"}, Keys: [4]string{"id-" + bot, "h1", "h2", "h3"}}
		models := crewModels(lead)
		if models != crewModels(lead) {
			t.Fatal("crewModels is not deterministic")
		}
		// The same bot looks the same leading another room or resting in the lounge, and keeps its look when its key changes (a demo lead becoming a real bot after the first commission).
		other := crewModels(Crew{Room: "ops", Names: [4]string{bot}})
		rest := crewModels(Crew{Room: "lounge", Phase: "rest", Names: [4]string{bot, "x"}, Keys: [4]string{"another-id", "other"}})
		if models[0] != other[0] || models[0] != rest[0] {
			t.Fatalf("%s: %s leading product, %s leading ops, %s resting", bot, models[0], other[0], rest[0])
		}
		seen := map[string]bool{}
		for n, m := range models {
			if m == "" || seen[m] || modelIndex(m) < 0 {
				t.Fatalf("%s: seat %d got %q in %v", bot, n, m, models)
			}
			seen[m] = true
		}
		// Hires take the unused models in hire order.
		want := slices.DeleteFunc(slices.Clone(hireModels[:]), func(m string) bool { return m == models[0] })[:3]
		if !slices.Equal(models[1:], want) {
			t.Fatalf("%s: hires %v, want %v", bot, models[1:], want)
		}
		lounge := crewModels(Crew{Room: "lounge", Phase: "rest", Names: [4]string{bot, bot + "1", bot + "2", bot + "3"}})
		if lounge[0] == lounge[1] || lounge[0] == lounge[2] || lounge[0] == lounge[3] || lounge[1] == lounge[2] || lounge[1] == lounge[3] || lounge[2] == lounge[3] {
			t.Fatalf("lounge repeats a model: %v", lounge)
		}
	}
	if m := crewModels(Crew{Room: "lobby", Phase: "reception", Names: [4]string{"Reception"}}); m != [4]string{"mira"} {
		t.Fatalf("the receptionist is %v", m)
	}
	if m := crewModels(Crew{Room: "product", Names: [4]string{"", "hire"}}); m != [4]string{"", "scout"} {
		t.Fatalf("an empty lead seat must stay empty: %v", m)
	}
}

func TestAllocateStaff(t *testing.T) {
	crews := fullCrews()
	crews[slices.Index(officeRooms, "lounge")].NeedsYou = true
	engineering, _ := layoutRoom("engineering")
	player := engineering.at(engineering.Inside)
	slots := allocateStaff(crews[:], "engineering", [4]bool{true, true, true, true}, player, staffLimit)
	if len(slots) > staffLimit || len(slots) == 0 {
		t.Fatalf("%d slots for a limit of %d", len(slots), staffLimit)
	}
	used := map[[2]int]bool{}
	for _, s := range slots {
		c := crews[s.crew]
		if c.Room == "engineering" {
			t.Fatal("the current room must use the outlined cast")
		}
		if used[[2]int{s.model, s.n}] || s.n >= staffPerModel {
			t.Fatalf("instance %s is handed out twice", staffID(staffModels[s.model], s.n))
		}
		used[[2]int{s.model, s.n}] = true
		if crewModels(c)[s.seat] != staffModels[s.model] {
			t.Fatalf("%s seat %d drawn as %s", c.Room, s.seat, staffModels[s.model])
		}
	}
	if crews[slots[0].crew].Room != "lounge" {
		t.Fatalf("a room that needs the CEO comes first, not %s", crews[slots[0].crew].Room)
	}
	// Every zoom level, including the full overview, draws everyone on a full floor outside the current room: ten rooms of four plus the receptionist.
	if staffLimit > len(staffModels)*staffPerModel {
		t.Fatal("the staff limit exceeds the pool")
	}
	if n := len(slots); n != 41 {
		t.Fatalf("a full floor draws %d of 41 people", n)
	}
}

// TestStaffPoolSameModel seats one person of the same model in each of the eleven rooms around the CEO, the limit of the default pool: every seat must still be drawn.
func TestStaffPoolSameModel(t *testing.T) {
	// A lounge bot whose name hashes to scout, the first hire model.
	var rester string
	for i := 0; rester == ""; i++ {
		if name := fmt.Sprint("rest-", i); crewModels(Crew{Room: "lounge", Phase: "rest", Names: [4]string{name}})[0] == "scout" {
			rester = name
		}
	}
	var crews [12]Crew
	for i, id := range officeRooms {
		c := Crew{Room: id, Active: -1}
		switch id {
		case "lobby":
			c.Names[0], c.Phase = "Reception", "reception"
		case "lounge":
			c.Names[0], c.Phase = rester, "rest"
		default:
			// A room whose lead seat is empty gives its one hire the first hire model.
			c.Names[1] = "hire"
		}
		crews[i] = c
	}
	slots := allocateStaff(crews[:], "lobby", [4]bool{true, true, true, true}, vec{X: 0, Z: 10.2}, staffLimit)
	if len(slots) != len(officeRooms)-1 {
		t.Fatalf("%d of %d seats drawn", len(slots), len(officeRooms)-1)
	}
	for _, s := range slots {
		if staffModels[s.model] != "scout" {
			t.Fatalf("%s seat %d drawn as %s", crews[s.crew].Room, s.seat, staffModels[s.model])
		}
	}
}

// handTip is the middle of the hand in a cuff joint's frame (cast.py: the forearm pivots at y 1.156, the hand reaches y 0.77).
var handTip = vec{Y: -.35, Z: .08}

func worldPoint(n *scene3d.Node, local vec) vec { return n.WorldMatrix().TransformPoint(local) }

func TestOfficeTravelCadence(t *testing.T) {
	w := world{office: true, travel: true, keys: input.NewActions(), player: vec{X: -6.7, Z: -4}, target: vec{X: -6.7, Z: 6}}
	w.planner().route = []vec{w.target}
	for range 60 {
		if !w.officeWalk(1.0 / 60) {
			t.Fatal("travel ended early")
		}
	}
	if steps := w.gait / math.Pi; steps < 2.2 || steps > 3.6 || absf(w.player.Z-4) > .001 {
		t.Errorf("fast travel %.2f steps/s at z=%.3f", steps, w.player.Z)
	}
}

func TestStepContact(t *testing.T) {
	scene := buildUniformStudio(t)
	c := &crowd{rigs: map[*scene3d.Node]*rig{}}
	for _, id := range []string{"ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3"} {
		g := c.rig(scene.Objects[id])
		for _, speed := range []float32{breakPace, errandPace, travelPace} {
			for i := range 120 {
				p := walkingPose(float32(i)*math.Pi/60, speed)
				g.apply(p)
				for side := range 2 {
					foot := g.joints[jShoeL+side]
					if foot == nil {
						t.Fatalf("%s: missing ankle", id)
					}
					toe := worldPoint(foot, vec{Y: -.096, Z: .184})
					heel := worldPoint(foot, vec{Y: -.096, Z: -.072})
					y := min(toe.Y, heel.Y)
					phase := (i + 60*side) % 120
					if y < -.008 || phase < 60 && y > .012 || phase == 90 && y < .083 {
						t.Fatalf("%s speed %.2f phase %d: sole at %.3f", id, speed, phase, y)
					}
					if phase == 15 && p.joints[jArmL+side][0] <= 0 {
						t.Fatalf("%s: arm follows the leading foot", id)
					}
				}
			}
		}
	}
}

func TestUniformSeatedPose(t *testing.T) {
	scene := buildUniformStudio(t)
	c := &crowd{rigs: map[*scene3d.Node]*rig{}}
	for _, m := range staffModels {
		g := c.rig(scene.Objects[castModels[m]])
		for j, n := range g.joints {
			if n == nil {
				t.Fatalf("%s: missing %s", m, jointNames[j])
			}
		}
		g.apply(seated(m, 0, 1, true))
		hip := worldPoint(g.joints[jLegL], vec{}).Y
		// The hip joint sits one thigh radius above the cushion. Soles must meet the floor on both sides.
		if bottom := hip - .092; absf(bottom-.45) > .015 {
			t.Errorf("%s: seat contact at %.3f", m, bottom)
		}
		for _, boot := range []int{jBootL, jBootR} {
			sole := worldPoint(g.joints[boot], vec{Y: -.51, Z: .04})
			if absf(sole.Y) > .025 {
				t.Errorf("%s: seated sole at %.3f", m, sole.Y)
			}
		}
		// Typing: both hands over the desk (0.3 to 1.0 m in front of the seat) at desk height, tapping no more than 6 cm.
		lo, hi := vec{X: 9, Y: 9, Z: 9}, vec{X: -9, Y: -9, Z: -9}
		for k := range 120 {
			st := seated(m, 0, 1, true)
			typing(&st, m, float32(k)/120, true)
			g.apply(st)
			for _, j := range []int{jCuffL, jCuffR} {
				p := worldPoint(g.joints[j], handTip)
				if p.Y < .70 || p.Y > .80 || p.Z < .3 || p.Z > 1 {
					t.Fatalf("%s: typing hand at %v", m, p)
				}
				if j == jCuffL {
					lo = vec{X: min(lo.X, p.X), Y: min(lo.Y, p.Y), Z: min(lo.Z, p.Z)}
					hi = vec{X: max(hi.X, p.X), Y: max(hi.Y, p.Y), Z: max(hi.Z, p.Z)}
				}
			}
		}
		if d := hi.Sub(lo).Len(); d > .06 || d < .005 {
			t.Errorf("%s: keystrokes move the hand %.3f m", m, d)
		}
	}
}

func TestOfficeContactAndExpression(t *testing.T) {
	for k := range 120 {
		now := float32(k) / 30
		if h := upright(now, 0, 0, 1).pos.Y; h < 0 || h > .012 {
			t.Fatalf("standing root floats %.3f above floor", h)
		}
		for _, phase := range []string{"building", "idle", "review", "stopped"} {
			weights := facialPose(Crew{Phase: phase}, 2, now)
			if phase != "stopped" && weights[2] < .1 || phase == "stopped" && (weights[2] > 0 || weights[3] < .6) {
				t.Fatalf("%s: expression %v", phase, weights)
			}
			if weights[1] != 0 {
				t.Fatalf("a listener is speaking: %v", weights)
			}
		}
	}
}

func TestOfficeMantleAndGreeting(t *testing.T) {
	scene := buildUniformStudio(t)
	c := &crowd{rigs: map[*scene3d.Node]*rig{}}
	for i, model := range staffModels {
		for _, id := range []string{castModels[model], staffID(model, 0)} {
			g := c.rig(scene.Objects[id])
			g.dress(1 + i)
			seatedPose, standingPose := seated(model, 0, 0, true), upright(0, 0, leadLean, 1)
			mantle := g.joints[jMantle]
			g.apply(standingPose)
			original := mantle.Local.Scale
			g.apply(seatedPose)
			// Sample the long panel near the hem in the mantle's local frame.
			hem := worldPoint(mantle, vec{Y: -1.1, Z: -.45}).Sub(seatedPose.pos)
			if hem.Z < -.24 || hem.Y < 1.23 {
				t.Errorf("%s: seated mantle covers the chair at %v", id, hem)
			}
			tucked := mantle.Local.Scale
			g.apply(seatedPose.mix(standingPose, .5))
			if mid := mantle.Local.Scale; !(tucked.Y < mid.Y && mid.Y < original.Y && tucked.Z < mid.Z && mid.Z < original.Z) {
				t.Fatalf("%s: abrupt mantle change %v -> %v -> %v", id, tucked, mid, original)
			}
			g.apply(standingPose)
			if mantle.Local.Scale != original || !mantle.Visible {
				t.Fatalf("%s: standing mantle not restored", id)
			}
			g.dress(1 + i + len(staffModels))
			g.apply(seatedPose)
			if mantle.Visible {
				t.Fatalf("%s: jacket acquired a mantle", id)
			}
		}
	}
}

func TestOfficeReviewHand(t *testing.T) {
	scene := buildStudio(t)
	c := &crowd{rigs: map[*scene3d.Node]*rig{}}
	cr := Crew{Room: "engineering", NeedsYou: true, Phase: "review"}
	r, _ := layoutRoom(cr.Room)
	e := errand{}
	e.advance(r, errandCall, 60)
	for _, model := range staffModels {
		g := c.rig(scene.Objects[castModels[model]])
		for k := range 30 {
			now := float32(k) / 10
			wave := e.stance(r, model, now, vec{}, true)
			st := wave
			st.address(cr, 0, now, 0)
			if st != wave {
				t.Fatal("approach changed the greeting at a distance")
			}
			g.apply(wave)
			if worldPoint(g.joints[jCuffR], handTip).Y < 1.6 {
				t.Fatalf("%s: missing distant wave", model)
			}
			st.address(cr, 0, now, 1)
			g.apply(st)
			if hand := worldPoint(g.joints[jCuffR], handTip); hand.Y > 1.32 || hand.Y < .72 {
				t.Fatalf("%s: hand at %v in a close conversation", model, hand)
			}
		}
	}
}

func TestPoseOfficeTiers(t *testing.T) {
	scene := buildStudio(t)
	crews := fullCrews()
	eng := slices.Index(officeRooms, "engineering")
	crews[eng].Phase, crews[eng].Active = "building", 2
	r, _ := layoutRoom("engineering")
	w := &world{built: scene, office: true, room: "engineering", player: r.at(r.Inside)}
	f := Floor{Office: true, Room: "engineering", Crews: &crews, Names: crews[eng].Names, Active: 2}
	// The stage camera at the default zoom: poseOffice hides staff outside its view.
	cam := w.camera(1.6)
	w.poseOffice(f, cam)
	models := crewModels(crews[eng])
	for _, m := range staffModels {
		node := scene.Objects[castModels[m]]
		n := slices.Index(models[:], m)
		if node.Visible != (n >= 0) {
			t.Fatalf("%s: outlined instance visible %v", m, node.Visible)
		}
		if n < 0 {
			continue
		}
		seat := r.at(r.Seats[n].Pos)
		if d := (vec{X: node.Local.Pos.X - seat.X, Z: node.Local.Pos.Z - seat.Z}).Len(); d > 1e-3 {
			t.Errorf("seat %d (%s) is %.2f m from its chair", n, m, d)
		}
		if !scene.Objects[fmt.Sprint("shade", n+1)].Visible {
			t.Errorf("seat %d has no shadow", n)
		}
	}
	visible := 0
	for _, m := range staffModels {
		for n := range staffPerModel {
			node := scene.Objects[staffID(m, n)]
			if node == nil {
				t.Fatalf("missing %s", staffID(m, n))
			}
			if !node.Visible {
				continue
			}
			visible++
			p := node.Local.Pos
			if roomAt(p) == "engineering" || roomAt(p) == "" {
				t.Errorf("%s stands at %v outside the other rooms", staffID(m, n), p)
			}
		}
	}
	if visible == 0 || visible > staffLimit {
		t.Fatalf("%d staff visible at the default zoom", visible)
	}
	// Closer in, the staff out of view are hidden, so the engine does not skin them.
	w.planner().zoom = 9
	w.poseOffice(f, w.camera(1.6))
	close := 0
	for _, m := range staffModels {
		for n := range staffPerModel {
			if scene.Objects[staffID(m, n)].Visible {
				close++
			}
		}
	}
	if close >= visible {
		t.Fatalf("%d staff visible at the closest zoom, %d at the default", close, visible)
	}
	w.planner().zoom = 18
	// A dialogue isolates the speaker: one outlined seat, no staff.
	w.closeup, w.focus = 1, 2
	w.poseOffice(f, cam)
	for _, m := range staffModels {
		want := m == models[2]
		if scene.Objects[castModels[m]].Visible != want {
			t.Fatalf("%s visible during the dialogue with seat 2", m)
		}
		if want {
			root := scene.Objects[castModels[m]]
			if y := worldPoint(root, vec{}).Y; y < 0 || y > .03 {
				t.Fatalf("speaker must stand clear of the desk, root Y = %.3f", y)
			}
		}
		for n := range staffPerModel {
			if scene.Objects[staffID(m, n)].Visible {
				t.Fatal("staff stay visible during a dialogue")
			}
		}
	}
}

// TestPoseOfficeHalfRate checks that staff past staffHalfRate from the camera are reposed on alternate frames, half of them on each, while nearer ones are reposed every frame.
func TestPoseOfficeHalfRate(t *testing.T) {
	scene := buildStudio(t)
	crews := fullCrews()
	r, _ := layoutRoom("engineering")
	w := &world{built: scene, office: true, room: "engineering", player: r.at(r.Inside), elapsed: 10}
	f := Floor{Office: true, Room: "engineering", Crews: &crews, Names: crews[slices.Index(officeRooms, "engineering")].Names}
	cam := w.camera(1.6)
	heads := func() map[string]math3d.Quat {
		out := map[string]math3d.Quat{}
		for _, m := range staffModels {
			for n := range staffPerModel {
				if node := scene.Objects[staffID(m, n)]; node.Visible {
					out[staffID(m, n)] = node.FindByName("head").Local.Rot
				}
			}
		}
		return out
	}
	w.poseOffice(f, cam)
	before := heads()
	far := map[string]bool{}
	for id := range before {
		far[id] = scene.Objects[id].Local.Pos.Sub(cam.Pos).Len() > staffHalfRate
	}
	frame := func() (moved map[string]bool) {
		w.elapsed += 1. / 60
		w.poseOffice(f, cam)
		after := heads()
		moved = map[string]bool{}
		for id, q := range after {
			moved[id] = q != before[id]
		}
		before = after
		return moved
	}
	first, second := frame(), frame()
	distant, skipped := 0, 0
	for id, isFar := range far {
		if !isFar {
			if !first[id] || !second[id] {
				t.Errorf("%s, nearer than %v m, skipped a frame", id, staffHalfRate)
			}
			continue
		}
		distant++
		if first[id] == second[id] {
			t.Errorf("%s moved %v then %v; a distant one is reposed every other frame", id, first[id], second[id])
		}
		if !first[id] {
			skipped++
		}
	}
	if distant < 4 || skipped == 0 || skipped == distant {
		t.Fatalf("%d of %d distant staff skipped the first frame; want about half", skipped, distant)
	}
}

func TestLeadErrands(t *testing.T) {
	for _, id := range officeRooms {
		r, _ := layoutRoom(id)
		if r.Call == nil {
			continue
		}
		goals := map[int][3]float32{errandCall: *r.Call}
		if r.Kind == "desk" {
			goals[errandPresent] = *r.Present
		}
		for goal, g := range goals {
			path := leadPath(r, r.Seats[0], [2]float32{g[0], g[1]})
			if path[0] != r.Seats[0].Pos || path[len(path)-1] != [2]float32{g[0], g[1]} {
				t.Fatalf("%s: path %v does not join the seat to the goal", id, path)
			}
			// After stepping out of the seat, the walk never passes through furniture or walls other than the presenting spot's marker.
			for i := 2; i < len(path); i++ {
				for _, b := range r.Obstacles {
					if b.contains(g[0], g[1]) || b.contains(r.Present[0], r.Present[1]) {
						continue
					}
					if crossesRect(path[i-1], path[i], b, .01) {
						t.Errorf("%s goal %d: leg %v-%v crosses %v", id, goal, path[i-1], path[i], b)
					}
				}
			}
		}
	}
	scene := buildStudio(t)
	crews := fullCrews()
	product := slices.Index(officeRooms, "product")
	r, _ := layoutRoom("product")
	w := &world{built: scene, office: true, room: "lobby", player: vec{X: 0, Z: 10.2}}
	f := Floor{Office: true, Room: "lobby", Crews: &crews}
	frame := func(n int) {
		for range n {
			w.elapsed += 1.0 / 60
			w.poseOffice(f, nil)
		}
	}
	frame(1)
	if s, _ := w.crewSpot("product", 0); s.Standing || s.Pos.Sub(r.at(r.Seats[0].Pos)).Len() > 1e-3 {
		t.Fatalf("an idle lead sits at the desk: %+v", s)
	}
	next := crews
	next[product].NeedsYou = true
	f.Crews = &next
	frame(30)
	mid, _ := w.crewSpot("product", 0)
	if !mid.Standing || mid.Calling {
		t.Fatalf("the lead must be up and heading for the door, the bubble not up before the hand: %+v", mid)
	}
	frame(240)
	call := r.at([2]float32{r.Call[0], r.Call[1]})
	if s, _ := w.crewSpot("product", 0); !s.Standing || !s.Calling || s.Pos.Sub(call).Len() > 1e-3 || math.Abs(float64(wrap(s.Yaw-r.Call[2]))) > 1e-3 {
		t.Fatalf("the lead must call from the door: %+v", s)
	}
	f.Crews = &crews
	frame(240)
	if s, _ := w.crewSpot("product", 0); s.Standing || s.Calling || s.Pos.Sub(r.at(r.Seats[0].Pos)).Len() > 1e-3 {
		t.Fatalf("the lead must return to the desk: %+v", s)
	}
	// Hires turn their heads toward a presenting lead.
	next = crews
	next[product].Phase = "planning"
	f.Crews = &next
	frame(240)
	lead, _ := w.crewSpot("product", 0)
	present := r.at([2]float32{r.Present[0], r.Present[1]})
	if !lead.Standing || lead.Pos.Sub(present).Len() > 1e-3 {
		t.Fatalf("the lead must present at the board: %+v", lead)
	}
	// Hires swivel toward the presenting lead, up to attendSwivel, and turn their heads the rest of the way. The hire beside the lead has the board behind them and turns furthest.
	for n := 1; n < 4; n++ {
		st := w.crowd.poses[product][n]
		seat := r.Seats[n]
		want := wrap(heading(r.at(seat.Pos), lead.Pos) - seat.Yaw)
		body := math3d.Clamp(want, -attendSwivel, attendSwivel)
		swivel := wrap(st.yaw - seat.Yaw)
		if math.Abs(float64(swivel-body)) > .05 {
			t.Errorf("seat %d swivels %.2f rad toward the lead, want %.2f", n, swivel, body)
		}
		if look := st.joints[jHead][1]; math.Abs(float64(look-math3d.Clamp(want-body, -.5, .5))) > .05 {
			t.Errorf("seat %d turns its head %.2f rad on top of a %.2f swivel, want %.2f in all", n, look, swivel, want)
		}
		if n == 1 && math.Abs(float64(swivel)) < attendSwivel-1e-3 {
			t.Errorf("the hire beside the lead swivels only %.2f rad", swivel)
		}
	}
	// Back at the desk, the hires face the camera again.
	f.Crews = &crews
	frame(240)
	if st := w.crowd.poses[product][3]; st.yaw != r.Seats[3].Yaw {
		t.Errorf("seat 3 still swivelled %.2f rad after the lead sat down", st.yaw)
	}
}

// TestTypingCue checks the active typist moves where the 55° camera sees them: above the monitors the head glances between the keys and the screen, while an idle sitter's head keeps its pitch.
func TestTypingCue(t *testing.T) {
	if typingNod > .09 || typingGlance > .55 || typingSweep > .35 {
		t.Fatal("typing head motion exceeds the reading cadence")
	}
	half := float32(.5 / typingGlance)
	for _, m := range staffModels {
		a, b := seated(m, 1, 2, true), seated(m, 1+half, 2, true)
		if a.joints[jHead][0] != b.joints[jHead][0] {
			t.Fatalf("%s: an idle sitter nods", m)
		}
		t0 := float32(1.25 / typingGlance)
		typing(&a, m, t0, true)
		typing(&b, m, t0+half, true)
		if d := a.joints[jHead][0] - b.joints[jHead][0]; d < 1.9*typingNod {
			t.Errorf("%s: the typist's head moves %.2f rad between glances", m, d)
		}
	}
}

// TestLoungeBreaks walks each lounge sitter to their break spot and back: the spot is free floor, the path leaves the sofa without crossing furniture, the sitter arrives within the break window and stands there facing the spot's yaw, then sits back down in their own seat. Sofa partners are never away together.
func TestLoungeBreaks(t *testing.T) {
	r, _ := layoutRoom("lounge")
	for n := range r.Seats {
		g, ok := breakSpot(r, n)
		if !ok {
			t.Fatalf("seat %d has no break spot", n)
		}
		for _, b := range r.Obstacles {
			if b.contains(g[0], g[1]) {
				t.Fatalf("seat %d: break spot %v is inside %v", n, g, b)
			}
		}
		path := leadPath(r, r.Seats[n], [2]float32{g[0], g[1]})
		if path[0] != r.Seats[n].Pos || path[len(path)-1] != [2]float32{g[0], g[1]} {
			t.Fatalf("seat %d: path %v does not join the seat to the spot", n, path)
		}
		for i := 2; i < len(path); i++ {
			for _, b := range r.Obstacles {
				if crossesRect(path[i-1], path[i], b, .01) {
					t.Errorf("seat %d: leg %v-%v crosses %v", n, path[i-1], path[i], b)
				}
			}
		}
		e := errand{seat: n, spot: g, pace: breakPace}
		var tm float32
		for ; tm < breakWindow; tm += .05 {
			e.advance(r, errandBreak, .05)
		}
		if e.p < e.total() {
			t.Fatalf("seat %d: still walking (%.2f of %.2f s) when the break window closes", n, e.p, e.total())
		}
		st := e.stance(r, "mira", tm, vec{X: 100}, true)
		if !st.standing || st.pos.Sub(r.at([2]float32{g[0], g[1]})).Len() > .05 || absf(wrap(st.yaw-g[2])) > 1e-3 {
			t.Fatalf("seat %d: at the spot the sitter is at %v yaw %.2f standing %v", n, st.pos, st.yaw, st.standing)
		}
		for i := 0; i < 400 && e.p > 0; i++ {
			e.advance(r, errandNone, .05)
		}
		home := e.stance(r, "mira", tm, vec{X: 100}, true)
		if e.p != 0 || home.standing || (vec{X: home.pos.X, Z: home.pos.Z}).Sub(r.at(r.Seats[n].Pos)).Len() > .3 {
			t.Fatalf("seat %d: after the break the sitter is at %v standing %v, not back on the sofa", n, home.pos, home.standing)
		}
	}
	for tm := float32(0); tm < 2*breakPeriod; tm += .25 {
		if (breakWanted(tm, 0) && breakWanted(tm, 1)) || (breakWanted(tm, 2) && breakWanted(tm, 3)) {
			t.Fatalf("both sitters of a sofa are on a break at %.2f s", tm)
		}
	}
}

// TestGreet turns a seated head toward a nearby CEO, up to its limit, and leaves it alone once the CEO walks away.
func TestGreet(t *testing.T) {
	st := stance{pos: vec{X: 0, Z: 0}, yaw: 0}
	greet(&st, vec{X: 1, Z: .2})
	if st.joints[jHead][1] < .55 {
		t.Fatalf("a CEO one metre to the side gets a head turn of %.2f", st.joints[jHead][1])
	}
	far := stance{}
	greet(&far, vec{X: 5})
	if far.joints[jHead][1] != 0 {
		t.Fatalf("a CEO five metres away gets a head turn of %.2f", far.joints[jHead][1])
	}
}

func TestOfficeTransfer(t *testing.T) {
	from, to := crewLocation{"product", 0}, crewLocation{"meeting", 0}
	trip := staffRoute(from, to)
	product, _ := layoutRoom(from.room)
	meeting, _ := layoutRoom(to.room)
	if trip.length <= 0 || trip.route[0] != product.at(product.Seats[0].Pos) || trip.route[len(trip.route)-1] != meeting.at(meeting.Seats[0].Pos) {
		t.Fatalf("transfer path %v", trip.route)
	}
	for _, r := range []*roomLayout{product, meeting} {
		if !slices.ContainsFunc(trip.route, func(p vec) bool { return p.Sub(r.at(r.Doorway)).Len() < 1e-4 }) {
			t.Errorf("missed door for %s", r.ID)
		}
	}
	var w world
	c := w.crowdState()
	base := seated("ken", 0, 0, true)
	base.pos = base.pos.Add(product.at(product.Seats[0].Pos))
	if got := c.transfer("person", from, "ken", base, 0, .05, true); got.pos != base.pos {
		t.Fatal("a snapshot must not invent a commute")
	}
	target := seated("ken", 0, 0, true)
	target.pos = target.pos.Add(meeting.at(meeting.Seats[0].Pos))
	var crossed bool
	for i := 0; i < 600; i++ {
		now := float32(i) / 30
		got := c.transfer("person", to, "ken", target, now, 1.0/30, true)
		if roomAt(got.pos) == "" && got.standing {
			crossed = true
		}
		if i == 599 && (got.pos != target.pos || !crossed || len(c.trips) != 0) {
			t.Fatalf("transfer did not finish: %+v", got)
		}
	}
}

func TestReportDeskRoutes(t *testing.T) {
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		if r.Call == nil {
			continue
		}
		c := Crew{Room: r.ID, Reporting: true, NeedsYou: true, Names: [4]string{"Lead"}}
		e := errand{}
		e.plan(r, leadErrand(r, c))
		if e.goal != errandReport || e.length == 0 || e.route[len(e.route)-1] != reportPoint {
			t.Fatalf("%s: missing report walk", r.ID)
		}
		inHall := false
		for j := 1; j < len(e.route); j++ {
			a, b := e.route[j-1], e.route[j]
			if a.Sub(r.at(r.Doorway)).Len() < .001 {
				inHall = true
			}
			if inHall && !legClear(a, b) {
				t.Errorf("%s: obstructed hall route %v to %v", r.ID, a, b)
			}
		}
		if !inHall {
			t.Errorf("%s skips doorway", r.ID)
		}
		e.p = e.total()
		st := e.stance(r, "ken", 0, vec{X: 11}, true)
		people := roomPeople(r, c, c.Names)
		if len(people) != 1 || !st.standing || absf(st.pos.X-people[0].pos.X) > .001 || absf(st.pos.Z-people[0].pos.Z) > .001 {
			t.Errorf("%s: 3D and chart disagree on report desk", r.ID)
		}
	}
}

func TestSeatedPose(t *testing.T) {
	scene := buildStudio(t)
	c := &crowd{rigs: map[*scene3d.Node]*rig{}}
	for _, m := range staffModels {
		g := c.rig(scene.Objects[castModels[m]])
		for j, n := range g.joints[:jShoeL] {
			if n == nil {
				t.Fatalf("%s: missing %s", m, jointNames[j])
			}
		}
		g.apply(seated(m, 0, 1, false))
		hip := worldPoint(g.joints[jLegL], vec{}).Y
		if slender[m] {
			// Perching: the bottom of the pelvis (12.8 cm under the hip pivot) sits on the 0.45 m seat instead of in it.
			if bottom := hip - .128; bottom < .44 || bottom > .52 {
				t.Errorf("%s perches with the pelvis at %.3f", m, bottom)
			}
		} else if hip < .42 || hip > .48 {
			t.Errorf("%s sits with the hips at %.3f", m, hip)
		}
		// Typing: both hands over the desk (0.3 to 1.0 m in front of the seat) at desk height, tapping no more than 6 cm.
		lo, hi := vec{X: 9, Y: 9, Z: 9}, vec{X: -9, Y: -9, Z: -9}
		for k := range 120 {
			st := seated(m, 0, 1, false)
			typing(&st, m, float32(k)/120, false)
			g.apply(st)
			for _, j := range []int{jCuffL, jCuffR} {
				p := worldPoint(g.joints[j], handTip)
				if p.Y < .70 || p.Y > .80 || p.Z < .3 || p.Z > 1 {
					t.Fatalf("%s: typing hand at %v", m, p)
				}
				if j == jCuffL {
					lo = vec{X: min(lo.X, p.X), Y: min(lo.Y, p.Y), Z: min(lo.Z, p.Z)}
					hi = vec{X: max(hi.X, p.X), Y: max(hi.Y, p.Y), Z: max(hi.Z, p.Z)}
				}
			}
		}
		if d := hi.Sub(lo).Len(); d > .06 || d < .005 {
			t.Errorf("%s: keystrokes move the hand %.3f m", m, d)
		}
	}
}

func BenchmarkOfficeUpdate(b *testing.B) {
	for level := 0; level < 5; level++ {
		b.Run(fmt.Sprintf("%dF", level+1), func(b *testing.B) {
			crews := fullCrews()
			var names [4]string
			for i := range crews {
				c := &crews[i]
				c.Employees = c.Keys
				c.Phase = "building"
				c.Working = [4]bool{true, true, true, true}
				if c.Room == "product" {
					names = c.Names
				}
			}
			f := Floor{Office: true, Room: "product", Names: names, Crews: &crews, Level: level, Upper: level > 0}
			w := officeWorld(f.Room)
			built, err := prepareLevel(true, staffCapacity{}.grow(f), false, building(level, f.Upper), "")
			if err != nil {
				b.Fatal(err)
			}
			w.built = built
			tick := func() {
				w.step(1.0/60, f, func(int) {})
				w.pose(f)
				w.sceneMode(f)
				cam := w.camera(1.6)
				w.poseOffice(f, cam)
				w.cullOffice(cam)
			}
			tick()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				tick()
			}
		})
	}
}

// The seats past the company's specialist desks have no furniture, so they take no outlined actor, no pooled staff instance and no staff capacity. The default of three seats everyone.
func TestPoseOfficeHires(t *testing.T) {
	for _, hires := range []int{1, 2, protocol.MaxStudioHires} {
		want := 1 + hires
		scene := buildStudio(t)
		crews := fullCrews()
		eng := slices.Index(officeRooms, "engineering")
		crews[eng].Phase, crews[eng].Active = "building", 3
		r, _ := layoutRoom("engineering")
		w := &world{built: scene, office: true, room: "engineering", player: r.at(r.Inside)}
		f := Floor{Office: true, Room: "engineering", Crews: &crews, Names: crews[eng].Names, Active: 3, Hires: hires}
		seated := 0
		for _, c := range officeCrews(f, &[13]Crew{}) {
			room, _ := layout.room(c.Room)
			for n, m := range crewModels(c) {
				if m == "" {
					continue
				}
				if room.Kind == "desk" && n >= want {
					t.Fatalf("hires %d: %s seat %d staffed", hires, c.Room, n)
				}
				if room.Kind == "desk" {
					seated++
				}
			}
			if c.Room == "engineering" && (c.Active == 3) != (want > 3) {
				t.Fatalf("hires %d: active seat %d", hires, c.Active)
			}
		}
		desks := 0
		for _, room := range layout.Rooms {
			if room.Kind == "desk" {
				desks += want
			}
		}
		if seated != desks {
			t.Fatalf("hires %d: %d people at desks, want %d", hires, seated, desks)
		}
		w.poseOffice(f, w.camera(1.6))
		models := crewModels(crews[eng])
		for n, m := range models {
			if node := scene.Objects[castModels[m]]; node.Visible != (n < want) {
				t.Fatalf("hires %d: seat %d outlined instance visible %v", hires, n, node.Visible)
			}
		}
		for _, m := range staffModels {
			for k := range staffPerModel {
				node := scene.Objects[staffID(m, k)]
				if !node.Visible {
					continue
				}
				for _, room := range layout.Rooms {
					if room.Kind != "desk" {
						continue
					}
					for _, s := range room.Seats[want:] {
						at := room.at(s.Pos)
						if (vec{X: node.Local.Pos.X - at.X, Z: node.Local.Pos.Z - at.Z}).Len() < .05 {
							t.Fatalf("hires %d: %s sits at vacated seat in %s", hires, staffID(m, k), room.ID)
						}
					}
				}
			}
		}
	}
}
