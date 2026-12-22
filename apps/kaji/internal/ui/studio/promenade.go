package studio

import (
	"math"
	"slices"

	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// The Product Studio opens an independent office. Only the seven outdoor districts have a shared ground plane.
var promenade = [...]string{"relay", "mill", "archive", "plaza", "guild", "atelier", "observatory"}

const (
	campusPitch = 20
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
	w.target.Z = max(campusFront, min(campusBack, w.target.Z))
	index := campusIndex(w.room)
	if index < 0 {
		w.target.X = max(-campusEnd, min(campusEnd, w.target.X))
		return
	}
	w.target.X = max(-float32(index)*campusPitch-campusEnd, min(float32(len(promenade)-1-index)*campusPitch+campusEnd, w.target.X))
	if w.travel {
		dx := w.player.X - w.target.X
		turn := float32(math.Atan2(float64(dx), 2.4))
		w.orbit += (turn - w.orbit) * min(1, dt*5)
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
		node.SetVisible(absf(offset) <= campusPitch*2)
		if node.Visible {
			node.SetPosition(district.origin.Add(vec{X: offset}))
		}
	}
	nodes["bay"].SetVisible(center < 0)
	if west := nodes["garden_west"]; west != nil {
		west.SetVisible(center > 0)
		nodes["garden_east"].SetVisible(center >= 0 && center < len(promenade)-1)
	}
}

// Each section belongs to its landmark, including the two halves of the adjoining bridges. All tall fittings sit beyond the north edge of the walkable surface.
func fitPromenade(scene *scenemodel.Built) error {
	b, err := newFittings("")
	if err != nil {
		return err
	}
	for i, id := range promenade {
		accent := []int{0x356678, 0x875f47, 0x43577a, 0x206675, 0x386656, 0x8a4e49, 0x4b5282}[i]
		b.origin = vec{Z: -district.origin.Z}
		b.concourse(accent, i)
		if err := b.attach(scene, scene.Objects[id], id, "walk_"+id); err != nil {
			return err
		}
	}
	return nil
}

func (b *fittings) concourse(accent, index int) {
	const (
		stone = 0xd9d6c7
		gold  = 0xba9153
		trim  = 0x394956
		edge  = 0x818b95
	)
	// The limestone terrace, raised plinths and lower service deck.
	b.box(edge, 0, -.54, -.8, 16.2, .94, 19)
	b.box(trim, 0, -1.16, -.8, 15.8, .31, 18.5)
	b.box(gold, 0, -.31, -.8, 16.26, .061, 19.06)
	b.box(stone, 0, -.053, -5.29, 16.15, .1, 10.6)
	for row := range 7 {
		for col := range 12 {
			tint := []int{0xced1dc, 0xe6dcda, 0xd5d5e1, 0xd4d4e0, 0xdcdbe4}[(col*3+row*7+col*row+index)%5]
			b.box(tint, (float32(col)-5.5)*1.35, -.046, .62+1.24*float32(row), 1.343, .087, 1.233)
		}
	}
	b.compassRose(accent)
	for _, s := range []float32{-1, 1} {
		for _, z := range []float32{2.22, 2.68, 5.81} {
			b.box(gold, s*5.26, .003, z, 5.68, .006, .037)
		}
		b.box(accent, 5.26*s, .002, 2.45, 5.68, .005, .365)
		b.box(gold, s*5.26, .005, 2.45, 5.68, .004, .027)
		// Flat guide lights mark the path without placing obstacles on the paving.
		for i := range 7 {
			x := (2.58 + float32(i)*.8) * s
			b.box(trim, x, .004, 5.51, .245, .008, .108)
			b.box(0xffe1a2, x, .011, 5.51, .16, .008, .052)
		}
		b.arcade(s, accent, s > 0 || index == 0)
		// Timber bridge over the cloud deck.
		b.box(trim, 9.05*s, -.26, 3.87, 1.9, .37, 9.59)
		for i := range 10 {
			b.box([]int{0xb18d70, 0xac8569, 0xb59578}[i%3], (8.195+float32(i)*.19)*s, -.038, 3.87, .183, .075, 9.56)
		}
		for _, z := range []float32{2.22, 2.68, 5.81} {
			b.box(gold, 9.05*s, .006, z, 1.9, .009, .041)
		}
		b.box(accent, 9.05*s, .003, 2.45, 1.9, .006, .366)
		b.box(gold, s*9.05, .008, 2.45, 1.9, .005, .027)
		if index == 0 && s < 0 || index == len(promenade)-1 && s > 0 {
			for i := range 10 {
				b.box(trim, s*9.84, .51, float32(i)-.51, .072, 1.03, .072)
			}
			for _, y := range []float32{.24, .58, 1.02} {
				b.box(gold, s*9.84, y, 3.97, .092, .064, 9.75)
			}
		}
	}
	// South overlook. Keep the rail below the over-the-shoulder camera.
	for i := range 20 {
		x := float32(i) - 9.5
		b.box(trim, x, .46, 8.46, .066, .94, .066)
		b.box(gold, x, .94, 8.46, .115, .072, .11)
	}
	for _, y := range []float32{.2, .48, .93} {
		b.box(trim, 0, y, 8.46, campusPitch, .048, .063)
	}
	b.box(gold, 0, .99, 8.46, campusPitch, .04, .083)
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

// Half of the north arcade on either side of each terrace. The pillar on a shared bridge belongs to the western terrace.
func (b *fittings) arcade(side float32, accent int, endPillar bool) {
	const stone, gold, ivory = 0xf1e4d4, 0xc99b57, 0xfff3db
	for _, x := range []float32{6.7, 10} {
		if x == 10 && !endPillar {
			continue
		}
		b.cylinder(stone, side*x, .18, -.65, .61, .36)
		b.cylinder(ivory, side*x, 2.16, -.65, .33, 3.82)
		for _, y := range []float32{.18, .46, 3.81, 4.02} {
			b.cylinder(gold, side*x, y, -.65, .425, .085)
		}
		b.cylinder(stone, side*x, 4.1, -.65, .47, .18)
		b.place(&b.leaf, accent, side*x, 4.4, -.65, .35, .58, .35, 0, 0, 0)
		b.cylinder(gold, side*x, 4.79, -.65, .042, .45)
	}
	x := side * 8.35
	for i := range 24 {
		a := (float32(i) + .5) * math.Pi / 24
		for _, band := range []struct {
			r, h, d float32
			c       int
		}{
			{1.62, .21, .27, stone}, {1.76, .072, .31, gold}, {1.49, .067, .31, accent},
		} {
			b.place(&b.cube, band.c, x+band.r*cos(a), 2.48+band.r*sin(a), -.65, band.h, .134*band.r, band.d, 0, 0, a)
		}
	}
	b.cylinder(gold, x, 3.59, -.65, .026, .71)
	b.cylinder(accent, x, 3.24, -.65, .28, .09)
	b.place(&b.leaf, 0xffde9c, x, 3, -.65, .26, .44, .26, 0, 0, 0)
	b.cylinder(gold, x, 2.75, -.65, .15, .08)
}
