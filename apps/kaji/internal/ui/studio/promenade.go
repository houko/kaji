package studio

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/city"
)

// The Product Studio opens an independent office. Only the seven outdoor districts have a shared ground plane.
var promenade = [...]string{"relay", "mill", "archive", "plaza", "guild", "atelier", "observatory"}

const (
	campusPitch = 20
	streetGate  = city.StreetLimit - streetDepth
	officeGate  = 9.6
	campusFront = .18
	campusBack  = 7.8
	campusEnd   = campusPitch/2 - .65
)

func campusIndex(room string) int { return slices.Index(promenade[:], room) }

// CampusNeighbor returns the next outdoor stop in walking order.
func CampusNeighbor(room string, direction int) string {
	index := campusIndex(room)
	next := index + direction
	if (direction != -1 && direction != 1) || index < 0 || next < 0 || next >= len(promenade) {
		return ""
	}
	return promenade[next]
}

func (w *world) startWalk(direction int) {
	direction = max(-1, min(1, direction))
	if CampusNeighbor(w.room, direction) == "" {
		return
	}
	w.pending = -1
	w.travel = true
	w.target = w.doorway().Add(vec{X: float32(direction) * campusPitch})
}

// District-local coordinates keep the camera, star and conversation anchors identical for walking and atlas arrivals. Move both ends of the route across each seam.
func (w *world) crossDistrict() {
	direction := 0
	if w.player.X > campusPitch/2 {
		direction = 1
	}
	if w.player.X < -campusPitch/2 {
		direction = -1
	}
	if direction == 0 {
		return
	}
	next := CampusNeighbor(w.room, direction)
	if next == "" {
		return
	}
	w.room = next
	offset := float32(direction) * campusPitch
	w.player.X -= offset
	w.target.X -= offset
	if w.arrive != nil {
		w.arrive(next)
	}
}

func (w *world) promenadeTarget(dt float32) {
	front, back := float32(campusFront), float32(campusBack)
	if w.room == "plaza" {
		if absf(w.target.X) < 2.4 {
			front = streetGate
		}
		if absf(w.target.X) < 1.6 {
			back = officeGate
		}
	}
	w.target.Z = max(front, min(back, w.target.Z))
	index := campusIndex(w.room)
	if index < 0 {
		w.target.X = max(-campusEnd, min(campusEnd, w.target.X))
		return
	}
	w.target.X = max(-float32(index)*campusPitch-campusEnd, min(float32(len(promenade)-1-index)*campusPitch+campusEnd, w.target.X))
	if w.travel {
		dx := w.player.X - w.target.X
		turn := float32(math.Atan2(float64(dx), 2.4))
		if w.target.Z == officeGate {
			turn = math.Pi
		}
		if w.target.Z == streetGate {
			turn = 0
		}
		w.orbit = wrapAngle(w.orbit + wrapAngle(turn-w.orbit)*min(1, dt*6))
	}
}

func (w *world) posePromenade(room string) {
	nodes := w.built.Objects
	center := campusIndex(room)
	for id := range leaders {
		node := nodes[id]
		index := campusIndex(id)
		if index < 0 || center < 0 {
			node.SetVisible(id == room)
			if id == room {
				node.SetPosition(district.origin)
			}
			continue
		}
		offset := float32(index-center) * campusPitch
		node.SetVisible(absf(offset) <= campusPitch*4)
		if node.Visible {
			node.SetPosition(district.origin.Add(vec{X: offset}))
		}
	}
	nodes["bay"].SetVisible(center < 0)
	if street := nodes["waterfront"]; street != nil {
		street.SetVisible(center >= 0)
		offset := float32(campusIndex("plaza")-center) * campusPitch
		street.SetPosition(vec{X: offset, Z: -streetDepth})
		if w.streetMotion != nil {
			w.streetMotion(w.elapsed, vec{X: -w.player.Z - streetDepth, Z: w.player.X - offset})
		}
	}
}

// The buildings and landscaping share their district’s transform as the player crosses the square.
func fitPromenade(scene *scenemodel.Built) error {
	b, err := newFittings("")
	if err != nil {
		return err
	}
	for i, id := range promenade {
		if err := b.fitSquare(scene, scene.Objects[id], id, i); err != nil {
			return err
		}
	}
	return city.SetDaySky(scene)
}

// Use flat triangles for the inlays so the fine graduations stay round without adding a stack of extruded cylinders.
func (b *fittings) compassRose(accent int) {
	const gold, ivory = 0xc69a56, 0xfff3d9
	point := func(a, r, y float32) vec {
		return b.origin.Add(vec{X: r * sin(a), Y: y, Z: 2.45 + r*cos(a)})
	}
	face := func(c int, a, tip, end vec) {
		base := uint32(len(b.mesh.Positions))
		color := linearTint(c)
		b.mesh.Positions = append(b.mesh.Positions, a, tip, end)
		b.mesh.Normals = append(b.mesh.Normals, vec{Y: 1}, vec{Y: 1}, vec{Y: 1})
		b.colors = append(b.colors, color, color, color)
		b.mesh.Indices = append(b.mesh.Indices, base, base+1, base+2)
	}
	const step = 2 * math.Pi / 96
	for i := range 96 {
		a := float32(i) * step
		outer := float32(0)
		for _, ring := range []struct {
			r float32
			c int
		}{
			{.23, 0xb5bdd2}, {.25, gold}, {.44, ivory}, {.46, gold}, {1.44, 0xb5bdd2}, {1.46, gold}, {1.57, 0xb5bdd2}, {1.59, gold}, {1.91, 0xb5bdd2}, {1.93, ivory}, {1.96, 0x354e74}, {2.21, 0xd9dcea}, {2.24, gold}, {2.41, accent}, {2.45, ivory}, {2.51, 0x354e74},
		} {
			x, y := point(a, ring.r, .01), point(a+step, ring.r, .01)
			face(ring.c, point(a, outer, .01), x, y)
			if outer > 0 {
				face(ring.c, point(a, outer, .01), y, point(a+step, outer, .01))
			}
			outer = ring.r
		}
		h := float32(.064)
		if i%4 == 0 {
			h = .132
		}
		r := 2.26 + h/2
		b.place(&b.cube, ivory, r*sin(a), .014, 2.45+r*cos(a), .019, .005, h, 0, a, 0)
		if i%6 == 0 {
			length := float32(1.18)
			if i%12 == 0 {
				length = 1.86
			}
			root, tip := point(a, .25, .019), point(a, length, .019)
			face(gold, root, tip, point(a+.37, .49, .019))
			face(ivory, root, point(a-.37, .49, .019), tip)
		}
	}
}

func wrapAngle(a float32) float32 { return float32(math.Remainder(float64(a), 2*math.Pi)) }

func officeExit() vec { return terraceCenter(layout.Terrace.Min[1] + 2.15) }

func (w *world) campusExit() int {
	if w.room == "plaza" {
		if w.player.Z <= streetGate+.02 {
			return EnterStreet
		}
		if w.player.Z >= officeGate-.02 {
			return EnterOffice
		}
	}
	return 0
}

// Pass through the mouth of each entrance before turning down a side street. Keep the destination unchanged during this intermediate leg.
func (w *world) nextPavingPoint() vec {
	if w.room == "plaza" {
		if w.player.Z < campusFront && absf(w.target.X) >= 2.4 {
			return vec{X: w.player.X, Z: campusFront}
		}
		if w.player.Z > campusBack && absf(w.target.X) >= 1.6 {
			return vec{X: w.player.X, Z: campusBack}
		}
		if w.target.Z < campusFront && absf(w.player.X) >= 2.4 {
			return vec{X: w.target.X, Z: campusFront}
		}
		if w.target.Z > campusBack && absf(w.player.X) >= 1.6 {
			return vec{X: w.target.X, Z: campusBack}
		}
	}
	return w.target
}

func (b *fittings) fitSquare(scene *scenemodel.Built, parent *scene3d.Node, id string, i int) error {
	accent := []int{0x356678, 0x875f47, 0x43577a, 0x206675, 0x386656, 0x8a4e49, 0x4b5282}[i]
	b.origin = vec{Z: -district.origin.Z}
	b.concourse(accent, i)
	if err := streetFronts(scene, parent, id, i); err != nil {
		return err
	}
	if err := b.attach(scene, parent, id, "walk_"+id); err != nil {
		return err
	}
	return nil
}
