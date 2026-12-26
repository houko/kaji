package studio

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

// SeatLabels are the localized names of the seat states. The screen fills them because the scene has no locale.
type SeatLabels struct {
	Idle, Working, Thinking, Attention, Error, Celebrating string
}

func (l SeatLabels) of(status string) string {
	switch status {
	case SeatWorking:
		return l.Working
	case SeatThinking:
		return l.Thinking
	case SeatAttention:
		return l.Attention
	case SeatError:
		return l.Error
	case SeatCelebrating:
		return l.Celebrating
	}
	return l.Idle
}

// personHit is the area of the canvas where a click selects one person, from just above the head to the feet.
type personHit struct {
	room, title, name, status string
	seat                      int
	head                      vec
	depth                     float32
	x0, y0, x1, y1            float32
}

var personIDCache = func() map[string][4]string {
	m := make(map[string][4]string, len(officeRooms))
	for _, room := range officeRooms {
		var ids [4]string
		for seat := range 4 {
			ids[seat] = fmt.Sprintf("studio-person-%s-%d", room, seat)
		}
		m[room] = ids
	}
	return m
}()

func (p *personHit) id() string {
	if p.seat >= 0 && p.seat < 4 {
		if ids, ok := personIDCache[p.room]; ok {
			return ids[p.seat]
		}
	}
	return fmt.Sprintf("studio-person-%s-%d", p.room, p.seat)
}

func (p *personHit) holds(x, y float32) bool { return x > p.x0 && x < p.x1 && y >= p.y0 && y <= p.y1 }

// people are the click areas of everyone on the floor in front of the camera, including those off screen.
func (w *world) people(cam *scene3d.Camera, width, height float32, f Floor) []personHit {
	out := w.personScratch[:0]
	sp := newScreenProjector(cam, width, height)
	floorPlan := w.storey()
	hires := f.ActiveHires()
	for idx := range f.Crews {
		c := f.Crews[idx]
		r, ok := floorPlan.room(c.Room)
		if !ok {
			continue
		}
		if c.Room == f.Room {
			c.Names = f.Names
		}
		c.vacate(r.seatsFor(hires))
		buf, n := w.livePeopleBuf(r, c, c.Names)
		for pi := range n {
			p := buf[pi]
			if f.FirstPerson && p.pos.Sub(w.player).LenSq() > 36 {
				continue
			}
			foot, depth, ok := sp.project(p.pos)
			if !ok {
				continue
			}
			top := p.pos.Add(vec{Y: tagHeight(p.standing)})
			head, _, visible := sp.project(top)
			if !visible {
				continue
			}
			reach := max(12, (foot.Y-head.Y)*.38)
			if f.ControlRoom {
				reach = max(16, reach)
			}
			out = append(out, personHit{room: c.Room, title: c.Title, name: p.name, status: c.resolvedSeatStatus(p.seat), seat: p.seat, head: top, depth: depth,
				x0: head.X - reach, y0: head.Y - 15, x1: head.X + reach, y1: foot.Y + 5})
		}
	}
	w.personScratch = out
	return out
}

// personAt is the index of the person a click at (x, y) selects, the nearest to the camera, or -1.
func personAt(people []personHit, x, y float32) int {
	best := -1
	for i := range people {
		if people[i].holds(x, y) && (best < 0 || people[i].depth < people[best].depth) {
			best = i
		}
	}
	return best
}

// coveredByNearer reports whether any person nearer than people[i] (or equal depth with smaller index) contains (x, y).
func coveredByNearer(people []personHit, i int, x, y float32) bool {
	depth := people[i].depth
	for j := range people {
		if j == i {
			continue
		}
		d := people[j].depth
		if (d < depth || (d == depth && j < i)) && people[j].holds(x, y) {
			return true
		}
	}
	return false
}

// signAt is the topmost sign or name tag drawn at (x, y).
func (w *world) signAt(x, y float32) (signHit, bool) {
	for i := len(w.signs) - 1; i >= 0; i-- {
		if s := w.signs[i]; x >= s.x0 && x <= s.x1 && y >= s.y0 && y <= s.y1 {
			return s, true
		}
	}
	return signHit{}, false
}

// overStandUp reports whether (x, y) is on the hint that ends sitting or an object view.
func overStandUp(x, y, width float32) bool { return absf(x-width/2) < 65 && y >= 58 && y <= 100 }

// peopleClickable reports whether tap can select people at all on this floor.
func (w *world) peopleClickable(f Floor) bool {
	return f.Office && f.Crews != nil && w.inspect != nil && !w.roofView && w.objectView == nil && f.Lift == 0 && !f.Closeup && w.closeup <= .15 && !f.Portrait && (!f.Menu || f.SceneClick)
}

// clickPoint is a point on screen where a click selects people[i], preferring the middle of what is visible of them. There is none when they are off screen or covered by a sign, someone nearer or a panel over the canvas.
func (w *world) clickPoint(people []personHit, i int, width, height float32) (float32, float32, bool) {
	p := &people[i]
	x0, y0, x1, y1 := max(0, p.x0), max(0, p.y0), min(width, p.x1), min(height, p.y1)
	if x1-x0 < 4 || y1-y0 < 4 {
		return 0, 0, false
	}
	// Pre-filter signs and nearer people whose bounding boxes overlap [x0, y0, x1, y1].
	var ovSigns [16]int
	nSigns := 0
	signsOverflow := false
	for si := len(w.signs) - 1; si >= 0; si-- {
		s := &w.signs[si]
		if s.x1 < x0 || s.x0 > x1 || s.y1 < y0 || s.y0 > y1 {
			continue
		}
		if nSigns < len(ovSigns) {
			ovSigns[nSigns] = si
			nSigns++
		} else {
			signsOverflow = true
			break
		}
	}
	var ovNear [16]int
	nNear := 0
	nearOverflow := false
	depth := p.depth
	for j := range people {
		if j == i {
			continue
		}
		o := &people[j]
		if o.depth > depth || (o.depth == depth && j > i) {
			continue
		}
		if o.x1 <= x0 || o.x0 >= x1 || o.y1 < y0 || o.y0 > y1 {
			continue
		}
		if nNear < len(ovNear) {
			ovNear[nNear] = j
			nNear++
		} else {
			nearOverflow = true
			break
		}
	}
	sitting := w.sitting()
	if nSigns == 0 && !signsOverflow && nNear == 0 && !nearOverflow && !sitting && w.uncovered == nil {
		return x0 + (x1-x0)*.5, y0 + (y1-y0)*.5, true
	}
	for _, v := range [...]float32{.5, .3, .7, .1, .9} {
		for _, u := range [...]float32{.5, .2, .8} {
			x, y := x0+(x1-x0)*u, y0+(y1-y0)*v
			if sitting && overStandUp(x, y, width) {
				continue
			}
			var hitSign signHit
			hasSign := false
			if signsOverflow {
				hitSign, hasSign = w.signAt(x, y)
			} else {
				for k := range nSigns {
					s := w.signs[ovSigns[k]]
					if x >= s.x0 && x <= s.x1 && y >= s.y0 && y <= s.y1 {
						hitSign, hasSign = s, true
						break
					}
				}
			}
			if hasSign {
				// A name tag in the control room selects the same person.
				if hitSign.seat != p.seat || hitSign.room != p.room {
					continue
				}
			} else if nearOverflow {
				if coveredByNearer(people, i, x, y) {
					continue
				}
			} else {
				covered := false
				for k := range nNear {
					if people[ovNear[k]].holds(x, y) {
						covered = true
						break
					}
				}
				if covered {
					continue
				}
			}
			if w.uncovered == nil || w.uncovered(x, y) {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

// behindWall reports whether a full-height wall hides p in the first-person view. The other views look over the walls or fade them.
func (w *world) behindWall(p *personHit, eye vec, f Floor) bool {
	if !f.FirstPerson || w.built == nil {
		return false
	}
	ray := math3d.Ray{Origin: eye, Dir: p.head.Sub(eye)}
	l := w.storey()
	for i := range l.Rooms {
		r := &l.Rooms[i]
		for _, wall := range r.Occluders {
			b := r.worldRect(wall.rect)
			if t, _, hit := ray.IntersectAABB(math3d.AABB{Min: vec{X: b.Min[0], Z: b.Min[1]}, Max: vec{X: b.Max[0], Y: wall.Height, Z: b.Max[1]}}); hit && t < 1 {
				return true
			}
		}
	}
	return false
}

// nodeInterval is how often, in seconds, the people's accessible elements follow the camera and the people. Replacing them on every frame would have the platform update each one 60 times a second.
const nodeInterval = .1

// nameUpdate is what the accessible elements were last built from.
type nameUpdate struct {
	floor         Floor
	width, height float32
	at            float32
	ready         bool
}

// namePeople gives everyone a click can select an accessible button at their place on the canvas.
func (w *world) namePeople(d *core.Drawing, width, height float32, f Floor) {
	last := &w.named
	changed := last.width != width || last.height != height || last.floor != f
	if changed && w.recheck != nil {
		w.recheck()
	}
	if changed || !last.ready || w.elapsed-last.at >= nodeInterval {
		*last = nameUpdate{floor: f, width: width, height: height, at: w.elapsed, ready: true}
		w.nodes = w.personNodes(w.nodes[:0], width, height, f)
	}
	for _, n := range w.nodes {
		d.Node(n)
	}
}

type statusLabelKey struct {
	name, state string
}

func (w *world) personLabelCached(name, state string) string {
	if state == "" {
		return name
	}
	key := statusLabelKey{name: name, state: state}
	if w.statusLabelCache != nil {
		if got, ok := w.statusLabelCache[key]; ok {
			return got
		}
	}
	got := name + " · " + state
	if w.statusLabelCache == nil {
		w.statusLabelCache = make(map[statusLabelKey]string, 64)
	} else if len(w.statusLabelCache) >= 256 {
		clear(w.statusLabelCache)
	}
	w.statusLabelCache[key] = got
	return got
}

func (w *world) personNodes(nodes []core.CanvasNode, width, height float32, f Floor) []core.CanvasNode {
	if width <= 0 || height <= 0 || !w.peopleClickable(f) {
		return nodes
	}
	cam := w.camera(width / height)
	people := w.people(cam, width, height, f)
	for i := range people {
		p := &people[i]
		if _, _, ok := w.clickPoint(people, i, width, height); !ok || w.behindWall(p, cam.Pos, f) {
			continue
		}
		// Whole points keep a person who only sways in their chair from changing the element.
		x0 := core.Points(math.Round(float64(max(0, p.x0))))
		y0 := core.Points(math.Round(float64(max(0, p.y0))))
		x1 := core.Points(math.Round(float64(min(width, p.x1))))
		y1 := core.Points(math.Round(float64(min(height, p.y1))))
		label := w.personLabelCached(p.name, f.SeatLabels.of(p.status))
		nodes = append(nodes, core.CanvasNode{ID: p.id(), Role: core.RoleButton, Label: label, ValueText: p.title,
			Bounds: core.Bounds{Origin: core.Point{X: x0, Y: y0}, Size: core.Size{Width: x1 - x0, Height: y1 - y0}}})
	}
	return nodes
}

// pressPerson clicks the person an accessible element stands for, wherever they are by now.
func (w *world) pressPerson(id string, width, height float32, f Floor) {
	if width <= 0 || height <= 0 || !w.peopleClickable(f) {
		return
	}
	people := w.people(w.camera(width/height), width, height, f)
	for i := range people {
		if people[i].id() != id {
			continue
		}
		if x, y, ok := w.clickPoint(people, i, width, height); ok {
			w.tap(x, y, width, height, f)
		}
		return
	}
}
