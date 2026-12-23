package studio

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLayoutContract(t *testing.T) {
	if layout.Version != 1 || len(layout.Rooms) != len(officeRooms) {
		t.Fatalf("layout version %d with %d rooms", layout.Version, len(layout.Rooms))
	}
	for _, id := range officeRooms {
		r, ok := layoutRoom(id)
		if !ok {
			t.Fatalf("%s: missing from the layout", id)
		}
		for i, s := range r.Seats {
			if s.Kind == "" {
				t.Errorf("%s: seat %d is empty", id, i)
			}
		}
		if (r.Kind == "desk" || r.Kind == "meeting") != (r.Present != nil && r.Call != nil) {
			t.Errorf("%s: present and call belong to rooms that take assignments", id)
		}
		if r.Closed != (id == "meeting" || id == "security") {
			t.Errorf("%s: closed is %v; only the meeting room and security close their walls", id, r.Closed)
		}
		// A closed room has its back, side and two front walls; an open zone only its back edge, and reception's solid wall alone hides what stands behind it.
		walls := 0
		for _, o := range r.Obstacles {
			side := r.Half[0] - .1
			if o.Min[0] <= -side && o.Max[0] >= -side || o.Max[0] >= side && o.Min[0] <= side || o.Min[1] <= -2.4 {
				walls++
			}
		}
		if r.Closed && walls < 5 || !r.Closed && walls < 1 {
			t.Errorf("%s: %d walls", id, walls)
		}
		if solid := r.Closed || id == "lobby"; solid != (len(r.Occluders) == 1) {
			t.Errorf("%s: %d occluders", id, len(r.Occluders))
		}
		door, ok := layout.Graph.Doors[id]
		if !ok || layout.Graph.node(door).Sub(r.at(r.Doorway)).Len() > 1e-4 {
			t.Errorf("%s: corridor door node does not match its doorway", id)
		}
	}
	for _, e := range layout.Graph.Edges {
		if e[0] < 0 || e[1] < 0 || e[0] >= len(layout.Graph.Nodes) || e[1] >= len(layout.Graph.Nodes) {
			t.Fatalf("edge %v out of range", e)
		}
	}
	if r, _ := layoutRoom("product"); r.at3(r.Sign).Sub(vec{X: -9.9, Y: .75, Z: -7.64}).Len() > 1e-4 {
		t.Fatalf("product sign at %v", r.at3(r.Sign))
	}
}

// TestCorridorsClear walks every corridor edge at the player's radius: the corridor props and the rooms' furniture leave each one open.
func TestCorridorsClear(t *testing.T) {
	if len(layout.Props) == 0 {
		t.Fatal("no corridor props")
	}
	for _, e := range layout.Graph.Edges {
		a, b := layout.Graph.node(e[0]), layout.Graph.node(e[1])
		for _, o := range officeObstacles {
			grown := rect{Min: [2]float32{o.Min[0] - playerRadius, o.Min[1] - playerRadius}, Max: [2]float32{o.Max[0] + playerRadius, o.Max[1] + playerRadius}}
			if crossesRect([2]float32{a.X, a.Z}, [2]float32{b.X, b.Z}, grown, 0) {
				t.Errorf("edge %v (%v to %v) passes within the player's radius of %v", e, a, b, o)
			}
		}
	}
}

// Corridor widths around the core: wall to wall between the core, the rooms' footprints and the floor's edge, and clear of every piece of furniture and corridor prop.
const (
	corridorWallWidth  = 5.19
	corridorClearWidth = 4.0
)

// TestCorridorWidths samples each corridor around the core, the east-west ones across the whole floor, every 0.25 m along its centre line and measures across it in both directions.
func TestCorridorWidths(t *testing.T) {
	core := layout.Core
	var walls []rect
	walls = append(walls, core)
	for i := range layout.Rooms {
		r := &layout.Rooms[i]
		walls = append(walls, r.worldRect(rect{Min: [2]float32{-r.Half[0], -r.Half[1]}, Max: [2]float32{r.Half[0], r.Half[1]}}))
	}
	// span is how far a point can go along one axis (dir ±1) before it meets a rectangle that covers it on the other axis, or the floor's edge.
	span := func(p [2]float32, axis int, dir float32, rects []rect) float32 {
		other := 1 - axis
		best := float32(0)
		if dir > 0 {
			best = layout.Bounds.Max[axis] - p[axis]
		} else {
			best = p[axis] - layout.Bounds.Min[axis]
		}
		for _, b := range rects {
			if p[other] < b.Min[other] || p[other] > b.Max[other] {
				continue
			}
			var d float32
			if dir > 0 {
				d = b.Min[axis] - p[axis]
			} else {
				d = p[axis] - b.Max[axis]
			}
			if d >= 0 && d < best {
				best = d
			}
		}
		return best
	}
	g := layout.Graph
	xs := [2]float32{g.Nodes[1][0], g.Nodes[2][0]}
	zs := [2]float32{g.Nodes[4][1], g.Nodes[8][1]}
	type run struct {
		name   string
		axis   int // the axis the corridor is measured across
		at     float32
		lo, hi float32
	}
	// The east-west corridors run the floor's width, between the walkways along its east and west edges.
	edge := g.Nodes[3][0] - 3
	runs := []run{
		{"window aisle", 1, g.Nodes[0][1], -edge, edge},
		{"lift hall", 1, g.Nodes[12][1], -edge, edge},
		{"north", 1, zs[0], -edge, edge},
		{"south", 1, zs[1], -edge, edge},
		{"west", 0, xs[0], core.Min[1], core.Max[1]},
		{"east", 0, xs[1], core.Min[1], core.Max[1]},
	}
	for _, c := range runs {
		for s := c.lo; s <= c.hi; s += .25 {
			var p [2]float32
			p[c.axis], p[1-c.axis] = c.at, s
			if w := span(p, c.axis, 1, walls) + span(p, c.axis, -1, walls); w < corridorWallWidth {
				t.Errorf("%s corridor at %.2f is %.2f m wall to wall, want %.1f", c.name, s, w, corridorWallWidth)
			}
			if w := span(p, c.axis, 1, officeObstacles) + span(p, c.axis, -1, officeObstacles); w < corridorClearWidth {
				t.Errorf("%s corridor at %.2f has %.2f m of clear floor, want %.1f", c.name, s, w, corridorClearWidth)
			}
		}
	}
}

func TestOfficeAisleClearance(t *testing.T) {
	for i, a := range layout.Rooms {
		for axis, center := range a.Center {
			if gap := layout.Bounds.Max[axis] + .3 - absf(center) - a.Half[axis]; gap < 6-.001 {
				t.Errorf("%s perimeter on axis %d: %.2f m", a.ID, axis, gap)
			}
		}
		for _, b := range layout.Rooms[:i] {
			if a.Center[1] != b.Center[1] || a.Center[1] == 0 {
				continue
			}
			if gap := absf(a.Center[0]-b.Center[0]) - a.Half[0] - b.Half[0]; gap < 4-.001 {
				t.Errorf("%s to %s: %.2f m", a.ID, b.ID, gap)
			}
		}
	}
	// Two independent walking lines must fit along each aisle between departments.
	for _, edge := range layout.Graph.Edges {
		a, b := layout.Graph.node(edge[0]), layout.Graph.node(edge[1])
		if a.X != b.X || absf(a.Z-b.Z) < 8 {
			continue
		}
		for _, x := range []float32{-.75, .75} {
			offset := vec{X: x}
			if !legClear(a.Add(offset), b.Add(offset)) {
				t.Errorf("blocked path at x=%.2f, z=%.2f to %.2f", a.X+x, a.Z, b.Z)
			}
		}
	}
}

// Existing ground-floor fixtures exercise the same navigation methods as the live world.
var (
	blocked       = layout.blocked
	slide         = layout.slide
	legClear      = layout.legClear
	roomAt        = layout.roomAt
	corridorPath  = layout.corridorPath
	roomRoute     = layout.roomRoute
	staffRoute    = layout.staffRoute
	allocateStaff = layout.allocateStaff
)
var officeObstacles = layout.obstacles

func TestResearchRoutes(t *testing.T) {
	for _, research := range []*officeLayout{&research, &engineeringFloor, &creativeFloor, &publishingFloor} {
		checkProductionRoutes(t, research)
	}
}
func checkProductionRoutes(t *testing.T, research *officeLayout) {
	if layout.Lifts != research.Lifts || layout.Terrace != research.Terrace || layout.Bounds != research.Bounds {
		t.Fatal("misaligned building core")
	}
	for _, edge := range research.Graph.Edges {
		a, b := research.Graph.node(edge[0]), research.Graph.node(edge[1])
		if !research.legClear(a, b) {
			t.Errorf("blocked corridor %v to %v", a, b)
		}
	}
	for _, id := range officeRooms {
		base, _ := layout.room(id)
		r, ok := research.room(id)
		if !ok || !r.upper || id != "lobby" && id != "lounge" && base.Center == r.Center {
			t.Fatal(id)
		}
		start := r.at(r.Doorway)
		if start.Sub(research.Graph.node(research.Graph.Doors[id])).Len() > .001 || research.roomAt(r.at(r.Inside)) != id {
			t.Error(id)
		}
		for _, s := range r.Seats {
			goal := r.at(s.Approach)
			route := research.roomRoute(r, start, goal)
			if len(route) == 0 || route[len(route)-1].Sub(goal).Len() > .05 || research.blocked(goal) {
				t.Errorf("%s unreachable seat %v", id, goal)
			}
		}
	}
}

func TestResearchAtrium(t *testing.T) {
	r, _ := research.room("lobby")
	for _, x := range []float32{-1.5, 0, 1.5} {
		for z := float32(2); z >= -1.6; z -= .1 {
			if research.blocked(r.at([2]float32{x, z})) {
				t.Fatalf("blocked atrium at %v %v", x, z)
			}
		}
	}
	for _, x := range []float32{-2.55, 2.55} {
		if !research.blocked(r.at([2]float32{x, .52})) {
			t.Fatal("missing showcase collision")
		}
	}
	if !layout.blocked(r.at([2]float32{0, -.18})) {
		t.Fatal("missing downstairs desk")
	}
	if (&world{upper: true}).useChair("lobby", r.at([2]float32{0, -1.3}), Floor{Upper: true}) {
		t.Fatal("upstairs reception seat")
	}
}

func TestStudioProductionPlan(t *testing.T) {
	lab, _ := research.room("data")
	for _, id := range []string{"security", "support", "ops"} {
		r, _ := research.room(id)
		if r.frame().origin.Sub(lab.frame().origin).Len() > 12 {
			t.Errorf("remote lab partner %s", id)
		}
	}
	for _, l := range []*officeLayout{&research, &engineeringFloor, &publishingFloor} {
		m, _ := l.room("meeting")
		if l.blocked(m.world(vec{X: 2.54, Z: -1})) {
			t.Fatal("phantom recording booth")
		}
	}
	r, _ := creativeFloor.room("meeting")
	goal := r.world(vec{X: 3.12, Z: -.78})
	route := creativeFloor.roomRoute(r, r.at(r.Inside), goal)
	if len(route) == 0 || route[len(route)-1].Sub(goal).Len() > .05 || !creativeFloor.blocked(r.world(vec{X: 2.54, Z: -1})) {
		t.Fatal("booth entrance or side wall")
	}
	for level := range 5 {
		up := level > 0
		plan := building(level, up)
		w := officeWorld("meeting")
		w.level, w.upper, w.built = level, up, buildStudio(t)
		if err := fitStorey(w.built, plan, ""); err != nil {
			t.Fatal(err)
		}
		f := Floor{Office: true, Room: "meeting", Level: level, Upper: up}
		w.sceneMode(f)
		s := w.officeNodes()
		want := 0
		for _, room := range plan.Rooms {
			if room.Stations < 0 || room.Stations > 4 || room.Stations == 0 && !(up && room.ID == "lobby") {
				t.Fatal(room.ID)
			}
			if room.Stations > 0 {
				want += 4 - room.Stations
			}
		}
		if len(s.reserve) != want {
			t.Fatalf("upper=%v: found %d spare chairs, want %d", up, len(s.reserve), want)
		}
		for _, seat := range s.reserve {
			r, _ := plan.room(seat.room)
			if seat.node.Visible || w.useChair(r.ID, r.at(r.Seats[seat.slot].Pos), f) {
				t.Fatalf("inactive seat selectable in %s", r.ID)
			}
			active := f
			active.Room = r.ID
			active.Names[seat.slot] = "Alex"
			w.sceneMode(active)
			if !seat.node.Visible {
				t.Fatalf("missing assigned chair in %s", r.ID)
			}
			w.sceneMode(f)
		}
		if level == 3 {
			w.player = goal
			w.sceneMode(f)
			if s.booth[0] == nil || s.booth[0].Local.Pos.X < .9 {
				t.Fatal("booth door blocked")
			}
			w.player = r.world(vec{})
			w.sceneMode(f)
			if s.booth[0].Local.Pos.X != 0 {
				t.Fatal("booth door left open")
			}
		}
	}
}

func TestStoreyConnections(t *testing.T) {
	for _, floor := range []*officeLayout{&layout, &research, &engineeringFloor, &creativeFloor, &publishingFloor} {
		g := floor.Graph
		for i := range floor.Rooms {
			r := &floor.Rooms[i]
			for j := range floor.Rooms {
				if i == j {
					continue
				}
				dst := floor.Rooms[j].ID
				path := floor.corridorPath(g.Doors[r.ID], g.Doors[dst])
				if len(path) < 2 {
					t.Fatal("no route", r.ID, dst)
				}
				for k := 1; k < len(path); k++ {
					if !floor.legClear(g.node(path[k-1]), g.node(path[k])) {
						t.Fatal("blocked corridor", r.ID, dst, k)
					}
				}
			}
			check := func(from, to vec) {
				at := from
				for _, point := range floor.roomRoute(r, from, to) {
					if !floor.legClear(at, point) {
						t.Errorf("upper=%v %s blocked leg %v to %v", r.upper, r.ID, at, point)
					}
					at = point
				}
				if to.Sub(at).Len() > .05 {
					t.Errorf("upper=%v %s unreachable %v to %v", r.upper, r.ID, from, to)
				}
			}
			for _, s := range r.Seats {
				if s.Kind == "" {
					continue
				}
				door, approach := r.at(r.Doorway), r.at(s.Approach)
				check(door, approach)
				check(approach, door)
			}
		}
	}
}

func TestOfficeFootprints(t *testing.T) {
	for level := range 5 {
		bounds := OfficeFootprints(level)
		if len(bounds) != len(officeRooms) {
			t.Fatalf("floor %d: got %d rooms", level+1, len(bounds))
		}
		for i, b := range bounds {
			if !(0 <= b[0] && b[0] < b[2] && b[2] <= 1 && 0 <= b[1] && b[1] < b[3] && b[3] <= 1) {
				t.Fatalf("floor %d room %d bounds %v", level+1, i, b)
			}
		}
	}
}

func TestDepartmentPlans(t *testing.T) {
	seen := map[int]int{}
	for level := range 5 {
		total := 0
		for _, r := range building(level, level > 0).Rooms {
			total += DeskCapacity(level, r.ID, protocol.MaxStudioHires)
			if r.Kind == "desk" && (r.Stations < 1 || r.Stations > len(r.Seats)) {
				t.Fatalf("invalid seats %d/%s", level, r.ID)
			}
		}
		if prev, ok := seen[total]; ok {
			t.Errorf("floors %d and %d share %d desks", prev+1, level+1, total)
		}
		seen[total] = level
		t.Logf("%dF: %d desks", level+1, total)
	}
}

// A company with fewer specialist desks gets a lead's seat and that many desks per desk room: the spare desks, monitors and chairs are left out, nobody is seated there and the swarm capacity shrinks with them. The default of three keeps every seat.
func TestHiresFurnishDesks(t *testing.T) {
	for _, level := range []int{0, 1, 4} {
		up := level > 0
		triangles := map[string]int{}
		for _, hires := range []int{protocol.MaxStudioHires, 2, 1} {
			want := 1 + hires
			scene := buildStudio(t)
			plan := building(level, up).staffed(hires)
			if err := fitStorey(scene, plan, ""); err != nil {
				t.Fatal(err)
			}
			w := officeWorld("lobby")
			w.level, w.upper, w.built = level, up, scene
			for _, r := range plan.Rooms {
				if r.Kind != "desk" {
					continue
				}
				if got := r.furnished(); got != want {
					t.Fatalf("%dF %s hires %d: %d seats, want %d", level+1, r.ID, hires, got, want)
				}
				if got := DeskCapacity(level, r.ID, hires); got != min(r.Stations, want) {
					t.Fatalf("%dF %s hires %d: capacity %d", level+1, r.ID, hires, got)
				}
				chairs := 0
				for id, n := range scene.Objects {
					if !strings.HasPrefix(id, "prop_"+r.ID+"_") {
						continue
					}
					p := n.Local.Pos
					slot := slices.IndexFunc(r.Seats[:], func(s seat) bool { return absf(s.Pos[0]-p.X) < .02 && absf(s.Pos[1]-p.Z) < .02 })
					if n.FindByName("chair") != nil && slot >= 0 {
						if n.Visible != (slot < want) {
							t.Fatalf("%dF %s hires %d: chair %d visible %v", level+1, r.ID, hires, slot, n.Visible)
						}
						if n.Visible {
							chairs++
						}
					}
					monitor := slices.ContainsFunc(n.Children(), func(c *scene3d.Node) bool { return strings.HasPrefix(c.Name, "monitor") })
					for _, s := range r.Seats[want:] {
						if d := s.desk(); monitor && n.Visible && absf(p.X-d[0]) < .45 && absf(p.Z-d[1]) < .35 {
							t.Fatalf("%dF %s hires %d: monitor %s left on a vacated desk", level+1, r.ID, hires, id)
						}
					}
				}
				if chairs != want {
					t.Fatalf("%dF %s hires %d: %d chairs, want %d", level+1, r.ID, hires, chairs, want)
				}
				if island(r) {
					continue
				}
				desks := 0
				for _, n := range scene.Models["room_"+r.ID].Nodes {
					p := n.Local.Pos
					slot := slices.IndexFunc(r.Seats[:], func(s seat) bool { d := s.desk(); return absf(d[0]-p.X) < .02 && absf(d[1]-p.Z) < .02 })
					if slot >= 0 && len(n.Children()) > 0 && !strings.Contains(n.Name, "_") && n.Visible {
						if slot >= want {
							t.Fatalf("%dF %s hires %d: desk %d left standing", level+1, r.ID, hires, slot)
						}
						desks++
					}
				}
				if desks != want {
					t.Fatalf("%dF %s hires %d: %d desks, want %d", level+1, r.ID, hires, desks, want)
				}
				// The keyboards and desk fittings of a vacated desk are not built either.
				count := 0
				if n := scene.Objects["room_"+r.ID].FindByName("detail_" + r.ID); n != nil {
					for _, d := range scene.Drawables {
						if d.Node == n {
							for _, p := range d.Parts {
								count += len(p.Mesh.Indices)
							}
						}
					}
				}
				if full, ok := triangles[r.ID]; ok && count >= full {
					t.Fatalf("%dF %s hires %d: %d fitting indices, %d with every desk", level+1, r.ID, hires, count, full)
				}
				if hires == protocol.MaxStudioHires {
					triangles[r.ID] = count
				}
			}
			// A seat past the company's desks keeps its chair away even when a stale panel still names someone there.
			for _, r := range plan.Rooms {
				if r.Kind != "desk" {
					continue
				}
				f := Floor{Office: true, Room: r.ID, Level: level, Upper: up, Hires: hires, Names: [4]string{"Lead", "Ada", "Bo", "Cy"}}
				w.sceneMode(f)
				for _, chair := range w.officeNodes().reserve {
					if chair.room == r.ID && chair.node.Visible != (chair.slot < want) {
						t.Fatalf("%dF %s hires %d: spare chair %d visible %v", level+1, r.ID, hires, chair.slot, chair.node.Visible)
					}
				}
			}
		}
	}
}

// Collision follows the furnished desks: where a company with fewer specialist desks has no desk or chair the player can stand, the desks left standing still block, a shared island keeps its footprint, and three desks keep the loaded plan.
func TestHiresFreeVacatedDesks(t *testing.T) {
	for level := range protocol.StudioFloors {
		up := level > 0
		base := building(level, up)
		if full := base.staffed(protocol.MaxStudioHires); !slices.Equal(full.obstacles, base.obstacles) {
			t.Fatalf("%dF: the plan with every desk differs from the loaded one", level+1)
		}
		for _, hires := range []int{1, 2, protocol.MaxStudioHires} {
			w := officeWorld("lobby")
			w.level, w.upper, w.hires = level, up, hires
			plan := w.storey()
			if f := (Floor{Level: level, Upper: up, Hires: hires}); f.storey() != plan || plan.hires != hires {
				t.Fatalf("%dF hires %d: the world and the floor see different plans", level+1, hires)
			}
			for i := range plan.Rooms {
				r := &plan.Rooms[i]
				if r.Kind != "desk" {
					continue
				}
				if island(*r) {
					if !slices.Equal(r.Obstacles, base.Rooms[i].Obstacles) {
						t.Fatalf("%dF %s hires %d: a shared island lost its footprint", level+1, r.ID, hires)
					}
					continue
				}
				for n, s := range r.Seats {
					d := s.desk()
					chair, desk := r.at(s.Pos), r.at(d)
					if vacated := n >= r.furnished(); vacated == plan.blocked(desk) {
						t.Errorf("%dF %s hires %d: desk %d blocked %v", level+1, r.ID, hires, n, !vacated)
					} else if vacated && plan.blocked(chair) {
						t.Errorf("%dF %s hires %d: the vacated chair %d still blocks", level+1, r.ID, hires, n)
					}
				}
			}
		}
	}
}

func TestHiddenSeatsHoldNobody(t *testing.T) {
	crews := &[12]Crew{}
	for i, id := range officeRooms {
		crews[i] = Crew{Room: id, Names: [4]string{"Lead", "A", "B", "C"}, Active: 3}
	}
	f := Floor{Office: true, Level: 2, Room: "engineering", Names: [4]string{"Lead", "A", "B", "C"}, Hires: 1, Crews: crews}
	c, ok := f.crewFor("design")
	if !ok || c.Names != [4]string{"Lead", "A", "", ""} || c.Active != -1 {
		t.Fatalf("design kept hidden seats: %+v", c.Names)
	}
	if !f.occupied("engineering", 1) || f.occupied("engineering", 2) || f.occupied("design", 3) {
		t.Fatal("a hidden seat counts as occupied")
	}
	if c, _ := (Floor{Office: true, Level: 2, Crews: crews}).crewFor("design"); c.Names[3] != "C" {
		t.Fatal("the default company lost its third specialist")
	}
}
