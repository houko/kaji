package studio

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// chartDeskQuads stores precomputed world-space XZ quads for one furnished desk seat on the software floor chart.
type chartDeskQuads struct {
	roomIdx  int
	chair    [4]float32
	back     [4]float32
	top      [4]float32
	monitor  [4]float32
	keyboard [4]float32
}

// officeLayout is models/office.layout.json, written by `python3 models/build.py --layout` from its LAYOUT dict. Room geometry is in room-local metres (origin at the room centre, local +Z toward the door and the camera); room centres and the corridor graph are world metres on the floor plane (X east, Z south).
type officeLayout struct {
	level int
	// hires is the number of specialist desks per desk room this plan is furnished for (officeLayout.staffed); zero, as loaded, furnishes every seat.
	hires          int
	obstacles      []rect
	chartObstacles []rect
	chartDesks     []chartDeskQuads
	roomIndex      map[string]int
	Version   int        `json:"version"`
	Bounds    rect       `json:"bounds"`
	Lifts     [2]float32 `json:"lifts"`
	Terrace   rect       `json:"terrace"`
	// Props are corridor furniture (plants, benches, water coolers, vending machines) as world-metre rectangles; the kind each was built as is in the JSON for the model builder only.
	Props []rect `json:"props"`
	// Core is the executive desk footprint in the atrium.
	Core  rect         `json:"core"`
	Rooms []roomLayout `json:"rooms"`
	Graph corridors    `json:"graph"`
}

// rect is an axis-aligned floor rectangle as [x, z] corners.
type rect struct {
	Min [2]float32 `json:"min"`
	Max [2]float32 `json:"max"`
}

func (r rect) contains(x, z float32) bool {
	return x >= r.Min[0] && x <= r.Max[0] && z >= r.Min[1] && z <= r.Max[1]
}

// occluder is a wall box from the floor to Height that hides what stands behind it.
type occluder struct {
	rect
	Height float32 `json:"height"`
}

// seat is a place for one person in a room. Yaw 0 faces local +Z and turns like math3d rotY. Approach is where the CEO stands to talk to the seat, facing ApproachYaw.
type seat struct {
	Pos         [2]float32 `json:"pos"`
	Yaw         float32    `json:"yaw"`
	Kind        string     `json:"kind"` // chair, sofa or stool
	Approach    [2]float32 `json:"approach"`
	ApproachYaw float32    `json:"approachYaw"`
}

type roomLayout struct {
	level int
	upper bool
	// hires is the number of specialist desks the built scene furnishes in a desk room, set on the copy officeLayout.staffed makes; zero, as loaded, furnishes every seat.
	hires  int
	ID     string     `json:"id"`
	Kind   string     `json:"kind"` // desk, meeting, lounge or lobby
	Center [2]float32 `json:"center"`
	Half   [2]float32 `json:"half"`
	Accent string     `json:"accent"`
	Carpet string     `json:"carpet"`
	// Closed rooms (the meeting room and security) have glass walls on three sides; every other room is an open zone whose only wall is its back edge.
	Closed bool `json:"closed,omitempty"`
	// Door is the local x range of the way in: a closed room's opening in its front wall, an open zone's entrance from the corridor.
	Door    [2]float32 `json:"door"`
	Doorway [2]float32 `json:"doorway"`
	Inside  [2]float32 `json:"inside"`
	// Sign and Lamp are local [x, y, z] anchors.
	Sign [3]float32 `json:"sign"`
	Lamp [3]float32 `json:"lamp"`
	// Seat 0 is the lead or receptionist, seats 1 to 3 the hires; in the lounge all four are resting places.
	Stations int     `json:"stations"`
	Seats    [4]seat `json:"seats"`
	// Present and Call are [x, z, yaw]: where the lead presents at the board and where the lead calls the CEO from the door. Only rooms that take assignments (desk and meeting) have them.
	Present   *[3]float32 `json:"present,omitempty"`
	Call      *[3]float32 `json:"call,omitempty"`
	Obstacles []rect      `json:"obstacles"`
	Occluders []occluder  `json:"occluders"`
}

// corridors is the walkable graph: 16 grid junctions first, then a pair of junctions per aisle between neighbouring zones, then one node per room doorway.
type corridors struct {
	Nodes [][2]float32   `json:"nodes"`
	Edges [][2]int       `json:"edges"`
	Doors map[string]int `json:"doors"`
}

var layout = loadStorey("office", false)
var research = loadStorey("research", true)

func storey(upper bool) *officeLayout {
	if upper {
		return &research
	}
	return &layout
}

var engineeringFloor = loadStorey("engineering", true)
var creativeFloor = loadStorey("creative", true)
var publishingFloor = loadStorey("publishing", true)

func building(level int, upper bool) *officeLayout {
	if set := activeAssets.Load(); set != nil {
		if level < 1 || level >= len(set.plans) {
			level = 0
			if upper {
				level = 1
			}
		}
		return set.plans[level][protocol.MaxStudioHires-1]
	}
	switch level {
	case 1:
		return &research
	case 2:
		return &engineeringFloor
	case 3:
		return &creativeFloor
	case 4:
		return &publishingFloor
	}
	return storey(upper)
}

// storey is the plan of the floor in view as furnished for the company's specialist desks, so collision, routes and the floor plan follow the desks the scene builds.
func (w *world) storey() *officeLayout { return building(w.level, w.upper).staffed(w.hires) }
func (f Floor) storey() *officeLayout  { return building(f.Level, f.Upper).staffed(f.Hires) }

func loadStorey(name string, upper bool) officeLayout {
	l, err := readStorey(assets, name, upper)
	if err != nil {
		panic(err)
	}
	return l
}

func readStorey(files fs.FS, name string, upper bool) (officeLayout, error) {
	data, err := fs.ReadFile(files, "models/"+name+".layout.json")
	if err != nil {
		return officeLayout{}, err
	}
	var l officeLayout
	if err := json.Unmarshal(data, &l); err != nil {
		return officeLayout{}, fmt.Errorf("office layout: %w", err)
	}
	l.level = map[string]int{"research": 1, "engineering": 2, "creative": 3, "publishing": 4}[name]
	l.roomIndex = make(map[string]int, len(l.Rooms))
	for i := range l.Rooms {
		l.Rooms[i].upper = upper
		l.Rooms[i].level = l.level
		l.roomIndex[l.Rooms[i].ID] = i
	}
	l.collectObstacles()
	return l, nil
}

// collectObstacles gathers the world-metre collision rectangles: the corridor props, the executive desk and every room's obstacles, and precomputes static software chart geometry.
func (l *officeLayout) collectObstacles() {
	l.obstacles = append(append([]rect(nil), l.Props...), l.Core)
	l.chartObstacles = l.chartObstacles[:0]
	l.chartDesks = l.chartDesks[:0]
	for i := range l.Rooms {
		r := &l.Rooms[i]
		for _, b := range r.Obstacles {
			wr := r.worldRect(b)
			l.obstacles = append(l.obstacles, wr)
			if b.Min[0] >= -r.Half[0] && b.Max[0] <= r.Half[0] && b.Min[1] >= -r.Half[1] && b.Max[1] <= r.Half[1] {
				l.chartObstacles = append(l.chartObstacles, wr)
			}
		}
		if r.Kind == "desk" && !island(*r) {
			for _, s := range r.Seats[:r.furnished()] {
				orig := r.at(s.Pos)
				sy64, cy64 := math.Sincos(float64(s.Yaw))
				sy, cy := float32(sy64), float32(cy64)
				quad := func(lx0, lz0, lx1, lz1 float32) [4]float32 {
					return [4]float32{
						orig.X + lx0*cy + lz0*sy,
						orig.Z + lz0*cy - lx0*sy,
						orig.X + lx1*cy + lz1*sy,
						orig.Z + lz1*cy - lx1*sy,
					}
				}
				l.chartDesks = append(l.chartDesks, chartDeskQuads{
					roomIdx:  i,
					chair:    quad(-.29, -.29, .29, .23),
					back:     quad(-.24, -.22, .24, .17),
					top:      quad(-.63, .30, .63, 1.0),
					monitor:  quad(-.44, .69, .44, .85),
					keyboard: quad(-.22, .37, .22, .48),
				})
			}
		}
	}
}

func liftCenter() float32 { return (layout.Lifts[0] + layout.Lifts[1]) / 2 }

func nearestLift(x float32) int {
	if x > liftCenter() {
		return 1
	}
	return 0
}

// DeskCapacity is how many staff a room seats in a company with this many specialist desks per room (protocol.StudioProfile.Hires). It excludes reception, lounge and meeting seats.
func DeskCapacity(level int, id string, hires int) int {
	if r, ok := building(level, level > 0).room(id); ok && r.Kind == "desk" {
		return min(r.Stations, r.seatsFor(hires))
	}
	return 0
}

// activeHires is the number of specialist desks per room, 1 to protocol.MaxStudioHires; any other value reads as protocol.MaxStudioHires.
func activeHires(hires int) int {
	if hires < 1 || hires > protocol.MaxStudioHires {
		return protocol.MaxStudioHires
	}
	return hires
}

// seatsFor is how many of the room's seats a company with this many specialist desks per room uses: the lead's seat and one desk per specialist in a desk room, every seat elsewhere. Seats from this index on have no furniture and take no staff.
func (r *roomLayout) seatsFor(hires int) int {
	if r.Kind != "desk" {
		return len(r.Seats)
	}
	return min(len(r.Seats), 1+activeHires(hires))
}

// furnished is how many of the room's seats the built scene furnishes.
func (r *roomLayout) furnished() int { return r.seatsFor(r.hires) }

// staffedPlans are the five storeys furnished for 1 to protocol.MaxStudioHires specialist desks per room, built once so a floor's plan is the same value from frame to frame.
var staffedPlans = func() (plans [protocol.StudioFloors][protocol.MaxStudioHires]*officeLayout) {
	for level := range plans {
		for i := range plans[level] {
			plans[level][i] = building(level, level > 0).furnish(i + 1)
		}
	}
	return plans
}()

// staffed is the plan to furnish for a company with this many specialist desks per room: fitStorey leaves out the desks and chairs of the seats past them, and the bench clusters shrink to the desks left standing, so the floor where a vacated desk stood is walkable.
func (layout *officeLayout) staffed(hires int) *officeLayout {
	if set := activeAssets.Load(); set != nil {
		return set.plans[layout.level][activeHires(hires)-1]
	}
	return staffedPlans[layout.level][activeHires(hires)-1]
}

// furnish copies the loaded plan for a company with this many specialist desks per room.
func (layout *officeLayout) furnish(hires int) *officeLayout {
	plan := *layout
	plan.hires = hires
	plan.Rooms = slices.Clone(layout.Rooms)
	for i := range plan.Rooms {
		r := &plan.Rooms[i]
		r.hires = hires
		r.Obstacles = r.benchObstacles()
	}
	plan.collectObstacles()
	return &plan
}

// benchObstacles are the room's obstacles with its bench cluster cut down to the desks it furnishes. The four bench desks stand back to back in two rows, seats 0 and 1 in one and seats 2 and 3 in the other, under one cluster rectangle that covers their desks and chairs; seats 0 and 1 are always furnished, so the cluster keeps their row's half and, of the other row, the quarter of each seat still furnished. A shared island and a room that furnishes every seat keep their obstacles.
func (r *roomLayout) benchObstacles() []rect {
	if r.Kind != "desk" || island(*r) || r.furnished() >= len(r.Seats) {
		return r.Obstacles
	}
	near, far := r.Seats[0].desk(), r.Seats[2].desk()
	cluster := slices.IndexFunc(r.Obstacles, func(b rect) bool { return b.contains(near[0], near[1]) && b.contains(far[0], far[1]) })
	if cluster < 0 {
		return r.Obstacles
	}
	b := r.Obstacles[cluster]
	// The rows meet where the back-to-back desks touch, halfway between the desk centres.
	split := (near[1] + far[1]) / 2
	kept, other := b, b
	if near[1] < split {
		kept.Max[1], other.Min[1] = split, split
	} else {
		kept.Min[1], other.Max[1] = split, split
	}
	out := append(slices.Clone(r.Obstacles[:cluster]), kept)
	// The two desks of a row meet halfway between their seats.
	middle := (r.Seats[2].Pos[0] + r.Seats[3].Pos[0]) / 2
	for _, s := range r.Seats[2:r.furnished()] {
		quarter := other
		if s.Pos[0] < middle {
			quarter.Max[0] = middle
		} else {
			quarter.Min[0] = middle
		}
		out = append(out, quarter)
	}
	return append(out, r.Obstacles[cluster+1:]...)
}

// desk is where the desk in front of the seat stands: kaji-assets/studio/models/build.py centres each bench desk 0.65 m ahead of its chair.
func (s seat) desk() [2]float32 {
	return [2]float32{s.Pos[0] + sin(s.Yaw)*.65, s.Pos[1] + cos(s.Yaw)*.65}
}

// layoutRoom is the office room with this id.
func layoutRoom(id string) (*roomLayout, bool) { return layout.room(id) }
func (layout *officeLayout) room(id string) (*roomLayout, bool) {
	if idx, ok := layout.roomIndex[id]; ok && idx < len(layout.Rooms) {
		return &layout.Rooms[idx], true
	}
	for i := range layout.Rooms {
		if layout.Rooms[i].ID == id {
			return &layout.Rooms[i], true
		}
	}
	return nil, false
}

// Office rooms are never turned, so local to world is a translation by the room centre.

// frame places the room's set at its centre with yaw 0.
func (r *roomLayout) frame() frame { return frame{origin: vec{X: r.Center[0], Z: r.Center[1]}} }

// world converts a local point, keeping its height.
func (r *roomLayout) world(local vec) vec {
	return vec{X: local.X + r.Center[0], Y: local.Y, Z: local.Z + r.Center[1]}
}

// at converts a local [x, z] floor point.
func (r *roomLayout) at(p [2]float32) vec { return vec{X: p[0] + r.Center[0], Z: p[1] + r.Center[1]} }

// at3 converts a local [x, y, z] anchor such as Sign or Lamp.
func (r *roomLayout) at3(p [3]float32) vec {
	return vec{X: p[0] + r.Center[0], Y: p[1], Z: p[2] + r.Center[1]}
}

// local converts a world point into the room's frame.
func (r *roomLayout) local(p vec) vec { return vec{X: p.X - r.Center[0], Y: p.Y, Z: p.Z - r.Center[1]} }

// worldRect converts a local rectangle.
func (r *roomLayout) worldRect(b rect) rect {
	return rect{Min: [2]float32{b.Min[0] + r.Center[0], b.Min[1] + r.Center[1]}, Max: [2]float32{b.Max[0] + r.Center[0], b.Max[1] + r.Center[1]}}
}

// node is a corridor graph node on the floor.
func (c corridors) node(i int) vec { return vec{X: c.Nodes[i][0], Z: c.Nodes[i][1]} }

// OfficeFootprints returns room bounds in floor-relative coordinates for the operations display.
func OfficeFootprints(level int) [][4]float32 {
	l := building(level, level > 0)
	b := l.Bounds
	width, depth := b.Max[0]-b.Min[0], b.Max[1]-b.Min[1]
	out := make([][4]float32, 0, len(l.Rooms))
	for _, r := range l.Rooms {
		out = append(out, [4]float32{(r.Center[0] - r.Half[0] - b.Min[0]) / width, (r.Center[1] - r.Half[1] - b.Min[1]) / depth, (r.Center[0] + r.Half[0] - b.Min[0]) / width, (r.Center[1] + r.Half[1] - b.Min[1]) / depth})
	}
	return out
}
