package studio

import (
	"encoding/json"
	"fmt"
)

// officeLayout is models/office.layout.json, written by `python3 models/build.py --layout` from its LAYOUT dict. Room geometry is in room-local metres (origin at the room centre, local +Z toward the door and the camera); room centres and the corridor graph are world metres on the floor plane (X east, Z south).
type officeLayout struct {
	level     int
	obstacles []rect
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
	level  int
	upper  bool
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
	switch level {
	case 2:
		return &engineeringFloor
	case 3:
		return &creativeFloor
	case 4:
		return &publishingFloor
	}
	return storey(upper)
}

func (w *world) storey() *officeLayout { return building(w.level, w.upper) }
func (f Floor) storey() *officeLayout  { return building(f.Level, f.Upper) }

func loadStorey(name string, upper bool) officeLayout {
	data, err := assets.ReadFile("models/" + name + ".layout.json")
	if err != nil {
		panic(err)
	}
	var l officeLayout
	if err := json.Unmarshal(data, &l); err != nil {
		panic(fmt.Errorf("office layout: %w", err))
	}
	l.level = map[string]int{"research": 1, "engineering": 2, "creative": 3, "publishing": 4}[name]
	l.obstacles = append(append([]rect(nil), l.Props...), l.Core)
	for i := range l.Rooms {
		r := &l.Rooms[i]
		r.upper = upper
		r.level = l.level
		for _, b := range r.Obstacles {
			l.obstacles = append(l.obstacles, r.worldRect(b))
		}
	}
	return l
}

func liftCenter() float32 { return (layout.Lifts[0] + layout.Lifts[1]) / 2 }

func nearestLift(x float32) int {
	if x > liftCenter() {
		return 1
	}
	return 0
}

// DeskCapacity excludes reception, lounge and meeting seats.
func DeskCapacity(level int, id string) int {
	if r, ok := building(level, level > 0).room(id); ok && r.Kind == "desk" {
		return min(r.Stations, len(r.Seats))
	}
	return 0
}

// layoutRoom is the office room with this id.
// Project wings reuse the production floor's walkable desk islands and their authored chair counts.
func WingCapacity(id string) int {
	if r, ok := research.room(id); ok && r.Kind == "desk" {
		return min(r.Stations, len(r.Seats))
	}
	return 0
}

func layoutRoom(id string) (*roomLayout, bool) { return layout.room(id) }
func (layout *officeLayout) room(id string) (*roomLayout, bool) {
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
